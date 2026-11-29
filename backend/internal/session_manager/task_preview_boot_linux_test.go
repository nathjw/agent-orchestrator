//go:build linux

package sessionmanager

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/previewserver"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func TestTaskCompletionRecoversPIDLessPreviewAfterProvenBootChange(t *testing.T) {
	m, store, _, _, rec := workflowReviewFixture(t)
	dataDir := t.TempDir()
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Fatal(err)
	}
	registry := filepath.Join(dataDir, "preview-processes.json")
	writeIntent := func(bootID string) {
		t.Helper()
		data, err := json.Marshal([]map[string]any{{"sessionId": rec.ID, "pid": 0, "bootId": bootID}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(registry, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeIntent("linux:" + strings.TrimSpace(string(boot)))
	m.preview = previewserver.New(nil, dataDir)
	task, _, err := store.GetTaskWorkflow(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	task, err = m.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: "preview-intent-complete", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision})
	if err == nil || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery || task.Lifecycle != domain.TaskOpen {
		t.Fatalf("same-boot uncertain intent accepted: %+v %v", task, err)
	}
	opID := task.Operation.ID
	m.preview = previewserver.New(nil, dataDir)
	task, err = m.ResumeTaskOperation(t.Context(), opID)
	if err == nil || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
		t.Fatalf("same-boot daemon restart released ownership: %+v %v", task, err)
	}
	// Model the disk record left by an earlier boot. The new manager compares
	// it with the actual kernel boot ID, not wall-clock time or a missing PID.
	writeIntent("linux:00000000-0000-0000-0000-000000000000")
	m.preview = previewserver.New(nil, dataDir)
	task, err = m.ResumeTaskOperation(t.Context(), opID)
	if err != nil || task.Lifecycle != domain.TaskCompleted || task.Operation != nil {
		t.Fatalf("confirmed later boot did not recover: %+v %v", task, err)
	}
	restarted := previewserver.New(nil, dataDir)
	if err := restarted.StopTaskPreview(t.Context(), rec.ID); err != nil {
		t.Fatal(err)
	}
}
