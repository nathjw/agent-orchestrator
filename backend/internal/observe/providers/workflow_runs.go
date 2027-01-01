package providers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// GitHub filters by creation time, not completion. Revisit the rerunnable
// interval, extending it to the oldest unfinished run seen in the last
// complete sweep. This compact fence survives arbitrarily many pending runs.
const rerunWindow = 30*24*time.Hour + overlap

type workflowWindow struct {
	Since, Pending time.Time
	Start, End     time.Time
}

func (w *workflowWindow) track(created time.Time) {
	if !created.IsZero() && (w.Pending.IsZero() || created.Before(w.Pending)) {
		w.Pending = created
	}
}

// A created search returns at most 1,000 runs. Bisect dense intervals at
// whole-second boundaries. Never checkpoint past a saturated second.
func (w *workflowWindow) split() error {
	first, last := w.Start.Unix(), w.End.Unix()
	if last <= first {
		return errExpired
	}
	w.End = time.Unix(first+(last-first)/2, 0).UTC()
	return nil
}

func (w *workflowWindow) advance(through time.Time) bool {
	if w.End.Unix() < through.Unix() {
		w.Start, w.End = w.End.Add(time.Second), through
		return true
	}
	w.track(through.Add(-rerunWindow))
	*w = workflowWindow{Since: w.Pending}
	return false
}

type workflowRun struct {
	ID         int64     `json:"id"`
	Workflow   int64     `json:"workflow_id"`
	Attempt    int64     `json:"run_attempt"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
	Branch     string    `json:"head_branch"`
	Event      string    `json:"event"`
	SHA        string    `json:"head_sha"`
	Created    time.Time `json:"created_at"`
	Started    time.Time `json:"run_started_at"`
	Updated    time.Time `json:"updated_at"`
}

var headSHA = regexp.MustCompile("^[a-fA-F0-9]{40}$")
var actionCode = regexp.MustCompile("^[a-z][a-z0-9_]{0,63}$")

func (githubActions) readPage(ctx context.Context, r *Reader, c cursor, page, limit int, token string) (decodedPage, error) {
	w := c.Workflow
	if r.spec.WorkflowID == "" || w.Since.IsZero() || w.Start.Before(w.Since) || w.End.Before(w.Start) || w.End.After(c.Through) {
		return decodedPage{}, errExpired
	}
	interval := w.Start.Format(time.RFC3339) + ".." + w.End.Format(time.RFC3339)
	q := url.Values{"created": {interval}, "per_page": {strconv.Itoa(limit)}, "page": {strconv.Itoa(page)}, "exclude_pull_requests": {"true"}}
	path := "/repos/" + r.spec.Resource + "/actions/workflows/" + r.spec.WorkflowID + "/runs?" + q.Encode()
	body, err := r.get(ctx, path, token)
	if err != nil {
		return decodedPage{}, err
	}
	var result struct {
		Total int           `json:"total_count"`
		Runs  []workflowRun `json:"workflow_runs"`
	}
	if json.Unmarshal(body.data, &result) != nil || result.Runs == nil || len(result.Runs) > limit {
		return decodedPage{}, errRead
	}
	// Even a truncated search can be the only observation of an attempt.
	out := decodedPage{
		split: result.Total >= 1000 || page*limit >= 1000 && len(result.Runs) == limit,
		more:  body.more || result.Total > page*limit || result.Total == 0 && len(result.Runs) == limit,
	}
	ids := sha256.New()
	for _, run := range result.Runs {
		if run.ID <= 0 || strconv.FormatInt(run.Workflow, 10) != r.spec.WorkflowID || run.Attempt <= 0 || run.Status == "" ||
			run.Created.IsZero() || run.Created.Unix() < w.Start.Unix() || run.Created.Unix() > w.End.Unix() {
			return decodedPage{}, errRead
		}
		fmt.Fprintf(ids, "%d/", run.ID)
		if run.Status != "completed" {
			if out.pending.IsZero() || run.Created.Before(out.pending) {
				out.pending = run.Created.UTC()
			}
			continue
		}
		if run.Updated.Before(run.Created) || !actionCode.MatchString(run.Conclusion) || !actionCode.MatchString(run.Event) ||
			!headSHA.MatchString(run.SHA) || strings.Contains(run.SHA, token) {
			return decodedPage{}, errRead
		}
		out.events = append(out.events, run.event(r.spec.Resource, token))
	}
	out.fingerprint = hex.EncodeToString(ids.Sum(nil))
	return out, nil
}

// Construct links from validated identities. Do not forward provider URLs,
// labels, commit messages, actors, job data or arbitrary payload fields.
func (row workflowRun) event(repo, token string) domain.SourceEvent {
	id := strconv.FormatInt(row.ID, 10)
	link := fmt.Sprintf("https://github.com/%s/actions/runs/%s/attempts/%d", repo, id, row.Attempt)
	fields := map[string]domain.EventValue{
		"workflowId": {Text: new(strconv.FormatInt(row.Workflow, 10))}, "runId": {Text: &id}, "attempt": {Integer: &row.Attempt},
		"runLink": {Text: &link}, "headSha": {Text: &row.SHA},
		"conclusion": {Text: new(publicText(row.Conclusion, token))}, "event": {Text: new(publicText(row.Event, token))},
		"createdAt": {Text: new(row.Created.UTC().Format(time.RFC3339Nano))}, "updatedAt": {Text: new(row.Updated.UTC().Format(time.RFC3339Nano))},
	}
	event := domain.SourceEvent{ID: fmt.Sprintf("%s/%d", id, row.Attempt), OccurredAt: row.Updated.UTC(), Fields: fields}
	if row.Branch != "" {
		display := publicText(row.Branch, token)
		fields["branch"] = domain.EventValue{Text: &display}
		if display != row.Branch {
			event.BranchDigest = domain.WorkflowBranchDigest(row.Branch)
		}
	}
	if !row.Started.IsZero() {
		fields["startedAt"] = domain.EventValue{Text: new(row.Started.UTC().Format(time.RFC3339Nano))}
	}
	return event
}

func workflowExamples(repo string, workflow int64) []domain.SourceEvent {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	run := workflowRun{ID: 1, Workflow: workflow, Attempt: 1, Conclusion: "failure", Branch: "main", Event: "push", SHA: "0123456789abcdef0123456789abcdef01234567", Created: at, Started: at, Updated: at.Add(time.Minute)}
	samples := []domain.SourceEvent{run.event(repo, "example-token")}
	run.Attempt, run.Conclusion = 2, "success"
	samples = append(samples, run.event(repo, "example-token"))
	run.ID, run.Attempt, run.Branch, run.Conclusion = 2, 1, "feature", "failure"
	return append(samples, run.event(repo, "example-token"))
}
