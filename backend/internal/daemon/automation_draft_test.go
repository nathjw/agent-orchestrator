package daemon

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestAutomationDraftWorker(t *testing.T) {
	for _, scenario := range []string{"standalone", "worktree", "no grant", "expired", "stale", "privileged without pending", "automatic with pending", "changed draft", "manual opt-in", "manual opt-out"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			root := t.TempDir()
			st := sqlitetest.MustOpen(t)
			now := time.Now().UTC().Truncate(time.Minute)
			checkout := filepath.Join(t.TempDir(), "project")
			input := standaloneInput()
			if scenario == "worktree" {
				worktreeRemote(t, checkout)
				input.Target = domain.AutomationWorktree
				input.ProjectID = "app.api"
			}
			require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "app.api", RegisteredAt: now, Path: checkout, Config: domain.ProjectConfig{DefaultBranch: "main", Env: map[string]string{"PROJECT_SECRET": "private"}, AgentRules: "project guidance", WorkQueueDefaults: &domain.WorkQueueSettings{AutoReview: true, AutoMerge: true}}}))
			require.NoError(t, st.EnsureWorkQueue(ctx, "app.api", "approved", now))
			if scenario != "no grant" {
				input.DraftGrant = &domain.AutomationDraftGrant{HostID: "host", ProjectID: "app.api", LaneID: "approved", MaxDrafts: 2, ExpiresAt: now.Add(time.Hour), Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "reviewed", Permissions: domain.PermissionModeDefault}}}
			}
			switch scenario {
			case "privileged without pending":
				input.Harness, input.ApprovalMode = domain.HarnessDeepSeek, domain.PermissionModeBypassPermissions
			case "automatic with pending", "changed draft":
				input.Harness, input.ApprovalMode = domain.HarnessDeepSeek, domain.PermissionModeAuto
				input.DraftGrant.MarkPending = true
			case "manual opt-out", "stale", "expired":
				input.DraftGrant.MarkPending = true
			}
			if scenario == "expired" {
				now = now.Add(-time.Hour)
				input.DraftGrant.ExpiresAt = now.Add(30 * time.Second)
			}
			broker, err := agentcli.New(root, st)
			require.NoError(t, err)
			broker.HostID = "host"
			launch := make(chan ports.ChatStartConfig, 1)
			release := make(chan struct{})
			sessions := standaloneSessions(st, root, scheduledDriver{broker: broker, harness: input.Harness, unattendedAuto: true, generate: func(ctx context.Context, c ports.ChatStartConfig, _ string) (string, error) {
				launch <- c
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-release:
					return "finished", nil
				}
			}})
			controller := &controllers.SessionsController{Svc: sessions.Service, DataDir: root}
			router := chi.NewRouter()
			router.Use(caller.Middleware, controller.TaskAgentMutationGuard)
			router.Route("/api/v1", (&controllers.WorkQueueController{Svc: workqueue.New(workqueue.Deps{Store: st, HostID: "host"})}).Register)
			done := make(chan struct{})
			go func() { defer close(done); _ = broker.Serve(ctx, router) }()
			defer func() { cancel(); <-done }()
			svc := automation.New(automation.Deps{HostID: "host", Store: st, Spawner: sessions, Agents: sessions.manager, Clock: func() time.Time { return now }})
			a, err := svc.Create(ctx, input)
			require.NoError(t, err)
			if strings.HasPrefix(scenario, "manual") {
				optIn := scenario == "manual opt-in"
				result, err := svc.Control(ctx, "operator", domain.AutomationControl{Action: domain.AutomationRunNow, AutomationID: a.ID, ExpectedRevision: a.Revision, MarkPendingOverride: &optIn})
				require.NoError(t, err)
				require.Equal(t, &optIn, result.Run.MarkPendingOverride)
			} else {
				now = a.NextRunAt
			}
			require.NoError(t, svc.Tick(ctx, now))
			var c ports.ChatStartConfig
			select {
			case c = <-launch:
			case <-ctx.Done():
				t.Fatal("missing worker")
			}
			rec, err := sessions.GetRecord(ctx, c.SessionID)
			require.NoError(t, err)
			require.Equal(t, input.ProjectID, rec.ProjectID)
			require.False(t, rec.UseMemories)
			require.Equal(t, input.ApprovalMode, c.Permissions)
			if input.ProjectID == "" {
				require.Empty(t, c.Env["PROJECT_SECRET"])
				require.NotContains(t, c.SystemPrompt, "project guidance")
				require.NotContains(t, c.SystemPrompt, checkout)
			}
			running, err := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
			require.NoError(t, err)
			require.Equal(t, input.DraftGrant, running.Version.DraftGrant)
			require.Equal(t, rec.Metadata.Prompt, running.Brief)
			offered := scenario != "no grant" && scenario != "expired"
			require.Equal(t, offered, strings.Contains(rec.Metadata.Prompt, "ao work-queue raise --project app.api --lane approved"))
			pending := scenario == "changed draft" || scenario == "automatic with pending" || scenario == "manual opt-in" || scenario == "stale"
			require.Equal(t, offered && !pending, c.Env[agentcli.EnvAutomationQueue] == "draft")
			require.Equal(t, pending, c.Env[agentcli.EnvAutomationQueue] == "pending")
			require.Equal(t, pending, strings.Contains(rec.Metadata.Prompt, "ao work-queue mark-pending"))
			if scenario == "stale" {
				prompt := "another task"
				_, err = svc.Update(ctx, a.ID, automation.UpdateInput{RequestID: "change", ExpectedRevision: &a.Revision, Prompt: &prompt})
				require.NoError(t, err)
			}
			tr, active, err := agentcli.Client(func(k string) string { return c.Env[k] })
			require.NoError(t, err)
			require.True(t, active)
			call := func(method, path, body string, status int) {
				t.Helper()
				req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1/api/v1/"+path, strings.NewReader(body))
				require.NoError(t, err)
				resp, err := tr.RoundTrip(req)
				require.NoError(t, err)
				defer resp.Body.Close()
				data, err := io.ReadAll(resp.Body)
				require.NoError(t, err)
				require.Equal(t, status, resp.StatusCode, "%s %s", path, data)
				require.NotContains(t, string(data), "private")
			}
			const base = "projects/app.api/work-queue"
			const body = `{"clientRequestId":"proposal","title":"Proposal","description":"Brief","laneId":"approved"}`
			call("GET", "projects/app.api", "", 403)
			call("GET", base, "", 403)
			call("PUT", base+"/drafts/item", `{"revision":1,"transition":"mark-pending"}`, 403)
			call("DELETE", base+"/drafts/item?revision=1", "", 403)
			call("POST", base+"/start", "{}", 403)
			call("POST", base+"/lanes/approved/resume", "{}", 403)
			call("POST", "work-queue/items/item/launch", "{}", 403)
			call("POST", base+"/raise?projectId=app.api", body, 403)
			call("POST", base+"/raise", strings.Replace(body, "}", `,"workflowRef":"ao.implementation@1"}`, 1), 403)
			call("POST", base+"/raise", strings.Replace(body, "}", `,"dependencyIds":["other"]}`, 1), 403)
			if offered && scenario != "stale" {
				call("POST", base+"/raise", body, 201)
				items, err := st.ListWorkQueueItems(ctx, "app.api")
				require.NoError(t, err)
				require.Len(t, items, 1)
				id := items[0].ID
				path := base + "/drafts/" + id
				const mark = `{"revision":1,"transition":"mark-pending"}`
				call("PUT", path, `{"revision":1,"transition":"return-to-draft"}`, 403)
				call("PUT", path, `{"revision":1,"transition":"mark-pending","title":"other"}`, 403)
				call("PUT", base+"/items/"+id, `{"revision":1,"draft":false}`, 403)
				call("GET", path, "", 403)
				if scenario == "changed draft" {
					edit := items[0]
					edit.Prompt = "Human revision"
					require.NoError(t, st.EditWorkQueueItem(ctx, edit))
					call("PUT", path, mark, 409)
				} else if pending {
					call("PUT", path, mark, 200)
				} else {
					call("PUT", path, mark, 403)
				}
				q, _, err := st.GetWorkQueue(ctx, "app.api")
				require.NoError(t, err)
				require.False(t, q.Running)
				saved, _, err := st.GetWorkQueueItem(ctx, id)
				require.NoError(t, err)
				require.Equal(t, !pending || scenario == "changed draft", saved.Draft)
				require.Equal(t, input.DraftGrant.Settings(), saved.Settings)
			} else {
				call("POST", base+"/raise", body, 403)
			}
			close(release)
			waitTurn(t, st, c.SessionID)
			call("POST", base+"/raise", body, 403)
			require.NoError(t, svc.Reconcile(ctx))
			detail, err := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
			require.NoError(t, err)
			require.Equal(t, domain.AutomationRunCompleted, detail.Run.Status)
			require.Equal(t, offered && scenario != "stale", len(detail.Drafts) == 1)
			if len(detail.Drafts) == 1 {
				require.Equal(t, scenario == "changed draft", detail.Drafts[0].ChangedDraftRefusedAt != nil)
				require.Equal(t, pending && scenario != "changed draft", detail.Drafts[0].MarkedPendingAt != nil)
			}
		})
	}
}
