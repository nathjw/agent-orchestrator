//go:build !windows

package sessionmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/previewserver"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

// The preview root exits on SIGTERM while its child keeps serving and ignores
// SIGTERM. Child output is detached so reaping the root does not wait on pipes.
func TestTaskPreviewDescendantHelper(t *testing.T) {
	mode := os.Getenv("AO_TASK_PREVIEW_HELPER")
	if mode == "" {
		return
	}
	if mode == "root" {
		child := exec.Command(os.Args[0], "-test.run=^TestTaskPreviewDescendantHelper$")
		child.Env = append(os.Environ(), "AO_TASK_PREVIEW_HELPER=child")
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		_ = child.Wait()
		return
	}
	signal.Ignore(syscall.SIGTERM)
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", os.Getenv("PORT")))
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "alive")
		if r.URL.Path == "/shutdown" {
			go func() { time.Sleep(20 * time.Millisecond); os.Exit(0) }()
		}
	})}
	go func() { time.Sleep(30 * time.Second); os.Exit(0) }()
	if err := server.Serve(listener); err != nil {
		t.Fatal(err)
	}
}

func TestTaskCompletionRetainsOwnershipForOrphanedPreview(t *testing.T) {
	m, s, _, _, rec := workflowReviewFixture(t)
	dir := rec.Metadata.WorkspacePath
	config := map[string]any{"version": 1, "configurations": []previewserver.Configuration{{
		Name: "web", RuntimeExecutable: os.Args[0], RuntimeArgs: []string{"-test.run=^TestTaskPreviewDescendantHelper$"},
		AutoPort: true, URL: "http://127.0.0.1:${PORT}", Env: map[string]string{"AO_TASK_PREVIEW_HELPER": "root"},
	}}}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".ao"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, previewserver.ConfigPath), data, 0o600); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	previews := previewserver.New(slog.New(slog.DiscardHandler), dataDir)
	m.preview = previews
	client := &http.Client{Timeout: time.Second}
	status, err := previews.Start(t.Context(), rec.ID, dir, "", nil)
	if err != nil {
		t.Fatalf("start: %+v %v", status, err)
	}
	shutdown := func() {
		resp, err := client.Get(status.URL + "/shutdown")
		if err == nil {
			_ = resp.Body.Close()
		}
	}
	t.Cleanup(shutdown)
	t.Cleanup(previews.Close)
	task, _, err := s.GetTaskWorkflow(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	task, err = m.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: "preview-complete", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision})
	assertRecovery := func(task domain.TaskWorkflow, err error) {
		t.Helper()
		if err == nil || task.Lifecycle != domain.TaskOpen || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
			t.Fatalf("unconfirmed preview lost task ownership: %+v %v", task, err)
		}
		resp, getErr := client.Get(status.URL)
		if getErr != nil {
			t.Fatalf("descendant should still be alive: %v", getErr)
		}
		_ = resp.Body.Close()
	}
	assertRecovery(task, err)
	opID := task.Operation.ID
	// Retry cannot turn the removed root/status into a success.
	task, err = m.ResumeTaskOperation(t.Context(), opID)
	assertRecovery(task, err)
	// Restart must retain the group obligation and must not signal the orphan
	// through the now-unverifiable root PID.
	m.preview = previewserver.New(slog.New(slog.DiscardHandler), dataDir)
	task, err = m.ResumeTaskOperation(t.Context(), opID)
	assertRecovery(task, err)
	shutdown()
	deadline := time.Now().Add(3 * time.Second)
	for {
		task, err = m.ResumeTaskOperation(t.Context(), opID)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(fmt.Errorf("recovery after descendant exit: %w", err))
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
	if task.Lifecycle != domain.TaskCompleted || task.Operation != nil {
		t.Fatalf("completion after confirmed group exit: %+v", task)
	}
	// An ordinary stop after completion cannot leave another hidden obligation.
	if err := m.preview.StopTaskPreview(context.Background(), rec.ID); err != nil {
		t.Fatal(err)
	}
}

func TestPreviewIntentWriteFailureThenRestartAllowsOnlyUnlaunchedCompletion(t *testing.T) {
	m, s, _, _, rec := workflowReviewFixture(t)
	journalDir := filepath.Join(t.TempDir(), "journal")
	previews := previewserver.New(nil, journalDir)
	t.Cleanup(previews.Close)
	// Introduce the write failure after the initial registry read, as a full
	// disk/failed replacement can happen between initialization and launch.
	if err := os.WriteFile(journalDir, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(rec.Metadata.WorkspacePath, "preview-started")
	cfg := map[string]any{"version": 1, "configurations": []previewserver.Configuration{{Name: "web", RuntimeExecutable: "sh", RuntimeArgs: []string{"-c", `touch "$PREVIEW_MARKER"; sleep 30`}, Env: map[string]string{"PREVIEW_MARKER": marker}, AutoPort: true, URL: "http://127.0.0.1:${PORT}", ReadyTimeoutMillis: 250}}}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rec.Metadata.WorkspacePath, ".ao"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rec.Metadata.WorkspacePath, previewserver.ConfigPath), data, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = previews.Start(t.Context(), rec.ID, rec.Metadata.WorkspacePath, "", nil)
	if err == nil {
		t.Fatal("preview accepted an unjournaled launch")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("project code ran before durable intent: %v", err)
	}
	restarted := previewserver.New(nil, journalDir)
	t.Cleanup(restarted.Close)
	m.preview = restarted
	task, _, err := s.GetTaskWorkflow(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	task, err = m.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: "journal-completion", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision})
	if err == nil || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
		t.Fatalf("unreadable registry accepted completion: %+v %v", task, err)
	}
	if err := os.Remove(journalDir); err != nil {
		t.Fatal(err)
	}
	// Once storage is repaired, restart can confirm an empty journal because
	// the failed intent write never admitted project execution.
	m.preview = previewserver.New(nil, journalDir)
	t.Cleanup(m.preview.(*previewserver.Manager).Close)
	task, err = m.ResumeTaskOperation(t.Context(), task.Operation.ID)
	if err != nil || task.Lifecycle != domain.TaskCompleted {
		t.Fatalf("safe retry: %+v %v", task, err)
	}
}
