package sessionmanager

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

// Inject a read failure or runtime relaunch after reservation but before admission.
type outgoingPrewriteFailureStore struct {
	*sqlite.Store
	failure      error
	failNextRead bool
	relaunch     bool
}

func (s *outgoingPrewriteFailureStore) ReserveNativeOutgoing(ctx context.Context, target domain.SessionID, delivery, launch, text string, metadata *domain.MessageMetadata, at time.Time) (string, error) {
	state, err := s.Store.ReserveNativeOutgoing(ctx, target, delivery, launch, text, metadata, at)
	if err == nil && state == "" && s.relaunch {
		s.relaunch, s.failure = false, nil
		rec, _, err := s.Store.GetSession(ctx, target)
		if err != nil {
			return "", err
		}
		rec.Metadata.RuntimeLaunchID = "launch-2"
		return state, s.UpdateSession(ctx, rec)
	}
	if err == nil && state == "" && s.failure != nil {
		s.failNextRead = true
	}
	return state, err
}

func (s *outgoingPrewriteFailureStore) GetSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	if s.failNextRead {
		err := s.failure
		s.failNextRead, s.failure = false, nil
		return domain.SessionRecord{}, false, err
	}
	return s.Store.GetSession(ctx, id)
}

func TestTransitionDrainRetriesKnownPrewriteFailure(t *testing.T) {
	for _, failure := range []error{errors.New("transient session read failure"), context.DeadlineExceeded, ErrOperationInProgress} {
		t.Run(failure.Error(), func(t *testing.T) {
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
			sender, recipient := create(domain.SessionModeChat), create(domain.SessionModeTUI)
			conversation, err := st.CreateConversation(ctx, "sender", domain.ConversationScopeSession, "proj", sender.ID, now)
			if err != nil {
				t.Fatal(err)
			}
			tr, created, err := st.CreateSessionInterfaceTransition(ctx, domain.SessionInterfaceTransition{ID: "transition", SessionID: recipient.ID, SourceMode: domain.SessionModeTUI, TargetMode: domain.SessionModeChat, Policy: domain.SessionInterfaceTransitionDrain, HistoryPolicy: domain.SessionInterfaceTransitionHistoryStrict, Phase: domain.SessionInterfaceTransitionRequested, CreatedAt: now, UpdatedAt: now})
			if err != nil || !created {
				t.Fatalf("create transition: %v %v", created, err)
			}
			messenger := &fakeMessenger{onSend: func(id domain.SessionID, text string) {
				key, ok := domain.CoordinationDeliveryID(text)
				if !ok {
					t.Fatalf("missing delivery envelope: %q", text)
				}
				rec, _, err := st.GetSession(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if errors.Is(failure, ErrOperationInProgress) {
					if rec.Metadata.RuntimeLaunchID != "launch-2" {
						t.Fatalf("write reached wrong launch: %+v", rec.Metadata)
					}
					stale := rec
					stale.Metadata.RuntimeLaunchID = "launch"
					if applied, err := st.UpdateSessionFromActivitySignalAndAcceptSemanticDelivery(ctx, stale, stale.Revision, key); err != nil || applied {
						t.Fatalf("stale launch receipt accepted: %v %v", applied, err)
					}
				}
				if applied, err := st.UpdateSessionFromActivitySignalAndAcceptSemanticDelivery(ctx, rec, rec.Revision, key); err != nil || !applied {
					t.Fatalf("receipt: %v %v", applied, err)
				}
			}}
			manager := New(Deps{Store: &outgoingPrewriteFailureStore{Store: st, failure: failure, relaunch: errors.Is(failure, ErrOperationInProgress)}, Messenger: messenger})
			for _, key := range []string{"first", "second"} {
				if err := manager.send(ctx, recipient.ID, key+" instruction", key, ports.MessageDeliveryOptions{SenderSessionID: string(sender.ID)}); err != nil {
					t.Fatal(err)
				}
			}
			if changed, err := st.AdvanceSessionInterfaceTransition(ctx, tr.ID, tr.Phase, domain.SessionInterfaceTransitionFailed, "native", "", "", now); err != nil || !changed {
				t.Fatalf("settle: %v %v", changed, err)
			}
			if err := manager.deliverTransitionMessages(ctx, tr); !errors.Is(err, failure) {
				t.Fatalf("first drain: %v", err)
			}
			if len(messenger.msgs) != 0 {
				t.Fatal("preparation failure reached native I/O")
			}
			assertStates := func(states ...string) []domain.ConversationActivity {
				t.Helper()
				snapshot, err := st.LoadConversationSnapshot(ctx, conversation.ID)
				if err != nil || len(snapshot.Activities) != len(states) {
					t.Fatalf("activities=%+v err=%v", snapshot.Activities, err)
				}
				for i, a := range snapshot.Activities {
					var d domain.OutgoingMessageDetail
					if err := json.Unmarshal(a.Detail, &d); err != nil {
						t.Fatal(err)
					}
					if errors.Is(failure, ErrOperationInProgress) && d.State != "pending" {
						wantLaunch := "launch"
						if d.State == "sent" {
							wantLaunch = "launch-2"
						}
						if d.RuntimeLaunchID != wantLaunch {
							t.Fatalf("reservation launch=%q want=%q", d.RuntimeLaunchID, wantLaunch)
						}
					}
					if d.State != states[i] || d.MessageMetadata.Sender.SessionID != sender.ID || d.MessageMetadata.Recipient.SessionID != recipient.ID {
						t.Fatalf("activity=%+v", d)
					}
				}
				return snapshot.Activities
			}
			before := assertStates("failed", "pending")
			if err := manager.deliverTransitionMessages(ctx, tr); err != nil {
				t.Fatalf("retry after transient failure: %v", err)
			}
			after := assertStates("sent", "sent")
			if before[0].ID != after[0].ID || before[1].ID != after[1].ID || len(messenger.msgs) != 2 {
				t.Fatalf("retry changed identity or writes: before=%+v after=%+v writes=%d", before, after, len(messenger.msgs))
			}
			pending, err := st.ListPendingSessionInterfaceTransitionMessages(ctx, tr.ID)
			if err != nil || len(pending) != 0 {
				t.Fatalf("later messages blocked: %+v %v", pending, err)
			}
		})
	}
}
