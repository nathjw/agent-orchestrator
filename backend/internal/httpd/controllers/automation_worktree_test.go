package controllers

import (
	"encoding/json"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestAutomationWorktreeHTTP(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC().Truncate(time.Minute)
	dir := t.TempDir()
	remote := filepath.Join(t.TempDir(), "remote.git")
	for _, args := range [][]string{{"init", "--bare", remote}, {"init", dir}, {"-C", dir, "remote", "add", "primary", remote}} {
		require.NoError(t, exec.CommandContext(ctx, "git", args...).Run())
	}
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: dir, RegisteredAt: now, Config: domain.ProjectConfig{DefaultBranch: "primary/release/main"}}))
	svc := automation.New(automation.Deps{Store: st, Clock: func() time.Time { return now }, Agents: testScheduledAgents{}})
	router := automationTestRouter(svc)
	call := func(method, path, body string, status int, out any) {
		t.Helper()
		req := httptest.NewRequest(method, "/automations"+path, strings.NewReader(body))
		if status == 403 {
			req.Header.Set(caller.Header, "agent")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), remote)
		if out != nil {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), out))
		}
	}
	const fields = `"target":"worktree","projectId":"p","harness":"codex","approvalMode":"default","accountId":"test","model":"demo","effort":"low","rrule":"FREQ=MINUTELY","timezone":"UTC"`
	const body = `{` + fields + `,"displayName":"One","prompt":"hello","kind":"worker","requestId":"create"}`
	var caps AutomationCapabilitiesResponse
	call("GET", "/capabilities", "", 200, &caps)
	require.True(t, caps.Worktree)
	require.True(t, caps.WorkspaceUpdates)
	require.Contains(t, caps.WorkspaceProjects, "p")
	call("POST", "", body, 403, nil)
	call("POST", "/preview", "{"+fields+"}", 403, nil)
	missingRemote := t.TempDir()
	require.NoError(t, exec.CommandContext(ctx, "git", "init", missingRemote).Run())
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "local", Path: missingRemote, RegisteredAt: now,
		Config: domain.ProjectConfig{DefaultBranch: "origin/main"}}))
	call("POST", "/preview", "{"+strings.Replace(fields, `"projectId":"p"`, `"projectId":"local"`, 1)+"}", 400, nil)
	var prev PreviewAutomationResponse
	call("POST", "/preview", "{"+fields+"}", 200, &prev)
	require.Equal(t, automation.WorkerInstructions, prev.WorkerInstructions)
	require.Equal(t, []AutomationRepositoryResponse{{Name: "__root__", RelativePath: ".", Remote: "primary", Branch: "release/main"}}, prev.Repositories)
	call("POST", "", strings.Replace(body, "worker", "orchestrator", 1), 400, nil)
	call("POST", "", strings.Replace(body, `"projectId":"p"`, `"projectId":"absent"`, 1), 404, nil)
	var created AutomationEnvelope
	call("POST", "", body, 201, &created)
	require.Equal(t, "worktree", created.Automation.Target)
	id := created.Automation.ID
	path := "/" + id
	var inherited PreviewAutomationResponse
	call("POST", "/preview", `{"automationId":"`+id+`"}`, 200, &inherited)
	require.Equal(t, automation.WorkerInstructions, inherited.WorkerInstructions)
	require.Equal(t, prev.Repositories, inherited.Repositories)
	call("POST", "/preview", `{"automationId":"`+id+`","target":"worktree"}`, 200, &inherited)
	call("POST", "/preview", `{"automationId":"`+id+`","projectId":"other"}`, 400, nil)
	call("DELETE", path, "", 409, nil)
	now = created.Automation.NextRunAt
	require.NoError(t, svc.Reconcile(ctx))
	// The due run keeps its old project even if the edit wins before claim.
	const detach = `{"requestId":"detach","expectedRevision":1,"target":"standalone"}`
	var changed AutomationEnvelope
	call("POST", "/preview", `{"automationId":"`+id+`","target":"standalone"}`, 200, &inherited)
	call("PATCH", path, detach, 403, nil)
	call("PATCH", path, detach, 200, &changed)
	require.Empty(t, changed.Automation.ProjectID)
	require.Equal(t, "standalone", changed.Automation.Target)
	require.Equal(t, "test", changed.Automation.AccountID)
	require.Equal(t, "default", changed.Automation.ApprovalMode)
	call("PATCH", path, `{"requestId":"bad","expectedRevision":2,"target":"project","projectId":"p"}`, 400, nil)
	call("PATCH", path, `{"requestId":"missing","expectedRevision":2,"target":"worktree","projectId":"missing"}`, 400, nil)
	run, found, err := st.ClaimNextAutomationRun(ctx, now, now.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, found)
	v, allowed, err := st.GetAutomationDispatch(ctx, run.ID)
	require.NoError(t, err)
	require.True(t, allowed)
	require.Equal(t, domain.AutomationWorktree, v.Target)
	rec, _, err := st.CreateAutomationSession(ctx, domain.SessionRecord{ProjectID: "p", AutomationRunID: &run.ID, AutomationInvocation: true, Kind: domain.KindWorker, Harness: domain.HarnessCodex, TaskType: domain.TaskPlanning, Mode: domain.SessionModeChat, ProvisionState: domain.SessionProvisionProvisioning, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	pin := domain.AutomationRepository(prev.Repositories[0])
	pin.SHA = strings.Repeat("a", 40)
	pins := []domain.AutomationRepository{pin}
	require.Error(t, st.PinAutomationRepositories(ctx, run.ID, "other", pins, now))
	require.NoError(t, st.PinAutomationRepositories(ctx, run.ID, rec.ID, pins, now))
	require.Error(t, st.PinAutomationRepositories(ctx, run.ID, rec.ID, pins, now))
	var history ListAutomationRunsResponse
	call("GET", path+"/runs", "", 200, &history)
	require.Len(t, history.Runs, 1)
	require.Equal(t, []AutomationRepositoryResponse{AutomationRepositoryResponse(pin)}, history.Runs[0].Repositories)
	var detail AutomationRunDetailResponse
	call("GET", path+"/runs/"+string(run.ID), "", 200, &detail)
	require.Equal(t, history.Runs[0], detail.Run)
	require.Contains(t, detail.Brief, pin.SHA)
	require.Equal(t, "p", detail.Settings.ProjectID)
	call("POST", "/preview", `{"automationId":"`+id+`","target":"worktree","projectId":"p"}`, 200, &inherited)
	require.Equal(t, prev.Repositories, inherited.Repositories)
	call("PATCH", path, `{"requestId":"attach","expectedRevision":2,"target":"worktree","projectId":"p"}`, 200, &changed)
	require.Equal(t, "p", changed.Automation.ProjectID)
	require.Equal(t, int64(3), changed.Automation.Revision)
	call("PATCH", path, detach, 200, &changed)
	require.Equal(t, int64(2), changed.Automation.Revision)
}
