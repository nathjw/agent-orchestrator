package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Materials are returned by a trusted snapshot service. Reopening a pass
// must return the same immutable source and diff.
type Materials struct {
	URL, SHA     string
	Diff, Source Pin
}

// RequiredComment is a finding that must appear in its own actionable
// provider thread. Line is a requested location, never a diff position.
type RequiredComment struct {
	File, Body string
	Line       int
}

// Only a publisher that has not attempted a write can return this error.
var errPublicationPreflight = errors.New("review publication preflight failed")
var errPublicationRefused = errors.New("review publication rejected")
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
		if c.ID == "" || seen[c.ID] || c.ThreadID == "" || threads[c.ThreadID] || (c.ReviewID != summary.ID && c.ReviewID != r.ID) || c.Author == "" || c.Author != summary.Author || c.Line < 0 {
			return false
		}
		// Resolution changes the live feedback barrier, not the evidence
		// that a required comment was posted on a retired review.
		if run.Status != domain.ReviewRunFailed && !domain.IsActionableReviewComment(c.Resolved, c.IsBot, c.File, c.Line) {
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
	checkReader func(context.Context, domain.ReviewRun, flow.Effect) error
	Roster      domain.TaskReviewerSettings
	Roles       []string // approved primary first, then enabled supporting members
	Materials   func(context.Context, string, flow.Check) (Materials, error)
	Read        func(context.Context, string, Claim) (ReaderReceipt, error)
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
	return plan.CheckReviewers(p.Roster.Reviewers) == nil
}

func (a *Implementation) reserve(ctx context.Context, c Claim, b admission) Result {
	target := b.fact.Check
	key := core.WorkflowPrefix + c.Effect.Key
	m, err := a.Panel.Materials(ctx, key, target)
	if err != nil {
		if c.Reconcile || errors.Is(err, errSelection) {
			return rejectPanelInput(c, err)
		}
		return refused(err)
	}
	var source sourceBundle
	if m.URL != target.PRURL || m.SHA != target.HeadSHA || m.Source.Session != c.Root || m.Diff.Session != c.Root || len(m.Diff.Content) == 0 ||
		json.Unmarshal(m.Source.Content, &source) != nil || source.Commit != m.SHA || source.Diff != m.Diff.Ref().ID || source.Repository == "" || len(source.Files) == 0 {
		return rejectPanelInput(c, errors.New("review source, diff and target must match the same session and commit"))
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
		"source": flow.Ref{Kind: "Snapshot", ID: m.Source.Ref().ID}, "diff": m.Diff.Ref(),
	}}
	return Result{Value: pass, Pins: []Pin{m.Diff, m.Source}}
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

// Settle the reservation in the same transaction that records a terminal
// panel failure. A retry has no failure path yet, and an ambiguous request
// has no settled reply. Neither is proof that the pass has ended.
func failUnpublishedPanels(ctx context.Context, q *gen.Queries, r gen.WorkflowRun, before flow.RunState, d flow.Decision) error {
	for _, failure := range d.HandlerFailures {
		// Local transforms and joins have no command. A timed-out external
		// request still needs reconciliation unless its reply is durable.
		if e, ok := before.Pending[failure.Path]; ok && (d.State.Replies[e.Key].Key != e.Key || (e.Session != "fresh" && e.Name != "ao.submitReview")) {
			continue
		}
		target := d.State.Facts[failure.Occurrence]
		if target.Name != "ao.reviewTarget" {
			continue
		}
		for key, reply := range d.State.Replies {
			pass, ok := reply.Result.(flow.Ref)
			if !ok || pass.Kind != "ReviewPass" || pass.ID != core.WorkflowPrefix+key {
				continue
			}
			cmd, err := q.WorkflowCommand(ctx, key)
			if err != nil {
				return err
			}
			reserve, err := request(cmd)
			if err != nil {
				return err
			}
			if cmd.RunID != r.ID || cmd.Status != "settled" || cmd.Superseded || reserve.Name != "ao.reserveReview" || reserve.Occurrence != failure.Occurrence {
				continue
			}
			run, err := q.GetReviewRun(ctx, pass.ID)
			if err != nil {
				return err
			}
			if string(run.SessionID) != r.Root || run.ParentRunID != "" || run.PRURL != target.Check.PRURL || run.TargetSha != target.Check.HeadSHA {
				return ErrStale
			}
			if run.Status == domain.ReviewRunRunning {
				if _, err = q.UpdateReviewRunResult(ctx, gen.UpdateReviewRunResultParams{ID: run.ID, Status: domain.ReviewRunFailed, Verdict: domain.VerdictNone, Body: "Workflow panel failed before publication"}); err != nil {
					return err
				}
			}
			break
		}
	}
	return nil
}

// A reserved review is no longer a candidate for a new observation.
// Retry the unsent command through normal admission. Recovery of a
// potentially accepted write must remain lookup-only.
func panelPreflightFailure(c Claim, err error) Result {
	if c.Reconcile {
		return Result{Unknown: true, Failure: err.Error()}
	}
	if c.Effect.Name != "ao.submitReview" {
		return result(c.Effect.Key, err)
	}
	return Result{Failure: err.Error(), retryUnsent: true}
}

// A failed admission or mismatched receipt says nothing about whether
// the original provider request was accepted.
func rejectPanelInput(c Claim, err error) Result {
	return Result{Unknown: c.Reconcile, Failure: err.Error()}
}

// Coordination can resume before the host has observed a changed review
// target. Check the durable pass, consent and PR in the assignment transaction.
func checkPanelAssignment(ctx context.Context, q *gen.Queries, root domain.SessionID, pass string, fact flow.Fact, e flow.Effect) error {
	if fact.Name != "ao.reviewTarget" || !strings.HasPrefix(pass, core.WorkflowPrefix) {
		return errRevoked
	}
	run, err := q.GetReviewRun(ctx, pass)
	if errors.Is(err, sql.ErrNoRows) {
		return errRevoked
	}
	if err != nil {
		return err
	}
	head, ok := e.Inputs["head"].(flow.Ref)
	if run.SessionID != root || run.ParentRunID != "" || run.Status != domain.ReviewRunRunning ||
		run.PRURL != fact.Check.PRURL || run.TargetSha != fact.Check.HeadSHA ||
		!ok || head.Kind != "Head" || head.ID != flow.Identity(pass, run.PRURL, run.TargetSha) {
		return errRevoked
	}
	worker, err := q.GetSession(ctx, root)
	if err != nil {
		return err
	}
	if !worker.AutoReviewEnabled || worker.IsTerminated {
		return errRevoked
	}
	prs, err := q.ListPRsBySession(ctx, root)
	if err != nil {
		return err
	}
	for _, pr := range prs {
		if pr.URL == run.PRURL && pr.HeadSha == run.TargetSha && pr.IsDraft == 0 && pr.IsClosed == 0 && pr.IsMerged == 0 {
			return nil
		}
	}
	return errRevoked
}

func (a *Implementation) panel(ctx context.Context, c Claim, b admission) Result {
	e, p := c.Effect, a.Panel
	if !p.valid(a.Plan) || a.Review == nil || b.fact.Name != "ao.reviewTarget" {
		return rejectPanelInput(c, ErrStale)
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
		// A sibling may already have ended this pass. Its failure cannot
		// settle the reader's own request or authorize another turn.
		if run.Status != domain.ReviewRunRunning && !(c.Reconcile && run.Status == domain.ReviewRunFailed) {
			return rejectPanelInput(c, ErrStale)
		}
		if !slices.Contains(p.Roles, e.Name) || rows[e.Name] != nil || !reflect.DeepEqual(e.Inputs["head"], pass.Fields["head"]) || !reflect.DeepEqual(e.Inputs["diff"], pass.Fields["diff"]) || e.Inputs["source"] != nil && !reflect.DeepEqual(e.Inputs["source"], pass.Fields["source"]) {
			return rejectPanelInput(c, ErrStale)
		}
		var r ReaderReceipt
		if c.Reconcile {
			r, err = p.LookupReader(ctx, pass.ID, e)
		} else {
			if p.checkReader != nil {
				if err := p.checkReader(ctx, run, e); err != nil {
					return rejectPanelInput(c, err)
				}
			}
			r, err = p.Read(ctx, pass.ID, c)
		}
		if c.Reconcile && err != nil {
			return rejectPanelInput(c, err)
		}
		if problem, ok := err.(*readerFailure); ok {
			return problem.result
		}
		if err != nil {
			return result(e.Key, err)
		}
		if r.Key != e.Key || r.Role != e.Name || r.Pass != pass.ID || r.Attempt != e.Attempt {
			return rejectPanelInput(c, ErrStale)
		}
		return Result{Value: r.Report}
	}
	if !reflect.DeepEqual(pass, e.Inputs["pass"]) || len(rows) != len(p.Roles) {
		return rejectPanelInput(c, ErrStale)
	}
	reports := make([]any, len(p.Roles))
	for i, role := range p.Roles {
		reports[i] = rows[role]
	}
	aggregate, _ := e.Inputs["report"].(flow.Record)
	request, err := panelSubmission(pass, aggregate, reports)
	if err != nil {
		return rejectPanelInput(c, err)
	}
	submission := request.SubmittedReview
	if run.Status == domain.ReviewRunComplete || run.Status == domain.ReviewRunDelivered {
		if request.matchesStored(run) {
			return result(run.GithubReviewID, nil)
		}
		return rejectPanelInput(c, ErrStale)
	}
	if run.Status != domain.ReviewRunRunning {
		return rejectPanelInput(c, ErrStale)
	}
	if _, err := a.check(ctx, c); err != nil {
		return panelPreflightFailure(c, err)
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
	if !c.Reconcile && errors.Is(err, errPublicationRefused) {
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
	if err := a.Review.AcceptWorkflowReview(ctx, run, submission, p.Roster, func() error { _, err := a.check(ctx, c); return err }); err != nil {
		return Result{Unknown: true, Failure: err.Error()}
	}
	return result(submission.GithubReviewID, nil)
}

func panelSubmission(pass flow.Ref, aggregate flow.Record, reports []any) (PanelSubmission, error) {
	if err := flow.VerifyPanel(reports, aggregate); err != nil {
		return PanelSubmission{}, err
	}
	// Retain the complete report and publish each required change through
	// the same SCM thread channel as native review feedback.
	body, err := json.Marshal(aggregate)
	if err != nil {
		return PanelSubmission{}, err
	}
	submission := reviews.SubmittedReview{RunID: pass.ID, Verdict: domain.VerdictChangesRequested, Body: string(body)}
	if aggregate["approved"] == true {
		submission.Verdict = domain.VerdictApproved
	}
	diff, ok := pass.Fields["diff"].(flow.Ref)
	if !ok || diff.Kind != "Artifact" || diff.ID == "" {
		return PanelSubmission{}, ErrStale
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
	return request, nil
}

func (s PanelSubmission) matchesStored(run domain.ReviewRun) bool {
	id, err := strconv.ParseUint(run.GithubReviewID, 10, 64)
	return err == nil && id > 0 && strconv.FormatUint(id, 10) == run.GithubReviewID &&
		(run.Status == domain.ReviewRunComplete || run.Status == domain.ReviewRunDelivered) &&
		run.ID == s.RunID && run.Body == s.Body && run.Verdict == s.Verdict
}

// A finished pass can outlive its head. Verify the immutable command and
// original reservation, then settle only its receipt. Never feed a historical
// publication into current review acceptance.
func (a *Implementation) inspectFinishedPublication(ctx context.Context, c Claim) (Result, bool) {
	unknown := Result{Unknown: true}
	pass, ok := c.Effect.Inputs["pass"].(flow.Ref)
	if !ok || pass.Kind != "ReviewPass" || !strings.HasPrefix(pass.ID, core.WorkflowPrefix) {
		return unknown, true
	}
	run, found, err := a.Coordinator.Store.GetReviewRun(ctx, pass.ID)
	if err != nil || !found {
		return unknown, true
	}
	if run.Status == domain.ReviewRunRunning {
		return Result{}, false
	}
	if _, err := a.inspectionRun(ctx, c); err != nil {
		return unknown, true
	}
	head, _ := pass.Fields["head"].(flow.Ref)
	if run.SessionID != c.Root || run.ParentRunID != "" || head.Kind != "Head" || head.ID != flow.Identity(run.ID, run.PRURL, run.TargetSHA) {
		return unknown, true
	}
	aggregate, _ := c.Effect.Inputs["report"].(flow.Record)
	reports, _ := aggregate["reports"].([]any)
	request, err := panelSubmission(pass, aggregate, reports)
	if err != nil {
		return unknown, true
	}
	// Acceptance may have committed just before the command receipt was
	// lost. That durable result is sufficient even if the provider is offline.
	if request.matchesStored(run) {
		return result(run.GithubReviewID, nil), true
	}
	if run.Status != domain.ReviewRunFailed || a.Panel == nil || a.Panel.Publisher == nil {
		return unknown, true
	}
	receipt, err := a.Panel.Publisher.Lookup(ctx, run, request)
	if err != nil || !receipt.matches(run, request) {
		return unknown, true
	}
	return result(receipt.ID, nil), true
}
