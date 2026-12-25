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
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type reservation struct {
	ID string
	PR flow.Record
}

func (r reservation) batch(roster domain.TaskReviewerSettings) string {
	return core.WorkflowPrefix + flow.Identity(r.ID, r.PR, roster.Reviewers)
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
	PR flow.Record
	reviews.SubmittedReview
	Required []RequiredComment
}

// PublicationReceipt comes from the provider, including the individual
// comments on an author-account COMMENT review. A body alone cannot
// establish that the normal SCM feedback route can see every objection.
type PublicationReceipt struct {
	verifier ports.SCMReviewPublicationVerifier // scoped to this lookup, never serialized
	ID       string
	Summary  domain.PullRequestReview
	Comments []domain.PullRequestComment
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

type Panel struct {
	checkAgent func(context.Context, domain.ReviewRun, flow.Effect) error
	Roster     domain.TaskReviewerSettings
	Roles      []string // approved primary first, then enabled supporting members
	Comparison func(context.Context, flow.Check) (flow.Record, error)
	// Lookup can verify an earlier publication after dispatch authority
	// ends. Only a fully bound panel receives the write capability.
	Lookup func(context.Context, domain.ReviewRun, PanelSubmission) (PublicationReceipt, error)
	// Publish must preserve every required finding in an actionable thread.
	// Use a file-level thread if a line cannot be anchored, or fail closed.
	Publish func(context.Context, domain.ReviewRun, PanelSubmission, func() error) (PublicationReceipt, error)
}

func (p *Panel) valid(plan flow.Plan) bool {
	if p == nil || p.Comparison == nil || p.Publish == nil || p.Lookup == nil || len(p.Roles) == 0 {
		return false
	}
	if route, err := plan.ReviewRoute(p.Roles); err != nil || route != "ao.reviewTarget" {
		return false
	}
	return plan.CheckReviewers(p.Roster.Reviewers) == nil
}

// A superseding SCM observation can remove both the pending effect and
// its fact. Authenticate the original command and its private reservation
// before asking whether the current comparison still permits dispatch.
func (a *Implementation) inspectReservation(ctx context.Context, c Claim) (Result, bool) {
	if _, err := a.inspectionRun(ctx, c); err != nil {
		return Result{Unknown: true}, true
	}
	run, found, err := a.Coordinator.Store.GetReviewRun(ctx, core.WorkflowPrefix+c.Effect.Key)
	if err != nil || !found || run.SessionID != c.Root || run.ParentRunID != "" ||
		!slices.ContainsFunc(c.Effect.Subjects, func(s flow.Subject) bool {
			return s.Scope == "pr/"+run.PRURL && s.Identity == run.TargetSHA
		}) {
		return Result{Unknown: true}, true
	}
	if run.Status == domain.ReviewRunFailed {
		return Result{NotAccepted: true, Failure: "review reservation retired"}, true
	}
	return Result{}, false
}

func (a *Implementation) reserve(ctx context.Context, c Claim, b admission) Result {
	target := b.fact.Check
	key := core.WorkflowPrefix + c.Effect.Key
	pr, err := a.Panel.Comparison(ctx, target)
	if err != nil {
		if c.Reconcile {
			return rejectPanelInput(c, err)
		}
		return refused(err)
	}
	base, _ := pr["base"].(string)
	repo, _ := pr["repository"].(string)
	if pr["url"] != target.PRURL || pr["head"] != target.HeadSHA || repo == "" || base == "" {
		return rejectPanelInput(c, ErrStale)
	}
	batch := reservation{key, pr}.batch(a.Panel.Roster)
	if c.Reconcile {
		run, err := a.Review.WorkflowPass(ctx, c.Root, key, target.PRURL, target.HeadSHA, a.Panel.Roster)
		if err != nil || run.Status != domain.ReviewRunRunning || run.BatchID != batch {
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
		out, err := a.Review.ReserveWorkflowPass(ctx, c.Root, c.Effect.Key, batch, target.PRURL, target.HeadSHA, base, a.Panel.Roster)
		if err != nil {
			if out.NotAccepted {
				return refused(err)
			}
			return Result{Unknown: true, Failure: err.Error()}
		}
	}
	return Result{Value: pr}
}

// Load only accepted results from this invocation's exact occurrence. An
// attempt that timed out, was retried or belongs to another run cannot vote.
func (a *Implementation) reports(ctx context.Context, c Claim, b admission) (pass reservation, rows map[string]any, err error) {
	rows = map[string]any{}
	agentPass := ""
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
				pr, ok := r.Result.(flow.Record)
				if !ok || pass.ID != "" || !reflect.DeepEqual(pr, c.Effect.Inputs["pr"]) {
					return ErrStale
				}
				pass = reservation{core.WorkflowPrefix + key, pr}
			case e.Session == "fresh":
				if rows[e.Name] != nil || !a.Plan.PanelMember(e) {
					return ErrStale
				}
				if !reflect.DeepEqual(e.Inputs["pr"], c.Effect.Inputs["pr"]) {
					return ErrStale
				}
				if cmd.ReviewPass == "" || agentPass != "" && agentPass != cmd.ReviewPass {
					return ErrStale
				}
				agentPass = cmd.ReviewPass
				if err := a.verifyAgentVote(ctx, q, c, e, cmd, r.Result); err != nil {
					return err
				}
				rows[e.Name] = r.Result
			}
		}
		if pass.ID == "" || agentPass != "" && agentPass != pass.ID {
			return ErrStale
		}
		return nil
	})
	return
}

// Verify the durable AO delivery and rebind the submitted JSON. A settled
// graph projection alone cannot establish who produced a vote.
func (a *Implementation) verifyAgentVote(ctx context.Context, q *gen.Queries, c Claim, e flow.Effect, cmd gen.WorkflowCommand, v any) error {
	if cmd.AgentRequest != "wf-agent-"+flow.Identity(c.Run, e.Key) || cmd.ResultTurn == "" {
		return ErrStale
	}
	w, err := q.GetCoordinationWork(ctx, cmd.AgentRequest)
	if err != nil || !w.WakeSuppressed || w.CallerSessionID != string(c.Root) || w.TargetTurnID != cmd.ResultTurn || w.Phase != "finished" || w.Outcome != "completed" {
		return ErrStale
	}
	agent, err := q.GetSession(ctx, domain.SessionID(w.TargetSessionID))
	if err != nil || agent.TaskParentID.String != string(c.Root) {
		return ErrStale
	}
	key, ok := domain.CoordinationWorkID(agent.ClientRequestID)
	if !ok || key != cmd.AgentRequest {
		return ErrStale
	}
	result := submission(c.Run, e, a.Plan.EffectRole(e), cmd.ResultJson)
	if result.Failure != "" || !reflect.DeepEqual(result.Value, v) {
		return ErrStale
	}
	return nil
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
			if _, ok := reply.Result.(flow.Record); !ok {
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
			run, err := q.GetReviewRun(ctx, core.WorkflowPrefix+key)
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
	pr, ok := e.Inputs["pr"].(flow.Record)
	if run.SessionID != root || run.ParentRunID != "" || run.Status != domain.ReviewRunRunning ||
		run.PRURL != fact.Check.PRURL || run.TargetSha != fact.Check.HeadSHA ||
		!ok || pr["base"] != run.WorkflowBaseSha || pr["url"] != run.PRURL || pr["head"] != run.TargetSha {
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
	for _, row := range prs {
		if row.URL == run.PRURL && row.HeadSha == run.TargetSha && (row.BaseSha == "" || row.BaseSha == pr["base"]) && row.IsDraft == 0 && row.IsClosed == 0 && row.IsMerged == 0 {
			return nil
		}
	}
	return errRevoked
}

func (a *Implementation) panel(ctx context.Context, c Claim, b admission) Result {
	e, p := c.Effect, a.Panel
	if p == nil || a.Review == nil || b.fact.Name != "ao.reviewTarget" {
		return rejectPanelInput(c, ErrStale)
	}
	checkPass := a.Review.WorkflowPass
	if c.Reconcile && e.Name == "ao.submitReview" && p.Lookup != nil && p.Publish == nil {
		// A lookup-only receiver must still prove the roster and the original
		// batch. Do not install the write capability, even temporarily.
		roster, err := a.Review.TaskReviewerSettings(ctx, c.Root)
		if err != nil {
			return rejectPanelInput(c, err)
		}
		rec, ok, err := a.Coordinator.Store.GetSession(ctx, c.Root)
		if err != nil || !ok {
			return rejectPanelInput(c, ErrStale)
		}
		if err = a.Coordinator.Store.CheckPanel(ctx, rec.ProjectID, a.Plan, roster.Reviewers); err != nil {
			return rejectPanelInput(c, err)
		}
		p = &Panel{Roster: roster, Roles: a.Plan.PanelRoles(), Lookup: p.Lookup}
		checkPass = a.Review.WorkflowReceiptPass
	} else if !p.valid(a.Plan) {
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
	run, err := checkPass(ctx, c.Root, pass.ID, t.PRURL, t.HeadSHA, p.Roster)
	if err != nil {
		return panelPreflightFailure(c, err)
	}
	if run.WorkflowBaseSHA != pass.PR["base"] || run.BatchID != pass.batch(p.Roster) {
		return rejectPanelInput(c, ErrStale)
	}
	if e.Session == "fresh" {
		// A sibling may already have ended this pass. Its failure cannot
		// settle the reader's own request or authorize another turn.
		if run.Status != domain.ReviewRunRunning && !(c.Reconcile && run.Status == domain.ReviewRunFailed) {
			return rejectPanelInput(c, ErrStale)
		}
		if !a.Plan.PanelMember(e) || !slices.Contains(p.Roles, e.Name) || rows[e.Name] != nil {
			return rejectPanelInput(c, ErrStale)
		}
		if c.Reconcile {
			return a.agentResult(ctx, e, pass.ID)
		}
		if p.checkAgent != nil {
			if err := p.checkAgent(ctx, run, e); err != nil {
				return rejectPanelInput(c, err)
			}
		}
		return a.launchAgent(ctx, c, pass.ID)
	}
	if !reflect.DeepEqual(pass.PR, e.Inputs["pr"]) || len(rows) != len(p.Roles) {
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
		receipt, err = p.Lookup(ctx, run, request)
	} else {
		receipt, err = p.Publish(ctx, run, request, func() error { _, err := a.check(ctx, c); return err })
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
	if err := a.Review.AcceptWorkflowReview(ctx, run, submission, p.Roster, receipt.verifier, func() error { _, err := a.check(ctx, c); return err }); err != nil {
		return Result{Unknown: true, Failure: err.Error()}
	}
	return result(submission.GithubReviewID, nil)
}

func panelSubmission(pass reservation, aggregate flow.Record, reports []any) (PanelSubmission, error) {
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
	request := PanelSubmission{SubmittedReview: submission, PR: pass.PR}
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
	row, err := a.inspectionRun(ctx, c)
	if err != nil {
		return unknown, true
	}
	state, err := checkpoint(row)
	if err != nil {
		return unknown, true
	}
	pass, rows, err := a.reports(ctx, c, admission{state: state, row: row})
	if err != nil {
		return unknown, true
	}
	run, found, err := a.Coordinator.Store.GetReviewRun(ctx, pass.ID)
	if err != nil || !found {
		return unknown, true
	}
	if run.Status == domain.ReviewRunRunning {
		return Result{}, false
	}
	if run.SessionID != c.Root || run.ParentRunID != "" || run.PRURL != pass.PR["url"] || run.TargetSHA != pass.PR["head"] {
		return unknown, true
	}
	aggregate, _ := c.Effect.Inputs["report"].(flow.Record)
	roles := a.Plan.PanelRoles()
	if len(rows) != len(roles) || run.WorkflowBaseSHA != pass.PR["base"] {
		return unknown, true
	}
	reports := make([]any, len(roles))
	for i, role := range roles {
		reports[i] = rows[role]
	}
	request, err := panelSubmission(pass, aggregate, reports)
	if err != nil {
		return unknown, true
	}
	// Acceptance may have committed just before the command receipt was
	// lost. That durable result is sufficient even if the provider is offline.
	if request.matchesStored(run) {
		return result(run.GithubReviewID, nil), true
	}
	if run.Status != domain.ReviewRunFailed || a.Panel == nil || a.Panel.Lookup == nil {
		return unknown, true
	}
	receipt, err := a.Panel.Lookup(ctx, run, request)
	if err != nil {
		return rejectPanelInput(c, err), true
	}
	if !receipt.matches(run, request) {
		return unknown, true
	}
	return result(receipt.ID, nil), true
}
