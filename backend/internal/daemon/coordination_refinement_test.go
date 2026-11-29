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
	if err != nil || len(snapshot.Messages) != 0 || len(snapshot.Turns) != 0 || len(snapshot.Activities) != 2 {
		t.Fatal(snapshot, err)
	}

	outgoing := snapshot.Activities[1]
	var outgoingDetail map[string]any
	if err := json.Unmarshal(outgoing.Detail, &outgoingDetail); err != nil {
		t.Fatal(err)
	}
	if outgoing.Kind != domain.ActivityKindAOAction || outgoingDetail["action"] != "message.outgoing" || outgoingDetail["state"] != "recorded" || outgoingDetail["acceptedAt"] != nil || outgoingDetail["recordedAt"] == nil || outgoingDetail["text"] != in.Message {
		t.Fatalf("outgoing progress=%v", outgoingDetail)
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

func TestPauseNoticeSubjectRemainsLeadWhenDeliveryDirectionChanges(t *testing.T) {
	for _, state := range []string{"requested", "paused", "resumed", "cancelled"} {
		t.Run(state, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			ctx, now := t.Context(), time.Now().UTC()
			sessions := make([]domain.SessionRecord, 0, 2)
			for _, name := range []string{"requester", "lead"} {
				project := domain.ProjectID(name + "-project")
				if err := st.UpsertProject(ctx, domain.ProjectRecord{ID: string(project), Path: t.TempDir(), RegisteredAt: now}); err != nil {
					t.Fatal(err)
				}
				rec, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: project, DisplayName: name, Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, CreatedAt: now, UpdatedAt: now})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := st.CreateConversation(ctx, name, domain.ConversationScopeSession, project, rec.ID, now); err != nil {
					t.Fatal(err)
				}
				sessions = append(sessions, rec)
			}
			requester, lead := sessions[0], sessions[1]
			pause := domain.CooperativePause{ID: "checkpoint", CallerSessionID: requester.ID, TargetSessionID: lead.ID, State: state, Checkpoint: "before publish", Reason: "review first", UpdatedAt: now}
			if err := recordPauseNotice(st)(ctx, pause); err != nil {
				t.Fatal(err)
			}
			recipient, sender := requester, lead
			conversationID, otherConversationID := "requester", "lead"
			if state == "paused" {
				recipient, sender = lead, requester
				conversationID, otherConversationID = otherConversationID, conversationID
			}
			snapshot, err := st.LoadConversationSnapshot(ctx, conversationID)
			if err != nil || len(snapshot.Messages) != 0 || len(snapshot.Turns) != 0 || len(snapshot.Activities) != 1 {
				t.Fatalf("notice snapshot=%+v err=%v", snapshot, err)
			}
			var detail struct {
				Metadata          *domain.MessageMetadata `json:"messageMetadata"`
				LeadSessionID     domain.SessionID        `json:"pauseLeadSessionId"`
				LeadProjectID     domain.ProjectID        `json:"pauseLeadProjectId"`
				SenderSessionID   domain.SessionID        `json:"senderSessionId"`
				SenderProjectID   domain.ProjectID        `json:"senderProjectId"`
				SenderDisplayName string                  `json:"senderDisplayName"`
			}
			if err := json.Unmarshal(snapshot.Activities[0].Detail, &detail); err != nil {
				t.Fatal(err)
			}
			metadata := detail.Metadata
			if metadata == nil || metadata.Subject == nil || *metadata.Subject != domain.SessionMessageIdentity(lead) {
				t.Fatalf("pause subject is not lead: %s", snapshot.Activities[0].Detail)
			}
			if metadata.Recipient == nil || *metadata.Recipient != domain.SessionMessageIdentity(recipient) || metadata.Emitter != domain.DaemonMessageIdentity() || metadata.SourceKind != domain.MessageSourcePause || metadata.Intent != domain.MessageIntentWorkflowFollowup {
				t.Fatalf("notice provenance=%+v", metadata)
			}
			if metadata.Pause == nil || metadata.Pause.State != pause.State || metadata.Pause.Checkpoint != pause.Checkpoint || metadata.Pause.Reason != pause.Reason {
				t.Fatalf("pause display facts=%+v", metadata.Pause)
			}
			if detail.LeadSessionID != lead.ID || detail.LeadProjectID != lead.ProjectID || detail.SenderSessionID != sender.ID || detail.SenderProjectID != sender.ProjectID || detail.SenderDisplayName != sender.DisplayName {
				t.Fatalf("notice routing identities=%+v", detail)
			}
			other, err := st.LoadConversationSnapshot(ctx, otherConversationID)
			if err != nil || len(other.Activities) != 0 {
				t.Fatalf("notice sent to wrong conversation: %+v err=%v", other, err)
			}
		})
	}
}
