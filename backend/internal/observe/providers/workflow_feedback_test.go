package providers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type workflowFixture struct {
	t      *testing.T
	dir    string
	store  *sqlite.Store
	svc    *automation.Service
	reader *Reader
	source domain.EventSource
	now    time.Time
	pages  []string
}

func newWorkflowFixture(t *testing.T) *workflowFixture {
	dir, rs := fixture(t, actionsConfig)
	st, err := sqlitetest.Open(dir)
	require.NoError(t, err)
	f := &workflowFixture{t: t, dir: dir, store: st, now: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)}
	t.Cleanup(func() { require.NoError(t, f.store.Close()) })
	f.start(rs[0])
	return f
}

func (f *workflowFixture) start(r *Reader) {
	r.clock = func() time.Time { return f.now }
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		require.Equal(f.t, http.MethodGet, req.Method)
		if req.URL.Path == "/user" {
			return response(200, `{"id":42}`), nil
		}
		require.Equal(f.t, "/repos/org/repo/actions/workflows/"+f.source.WorkflowID+"/runs", req.URL.Path)
		require.NotEmpty(f.t, f.pages)
		page := f.pages[0]
		f.pages = f.pages[1:]
		return response(200, page), nil
	})
	f.reader = r
	f.source = r.SelectWorkflow("77").Describe()
	f.svc = automation.New(automation.Deps{Store: journal{f.store}, Agents: journal{f.store}, Clock: r.clock, Readers: []automation.EventReader{r}})
}

func (f *workflowFixture) restart() {
	require.NoError(f.t, f.store.Close())
	st, err := sqlite.OpenPreMigrated(f.dir)
	require.NoError(f.t, err)
	f.store = st
	rs, err := Load(f.t.Context(), f.dir, "host-one", st)
	require.NoError(f.t, err)
	f.start(rs[0])
}

func (f *workflowFixture) subscribe(key, field, op, value string) domain.Automation {
	a, err := f.svc.Create(f.t.Context(), automation.CreateInput{
		Target: domain.AutomationStandalone, RequestID: key, Kind: domain.KindWorker, Harness: domain.HarnessCodex,
		ApprovalMode: domain.PermissionModeDefault, DisplayName: key, Prompt: "triage", AccountID: "agent-login",
		Trigger: &domain.AutomationTrigger{Kind: "event", Source: f.source.ID, Scope: f.source.Scope, Permission: f.source.Permission, Match: "all",
			Filters: []domain.EventPredicate{{Field: field, Operator: op, Value: domain.EventValue{Text: &value}}}},
	})
	require.NoError(f.t, err)
	return a
}

func (f *workflowFixture) tick(pages ...string) {
	f.t.Helper()
	f.pages = pages
	require.NoError(f.t, f.svc.Tick(f.t.Context(), f.now))
	require.Empty(f.t, f.pages)
	health, err := f.store.AutomationSourceHealth(f.t.Context(), f.source.Stream())
	require.NoError(f.t, err)
	require.Empty(f.t, health.Failure)
	f.now = f.now.Add(2 * time.Minute)
}

func (f *workflowFixture) runs(a domain.Automation) []string {
	items, err := f.svc.Runs(f.t.Context(), domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(f.t, err)
	var ids []string
	for _, item := range items.Items {
		ids = append(ids, item.Event.ID)
	}
	return ids
}

const emptyRuns = `{"workflow_runs":[]}`
const failedRun = `{"id":121,"workflow_id":77,"run_attempt":1,"status":"completed","conclusion":"failure","head_branch":"main","event":"push","head_sha":"0123456789abcdef0123456789abcdef01234567","created_at":"2026-02-01T11:00:00Z","updated_at":"2026-02-01T12:01:00Z"}`
const rerunPage = `{"workflow_runs":[{"id":121,"workflow_id":77,"run_attempt":2,"status":"completed","conclusion":"success","head_branch":"main","event":"push","head_sha":"0123456789abcdef0123456789abcdef01234567","created_at":"2026-02-01T11:00:00Z","updated_at":"2026-02-01T12:03:00Z"}]}`

func TestWorkflowSplitKeepsObservedAttempt(t *testing.T) {
	f := newWorkflowFixture(t)
	a := f.subscribe("split", "conclusion", "equals", "failure")
	f.tick(emptyRuns)
	f.tick(`{"total_count":1000,"workflow_runs":[` + failedRun + `]}`)
	f.restart()
	f.tick(emptyRuns)
	f.tick(rerunPage)
	f.tick(rerunPage)
	require.Equal(t, []string{"121/1"}, f.runs(a))
}

func TestWorkflowAfterCutoffSurvivesRerun(t *testing.T) {
	f := newWorkflowFixture(t)
	active := f.subscribe("active", "conclusion", "equals", "failure")
	edited := f.subscribe("edited", "conclusion", "equals", "failure")
	f.now = f.now.Add(-2 * time.Minute)
	f.tick(emptyRuns)
	a := f.subscribe("initial", "conclusion", "equals", "failure")
	const first = `{"total_count":26,"workflow_runs":[{"id":122,"workflow_id":77,"run_attempt":1,"status":"in_progress","created_at":"2026-02-01T11:00:00Z"}]}`
	f.tick(first)
	b := f.subscribe("joining", "conclusion", "equals", "failure")
	f.tick(`{"total_count":26,"workflow_runs":[`+failedRun+`]}`, first)
	for _, sub := range []domain.Automation{active, edited, a, b} {
		checks, _, err := f.svc.Checks(t.Context(), sub.ID, 0, 10)
		require.NoError(t, err)
		require.Empty(t, checks)
	}
	updated, err := f.svc.Update(t.Context(), edited.ID, automation.UpdateInput{
		RequestID: "edit", ExpectedRevision: &edited.Revision, Prompt: new("updated"),
	})
	require.NoError(t, err)
	require.EqualValues(t, 2, updated.Revision)
	late := f.subscribe("after-observation", "conclusion", "equals", "failure")
	f.restart()
	f.tick(rerunPage)
	f.tick(rerunPage)
	require.Equal(t, []string{"121/1"}, f.runs(a))
	require.Equal(t, []string{"121/1"}, f.runs(active))
	require.Empty(t, f.runs(edited))
	checks, _, err := f.svc.Checks(t.Context(), edited.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, checks, 2)
	require.Equal(t, "121/2", checks[0].EventID)
	require.Equal(t, updated.Revision, checks[0].Revision)
	require.Equal(t, "121/1", checks[1].EventID)
	require.Equal(t, edited.Revision, checks[1].Revision)
	require.Equal(t, "edited", checks[1].Reason)
	require.Empty(t, checks[1].RunID)
	for _, sub := range []domain.Automation{b, late} {
		require.Empty(t, f.runs(sub))
		checks, _, err := f.svc.Checks(t.Context(), sub.ID, 0, 10)
		require.NoError(t, err)
		require.Len(t, checks, 2)
		for _, check := range checks {
			require.Equal(t, "baseline", check.Reason)
		}
	}
}

func TestWorkflowDeferredLastSubscriberLeaves(t *testing.T) {
	for _, reason := range []string{"paused", "edited"} {
		t.Run(reason, func(t *testing.T) {
			f := newWorkflowFixture(t)
			a := f.subscribe("only", "conclusion", "equals", "failure")
			f.now = f.now.Add(-2 * time.Minute)
			f.tick(emptyRuns)
			f.tick(`{"workflow_runs":[` + failedRun + `]}`)
			checks, _, err := f.svc.Checks(t.Context(), a.ID, 0, 10)
			require.NoError(t, err)
			require.Empty(t, checks)

			original := f.source.Stream()
			edit := automation.UpdateInput{RequestID: "leave", ExpectedRevision: &a.Revision}
			if reason == "paused" {
				edit.Enabled = new(false)
			} else {
				trigger := *a.Trigger
				trigger.Scope = f.reader.SelectWorkflow("78").Describe().Scope
				edit.Trigger = &trigger
			}
			_, err = f.svc.Update(t.Context(), a.ID, edit)
			require.NoError(t, err)
			f.restart()
			if reason == "paused" {
				f.tick()
			} else {
				// Only the new workflow may be polled.
				f.source = f.reader.SelectWorkflow("78").Describe()
				f.tick(emptyRuns)
			}
			checks, _, err = f.svc.Checks(t.Context(), a.ID, 0, 10)
			require.NoError(t, err)
			require.Len(t, checks, 1)
			require.Equal(t, original, checks[0].Stream)
			require.Equal(t, "121/1", checks[0].EventID)
			require.Equal(t, a.Revision, checks[0].Revision)
			require.Equal(t, reason, checks[0].Reason)
			require.Empty(t, checks[0].RunID)
			require.Empty(t, f.runs(a))
		})
	}
}

func TestWorkflowLongBranchPreviewAndLive(t *testing.T) {
	f := newWorkflowFixture(t)
	const branch = "feature/enable-workflow-trigger-notifications"
	eq := f.subscribe("exact", "branch", "equals", branch)
	ne := f.subscribe("exclude", "branch", "differs", branch)
	f.tick(emptyRuns)
	var run workflowRun
	require.NoError(t, json.Unmarshal([]byte(failedRun), &run))
	run.Branch = branch
	data, err := json.Marshal(run)
	require.NoError(t, err)
	f.tick(`{"workflow_runs":[` + string(data) + `]}`)
	for _, a := range []domain.Automation{eq, ne} {
		sample := f.source.Examples[0]
		sample.Fields["branch"] = domain.EventValue{Text: new(branch)}
		preview, err := f.svc.PreviewEvents(*a.Trigger, a.ID, []domain.SourceEvent{sample})
		require.NoError(t, err)
		require.Equal(t, a.ID == eq.ID, preview[0].Matched)
		checks, _, err := f.svc.Checks(t.Context(), a.ID, 0, 10)
		require.NoError(t, err)
		require.Len(t, checks, 1)
		require.Equal(t, "feature/[opaque]", *checks[0].Event.Fields["branch"].Text)
		require.Equal(t, preview[0].Matched, len(f.runs(a)) == 1, a.DisplayName)
		require.Empty(t, checks[0].Event.BranchDigest)
		evidence, err := json.Marshal(checks)
		require.NoError(t, err)
		require.NotContains(t, string(evidence), branch)
		require.NotContains(t, string(evidence), domain.WorkflowBranchDigest(branch))
	}
}

func TestWorkflowCompletionOnRecheckedPage(t *testing.T) {
	f := newWorkflowFixture(t)
	a := f.subscribe("rechecked", "conclusion", "equals", "failure")
	f.tick(emptyRuns)
	f.tick(`{"total_count":26,"workflow_runs":[{"id":121,"workflow_id":77,"run_attempt":1,"status":"in_progress","created_at":"2026-02-01T11:00:00Z"}]}`)
	f.tick(emptyRuns, `{"total_count":26,"workflow_runs":[`+failedRun+`]}`)
	f.tick(rerunPage)
	require.Equal(t, []string{"121/1"}, f.runs(a))
}

func TestWorkflowSaturatedSecondKeepsEvidence(t *testing.T) {
	f := newWorkflowFixture(t)
	a := f.subscribe("saturated", "conclusion", "equals", "failure")
	f.tick(emptyRuns)
	page := `{"total_count":1000,"workflow_runs":[` + failedRun + `]}`
	// Restrict the query to the single creation second.
	created := time.Date(2026, 2, 1, 11, 0, 0, 0, time.UTC)
	raw, err := json.Marshal(cursor{High: f.now, Through: f.now, Page: 1,
		Workflow: &workflowWindow{Since: created, Start: created, End: created}})
	require.NoError(t, err)
	ctx := t.Context()
	pos, ok, err := f.store.AutomationSourcePosition(ctx, f.source.Stream())
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, f.store.CommitAutomationPage(ctx, f.source, pos, domain.EventPage{NextCursor: string(raw), More: true}, "", f.now))
	f.tick(page)
	health, err := f.store.AutomationSourceHealth(ctx, f.source.Stream())
	require.NoError(t, err)
	require.True(t, health.ResyncRequired)
	require.EqualValues(t, 1, health.Gaps)
	require.Equal(t, []string{"121/1"}, f.runs(a))
}
