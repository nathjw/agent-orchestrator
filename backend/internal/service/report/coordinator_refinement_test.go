package report

import (
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

func TestCompletedReportSupersedesOnlyEarlierSameWorkerCheckpointsInPrivatePrompt(t *testing.T) {
	now := time.Now().UTC()
	batch := PreparedBatch{Reports: []domain.ReportRecord{
		{ID: "waiting", SessionID: "lead", ProjectID: "p", State: domain.ReportCheckpoint, Note: "obsolete waiting", CreatedAt: now},
		{ID: "other", SessionID: "other", ProjectID: "p", State: domain.ReportCheckpoint, Note: "other worker progress", CreatedAt: now},
		{ID: "blocked", SessionID: "lead", ProjectID: "p", State: domain.ReportNeedsInput, Note: "important question", CreatedAt: now},
		{ID: "done", SessionID: "lead", ProjectID: "p", State: domain.ReportDone, Note: "final result", CreatedAt: now.Add(time.Second)},
		{ID: "newer", SessionID: "lead", ProjectID: "p", State: domain.ReportCheckpoint, Note: "new assignment progress", CreatedAt: now.Add(2 * time.Second)},
	}}
	text := batch.Render()
	if strings.Contains(text, "obsolete waiting") == localprofile.Enabled {
		t.Fatal(text)
	}
	for _, kept := range []string{"other worker progress", "important question", "final result", "new assignment progress"} {
		if !strings.Contains(text, kept) {
			t.Fatal("lost report", kept, text)
		}
	}
	if len(batch.Reports) != 5 {
		t.Fatal("superseded durable history/acknowledgement records were discarded")
	}
}
