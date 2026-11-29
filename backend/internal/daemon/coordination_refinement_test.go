package daemon

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	coordinationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestCoordinationProgressPersistsOneNoticeWithoutControllerOrTurn(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	rec, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := st.CreateConversation(t.Context(), "quiet-progress", domain.ConversationScopeSession, "", rec.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	record := recordCoordinationProgress(st)
	in := coordinationsvc.ProgressInput{ID: "stable-update", SenderSessionID: rec.ID, TargetSessionID: rec.ID, Message: "  Verified one fact\nfull original context  ", Summary: "Verified"}
	for range 2 {
		if _, err := record(t.Context(), in, rec, rec); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := st.LoadConversationSnapshot(t.Context(), conversation.ID)
	if err != nil || len(snapshot.Messages) != 0 || len(snapshot.Turns) != 0 || len(snapshot.Activities) != 1 {
		t.Fatal(snapshot, err)
	}

	activity := snapshot.Activities[0]
	var detail struct {
		Text     string                  `json:"text"`
		Metadata *domain.MessageMetadata `json:"messageMetadata"`
	}
	if err := json.Unmarshal(activity.Detail, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Text != in.Message || detail.Metadata == nil || detail.Metadata.Intent != domain.MessageIntentProgress || detail.Metadata.Sender.SessionID != rec.ID || detail.Metadata.Recipient.SessionID != rec.ID || detail.Metadata.Summary != "Verified" {
		t.Fatalf("notice=%s", activity.Detail)
	}

	if activity.TurnID != "" || activity.Kind != domain.ActivityKindSystem || !strings.Contains(string(activity.Detail), `"event":"agent.progress"`) {
		t.Fatal(activity)
	}
}
