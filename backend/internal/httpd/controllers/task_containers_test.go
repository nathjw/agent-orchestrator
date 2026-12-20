package controllers_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type offlineDocker struct {
	probeErr error
}

func (d *offlineDocker) CheckSessionContainers(context.Context, domain.SessionID) error {
	return d.probeErr
}

func (*offlineDocker) ConfirmSessionContainersStopped(context.Context, domain.SessionID) error {
	return errors.New("private endpoint details")
}

func (*offlineDocker) ReapSessionContainers(context.Context, domain.SessionID) (int, error) {
	return 0, nil
}

func TestTaskContainerFailureAndProjectOptOutHTTP(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	now := time.Now()
	project := domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}
	if err := st.UpsertProject(ctx, project); err != nil {
		t.Fatal(err)
	}
	root, err := st.CreateSession(ctx, domain.SessionRecord{
		ProjectID: domain.ProjectID(project.ID), Kind: domain.KindWorker,
		Mode: domain.SessionModeTUI, Harness: domain.HarnessCodex,
		Metadata:  domain.SessionMetadata{WorkspacePath: t.TempDir()},
		Activity:  domain.Activity{State: domain.ActivityExited, LastActivityAt: now},
		CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	docker := &offlineDocker{probeErr: errors.New("private endpoint details")}
	life := lifecycle.New(st, nil, lifecycle.WithContainerReaper(docker, st))
	manager := sessionmanager.New(sessionmanager.Deps{Store: st, Lifecycle: life, DataDir: t.TempDir()})
	if err := manager.ReconcileStartupSafety(ctx); err != nil {
		t.Fatal(err)
	}
	if err := manager.ReconcileBackground(ctx); err != nil {
		t.Fatal(err)
	}
	svc := sessionsvc.New(manager, st)
	router := httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Sessions: svc}, httpd.ControlDeps{})
	post := func(path, body string, status int) {
		t.Helper()
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+string(root.ID)+path, strings.NewReader(body)))
		got := rr.Body.String()
		if rr.Code != status || strings.Contains(got, "private endpoint") ||
			(status == http.StatusConflict && (!strings.Contains(got, "TASK_CONTAINER_CLEANUP_UNAVAILABLE") || !strings.Contains(got, "Docker cleanup") || !strings.Contains(got, "requestId"))) {
			t.Fatalf("%s: %d %s", path, rr.Code, got)
		}
	}
	state := func() domain.TaskWorkflow {
		t.Helper()
		wf, err := svc.TaskWorkflow(ctx, root.ID)
		if err != nil {
			t.Fatal(err)
		}
		return wf
	}
	post("/kill", "{}", http.StatusConflict)
	complete := fmt.Sprintf(`{"requestId":"accept","command":"complete","reason":"accepted","expectedRevision":%d}`, state().Revision)
	post("/workflow", complete, http.StatusConflict)
	if wf := state(); wf.Operation != nil || wf.Lifecycle != domain.TaskOpen {
		t.Fatalf("failed probe took ownership: %+v", wf)
	}

	// Simulate Docker disappearing after admission, including a failed retry.
	docker.probeErr = nil
	post("/workflow", complete, http.StatusConflict)
	op := state().Operation
	if op == nil || op.Phase != domain.TaskOperationRecovery || strings.Contains(op.Error, "private endpoint") {
		t.Fatalf("unexpected operation: %+v", op)
	}
	retry := fmt.Sprintf(`{"operationId":%q}`, op.ID)
	post("/workflow/recover", retry, http.StatusConflict)
	project.Config.ContainerReap.Disabled = true
	if err := st.UpsertProject(ctx, project); err != nil {
		t.Fatal(err)
	}
	docker.probeErr = errors.New("still offline")
	if err := life.CheckTaskContainers(ctx, root.ID); err != nil {
		t.Fatalf("disabled cleanup still requires Docker: %v", err)
	}
	post("/workflow/recover", retry, http.StatusOK)
	if wf := state(); wf.Operation != nil || wf.Lifecycle != domain.TaskCompleted {
		t.Fatalf("retry did not complete: %+v", wf)
	}
}
