//go:build windows

package sessionmanager

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/previewserver"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func TestUnsupportedPreviewDoesNotTrapTaskArchive(t *testing.T) {
	m, s, _, _, rec := workflowReviewFixture(t)
	config := map[string]any{"version": 1, "configurations": []previewserver.Configuration{{Name: "web", RuntimeExecutable: os.Args[0], RuntimeArgs: []string{"-test.run=^TestUnsupportedPreviewDoesNotTrapTaskArchive$"}, AutoPort: true, URL: "http://127.0.0.1:${PORT}"}}}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rec.Metadata.WorkspacePath, ".ao"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rec.Metadata.WorkspacePath, previewserver.ConfigPath), data, 0600); err != nil {
		t.Fatal(err)
	}
	previews := previewserver.New(nil, t.TempDir())
	t.Cleanup(previews.Close)
	m.preview = previews
	for range 2 {
		_, err := previews.Start(t.Context(), rec.ID, rec.Metadata.WorkspacePath, "", nil)
		var previewErr previewserver.Error
		if !errors.As(err, &previewErr) || previewErr.Code != "PREVIEW_UNSUPPORTED" {
			t.Fatalf("start: %v", err)
		}
		if err := previews.StopSession(t.Context(), rec.ID); err != nil {
			t.Fatal(err)
		}
		if err := previews.StopTaskPreview(t.Context(), rec.ID); err != nil {
			t.Fatalf("refused launch created a stop obligation: %v", err)
		}
	}
	task, _, err := s.GetTaskWorkflow(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	request := taskworkflow.Request{TaskID: rec.ID, RequestID: "archive-refused-preview", Command: domain.TaskStopAndArchive, ExpectedRevision: task.Revision}
	for range 2 {
		task, err = m.ApplyTaskCommand(t.Context(), request)
		if err != nil || task.Lifecycle != domain.TaskArchived || task.Operation != nil {
			t.Fatalf("archive/retry: %+v %v", task, err)
		}
	}
}
