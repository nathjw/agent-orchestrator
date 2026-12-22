package workflow

import (
	"context"
	"encoding/json"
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

// Publisher is the authorised primary's provider boundary. Lookup must match
// pass, repository, SHA, primary, verdict and body. It must never post.
type Publisher interface {
	Publish(context.Context, domain.ReviewRun, reviews.SubmittedReview) (string, error)
	Lookup(context.Context, domain.ReviewRun, reviews.SubmittedReview) (string, error)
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
	Publisher Publisher
}

func (p *Panel) valid(plan flow.Plan) bool {
	if p == nil || p.Read == nil || p.Materials == nil || p.Publisher == nil || len(p.Roles) == 0 {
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
	if err != nil || m.URL != target.PRURL || m.SHA != target.HeadSHA || m.Source == "" || m.Diff.Session != c.Root || len(m.Diff.Content) == 0 {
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
			return result(key, err)
		}
		if !slices.ContainsFunc(fresh.ReviewEvidence(b.state.Subjects, true), func(f flow.Fact) bool { return f.Key() == c.Effect.Occurrence }) {
			return result(key, ErrStale)
		}
		if _, err := a.check(ctx, c); err != nil {
			return result(key, ErrStale)
		}
		if _, err := a.Review.ReserveWorkflowPass(ctx, c.Root, c.Effect.Key, m.URL, m.SHA, a.Panel.Roster); err != nil {
			return result(key, err)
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
		return result(e.Key, err)
	}
	t := b.fact.Check
	run, err := a.Review.WorkflowPass(ctx, c.Root, pass.ID, t.PRURL, t.HeadSHA, p.Roster)
	if err != nil {
		return result(e.Key, err)
	}
	if e.Session == "fresh" {
		if run.Status != domain.ReviewRunRunning || rows[e.Name] != nil || !reflect.DeepEqual(e.Inputs["head"], pass.Fields["head"]) || !reflect.DeepEqual(e.Inputs["diff"], pass.Fields["diff"]) || e.Inputs["source"] != nil && !reflect.DeepEqual(e.Inputs["source"], pass.Fields["source"]) {
			return result(e.Key, ErrStale)
		}
		r, err := p.Read(ctx, pass.ID, e)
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
	// Retain every finding in the body. Never invent inline diff positions
	// or claim that an internal approval satisfied a provider requirement.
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
		return result(e.Key, ErrStale)
	}
	if c.Reconcile {
		submission.GithubReviewID, err = p.Publisher.Lookup(ctx, run, submission)
	} else {
		submission.GithubReviewID, err = p.Publisher.Publish(ctx, run, submission)
	}
	if err != nil || submission.GithubReviewID == "" {
		return Result{Unknown: true}
	}
	if _, err := a.check(ctx, c); err != nil {
		return Result{Unknown: true}
	}
	return result(submission.GithubReviewID, a.Review.AcceptWorkflowReview(ctx, run, submission, p.Roster, func() error { _, err := a.check(ctx, c); return err }))
}
