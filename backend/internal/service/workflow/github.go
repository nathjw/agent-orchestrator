package workflow

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/github"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type publicationTarget struct {
	provider  *github.Provider
	publisher domain.WorkflowPublisher
	owner     *Implementation
}

// Resolve the provider identity against AO's registered task worktrees.
// No source or patch is read to reserve a pass or dispatch an agent.
func (p publicationTarget) comparison(ctx context.Context, target flow.Check) (flow.Record, error) {
	ref, base, err := p.provider.WorkflowTarget(ctx, target.PRURL, target.HeadSHA, p.publisher)
	if err != nil {
		return nil, err
	}
	if !commit.MatchString(base) || !commit.MatchString(target.HeadSHA) || ref.Repo.Repo == "" {
		return nil, errors.New("missing PR repository or full comparison commits")
	}
	if _, err = p.owner.repository(ctx, ref.Repo.Repo); err != nil {
		return nil, err
	}
	return flow.Record{"url": ref.URL, "head": target.HeadSHA, "base": base, "repository": ref.Repo.Repo}, nil
}

func (p publicationTarget) checkedTarget(ctx context.Context, run domain.ReviewRun, pr flow.Record) (ports.SCMPRRef, error) {
	ref, base, err := p.provider.WorkflowTarget(ctx, run.PRURL, run.TargetSHA, p.publisher)
	if err != nil {
		return ref, err
	}
	if pr["base"] != base || pr["head"] != run.TargetSHA || pr["url"] != ref.URL || pr["repository"] != ref.Repo.Repo {
		return ref, errComparisonChanged
	}
	_, err = p.owner.repository(ctx, ref.Repo.Repo)
	return ref, err
}

func (p publicationTarget) checkAgent(ctx context.Context, run domain.ReviewRun, e flow.Effect) error {
	pr, _ := e.Inputs["pr"].(flow.Record)
	_, err := p.checkedTarget(ctx, run, pr)
	return err
}

// Hunk data is optional. Preserve findings as file threads if local
// objects or line anchors are unavailable, including very large diffs.
func (p publicationTarget) anchors(ctx context.Context, s PanelSubmission) []byte {
	if len(s.Required) == 0 {
		return nil
	}
	repo, err := p.owner.repository(ctx, s.PR["repository"].(string))
	if err != nil {
		return nil
	}
	base, head := s.PR["base"].(string), s.PR["head"].(string)
	if !commit.MatchString(base) || !commit.MatchString(head) {
		return nil
	}
	diff, err := repo.objects(ctx, 8<<20, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--src-prefix=a/", "--dst-prefix=b/", "--unified=3", "--no-renames", base+"..."+head, "--")
	if err != nil {
		return nil
	}
	return diff
}

func reviewBody(run domain.ReviewRun, s PanelSubmission) string {
	return ":robot: " + s.Body + "\n\n<!-- " + run.ID + " -->"
}
func (p publicationTarget) Publish(ctx context.Context, run domain.ReviewRun, s PanelSubmission, recheck func() error) (PublicationReceipt, error) {
	ref, err := p.checkedTarget(ctx, run, s.PR)
	if err != nil {
		return PublicationReceipt{}, errors.Join(errPublicationPreflight, err)
	}
	comments := reviewComments(p.anchors(ctx, s), s.Required)
	if err = recheck(); err != nil {
		return PublicationReceipt{}, errors.Join(errPublicationPreflight, err)
	}
	authorize := func() error {
		current, err := p.owner.Review.WorkflowPass(ctx, run.SessionID, run.ID, run.PRURL, run.TargetSHA, p.owner.Panel.Roster)
		if err != nil {
			return errors.Join(errPublicationPreflight, err)
		}
		if current.Status != domain.ReviewRunRunning || current.BatchID != run.BatchID || current.WorkflowBaseSHA != run.WorkflowBaseSHA {
			return errors.Join(errPublicationPreflight, ErrStale)
		}
		if err = recheck(); err != nil {
			return errors.Join(errPublicationPreflight, err)
		}
		return nil
	}
	if err = p.provider.PostWorkflowReview(ctx, ref, p.publisher, reviewBody(run, s), comments, authorize); err != nil {
		if errors.Is(err, domain.ErrPublisherUnavailable) || errors.Is(err, domain.ErrPublisherChanged) || errors.Is(err, domain.ErrPublisherMissing) {
			return PublicationReceipt{}, errors.Join(errPublicationPreflight, err)
		}
		if errors.Is(err, github.ErrWorkflowReviewRefused) {
			return PublicationReceipt{}, fmt.Errorf("%w: %w", errPublicationRefused, err)
		}
		return PublicationReceipt{}, err
	}
	return p.Lookup(ctx, run, s)
}
func (p publicationTarget) Lookup(ctx context.Context, run domain.ReviewRun, s PanelSubmission) (PublicationReceipt, error) {
	if run.Status == domain.ReviewRunFailed {
		ref, err := p.provider.WorkflowReceiptTarget(ctx, run.PRURL, run.TargetSHA, p.publisher)
		if err != nil {
			return PublicationReceipt{}, err
		}
		return p.receipt(ctx, ref, run, s)
	}
	ref, err := p.checkedTarget(ctx, run, s.PR)
	if err != nil {
		return PublicationReceipt{}, err
	}
	return p.receipt(ctx, ref, run, s)
}
func (p publicationTarget) receipt(ctx context.Context, ref ports.SCMPRRef, run domain.ReviewRun, s PanelSubmission) (PublicationReceipt, error) {
	// Receipt identity comes from the original pass even when looking up
	// a retired review against a PR that has since advanced.
	ref.ReviewTargetSHA = run.TargetSHA
	v, err := p.provider.FetchWorkflowReview(ctx, ref, p.publisher.Login, reviewBody(run, s))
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
	publisher := a.Plan.Publisher()
	if !publisher.Approved() {
		return domain.ErrPublisherMissing
	}
	if h.GitHub == nil || h.Review == nil {
		return domain.ErrPublisherUnavailable
	}
	roster, err := h.Review.TaskReviewerSettings(ctx, a.Run.Root)
	if err != nil {
		return err
	}
	a.repositories = github.NewRepoResolver(h.GitHub)
	pub := publicationTarget{h.GitHub, publisher, a}
	panel := &Panel{Roster: roster, Comparison: pub.comparison, Publish: pub.Publish, Lookup: pub.Lookup}
	panel.Roles = a.Plan.PanelRoles()
	panel.checkAgent = pub.checkAgent
	if err := a.Plan.CheckReviewers(roster.Reviewers); err != nil {
		return err
	}
	if !panel.valid(a.Plan) {
		return errors.New("match the enabled primary and supporting reviewer settings to the pinned panel order")
	}
	a.Panel = panel
	return nil
}

func (c *Coordinator) recheckPanelDelivery(ctx context.Context, root domain.SessionID, r gen.WorkflowRun, cmd gen.WorkflowCommand, e flow.Effect) error {
	if c.Reviewers == nil || c.ReviewProvider == nil {
		return coordination.ErrDeliveryDeferred
	}
	run, ok, err := c.Store.GetReviewRun(ctx, cmd.ReviewPass)
	if err != nil {
		return err
	}
	if !ok {
		return errRevoked
	}
	roster, err := c.Reviewers(ctx, root)
	if err != nil {
		return err
	}
	pr, _ := e.Inputs["pr"].(flow.Record)
	pass := reservation{cmd.ReviewPass, pr}
	if pass.batch(roster) != run.BatchID {
		return errRevoked
	}
	raw, err := c.Store.WorkflowGraph(ctx, r.Snapshot)
	if err != nil {
		return err
	}
	p, err := flow.Recompile(raw, r.Snapshot)
	if err != nil {
		return err
	}
	rec, ok, err := c.Store.GetSession(ctx, root)
	if err != nil {
		return err
	}
	if !ok || c.Store.CheckWorkflowAgents(ctx, p, true) != nil {
		return errRevoked
	}
	if err := c.Store.CheckPanel(ctx, rec.ProjectID, p, roster.Reviewers); err != nil {
		if errors.Is(err, store.ErrPanelLookup) {
			return errors.Join(coordination.ErrDeliveryDeferred, err)
		}
		return errRevoked
	}
	a := &Implementation{Run: Run{Root: root, ID: r.ID}, Coordinator: c, repositories: github.NewRepoResolver(c.ReviewProvider)}
	pub := publicationTarget{c.ReviewProvider, p.Publisher(), a}
	if err := pub.checkAgent(ctx, run, e); err != nil {
		if errors.Is(err, errComparisonChanged) {
			return errRevoked
		}
		return errors.Join(coordination.ErrDeliveryDeferred, err)
	}
	return nil
}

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
			if pr.URL == run.PRURL && (pr.Closed || pr.Merged || pr.HeadSHA != "" && pr.HeadSHA != run.TargetSHA || pr.BaseSHA != "" && pr.BaseSHA != run.WorkflowBaseSHA) {
				if err = a.Review.RetireWorkflowPass(ctx, a.Run.Root, run.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
