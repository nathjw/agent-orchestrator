package workflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/github"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type publicationTarget struct {
	provider *github.Provider
	login    string
	owner    *Implementation
}

func (p publicationTarget) materials(ctx context.Context, key string, target flow.Check) (Materials, error) {
	ref, base, err := p.provider.WorkflowTarget(ctx, target.PRURL, target.HeadSHA, p.login)
	if err != nil {
		return Materials{}, err
	}
	repo, diff, mergeBase, err := p.comparison(ctx, key, ref, base, false)
	if err != nil {
		return Materials{}, err
	}
	source, err := p.owner.selectSource(ctx, repo, p.owner.Plan.ReviewSource(), key, target.HeadSHA, mergeBase, diff)
	if err != nil {
		return Materials{}, err
	}
	return Materials{URL: ref.URL, SHA: target.HeadSHA, Source: source, Diff: diff}, nil
}

func diffHeader(ref ports.SCMPRRef, base string) string {
	return fmt.Sprintf("%s\nhead %s\nbase %s\n", ref.URL, ref.ReviewTargetSHA, base)
}

func (p publicationTarget) comparison(ctx context.Context, key string, ref ports.SCMPRRef, base string, legacy bool) (repository, Pin, string, error) {
	head := ref.ReviewTargetSHA
	if !commit.MatchString(base) || !commit.MatchString(head) || ref.Repo.Repo == "" {
		return repository{}, Pin{}, "", errors.New("missing PR repository or full base and head commits")
	}
	repo, err := p.owner.repository(ctx, p.owner.Plan.ReviewSource().Repository, ref.Repo.Repo)
	if err != nil {
		return repository{}, Pin{}, "", err
	}
	for _, sha := range []string{base, head} {
		b, err := repo.objects(ctx, 128, "rev-parse", "--verify", sha+"^{commit}")
		if err != nil || strings.TrimSpace(string(b)) != sha {
			return repository{}, Pin{}, "", fmt.Errorf("review of %s requires local commits %s and %s", ref.Repo.Repo, base, head)
		}
	}
	b, err := repo.objects(ctx, 128, "merge-base", "--all", base, head)
	mergeBase := strings.TrimSpace(string(b))
	if err != nil || !commit.MatchString(mergeBase) {
		return repository{}, Pin{}, "", fmt.Errorf("review of %s requires local commits %s and %s with one merge base", ref.Repo.Repo, base, head)
	}
	header := diffHeader(ref, base) + "merge base " + mergeBase + "\n"
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--src-prefix=a/", "--dst-prefix=b/", "--unified=3"}
	if legacy {
		// Old passes used Git's rename and submodule defaults. Even an
		// unchanged comparison can differ if we apply the new flags.
		header = ref.URL + "\n" + head + "\n"
		args = append(args, base+"..."+head, "--")
	} else {
		args = append(args, "--no-renames", "--ignore-submodules=none", "--submodule=short", mergeBase, head, "--")
	}
	diff, err := repo.objects(ctx, maxContext-len(header), args...)
	if err != nil {
		return repository{}, Pin{}, "", fmt.Errorf("review diff for %s: %w", ref.Repo.Repo, err)
	}
	if len(diff) == 0 || !utf8.Valid(diff) || bytes.IndexByte(diff, 0) >= 0 {
		return repository{}, Pin{}, "", selectionError("review requires a nonempty UTF-8 diff")
	}
	return repo, Pin{Session: p.owner.Run.Root, Artifact: key, Version: 1, Content: append([]byte(header), diff...), internal: true}, mergeBase, nil
}

// Check the provider immediately before a new inference. Recovery of an
// already dispatched reader remains lookup-only, even on a retired head.
func (p publicationTarget) checkReader(ctx context.Context, run domain.ReviewRun, e flow.Effect) error {
	ref, ok := e.Inputs["diff"].(flow.Ref)
	if !ok || ref.Kind != "Artifact" {
		return ErrStale
	}
	b, err := p.owner.Coordinator.Artifact(ctx, p.owner.Run, ref.ID)
	if err != nil {
		return err
	}
	target, base, err := p.provider.WorkflowTarget(ctx, run.PRURL, run.TargetSHA, p.login)
	if err != nil {
		return err
	}
	if bytes.HasPrefix(b, []byte(diffHeader(target, base))) {
		return nil
	}
	if !legacyDiff(target, b) {
		return errComparisonChanged
	}
	// Legacy pins omit the base. Rebuild the original comparison before
	// every new inference, even for roles without a source grant.
	repo, err := p.verifyComparison(ctx, run.ID, target, base, ref.ID, b)
	if err != nil || e.Inputs["source"] == nil {
		return err
	}
	head, ok := e.Inputs["head"].(flow.Ref)
	if !ok || head.Kind != "Head" || head.ID != flow.Identity(run.ID, run.PRURL, run.TargetSHA) {
		return ErrStale
	}
	source, ok := e.Inputs["source"].(flow.Ref)
	if !ok || source.Kind != "Snapshot" || source.ID != run.TargetSHA || len(p.owner.Plan.ReviewSource().Required) != 0 {
		return ErrStale
	}
	key := legacyReviewKey(run.ID, ref.ID, run.TargetSHA)
	_, err = p.owner.legacyPin(ctx, key, run.TargetSHA, func() (repository, error) { return repo, nil })
	return err
}

// Retargeting can change the three-dot diff without changing the head.
// Compare the exact bytes shown to readers, including on receipt recovery.
func (p publicationTarget) checkedTarget(ctx context.Context, run domain.ReviewRun, s PanelSubmission) (ports.SCMPRRef, []byte, error) {
	ref, base, err := p.provider.WorkflowTarget(ctx, run.PRURL, run.TargetSHA, p.login)
	if err != nil {
		return ports.SCMPRRef{}, nil, err
	}
	pinned, err := p.owner.Coordinator.Artifact(ctx, p.owner.Run, s.DiffID)
	if err != nil {
		return ports.SCMPRRef{}, nil, err
	}
	if _, err = p.verifyComparison(ctx, run.ID, ref, base, s.DiffID, pinned); err != nil {
		return ports.SCMPRRef{}, nil, err
	}
	return ref, pinned, nil
}

func legacyDiff(ref ports.SCMPRRef, pinned []byte) bool {
	return bytes.HasPrefix(pinned, []byte(ref.URL+"\n"+ref.ReviewTargetSHA+"\n"))
}

func (p publicationTarget) verifyComparison(ctx context.Context, pass string, ref ports.SCMPRRef, base, diffID string, pinned []byte) (repository, error) {
	legacy := legacyDiff(ref, pinned)
	repo, diff, _, err := p.comparison(ctx, pass, ref, base, legacy)
	if err != nil {
		return repository{}, err
	}
	if !bytes.Equal(pinned, diff.Content) || diff.Ref().ID != diffID {
		if legacy {
			// A pre-upgrade POST may already have succeeded. A mismatch
			// cannot release its publication barrier for a replacement.
			return repository{}, errors.New("cannot verify the original legacy review comparison")
		}
		return repository{}, errComparisonChanged
	}
	return repo, nil
}

func reviewBody(run domain.ReviewRun, s PanelSubmission) string {
	return ":robot: " + s.Body + "\n\n<!-- " + run.ID + " -->"
}
func (p publicationTarget) Publish(ctx context.Context, run domain.ReviewRun, s PanelSubmission, recheck func() error) (PublicationReceipt, error) {
	ref, diff, err := p.checkedTarget(ctx, run, s)
	if err != nil {
		return PublicationReceipt{}, errors.Join(errPublicationPreflight, err)
	}
	comments := reviewComments(diff, s.Required)
	if current, err := p.owner.Review.WorkflowPass(ctx, run.SessionID, run.ID, run.PRURL, run.TargetSHA, p.owner.Panel.Roster); err != nil {
		return PublicationReceipt{}, errors.Join(errPublicationPreflight, err)
	} else if current.Status != domain.ReviewRunRunning {
		return PublicationReceipt{}, errors.Join(errPublicationPreflight, ErrStale)
	}
	if err = recheck(); err != nil {
		return PublicationReceipt{}, errors.Join(errPublicationPreflight, err)
	}
	if err = p.provider.PostWorkflowReview(ctx, ref, reviewBody(run, s), comments); err != nil {
		if errors.Is(err, github.ErrWorkflowReviewRefused) {
			return PublicationReceipt{}, fmt.Errorf("%w: %w", errPublicationRefused, err)
		}
		return PublicationReceipt{}, err
	}
	return p.Lookup(ctx, run, s)
}
func (p publicationTarget) Lookup(ctx context.Context, run domain.ReviewRun, s PanelSubmission) (PublicationReceipt, error) {
	if run.Status == domain.ReviewRunFailed {
		ref, err := p.provider.WorkflowReceiptTarget(ctx, run.PRURL, run.TargetSHA, p.login)
		if err != nil {
			return PublicationReceipt{}, err
		}
		return p.receipt(ctx, ref, run, s)
	}
	ref, _, err := p.checkedTarget(ctx, run, s)
	if err != nil {
		return PublicationReceipt{}, err
	}
	return p.receipt(ctx, ref, run, s)
}
func (p publicationTarget) receipt(ctx context.Context, ref ports.SCMPRRef, run domain.ReviewRun, s PanelSubmission) (PublicationReceipt, error) {
	// Receipt identity comes from the original pass even when looking up
	// a retired review against a PR that has since advanced.
	ref.ReviewTargetSHA = run.TargetSHA
	v, err := p.provider.FetchWorkflowReview(ctx, ref, p.login, reviewBody(run, s))
	if err != nil {
		return PublicationReceipt{}, err
	}
	var out PublicationReceipt
	for _, r := range v.Reviews {
		u, err := url.Parse(r.URL)
		if err != nil || out.ID != "" {
			return PublicationReceipt{}, ErrStale
		}
		out.ID = strings.TrimPrefix(u.Fragment, "pullrequestreview-")
		if n, err := strconv.ParseUint(out.ID, 10, 64); err != nil || n == 0 {
			return PublicationReceipt{}, ErrStale
		}
		out.Summary = domain.PullRequestReview{ID: r.ID, Author: r.Author, State: domain.ReviewDecision(r.State), Body: s.Body, URL: r.URL, TargetSHA: r.TargetSHA}
		for _, thread := range v.Threads {
			for _, c := range thread.Comments {
				// GraphQL comments identify the parent by databaseId. The
				// summary's id is the opaque node ID, retained for the receipt.
				if c.ReviewID == out.ID && strings.HasPrefix(c.Body, ":robot: ") {
					out.Comments = append(out.Comments, domain.PullRequestComment{ID: c.ID, Author: c.Author, ReviewID: c.ReviewID, ThreadID: thread.ID, File: thread.Path, Line: thread.Line, Body: strings.TrimPrefix(c.Body, ":robot: "), IsBot: c.IsBot, Resolved: thread.Resolved})
				}
			}
		}
	}
	if v.Partial || !out.matches(run, s) {
		return PublicationReceipt{}, ErrStale
	}
	return out, nil
}

func (h *Host) bindReview(ctx context.Context, a *Implementation) error {
	login := os.Getenv("AO_WORKFLOW_GITHUB_PRIMARY")
	if h.GitHub == nil || h.Review == nil || login == "" || login != a.Plan.Primary() {
		return errors.New("set the approved workflow GitHub primary")
	}
	roster, err := h.Review.TaskReviewerSettings(ctx, a.Run.Root)
	if err != nil {
		return err
	}
	a.repositories = github.NewRepoResolver(h.GitHub)
	pub := publicationTarget{h.GitHub, login, a}
	panel := &Panel{Roster: roster, Materials: pub.materials, Publisher: pub}
	panel.Roles = a.Plan.PanelRoles()
	panel.checkReader = pub.checkReader
	receipt := func(pass string, e flow.Effect, out Result) (ReaderReceipt, error) {
		if out.Failure != "" {
			return ReaderReceipt{}, &readerFailure{out}
		}
		return ReaderReceipt{Key: e.Key, Pass: pass, Role: e.Name, Attempt: e.Attempt, Report: out.Value.(flow.Record)}, nil
	}
	panel.Read = func(ctx context.Context, pass string, c Claim) (ReaderReceipt, error) {
		return receipt(pass, c.Effect, a.read(ctx, c, pass))
	}
	panel.LookupReader = func(ctx context.Context, pass string, e flow.Effect) (ReaderReceipt, error) {
		return receipt(pass, e, a.lookupReader(ctx, e, pass))
	}
	if !panel.valid(a.Plan) {
		return errors.New("match the enabled primary and supporting reviewer settings to the pinned panel order")
	}
	a.Panel = panel
	return nil
}

type readerFailure struct{ result Result }

func (e *readerFailure) Error() string { return e.result.Failure }

func (a *Implementation) retireObsolete(ctx context.Context) error {
	runs, err := a.Coordinator.Store.ListReviewRunsBySession(ctx, a.Run.Root)
	if err != nil {
		return err
	}
	prs, err := a.Coordinator.Store.ListPRsBySession(ctx, a.Run.Root)
	if err != nil {
		return err
	}
	for _, run := range runs {
		if !strings.HasPrefix(run.ID, core.WorkflowPrefix) || run.Status != domain.ReviewRunRunning {
			continue
		}
		for _, pr := range prs {
			if pr.URL == run.PRURL && (pr.Closed || pr.Merged || pr.HeadSHA != "" && pr.HeadSHA != run.TargetSHA) {
				if err = a.Review.RetireWorkflowPass(ctx, a.Run.Root, run.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
