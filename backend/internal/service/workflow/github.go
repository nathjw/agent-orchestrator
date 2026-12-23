package workflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"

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
	diff, err := p.comparison(ctx, key, ref, base)
	if err != nil {
		return Materials{}, err
	}
	if len(diff.Content) == 0 {
		return Materials{}, errors.New("review requires a nonempty diff")
	}
	return Materials{URL: ref.URL, SHA: target.HeadSHA, Source: target.HeadSHA, Diff: diff}, nil
}

func (p publicationTarget) comparison(ctx context.Context, key string, ref ports.SCMPRRef, base string) (Pin, error) {
	rec, ok, err := p.owner.Coordinator.Store.GetSession(ctx, p.owner.Run.Root)
	if !ok || err != nil || rec.Metadata.WorkspacePath == "" {
		return Pin{}, ErrStale
	}
	cmd := exec.CommandContext(ctx, "git", "--no-replace-objects", "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--src-prefix=a/", "--dst-prefix=b/", "--unified=3", base+"..."+ref.ReviewTargetSHA, "--")
	cmd.Dir = rec.Metadata.WorkspacePath
	var diff boundedBuffer
	fmt.Fprintf(&diff, "%s\n%s\n", ref.URL, ref.ReviewTargetSHA)
	start := diff.Len()
	cmd.Stdout = &diff
	if err = cmd.Run(); err != nil {
		return Pin{}, errors.New("review requires a bounded local diff at the provider commits")
	}
	if diff.Len() == start {
		return Pin{}, nil
	}
	return Pin{Session: rec.ID, Artifact: key, Version: 1, Content: diff.Bytes(), internal: true}, nil
}

// Retargeting can change the three-dot diff without changing the head.
// Compare the exact bytes shown to readers, including on receipt recovery.
func (p publicationTarget) checkedTarget(ctx context.Context, run domain.ReviewRun, s PanelSubmission) (ports.SCMPRRef, []byte, error) {
	ref, base, err := p.provider.WorkflowTarget(ctx, run.PRURL, run.TargetSHA, p.login)
	if err != nil {
		return ports.SCMPRRef{}, nil, err
	}
	diff, err := p.comparison(ctx, run.ID, ref, base)
	if err != nil {
		return ports.SCMPRRef{}, nil, err
	}
	if len(diff.Content) == 0 || diff.Ref().ID != s.DiffID {
		return ports.SCMPRRef{}, nil, errComparisonChanged
	}
	return ref, diff.Content, nil
}

type boundedBuffer struct{ buf bytes.Buffer }

func (b *boundedBuffer) Write(v []byte) (int, error) {
	if b.buf.Len()+len(v) > maxContext {
		return 0, errors.New("diff exceeds context limit")
	}
	return b.buf.Write(v)
}
func (b *boundedBuffer) Bytes() []byte { return b.buf.Bytes() }
func (b *boundedBuffer) Len() int      { return b.buf.Len() }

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
	pub := publicationTarget{h.GitHub, login, a}
	panel := &Panel{Roster: roster, Materials: pub.materials, Publisher: pub}
	for _, reader := range a.Plan.Readers() {
		if a.Plan.Role(reader.Role).Result == "ReviewResult" {
			panel.Roles = append(panel.Roles, reader.Role)
		}
	}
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
