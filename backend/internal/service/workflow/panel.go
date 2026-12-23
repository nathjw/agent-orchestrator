package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Materials are returned by a trusted snapshot service. Reopening a pass
// must return the same immutable source and diff.
type Materials struct {
	URL, SHA, Source string
	Diff             Pin
}

// RequiredComment is a finding that must appear in its own actionable
// provider thread. Line is a requested location, never a diff position.
type RequiredComment struct {
	File, Body string
	Line       int
}

// Only a publisher that has not attempted a write can return this error.
var errPublicationPreflight = errors.New("review publication preflight failed")
var errComparisonChanged = errors.New("review comparison changed since the panel read it")

type PanelSubmission struct {
	DiffID string
	reviews.SubmittedReview
	Required []RequiredComment
}

// PublicationReceipt comes from the provider, including the individual
// comments on an author-account COMMENT review. A body alone cannot
// establish that the normal SCM feedback route can see every objection.
type PublicationReceipt struct {
	ID       string
	Summary  domain.PullRequestReview
	Comments []domain.PullRequestComment
}

// Publisher is the authorised primary's provider boundary. Verify pass,
// repository, head, primary and verdict. If a line is absent or cannot be
// anchored, use an actionable file-level thread on the same file. If that
// is unsupported, return an error for manual recovery. Never invent a line,
// drop a finding or publish during Lookup.
type Publisher interface {
	Publish(context.Context, domain.ReviewRun, PanelSubmission, func() error) (PublicationReceipt, error)
	Lookup(context.Context, domain.ReviewRun, PanelSubmission) (PublicationReceipt, error)
}

func (r PublicationReceipt) matches(run domain.ReviewRun, s PanelSubmission) bool {
	summary := r.Summary
	if run.ID != s.RunID || summary.ID == "" || !domain.ReviewMatchesPublishedID(r.ID, summary.ID, summary.URL) || summary.TargetSHA != run.TargetSHA || summary.Body != s.Body || len(s.Required) != len(r.Comments) {
		return false
	}
	if summary.State != domain.ReviewNone && !(summary.State == domain.ReviewApproved && s.Verdict == domain.VerdictApproved || summary.State == domain.ReviewChangesRequest && s.Verdict == domain.VerdictChangesRequested) {
		return false
	}
	seen, threads := map[string]bool{}, map[string]bool{}
	remaining := slices.Clone(s.Required)
	for _, c := range r.Comments {
		if c.ID == "" || seen[c.ID] || c.ThreadID == "" || threads[c.ThreadID] || (c.ReviewID != summary.ID && c.ReviewID != r.ID) || c.Author == "" || c.Author != summary.Author || c.Line < 0 || !domain.IsActionableReviewComment(c.Resolved, c.IsBot, c.File, c.Line) {
			return false
		}
		match := slices.IndexFunc(remaining, func(want RequiredComment) bool {
			return c.File == want.File && (c.Line == want.Line || c.Line == 0) && c.Body == want.Body
		})
		if match < 0 {
			return false
		}
		seen[c.ID], threads[c.ThreadID] = true, true
		remaining = slices.Delete(remaining, match, match+1)
	}
	return true
}

// ReaderReceipt metadata comes from the authenticated runtime, never the
// model's output. The reducer validates the closed result schema.
type ReaderReceipt struct {
	Key, Pass, Role string
	Attempt         int
	Report          flow.Record
}

type Panel struct {
	Roster    domain.TaskReviewerSettings
	Roles     []string // approved primary first, then enabled supporting members
	Materials func(context.Context, string, flow.Check) (Materials, error)
	Read      func(context.Context, string, flow.Effect) (ReaderReceipt, error)
	// LookupReader queries an authenticated durable result without starting work.
	LookupReader func(context.Context, string, flow.Effect) (ReaderReceipt, error)
	Publisher    Publisher
}

func (p *Panel) valid(plan flow.Plan) bool {
	if p == nil || p.Read == nil || p.LookupReader == nil || p.Materials == nil || p.Publisher == nil || len(p.Roles) == 0 {
		return false
	}
	if route, err := plan.ReviewRoute(p.Roles); err != nil || route != "ao.reviewTarget" {
		return false
	}
	i := 0
	for _, member := range p.Roster.Reviewers {
		if member.Disabled {
			continue
		}
		if i >= len(p.Roles) || slices.Contains(p.Roles[:i], p.Roles[i]) || !plan.MatchesReader(p.Roles[i], member) {
			return false
		}
		i++
	}
	return i == len(p.Roles)
}

func (a *Implementation) reserve(ctx context.Context, c Claim, b admission) Result {
	target := b.fact.Check
	key := core.WorkflowPrefix + c.Effect.Key
	m, err := a.Panel.Materials(ctx, key, target)
	if err != nil {
		if c.Reconcile {
			return Result{Unknown: true}
		}
		return refused(err)
	}
	if m.URL != target.PRURL || m.SHA != target.HeadSHA || m.Source == "" || m.Diff.Session != c.Root || len(m.Diff.Content) == 0 {
		return result(key, ErrStale)
	}
	if c.Reconcile {
		run, err := a.Review.WorkflowPass(ctx, c.Root, key, m.URL, m.SHA, a.Panel.Roster)
		if err != nil || run.Status != domain.ReviewRunRunning {
			return Result{Unknown: true}
		}
	} else {
		if a.Auto == nil {
			return result(key, ErrStale)
		}
		fresh, err := a.Auto.Collect(ctx, c.Root)
		if err != nil {
			return refused(err)
		}
		if !slices.ContainsFunc(fresh.ReviewEvidence(b.state.Subjects, true), func(f flow.Fact) bool { return f.Check.OK() && f.Key() == c.Effect.Occurrence }) {
			return Result{NotAccepted: true, Failure: core.ErrWorkflowTargetUnavailable.Error()}
		}
		if _, err := a.check(ctx, c); err != nil {
			return result(key, ErrStale)
		}
		out, err := a.Review.ReserveWorkflowPass(ctx, c.Root, c.Effect.Key, m.URL, m.SHA, a.Panel.Roster)
		if err != nil {
			if out.NotAccepted {
				return refused(err)
			}
			return Result{Unknown: true, Failure: err.Error()}
		}
	}
	pass := flow.Ref{Kind: "ReviewPass", ID: key, Fields: flow.Record{
		"head":   flow.Ref{Kind: "Head", ID: flow.Identity(key, m.URL, m.SHA)},
		"source": flow.Ref{Kind: "Snapshot", ID: m.Source}, "diff": m.Diff.Ref(),
	}}
	return Result{Value: pass, Pins: []Pin{m.Diff}}
}

// Load only accepted results from this invocation's exact occurrence. An
// attempt that timed out, was retried or belongs to another run cannot vote.
func (a *Implementation) reports(ctx context.Context, c Claim, b admission) (pass flow.Ref, rows map[string]any, err error) {
	rows = map[string]any{}
	err = a.Coordinator.Store.WorkflowWrite(ctx, c.Root, func(q *gen.Queries) error {
		for key, r := range b.state.Replies {
			if r.Failure != "" {
				continue
			}
			cmd, err := q.WorkflowCommand(ctx, key)
			if err != nil {
				return err
			}
			if cmd.RunID != c.ID || cmd.Status != "settled" || cmd.Superseded {
				continue
			}
			e, err := request(cmd)
			if err != nil {
				return err
			}
			if e.Occurrence != c.Effect.Occurrence || e.Attempt != b.state.Attempts[e.Path]+1 || !reflect.DeepEqual(r.Result, b.state.Results[e.Path]) {
				continue
			}
			switch {
			case e.Name == "ao.reserveReview":
				pass, _ = r.Result.(flow.Ref)
				if pass.ID != core.WorkflowPrefix+key {
					return ErrStale
				}
			case e.Session == "fresh":
				if rows[e.Name] != nil || !slices.Contains(a.Panel.Roles, e.Name) {
					return ErrStale
				}
				rows[e.Name] = r.Result
			}
		}
		if pass.ID == "" {
			return ErrStale
		}
		return nil
	})
	return
}

// A reserved review is no longer a candidate for a new observation.
// Retry the unsent command through normal admission. Recovery of a
// potentially accepted write must remain lookup-only.
func panelPreflightFailure(c Claim, err error) Result {
	if c.Effect.Name != "ao.submitReview" || c.Reconcile {
		return result(c.Effect.Key, err)
	}
	return Result{Failure: err.Error(), retryUnsent: true}
}

func (a *Implementation) panel(ctx context.Context, c Claim, b admission) Result {
	e, p := c.Effect, a.Panel
	if !p.valid(a.Plan) || a.Review == nil || b.fact.Name != "ao.reviewTarget" {
		return result(e.Key, ErrStale)
	}
	if e.Name == "ao.reserveReview" {
		return a.reserve(ctx, c, b)
	}
	pass, rows, err := a.reports(ctx, c, b)
	if err != nil {
		return panelPreflightFailure(c, err)
	}
	t := b.fact.Check
	run, err := a.Review.WorkflowPass(ctx, c.Root, pass.ID, t.PRURL, t.HeadSHA, p.Roster)
	if err != nil {
		return panelPreflightFailure(c, err)
	}
	if e.Session == "fresh" {
		if run.Status != domain.ReviewRunRunning || !slices.Contains(p.Roles, e.Name) || rows[e.Name] != nil || !reflect.DeepEqual(e.Inputs["head"], pass.Fields["head"]) || !reflect.DeepEqual(e.Inputs["diff"], pass.Fields["diff"]) || e.Inputs["source"] != nil && !reflect.DeepEqual(e.Inputs["source"], pass.Fields["source"]) {
			return result(e.Key, ErrStale)
		}
		read := p.Read
		if c.Reconcile {
			read = p.LookupReader
		}
		r, err := read(ctx, pass.ID, e)
		if problem, ok := err.(*readerFailure); ok {
			return problem.result
		}
		if err != nil {
			return result(e.Key, err)
		}
		if r.Key != e.Key || r.Role != e.Name || r.Pass != pass.ID || r.Attempt != e.Attempt {
			return result(e.Key, ErrStale)
		}
		return Result{Value: r.Report}
	}
	if !reflect.DeepEqual(pass, e.Inputs["pass"]) || len(rows) != len(p.Roles) {
		return result(e.Key, ErrStale)
	}
	reports := make([]any, len(p.Roles))
	for i, role := range p.Roles {
		reports[i] = rows[role]
	}
	aggregate, _ := e.Inputs["report"].(flow.Record)
	if err := flow.VerifyPanel(reports, aggregate); err != nil {
		return Result{Failure: err.Error()}
	}
	// Retain the complete report and publish each required change through
	// the same SCM thread channel as native review feedback.
	body, err := json.Marshal(aggregate)
	if err != nil {
		return Result{Failure: err.Error()}
	}
	submission := reviews.SubmittedReview{RunID: pass.ID, Verdict: domain.VerdictChangesRequested, Body: string(body)}
	if aggregate["approved"] == true {
		submission.Verdict = domain.VerdictApproved
	}
	if run.Status == domain.ReviewRunComplete || run.Status == domain.ReviewRunDelivered {
		if run.Body == submission.Body && run.Verdict == submission.Verdict && run.GithubReviewID != "" {
			return result(run.GithubReviewID, nil)
		}
		return result(e.Key, ErrStale)
	}
	if run.Status != domain.ReviewRunRunning {
		return result(e.Key, ErrStale)
	}
	if _, err := a.check(ctx, c); err != nil {
		return panelPreflightFailure(c, err)
	}
	diff, ok := pass.Fields["diff"].(flow.Ref)
	if !ok || diff.Kind != "Artifact" || diff.ID == "" {
		return result(e.Key, ErrStale)
	}
	request := PanelSubmission{SubmittedReview: submission, DiffID: diff.ID}
	for _, raw := range aggregate["requiredChanges"].([]any) {
		finding := raw.(flow.Record)
		line, _ := finding["line"].(int)
		file := finding["file"].(string)
		location := file
		if line > 0 {
			location = fmt.Sprintf("%s:%d", file, line)
		}
		body := fmt.Sprintf("[%s] %s — %s\n\n%s", finding["severity"], location, finding["description"], finding["recommendation"])
		request.Required = append(request.Required, RequiredComment{File: file, Line: line, Body: body})
	}
	var receipt PublicationReceipt
	if c.Reconcile {
		receipt, err = p.Publisher.Lookup(ctx, run, request)
	} else {
		receipt, err = p.Publisher.Publish(ctx, run, request, func() error { _, err := a.check(ctx, c); return err })
	}
	if errors.Is(err, errComparisonChanged) {
		if err := a.Review.InvalidateWorkflowComparison(ctx, run); err != nil {
			return Result{Unknown: true, Failure: err.Error()}
		}
		return Result{Failure: err.Error()}
	}
	if !c.Reconcile && errors.Is(err, errPublicationPreflight) {
		return panelPreflightFailure(c, err)
	}
	if err != nil {
		return Result{Unknown: true, Failure: err.Error()}
	}
	if !receipt.matches(run, request) {
		return Result{Unknown: true, Failure: "review or required provider threads could not be verified"}
	}
	submission.GithubReviewID = receipt.ID
	if _, err := a.check(ctx, c); err != nil {
		return Result{Unknown: true}
	}
	return result(submission.GithubReviewID, a.Review.AcceptWorkflowReview(ctx, run, submission, p.Roster, func() error { _, err := a.check(ctx, c); return err }))
}
