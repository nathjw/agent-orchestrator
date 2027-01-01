package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/runfile"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestAutomationSignedDraftCommands(t *testing.T) {
	for _, target := range []string{domain.AutomationStandalone, domain.AutomationWorktree} {
		t.Run(target, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			now := time.Now().UTC()
			root := t.TempDir()
			st := sqlitetest.MustOpen(t)
			for _, project := range []string{"p", "other"} {
				require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: project, Path: t.TempDir(), RegisteredAt: now, Config: domain.ProjectConfig{Env: map[string]string{"SECRET": "private"}, WorkQueueDefaults: &domain.WorkQueueSettings{AutoReview: true, AutoMerge: true}}}))
				require.NoError(t, st.EnsureWorkQueue(ctx, domain.ProjectID(project), project+"-lane", now))
			}
			_, err := st.CreateWorkQueueLane(ctx, domain.WorkQueueLane{ID: "second", Name: "second", ProjectID: "p", CreatedAt: now})
			require.NoError(t, err)
			grant := &domain.AutomationDraftGrant{MarkPending: true, HostID: "host", ProjectID: "p", LaneID: "p-lane", ExpiresAt: now.Add(time.Hour), MaxDrafts: 3, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "reviewed", Permissions: domain.PermissionModeDefault}}}
			var owner domain.ProjectID
			if target == domain.AutomationWorktree {
				owner = "p"
			}
			a, err := st.CreateAutomation(ctx, domain.Automation{ID: "schedule", DraftGrant: grant, Target: target, ProjectID: owner, Harness: domain.HarnessCodex, Kind: domain.KindWorker, ApprovalMode: domain.PermissionModeDefault, Enabled: true, DisplayName: "Daily", Prompt: "test", RRuleText: "FREQ=DAILY", Timezone: "UTC", NextRunAt: now, CreatedAt: now, UpdatedAt: now})
			require.NoError(t, err)
			_, _, err = st.CreateAutomationRun(ctx, domain.AutomationRun{ID: "run", AutomationID: a.ID, ScheduledFor: now, Status: domain.AutomationRunPending, CreatedAt: now, UpdatedAt: now})
			require.NoError(t, err)
			broker, err := agentcli.New(root, st)
			require.NoError(t, err)
			broker.HostID = "host"
			sessions := &controllers.SessionsController{Svc: session.NewWithDeps(session.Deps{Store: st, DataDir: root}), DataDir: root}
			queue := workqueue.New(workqueue.Deps{HostID: "host", Store: st})
			svc := automation.New(automation.Deps{HostID: "host", Store: st})
			router := chi.NewRouter()
			router.Use(caller.Middleware, sessions.TaskAgentMutationGuard)
			router.Route("/api/v1", func(r chi.Router) {
				(&controllers.WorkQueueController{Svc: queue}).Register(r)
				(&controllers.AutomationsController{Svc: svc}).Register(r)
			})
			done := make(chan struct{})
			go func() { defer close(done); _ = broker.Serve(ctx, router) }()
			defer func() { cancel(); <-done }()
			cfg := setConfigEnv(t)
			require.NoError(t, runfile.Write(cfg.runFile, runfile.Info{PID: os.Getpid(), Port: 1, StartedAt: now}))
			launch := func() (domain.AutomationRun, domain.SessionRecord) {
				t.Helper()
				run, claimed, err := st.ClaimNextAutomationRun(ctx, now, now.Add(time.Minute))
				require.NoError(t, err)
				require.True(t, claimed)
				rec, _, err := st.CreateAutomationSession(ctx, domain.SessionRecord{AutomationRunID: &run.ID, AutomationInvocation: true, ProjectID: owner, Mode: domain.SessionModeChat, Kind: domain.KindWorker, Harness: a.Harness, TaskType: domain.TaskPlanning, CreatedAt: now, UpdatedAt: now})
				require.NoError(t, err)
				_, err = st.UpdateSessionArtifactOutput(ctx, rec.ID, root, rec.OutputType)
				require.NoError(t, err)
				conv, err := st.CreateConversation(ctx, "conversation-"+string(run.ID), domain.ConversationScopeSession, owner, rec.ID, now)
				require.NoError(t, err)
				turn := "turn-" + string(run.ID)
				require.NoError(t, st.AdoptProviderTurn(ctx, conv.ID, rec.ID, "generation", turn, "provider-"+turn, now))
				require.NoError(t, st.BindAutomationTurn(ctx, run.ID, rec.ID, turn))
				_, err = st.MarkAutomationRunRunning(ctx, run.ID, rec.ID, now)
				require.NoError(t, err)
				env, err := broker.Env(ctx, agentcli.Principal{SessionID: string(rec.ID), ProjectID: string(owner)})
				require.NoError(t, err)
				t.Setenv("AO_SESSION_ID", string(rec.ID))
				t.Setenv("AO_PROJECT_ID", string(owner))
				for k, v := range env {
					t.Setenv(k, v)
				}
				require.Equal(t, "pending", env[agentcli.EnvAutomationQueue])
				return run, rec
			}
			run, rec := launch()
			raise := func(id, title, project, lane string) (string, error) {
				out, _, err := executeCLI(t, Deps{}, "work-queue", "raise", "--project", project, "--lane", lane, "--request-id", id, "--title", title, "--description", "propose")
				return out, err
			}
			out, err := raise("key", "Proposal", "p", "p-lane")
			require.NoError(t, err, out)
			require.NotContains(t, out, "reviewed")
			require.NotContains(t, out, "settings")
			var res controllers.WorkQueueRaiseResponse
			require.NoError(t, json.Unmarshal([]byte(out), &res))
			require.NotNil(t, res.Receipt)
			receipt := res.Receipt
			require.Equal(t, run.ID, receipt.RunID)
			require.Equal(t, rec.ID, receipt.SessionID)
			require.Contains(t, receipt.Link, "/projects/p/work-queue/items/"+receipt.ItemID)
			item, found, err := st.GetWorkQueueItem(ctx, receipt.ItemID)
			require.NoError(t, err)
			require.True(t, found && item.Draft)
			require.Equal(t, grant.Settings(), item.Settings)
			require.Equal(t, rec.ID, item.RaisedByAgent.SessionID)
			require.Equal(t, run.ID, item.RaisedByAgent.RunID)
			for _, key := range []string{"key", "new-key"} {
				again, err := raise(key, "Proposal", "p", "p-lane")
				require.NoError(t, err)
				require.JSONEq(t, out, again)
			}
			_, err = raise("new-key", "changed", "p", "p-lane")
			require.ErrorContains(t, err, "WORK_QUEUE_CHANGED")
			replayAlias, err := raise("new-key", "Proposal", "p", "p-lane")
			require.NoError(t, err)
			require.JSONEq(t, out, replayAlias)
			for _, tc := range [][]string{{"key", "changed", "p", "p-lane"}, {"key", "Proposal", "p", "second"}, {"key", "Proposal", "other", "other-lane"}} {
				_, err := raise(tc[0], tc[1], tc[2], tc[3])
				require.Error(t, err, tc)
			}
			signed := caller.WithAutomationIdentity(ctx, string(rec.ID), string(owner), rec.CreatedAt.UTC().Format(time.RFC3339Nano), string(run.ID))
			_, err = st.AutomationDraftGrant(signed, "another-host", "p", "p-lane")
			require.ErrorIs(t, err, domain.ErrAutomationDraftDenied)
			_, err = queue.View(signed, "p")
			require.Error(t, err)
			_, err = queue.Item(signed, "p", item.ID)
			require.Error(t, err)
			_, err = queue.SetRunning(signed, "p", 1, true)
			require.Error(t, err)
			require.Error(t, queue.SetLanePaused(signed, "p", "p-lane", false))
			help, _, err := executeCLI(t, Deps{}, "work-queue", "--help")
			require.NoError(t, err)
			require.Contains(t, help, "raise")
			require.Contains(t, help, "mark-pending")
			require.NotContains(t, help, "return-to-draft")
			require.NotContains(t, help, "delete")
			require.NotContains(t, help, "list")
			require.NotContains(t, help, "edit")
			mark := func(id, revision string) (string, error) {
				out, _, err := executeCLI(t, Deps{}, "work-queue", "mark-pending", id, "--project", "p", "--revision", revision)
				return out, err
			}
			require.EqualValues(t, 1, receipt.ItemRevision)
			_, err = mark(item.ID, "2")
			require.Error(t, err)
			require.NoError(t, st.SetWorkQueueLanePaused(ctx, "p", "p-lane", true))
			_, err = mark(item.ID, "1")
			require.ErrorContains(t, err, "WORK_QUEUE_CHANGED")
			lanes, err := st.ListWorkQueueLanes(ctx, "p")
			require.NoError(t, err)
			require.True(t, lanes[0].Paused)
			require.NoError(t, st.SetWorkQueueLanePaused(ctx, "p", "p-lane", false))
			// Bypass the broker to exercise the daemon's own route and body guards.
			for _, tc := range []struct{ path, body string }{
				{"items/", `{"revision":1,"draft":false}`},
				{"drafts/", `{"revision":1,"title":"edit","transition":"mark-pending"}`},
				{"drafts/", `{"revision":1,"transition":"return-to-draft"}`},
			} {
				req := httptest.NewRequestWithContext(signed, http.MethodPut, "/api/v1/projects/p/work-queue/"+tc.path+item.ID, strings.NewReader(tc.body))
				req.Header.Set(caller.Header, string(rec.ID))
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				require.Equal(t, 403, w.Code, w.Body.String())
			}
			// Approval can move the item to Pending without starting the queue.
			approved, err := mark(item.ID, "1")
			require.NoError(t, err)
			require.NotContains(t, approved, "settings")
			require.NotContains(t, approved, "reviewed")
			var result controllers.WorkQueueDraftEditResponse
			require.NoError(t, json.Unmarshal([]byte(approved), &result))
			require.Nil(t, result.Item)
			require.NotNil(t, result.Receipt)
			require.NotNil(t, result.Receipt.MarkedPendingAt)
			replayed, err := mark(item.ID, "1")
			require.NoError(t, err)
			require.JSONEq(t, approved, replayed)
			q, found, err := st.GetWorkQueue(ctx, "p")
			require.NoError(t, err)
			require.True(t, found)
			require.False(t, q.Running)
			current, found, err := st.GetWorkQueueItem(ctx, item.ID)
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, "pending", current.State)
			require.Equal(t, "pending", current.Phase)
			item.Draft = false
			item.Revision++
			item.UpdatedAt = *result.Receipt.MarkedPendingAt
			require.Equal(t, item, current)
			left, err := raise("untouched", "Earlier", "p", "p-lane")
			require.NoError(t, err)
			var earlier controllers.WorkQueueRaiseResponse
			require.NoError(t, json.Unmarshal([]byte(left), &earlier))
			require.NotNil(t, earlier.Receipt)
			// Neither the discovery hint nor a caller header authenticates a request.
			t.Setenv(agentcli.EnvAutomationQueue, "")
			_, _, err = executeCLI(t, Deps{}, "work-queue", "list", "--project", "p")
			require.ErrorContains(t, err, "AGENT_CLI_SCOPE")
			req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/p/work-queue/raise", strings.NewReader(`{"laneId":"p-lane","title":"Proposal","description":"propose","clientRequestId":"key"}`))
			req.Header.Set(caller.Header, string(rec.ID))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, 403, w.Code)
			for _, signed := range []context.Context{
				caller.WithAutomationIdentity(ctx, string(rec.ID), string(owner), "stale", string(run.ID)),
				caller.WithAutomationIdentity(ctx, "other", string(owner), now.Format(time.RFC3339Nano), string(run.ID)),
				caller.WithAutomationIdentity(ctx, string(rec.ID), string(owner), now.Format(time.RFC3339Nano), "another-run"),
				caller.WithAgentIdentity(ctx, string(rec.ID), string(owner), now.Format(time.RFC3339Nano)),
			} {
				_, err := queue.Raise(signed, "p", rec.ID, workqueue.AgentDraftInput{LaneID: "p-lane", Title: "Proposal", Description: "propose", ClientRequestID: "key"})
				require.Error(t, err)
			}
			require.NoError(t, st.CaptureAutomationTurn(ctx, domain.AutomationTurn{ID: run.ID, SessionID: rec.ID, StartedAt: now, FinishedAt: now, Outcome: "failed"}))
			_, err = raise("key", "Proposal", "p", "p-lane")
			require.ErrorContains(t, err, "AGENT_CLI_SCOPE")
			require.NoError(t, lifecycle.New(st, nil).MarkTerminated(ctx, rec.ID))
			require.NoError(t, st.RecordAutomationStage(ctx, run, "turn", "failed after creation", domain.AutomationRunFailed, now))
			_, err = raise("key", "Proposal", "p", "p-lane")
			require.ErrorContains(t, err, "AGENT_CLI_SCOPE")
			detail, err := svc.Detail(ctx, a.ID, run.ID)
			require.NoError(t, err)
			require.ElementsMatch(t, []domain.AutomationDraftReceipt{*result.Receipt, *earlier.Receipt}, detail.Drafts)
			// A deleted item must not be recreated by the next worker.
			require.NoError(t, st.DeleteWorkQueueItem(ctx, "p", item.ID, item.Revision))
			_, _, err = st.ApplyAutomationControl(ctx, domain.AutomationRequest{ID: "retry", Fingerprint: "f"}, domain.AutomationControl{Action: domain.AutomationRetryRun, RunID: run.ID, ExpectedAttempt: &run.AttemptCount, AutomationID: a.ID, ExpectedRevision: a.Revision}, domain.AutomationRun{ID: "retry", RetryContext: &domain.AutomationRetry{OriginalRunID: run.ID}}, now)
			require.NoError(t, err)
			launch()
			_, err = mark(earlier.Receipt.ItemID, "1")
			require.ErrorContains(t, err, "AGENT_CLI_SCOPE")
			_, err = mark(item.ID, "1")
			require.ErrorContains(t, err, "AGENT_CLI_SCOPE")
			replay, err := raise("key", "Proposal", "p", "p-lane")
			require.NoError(t, err)
			require.JSONEq(t, out, replay)
			replayAlias, err = raise("new-key", "Proposal", "p", "p-lane")
			require.NoError(t, err)
			require.JSONEq(t, out, replayAlias)
			_, err = raise("new-key", "different", "p", "p-lane")
			require.ErrorContains(t, err, "WORK_QUEUE_CHANGED")
			_, err = raise("extra", "second", "p", "p-lane")
			require.NoError(t, err)
			_, err = raise("different", "different", "p", "p-lane")
			require.ErrorContains(t, err, "AUTOMATION_DRAFT_LIMIT")
			rows, err := st.ListWorkQueueItems(ctx, "p")
			require.NoError(t, err)
			require.Len(t, rows, 2)
			require.True(t, rows[0].Draft)
			require.Equal(t, "second", rows[1].Title)
			_, err = svc.Update(ctx, a.ID, automation.UpdateInput{RevokeDraftGrant: true, ExpectedRevision: &a.Revision, RequestID: "revoke"})
			require.NoError(t, err)
			_, err = mark(rows[1].ID, "1")
			require.ErrorContains(t, err, "AGENT_CLI_SCOPE")
			_, err = raise("key", "Proposal", "p", "p-lane")
			require.ErrorContains(t, err, "AGENT_CLI_SCOPE")
		})
	}
}
