package workqueue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/notify"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	notificationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/notification"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type ownedInputTurn struct{ conversation, provider string }

type ownedInputDriver struct {
	store           *sqlite.Store
	spawns, submits int
	turns           map[string]ownedInputTurn
}

func (d *ownedInputDriver) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	d.spawns++
	if cfg.Prompt != "" {
		return domain.Session{}, 0, 0, errors.New("prompt escaped coordination delivery")
	}
	now := time.Now().UTC()
	rec, err := d.store.CreateSession(ctx, domain.SessionRecord{ProjectID: cfg.ProjectID, Kind: domain.KindWorker,
		Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, ClientRequestID: cfg.ClientRequestID,
		ClientRequestHash: cfg.ClientRequestHash, ClientRequestCommitted: true,
		Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		return domain.Session{}, 0, 0, err
	}
	if _, err := d.store.CreateConversation(ctx, "conversation-"+string(rec.ID), domain.ConversationScopeSession, cfg.ProjectID, rec.ID, now); err != nil {
		return domain.Session{}, 0, 0, err
	}
	if err := d.store.ClaimChatControllerGeneration(ctx, rec.ID, "owned-input-generation"); err != nil {
		return domain.Session{}, 0, 0, err
	}
	return domain.Session{SessionRecord: rec, StatusReadiness: "ready"}, 0, 0, nil
}

func (d *ownedInputDriver) Submit(ctx context.Context, target domain.SessionID, text, key string, _ domain.SessionID, metadata *domain.MessageMetadata) error {
	d.submits++
	if _, exists := d.turns[key]; exists {
		return nil
	}
	conversation, err := d.store.ConversationForSession(ctx, target)
	if err != nil {
		return err
	}
	turn := fmt.Sprintf("owned-input-turn-%d", d.submits)
	now := time.Now().UTC()
	if _, err := d.store.AppendUserMessage(ctx, conversation.ID, target, "owned-input-generation", domain.ConversationMessage{
		ID: "message-" + turn, Text: text, ClientMessageID: key, Origin: domain.MessageOriginAutomation, MessageMetadata: metadata,
	}, turn, now); err != nil {
		return err
	}
	if err := d.store.BindTurnToProvider(ctx, turn, turn, now); err != nil {
		return err
	}
	d.turns[key] = ownedInputTurn{conversation.ID, turn}
	return nil
}

func (*ownedInputDriver) Steer(context.Context, domain.SessionID, string, string, domain.SessionID, bool, *domain.MessageMetadata) (string, error) {
	return "", errors.New("unexpected owned-input steer")
}

type ownedInputSessions struct {
	queueSessions
	store        *sqlite.Store
	orchestrator domain.SessionID
}

func (s ownedInputSessions) Get(ctx context.Context, id domain.SessionID) (domain.Session, error) {
	rec, found, err := s.store.GetSession(ctx, id)
	if err != nil {
		return domain.Session{}, err
	}
	if !found {
		return domain.Session{}, fmt.Errorf("owned session missing: %s", id)
	}
	return domain.Session{SessionRecord: rec, StatusReadiness: "ready"}, nil
}

func (s ownedInputSessions) SpawnOrchestrator(ctx context.Context, _ domain.ProjectID, _ bool, _ domain.SessionMode, _ domain.PermissionMode) (domain.Session, error) {
	return s.Get(ctx, s.orchestrator)
}

func ownedInputFixture(t *testing.T) (*Service, *sqlite.Store, *SessionRuntime, *coordination.Service, *ownedInputDriver, domain.WorkQueueItem, domain.CoordinationWork) {
	t.Helper()
	return ownedInputFixtureWithSettings(t, settingsFixture())
}

func ownedInputFixtureWithSettings(t *testing.T, settings domain.WorkQueueSettings) (*Service, *sqlite.Store, *SessionRuntime, *coordination.Service, *ownedInputDriver, domain.WorkQueueItem, domain.CoordinationWork) {
	t.Helper()
	return ownedInputFixtureAt(t, t.TempDir(), settings)
}

func ownedInputFixtureAt(t *testing.T, dir string, settings domain.WorkQueueSettings, files ...AttachmentInput) (*Service, *sqlite.Store, *SessionRuntime, *coordination.Service, *ownedInputDriver, domain.WorkQueueItem, domain.CoordinationWork) {
	t.Helper()
	s, st, _ := fixtureAt(t, dir)
	s.d.Notifications = notify.New(notify.Deps{Store: st})
	input := ItemInput{Title: "Test work", ClientRequestID: "owned-input", LaneID: view(t, s).Lanes[0].ID, Prompt: "Implement owned-input", Settings: &settings}
	if len(files) > 0 {
		s.d.Attachments = attachmentstore.New(dir)
		input.Attachments = &files
	}
	i, err := s.Create(t.Context(), "p", input)
	if err != nil {
		t.Fatal(err)
	}
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	now := time.Now().UTC()
	orchestrator, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindOrchestrator,
		Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	i.OrchestratorID = orchestrator.ID
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	driver := &ownedInputDriver{store: st, turns: map[string]ownedInputTurn{}}
	coordinator := coordination.New(coordination.Deps{Store: st, Spawner: driver, Messenger: driver, HoldWork: s.HoldWork})
	rt := &SessionRuntime{Store: st, Coordination: coordinator, Sessions: ownedInputSessions{store: st, orchestrator: orchestrator.ID}}
	// This fixture isolates workflow attention/input delivery. Consume the
	// independent start notice through its existing fake runtime first.
	if err := s.reconcileStateNotice(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	s.d.Runtime = rt
	// Model a crash/race before Service.Launch records the returned target.
	root, err := rt.Launch(t.Context(), read(t, s, i.ID))
	if err == nil && root.Phase == "pending" {
		err = coordinator.AssignBound(t.Context(), root.ID, orchestrator.ID, root.TargetSessionID)
		if err == nil {
			root, err = coordinator.Get(t.Context(), root.ID)
		}
	}
	if err != nil || root.Phase != "running" || root.TargetSessionID == "" || read(t, s, i.ID).LeadSessionID != "" {
		t.Fatal("could not prepare asynchronous startup before queue bookkeeping", root, err)
	}
	return s, st, rt, coordinator, driver, read(t, s, i.ID), root
}

func finishOwnedInput(t *testing.T, co *coordination.Service, d *ownedInputDriver, w domain.CoordinationWork, outcome domain.TurnState) {
	t.Helper()
	turn, found := d.turns[domain.CoordinationWorkDeliveryID(w.ID)]
	if !found {
		t.Fatal("input was not durably accepted", w)
	}
	if err := d.store.SettleTurn(t.Context(), turn.conversation, turn.provider, outcome, "provider stopped unexpectedly", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := co.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestFailedStartupRetainsLeadBeforeQueueReconciliation(t *testing.T) {
	s, st, _, co, d, i, root := ownedInputFixture(t)
	finishOwnedInput(t, co, d, root, domain.TurnStateFailed)
	// The finished callback is processed before any queue sweep can discover lead.
	if err := co.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	blocked := read(t, s, i.ID)
	if blocked.Phase != "blocked" || !strings.HasPrefix(blocked.Error, manualInterventionPrefix) || blocked.LeadSessionID != root.TargetSessionID {
		t.Fatal("startup fence discarded the root target lead", blocked, root)
	}
	sweep(t, s, 3)
	if err := s.Retry(t.Context(), "p", i.ID, blocked.Revision); err != nil {
		t.Fatal("human Retry required replacing an available lead", err)
	}
	sweep(t, s, 1)
	if current := read(t, s, i.ID); current.LeadSessionID != root.TargetSessionID || current.ResumeGeneration == 0 || d.spawns != 1 || d.submits != 1 {
		t.Fatal("human Retry replaced or replayed the retained startup", current, d.spawns, d.submits)
	}
	if saved, _, err := st.GetCoordinationWork(t.Context(), root.ID); err != nil || saved.WakeState != "unavailable" || !strings.Contains(saved.WakeError, "manual intervention") {
		t.Fatal("failed startup callback was not retired", saved, err)
	}
}

func TestFailedCallbackFreeRetryAndResumeRequireHuman(t *testing.T) {
	for _, input := range []string{"retry", "resume"} {
		for _, outcome := range []domain.TurnState{domain.TurnStateFailed, domain.TurnStateRecovered} {
			t.Run(input+"/"+string(outcome), func(t *testing.T) {
				s, st, _, co, d, i, root := ownedInputFixture(t)
				// This path starts with the lead already recorded, independently
				// of the startup-race regression above.
				i.LeadSessionID, i.Phase = root.TargetSessionID, "running"
				if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
					t.Fatal(err)
				}
				if input == "retry" {
					finishOwnedInput(t, co, d, root, domain.TurnStateFailed)
					if err := co.RunOnce(t.Context()); err != nil {
						t.Fatal(err)
					}
					page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
					if err != nil || len(page.Notifications) != 1 {
						t.Fatal("initial root failure was not fenced", page, err)
					}
					if _, _, err := st.DeleteNotification(t.Context(), page.Notifications[0].ID); err != nil {
						t.Fatal(err)
					}
					i = read(t, s, i.ID)
					if err := s.Retry(t.Context(), "p", i.ID, i.Revision); err != nil {
						t.Fatal(err)
					}
				} else {
					finishOwnedInput(t, co, d, root, domain.TurnStateCompleted)
					if err := st.SetCoordinationWakeState(t.Context(), root.ID, "accepted", "", time.Now()); err != nil {
						t.Fatal(err)
					}
					if err := d.Submit(t.Context(), i.LeadSessionID, "paused follow-up", "paused-owned-input", i.LeadSessionID, nil); err != nil {
						t.Fatal(err)
					}
					pausedTurn := d.turns["paused-owned-input"]
					if err := st.SettleTurn(t.Context(), pausedTurn.conversation, pausedTurn.provider, domain.TurnStateInterrupted, "", time.Now()); err != nil {
						t.Fatal(err)
					}
					i = read(t, s, i.ID)
					i.Phase = "paused"
					if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
						t.Fatal(err)
					}
					if err := st.SaveWorkQueuePause(t.Context(), i.ID, view(t, s).Queue.Generation, domain.WorkQueuePause{
						Agents: []domain.SessionID{i.LeadSessionID}, Active: []domain.SessionID{i.LeadSessionID}, CapturedAt: time.Now().UTC(),
					}); err != nil {
						t.Fatal(err)
					}
				}
				sweep(t, s, 1) // Real SessionRuntime.Resume creates the saved input.
				current := read(t, s, i.ID)
				if current.ResumeGeneration == 0 || current.LeadSessionID != root.TargetSessionID {
					t.Fatal("did not resume the same lead", current)
				}
				rows, err := st.ListOutstandingCoordinationWork(t.Context(), 100)
				if err != nil || len(rows) != 1 || !strings.HasPrefix(rows[0].ID, "queue-"+input+"-") {
					t.Fatal("real Resume did not create the expected callback-free input", rows, err)
				}
				w := rows[0]
				if err := co.Process(t.Context(), w.ID); err != nil {
					t.Fatal(err)
				}
				finishOwnedInput(t, co, d, w, outcome)
				if rows, err := st.ListOutstandingCoordinationWork(t.Context(), 100); err != nil || len(rows) != 0 {
					t.Fatal("finished callback-free input remained outstanding", rows, err)
				}
				submits := d.submits
				sweep(t, s, 1)
				blocked := read(t, s, i.ID)
				if blocked.Phase != "blocked" || !strings.HasPrefix(blocked.Error, manualInterventionPrefix) || blocked.LeadSessionID != root.TargetSessionID {
					t.Fatal("failed retry/resume escaped the new manual fence", blocked)
				}
				if input == "resume" {
					// Resume now recovers the previously unsaved startup acceptance.
					// Settle its independent FYI before checking failed-input quietness.
					notice, found, err := st.GetCoordinationWork(t.Context(), "queue-started-"+i.ID)
					if err != nil || !found || notice.TargetSessionID != i.OrchestratorID || notice.MessageMetadata == nil || notice.MessageMetadata.Intent != domain.MessageIntentProgress || notice.WakeState != "unavailable" {
						t.Fatal("resumed startup did not produce its independent FYI", notice, err)
					}
					if err := st.FinishCoordinationWork(t.Context(), notice.ID, "completed", "", "", time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				seq, err := st.LatestSeq(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				sweep(t, s, 6)
				if err := co.RunOnce(t.Context()); err != nil {
					t.Fatal(err)
				}
				if after, err := st.LatestSeq(t.Context()); err != nil || after != seq || read(t, s, i.ID).Revision != blocked.Revision || d.submits != submits || d.spawns != 1 {
					t.Fatal("retired input churned or replayed work", seq, after, err, d.submits)
				}
				page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
				if err != nil || len(page.Notifications) != 1 || page.Notifications[0].Type != domain.NotificationWorkQueueFailed {
					t.Fatal("new failure notice missing or duplicated", page, err)
				}
				if outcome == domain.TurnStateRecovered {
					if err := s.Retry(t.Context(), "p", i.ID, blocked.Revision); err == nil || read(t, s, i.ID).Revision != blocked.Revision {
						t.Fatal("uncertain input could be replayed through Retry", err)
					}
				} else {
					if err := s.Retry(t.Context(), "p", i.ID, blocked.Revision); err != nil {
						t.Fatal(err)
					}
					sweep(t, s, 1)
					if current := read(t, s, i.ID); strings.HasPrefix(current.Error, manualInterventionPrefix) || current.LeadSessionID != root.TargetSessionID || d.spawns != 1 {
						t.Fatal("human Retry reprocessed the retired failure", current)
					}
				}
			})
		}
	}
}
