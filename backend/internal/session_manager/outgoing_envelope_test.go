package sessionmanager

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func TestNativeOutgoingEnvelopeLikeTextUsesReservedReceipt(t *testing.T) {
	for _, body := range []string{domain.WrapSessionDelivery("quoted-id", "quoted body"), domain.WrapReportDelivery("quoted-id", "quoted report")} {
		for _, suppliedKey := range []string{"", "stable-send"} {
			t.Run(body[:20]+"/"+suppliedKey, func(t *testing.T) {
				ctx := t.Context()
				st, err := sqlite.Open(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = st.Close() })
				now := time.Now().UTC()
				if err := st.UpsertProject(ctx, domain.ProjectRecord{ID: "proj", Path: t.TempDir(), RegisteredAt: now}); err != nil {
					t.Fatal(err)
				}
				create := func(mode domain.SessionMode) domain.SessionRecord {
					t.Helper()
					rec, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: "proj", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode, Mode: mode, CreatedAt: now, UpdatedAt: now, FirstSignalAt: now, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, Metadata: domain.SessionMetadata{RuntimeLaunchID: "launch"}})
					if err != nil {
						t.Fatal(err)
					}
					return rec
				}
				sender, target := create(domain.SessionModeChat), create(domain.SessionModeTUI)
				conversation, err := st.CreateConversation(ctx, "sender", domain.ConversationScopeSession, "proj", sender.ID, now)
				if err != nil {
					t.Fatal(err)
				}
				wantKey := suppliedKey
				if wantKey == "" {
					wantKey = "session-send:generated"
				}
				messenger := &fakeMessenger{onSend: func(id domain.SessionID, text string) {
					key, ok := domain.CoordinationDeliveryID(text)
					if !ok || key != wantKey || !strings.Contains(text, body) {
						t.Fatalf("wrong outer envelope: %q", text)
					}
					rec, _, err := st.GetSession(ctx, id)
					if err != nil {
						t.Fatal(err)
					}
					if applied, err := st.UpdateSessionFromActivitySignalAndAcceptSemanticDelivery(ctx, rec, rec.Revision, key); err != nil || !applied {
						t.Fatalf("receipt: %v %v", applied, err)
					}
				}}
				manager := New(Deps{Store: st, Messenger: messenger, NewLaunchID: func() string { return "generated" }})
				opts := ports.MessageDeliveryOptions{SenderSessionID: string(sender.ID)}
				if err := manager.send(ctx, target.ID, body, suppliedKey, opts); err != nil {
					t.Fatal(err)
				}
				if err := manager.send(ctx, target.ID, body, wantKey, opts); err != nil {
					t.Fatalf("accepted replay: %v", err)
				}
				if len(messenger.msgs) != 1 {
					t.Fatalf("accepted send redispatched: %d writes", len(messenger.msgs))
				}
				snapshot, err := st.LoadConversationSnapshot(ctx, conversation.ID)
				if err != nil || len(snapshot.Activities) != 1 {
					t.Fatalf("outgoing=%+v err=%v", snapshot.Activities, err)
				}
				var d domain.OutgoingMessageDetail
				if err := json.Unmarshal(snapshot.Activities[0].Detail, &d); err != nil {
					t.Fatal(err)
				}
				if d.State != "sent" || d.Text != body || string(d.AcceptedAt) == "null" || len(d.AcceptedAt) == 0 || snapshot.Activities[0].ID != domain.OutgoingDeliveryActivityID(target.ID, wantKey) {
					t.Fatalf("receipt did not settle original content: %+v", d)
				}
			})
		}
	}
}
