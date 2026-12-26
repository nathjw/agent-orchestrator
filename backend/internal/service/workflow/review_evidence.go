package workflow

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// A report describes a recorded vote or the combined report sent for
// publication. Neither constitutes permission to merge.
type ReviewReport struct {
	Approved        bool   `json:"approved"`
	Summary         string `json:"summary,omitempty"`
	RequiredChanges int    `json:"requiredChanges"`
	Suggestions     int    `json:"suggestions"`
}
type RecordedReview struct {
	ExpectedReports int64  `json:"expectedReports,omitempty"`
	Body            string `json:"body,omitempty"`
	ID              string `json:"id"`
	ReviewID        string `json:"reviewId,omitempty"`
	SettingID       string `json:"settingId,omitempty"`
	Batch           string `json:"batch"`
	Parent          string `json:"parent,omitempty"`
	PR              string `json:"pr"`
	Head            string `json:"head"`
	Base            string `json:"base,omitempty"`
	Harness         string `json:"harness,omitempty"`
	Status          string `json:"status"`
	Verdict         string `json:"verdict,omitempty"`
	Created         int64  `json:"created"`
	Delivered       int64  `json:"delivered,omitempty"`
	Publication     string `json:"publication,omitempty"`
	Comparison      string `json:"comparison" enum:"matching,superseded,unknown"`
}
type RunPR struct {
	URL      string     `json:"url"`
	Number   int64      `json:"number"`
	Head     string     `json:"head,omitempty"`
	Base     string     `json:"base,omitempty"`
	State    string     `json:"state,omitempty"`
	CI       string     `json:"ci,omitempty"`
	Observed int64      `json:"observed,omitempty"`
	MergedAt int64      `json:"mergedAt,omitempty"`
	Checks   []RunCheck `json:"checks,omitempty"`
}
type RunCheck struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	URL     string `json:"url,omitempty"`
	Created int64  `json:"created,omitempty"`
}

func (step *StepView) review(e flow.Effect, s flow.RunState) {
	for _, sub := range step.Subjects {
		if sub.Superseded {
			step.Superseded = true
		}
	}
	var value any
	switch e.Name {
	case "ao.requestNativeReview":
		step.ReviewBatch = core.WorkflowBatchID(e.Key)
		if e.SourceEvidence != "" {
			step.ReviewBatch = e.SourceEvidence
		}
	case "ao.reserveReview":
		step.ReviewPass = core.WorkflowPrefix + e.Key
	case "ao.submitReview":
		value = e.Inputs["report"]
	default:
		if e.TaskAgent() && step.ReviewPass != "" && step.Received {
			value = s.Replies[e.Key].Result
		}
	}
	report, ok := value.(flow.Record)
	if !ok {
		return
	}
	approved, vote := report["approved"].(bool)
	changes, required := report["requiredChanges"].([]any)
	suggestions, optional := report["suggestions"].([]any)
	summary, _ := report["summary"].(string)
	if vote && required && optional && approved == (len(changes) == 0) {
		step.Report = &ReviewReport{approved, summary, len(changes), len(suggestions)}
	}
}

func link(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" {
		return ""
	}
	return raw
}

func (out *Inspection) reviewEvidence(ctx context.Context, q *gen.Queries, root domain.SessionID, s flow.RunState, prs []gen.PR) error {
	passes, batches := []string{}, []string{}
	byOccurrence := map[string]string{}
	for i := range out.Steps {
		step := &out.Steps[i]
		if step.ReviewPass != "" {
			passes = append(passes, step.ReviewPass)
			if step.Occurrence != "" && (step.Received || step.AgentRequest != "") {
				byOccurrence[step.Occurrence] = step.ReviewPass
			}
		}
		if step.ReviewBatch != "" {
			batches = append(batches, step.ReviewBatch)
		}
	}
	for i := range out.Steps {
		step := &out.Steps[i]
		if step.ReviewPass == "" && step.Occurrence != "" {
			step.ReviewPass = byOccurrence[step.Occurrence]
		}
	}
	urls := map[string]int{}
	slices.SortFunc(prs, func(a, b gen.PR) int { return strings.Compare(a.URL, b.URL) })
	for _, pr := range prs {
		if _, ok := s.Subjects["pr/"+pr.URL]; !ok || link(pr.URL) == "" {
			continue
		}
		v := RunPR{URL: pr.URL, Number: pr.Number, Head: pr.HeadSha, Base: pr.BaseSha, State: string(pr.PRState), CI: string(pr.CIState)}
		if pr.IsMerged != 0 {
			v.State = "merged"
		} else if pr.IsClosed != 0 {
			v.State = "closed"
		}
		if pr.ObservedAt.Valid {
			v.Observed = pr.ObservedAt.Time.UnixMilli()
		}
		if pr.MergedAtProvider.Valid {
			v.MergedAt = pr.MergedAtProvider.Time.UnixMilli()
		}
		urls[pr.URL] = len(out.PullRequests)
		out.PullRequests = append(out.PullRequests, v)
	}
	if len(urls) > 0 {
		checks, err := q.WorkflowInspectionChecks(ctx, gen.WorkflowInspectionChecksParams{SessionID: root, Limit: historyWindow + 1})
		if err != nil {
			return err
		}
		if len(checks) > historyWindow {
			out.Truncated = true
			checks = checks[:historyWindow]
		}
		for _, check := range checks {
			if i, ok := urls[check.PRURL]; ok {
				pr := &out.PullRequests[i]
				v := RunCheck{Name: check.Name, Status: string(check.Status), URL: link(check.URL)}
				if !check.CreatedAt.IsZero() {
					v.Created = check.CreatedAt.UnixMilli()
				}
				pr.Checks = append(pr.Checks, v)
			}
		}
	}
	if len(passes)+len(batches) == 0 {
		return nil
	}
	passIDs, _ := json.Marshal(passes)
	batchIDs, _ := json.Marshal(batches)
	rows, err := q.WorkflowInspectionReviews(ctx, gen.WorkflowInspectionReviewsParams{Root: root, Passes: string(passIDs), Batches: string(batchIDs), WindowSize: historyWindow + 1})
	if err != nil {
		return err
	}
	if len(rows) > historyWindow {
		out.Truncated = true
		rows = rows[:historyWindow]
	}
	for _, r := range rows {
		v := RecordedReview{
			ID: r.ID, ReviewID: r.ReviewID, SettingID: r.SettingID, Parent: r.ParentRunID, Batch: r.BatchID,
			PR: link(r.PRURL), Head: r.TargetSha, Base: r.WorkflowBaseSha,
			Harness: string(r.Harness), Status: string(r.Status), Verdict: string(r.Verdict),
			Created: r.CreatedAt.UnixMilli(), Publication: r.GithubReviewID, Comparison: "unknown",
		}
		// Failed and cancelled rows can contain internal diagnostics instead of a report.
		if (r.Status == domain.ReviewRunComplete || r.Status == domain.ReviewRunDelivered) &&
			(r.Verdict == domain.VerdictApproved || r.Verdict == domain.VerdictChangesRequested) && !slices.Contains(passes, r.ID) {
			v.Body = r.Body
		}
		v.ExpectedReports = r.ExpectedReports
		if r.DeliveredAt.Valid {
			v.Delivered = r.DeliveredAt.Time.UnixMilli()
		}
		if i, ok := urls[r.PRURL]; ok {
			pr := out.PullRequests[i]
			headKnown := pr.Head != "" && v.Head != ""
			baseKnown := pr.Base != "" && v.Base != ""
			switch {
			case headKnown && pr.Head != v.Head, baseKnown && pr.Base != v.Base:
				v.Comparison = "superseded"
			case headKnown && (v.Base == "" || baseKnown):
				v.Comparison = "matching"
			}
		}
		out.Reviews = append(out.Reviews, v)
	}
	return nil
}

// Count confirmed reservations in command order within this run and PR.
// A retry of a reviewer is still part of the same reservation. With a
// partial command window we cannot know how many earlier rounds ran.
type reviewRounds struct {
	byPR         map[string]int
	byOccurrence map[string]int
}

func newReviewRounds(partial bool) *reviewRounds {
	if partial {
		return nil
	}
	return &reviewRounds{byPR: map[string]int{}, byOccurrence: map[string]int{}}
}

func (r *reviewRounds) observe(e flow.Effect, state flow.RunState) int {
	if r == nil || e.Occurrence == "" {
		return 0
	}
	if e.Name == "ao.reserveReview" && e.Kind == "action" && r.byOccurrence[e.Occurrence] == 0 {
		reply, ok := state.Replies[e.Key]
		if !ok || reply.Failure != "" || reply.Result == nil {
			return 0
		}
		for _, sub := range e.Subjects {
			if strings.HasPrefix(sub.Scope, "pr/") {
				r.byPR[sub.Scope]++
				r.byOccurrence[e.Occurrence] = r.byPR[sub.Scope]
				break
			}
		}
	}
	return r.byOccurrence[e.Occurrence]
}
