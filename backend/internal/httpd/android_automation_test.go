package httpd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestAndroidTaskAutomation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		project bool
		review  *bool
		merge   bool
	}{
		{"enable", false, new(true), false},
		{"both", false, new(true), true},
		{"disable", true, new(false), false},
		{"merge only", true, new(false), true},
		{"inherit on", true, nil, false},
		{"inherit off", false, nil, true},
		{"inherit on with merge", true, nil, true},
		{"inherit off without merge", false, nil, false},
		{"explicit on matches project", true, new(true), false},
		{"explicit off matches project", false, new(false), false},
		{"explicit on matches project with merge", true, new(true), true},
		{"explicit off matches project with merge", false, new(false), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			h := newLaunchHost(t, "alpha")
			project := domain.ProjectRecord{ID: "lab", Path: t.TempDir(), RegisteredAt: time.Now(), RepoOriginURL: "https://github.com/org/lab", Config: domain.ProjectConfig{
				Worker: domain.RoleOverride{Harness: domain.HarnessCodex}, AutoReview: tc.project, WorkersRequestReview: true,
				AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}},
			}}
			require.NoError(t, h.store.UpsertProject(ctx, project))
			var preview controllers.TaskLaunchResponse
			require.NoError(t, json.Unmarshal([]byte(h.check(t, "projects/lab/task-launch?worker=codex", "", 200)), &preview))
			require.Equal(t, tc.project, preview.Defaults.AutoReview)
			require.Len(t, preview.Defaults.Reviewers, 2)
			require.Len(t, preview.Automation, 6)
			keys := map[string]bool{preview.Defaults.Key: true}
			var key string
			effective := tc.project
			if tc.review != nil {
				effective = *tc.review
			}
			for _, choice := range preview.Automation {
				require.Regexp(t, "^[0-9a-f]{64}$", choice.Key)
				require.False(t, keys[choice.Key], "old hosts must reject every policy key")
				keys[choice.Key] = true
				if choice.AutoMerge == tc.merge && (choice.AutoReview == nil) == (tc.review == nil) && (tc.review == nil || *choice.AutoReview == effective) {
					key = choice.Key
				}
			}
			require.NotEmpty(t, key)
			var flow workflow.Preview
			previewBody := fmt.Sprintf(`{"operation":"preview","definition":{"ref":"ao.implementation@1"},"review":{"worker":"codex","autoReview":%t},"launch":{"taskType":"implementation","queued":false,"draft":false,"autoMerge":%t,"fileCount":1,"promptProvided":true}}`, effective, tc.merge)
			require.NoError(t, json.Unmarshal([]byte(h.check(t, "projects/lab/workflows", previewBody, 200)), &flow))
			require.NotEmpty(t, flow.ReaderKey)
			// Supply a branch so the synthetic provider only handles the worker
			// conversation, without a separate branch-naming call.
			body := func(review *bool, merge bool) string {
				field := ""
				if review != nil {
					field = fmt.Sprintf(`"autoReview":%t,`, *review)
				}
				return fmt.Sprintf(`{"projectId":"lab","clientRequestId":"first","branch":"lab-task","mode":"chat","harness":"codex","prompt":"Compare","taskType":"implementation","expectedLaunchKey":%q,"workflowReaderKey":%q,%s"autoMerge":%t,"attachments":[{"mimeType":"text/plain","data":"bm90ZXM="}]}`, key, flow.ReaderKey, field, merge)
			}
			original := body(tc.review, tc.merge)
			changedReview := body(new(!effective), tc.merge)
			if tc.review == nil {
				changedReview = body(new(effective), tc.merge)
			}
			changedMerge := body(tc.review, !tc.merge)
			for _, bad := range []string{changedReview, changedMerge, strings.Replace(original, flow.ReaderKey, "stale", 1)} {
				require.Contains(t, h.check(t, "sessions", bad, 409), "TASK_CHANGED")
			}
			if tc.review != nil {
				require.Contains(t, h.check(t, "sessions", strings.Replace(original, key, preview.Defaults.Key, 1), 409), "TASK_CHANGED")
			}
			badGroup := strings.Replace(original, "{", `{"taskGroup":{"group":{"id":"missing","revision":1}},`, 1)
			require.Contains(t, h.check(t, "sessions", badGroup, 409), "TASK_GROUP_CHANGED")
			// A default changed while the attachment was uploading. Even an explicit
			// override must be reviewed again. Restore it for the successful request.
			drift := project
			drift.Config.AutoReview = !tc.project
			require.NoError(t, h.store.UpsertProject(ctx, drift))
			require.Contains(t, h.check(t, "sessions", original, 409), "TASK_CHANGED")
			require.Empty(t, h.provider.starts)
			rows, err := h.store.ListAllSessions(ctx)
			require.NoError(t, err)
			require.Empty(t, rows)
			require.NoError(t, h.store.UpsertProject(ctx, project))
			// Change the native reviewer after both preview and manager checks.
			// No panel resolver runs for the built-in workflow.
			changed := project
			changed.Config.Reviewers = []domain.ReviewerConfig{{Harness: domain.ReviewerDeepSeek}}
			h.provider.preflight = func() error {
				return h.store.UpsertProject(ctx, changed)
			}
			require.Contains(t, h.check(t, "sessions", original, 409), "TASK_CHANGED")
			require.Empty(t, h.provider.starts)
			require.Empty(t, h.provider.sends)
			rows, err = h.store.ListAllSessions(ctx)
			require.NoError(t, err)
			require.Empty(t, rows)
			require.Contains(t, h.check(t, "projects/lab/task-receipts/first", "", 200), `"sessionId":""`)
			h.provider.preflight = nil
			require.NoError(t, h.store.UpsertProject(ctx, project))
			before, _, err := h.store.GetProject(ctx, "lab")
			require.NoError(t, err)
			h.provider.beforeStart = func(id domain.SessionID) error {
				row, ok, err := h.store.GetSession(ctx, id)
				if err != nil || !ok || row.AutoReviewEnabled != effective {
					return fmt.Errorf("initial review %t, found %t, error %v", row.AutoReviewEnabled, ok, err)
				}
				policy, err := h.store.TaskAutoMerge(ctx, id)
				if err != nil || policy.Owner != "task" || policy.Enabled != tc.merge {
					return fmt.Errorf("initial policy %+v, error %v", policy, err)
				}
				return nil
			}
			h.check(t, "sessions", original, 201) // Discard the reply.
			var receipt controllers.TaskReceiptResponse
			require.NoError(t, json.Unmarshal([]byte(h.check(t, "projects/lab/task-receipts/first", "", 200)), &receipt))
			require.NotEmpty(t, receipt.SessionID)
			path := "sessions/" + string(receipt.SessionID)
			var task controllers.SessionResponse
			require.NoError(t, json.Unmarshal([]byte(h.check(t, path, "", 200)), &task))
			require.Empty(t, task.Session.PRs)
			require.Equal(t, effective, task.Session.AutoReviewEnabled)
			var policy domain.TaskAutoMerge
			require.NoError(t, json.Unmarshal([]byte(h.check(t, path+"/auto-merge", "", 200)), &policy))
			require.Equal(t, tc.merge, policy.Enabled)
			require.Equal(t, "task", policy.Owner)
			after, _, err := h.store.GetProject(ctx, "lab")
			require.NoError(t, err)
			require.Equal(t, before.Config, after.Config)
			require.NoError(t, h.store.UpsertProject(ctx, drift))
			require.Contains(t, h.check(t, "sessions", original, 201), string(receipt.SessionID))
			for _, bad := range []string{changedReview, changedMerge} {
				require.Contains(t, h.check(t, "sessions", bad, 409), "CLIENT_REQUEST_CONFLICT")
			}
			rows, err = h.store.ListAllSessions(ctx)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Len(t, h.provider.starts, 1)
			require.Empty(t, h.provider.sends)
			h.deliverOpening(t, receipt.SessionID)
			require.Len(t, h.provider.sends, 1)
		})
	}
}

func TestAndroidTaskAutomationScope(t *testing.T) {
	h := newLaunchHost(t, "alpha")
	const body = `{"projectId":"lab","harness":"codex","autoReview":false,"expectedLaunchKey":"choice","workflowReaderKey":"checked"}`
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set(caller.Header, "lab-1") },
		func(r *http.Request) { *r = *r.WithContext(caller.WithAgentScope(r.Context(), "lab-1", "lab")) },
	} {
		require.Equal(t, 403, h.request("sessions", body, change).Code)
	}
	for _, fields := range []string{`"taskType":"planning"`, `"taskType":"pr_review"`, `"kind":"orchestrator"`, `"taskParentId":"lab-1"`, `"parentSessionId":"lab-1"`, `"review":{}`} {
		h.check(t, "sessions", strings.Replace(body, "{", "{"+fields+",", 1), 400)
	}
	for _, replace := range []string{"lab", "codex", "checked", "choice"} {
		h.check(t, "sessions", strings.Replace(body, replace, "", 1), 400)
	}
	require.Empty(t, h.provider.starts)
	require.Empty(t, h.provider.sends)
}

func TestAndroidTaskReviewers(t *testing.T) {
	for _, auto := range []bool{true, false} {
		t.Run(fmt.Sprint(auto), func(t *testing.T) {
			ctx := t.Context()
			h := newLaunchHost(t, "alpha")
			project := domain.ProjectRecord{ID: "lab", Path: t.TempDir(), RegisteredAt: time.Now(), Config: domain.ProjectConfig{
				Worker: domain.RoleOverride{Harness: domain.HarnessCodex}, AutoReview: auto,
			}}
			require.NoError(t, h.store.UpsertProject(ctx, project))
			var defaults controllers.TaskLaunchResponse
			require.NoError(t, json.Unmarshal([]byte(h.check(t, "projects/lab/task-launch?worker=codex", "", 200)), &defaults))
			require.Equal(t, domain.AllReviewerHarnesses, defaults.ReviewerHarnesses)
			const rows = `[{"harness":"claude-code","agentConfig":{"model":"first"}},{"harness":"codex","agentConfig":{"effort":"high","permissions":"auto","useMemories":true}}]`
			var preview workflow.Preview
			check := fmt.Sprintf(`{"operation":"preview","definition":{"ref":"ao.implementation@1"},"review":{"worker":"codex","autoReview":%t,"reviewers":%s},"launch":{"taskType":"implementation","queued":false,"draft":false,"autoMerge":false,"fileCount":0,"promptProvided":true}}`, auto, rows)
			require.NoError(t, json.Unmarshal([]byte(h.check(t, "projects/lab/workflows", check, 200)), &preview))
			require.NotEmpty(t, preview.ReaderKey)
			key := defaults.Defaults.AutomationKey(nil, false)
			body := fmt.Sprintf(`{"projectId":"lab","clientRequestId":"one","branch":"lab-task","mode":"chat","harness":"codex","prompt":"Review","taskType":"implementation","expectedLaunchKey":%q,"workflowReaderKey":%q,"reviewers":%s}`, key, preview.ReaderKey, rows)
			for _, bad := range []string{`[]`, `[{"harness":"unknown"}]`, `[{"harness":"codex","agentConfig":{"permissions":"invalid"}}]`,
				"[" + strings.Repeat(`{"harness":"codex"},`, 9) + `{"harness":"codex"}]`} {
				h.check(t, "sessions", strings.Replace(body, rows, bad, 1), 400)
			}
			for _, bad := range []string{strings.Replace(body, "high", "low", 1), strings.Replace(body, key, defaults.Defaults.Key, 1),
				strings.Replace(body, `,"reviewers":`+rows, "", 1)} {
				require.Contains(t, h.check(t, "sessions", bad, 409), "TASK_CHANGED")
			}
			for _, field := range []string{`"taskParentId":"lab-1"`, `"parentSessionId":"lab-1"`, `"kind":"orchestrator"`} {
				h.check(t, "sessions", strings.Replace(body, "{", "{"+field+",", 1), 400)
			}
			h.check(t, "sessions", strings.Replace(body, "implementation", "planning", 1), 400)
			require.Equal(t, 403, h.request("sessions", body, func(r *http.Request) { r.Header.Set(caller.Header, "lab-1") }).Code)
			require.Empty(t, h.provider.starts)
			h.provider.beforeStart = func(id domain.SessionID) error {
				roster, ok, err := h.store.GetTaskReviewerSettings(ctx, id)
				if err != nil || !ok || len(roster.Reviewers) != 2 {
					return fmt.Errorf("missing initial reviewers: %v", err)
				}
				return nil
			}
			var result controllers.SpawnSessionResponse
			require.NoError(t, json.Unmarshal([]byte(h.check(t, "sessions", body, 201)), &result))
			id := result.Session.ID
			roster, ok, err := h.store.GetTaskReviewerSettings(ctx, id)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, []domain.TaskReviewer{
				{ID: "primary", Harness: domain.ReviewerClaudeCode, AgentConfig: domain.AgentConfig{Model: "first"}},
				{ID: "additional-1", Harness: domain.ReviewerCodex, AgentConfig: domain.AgentConfig{Effort: "high", Permissions: "auto", UseMemories: new(true)}},
			}, roster.Reviewers)
			require.Equal(t, auto, result.Session.AutoReviewEnabled)
			require.Contains(t, h.check(t, "sessions", strings.Replace(body, "high", "low", 1), 409), "CLIENT_REQUEST_CONFLICT")
			require.Contains(t, h.check(t, "sessions", body, 201), string(id))
			require.Len(t, h.provider.starts, 1)
			got, _, err := h.store.GetProject(ctx, "lab")
			require.NoError(t, err)
			require.Empty(t, got.Config.Reviewers)
			require.Empty(t, got.Config.AdditionalReviewers)
		})
	}
}
