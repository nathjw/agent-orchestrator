package workqueue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type followupDelivery struct {
	store        *sqlite.Store
	conversation string
	calls        int
	human        bool
}

func (d *followupDelivery) Submit(ctx context.Context, target domain.SessionID, text, key string, _ domain.SessionID, metadata *domain.MessageMetadata) error {
	d.calls++
	now := time.Now()
	origin := domain.MessageOriginAutomation
	if d.human {
		origin = domain.MessageOriginHuman
	}
	id := fmt.Sprintf("followup-turn-%d", d.calls)
	if _, err := d.store.AppendUserMessage(ctx, d.conversation, target, "followup-generation", domain.ConversationMessage{ID: id + "-user", Text: text, ClientMessageID: key, Origin: origin}, id, now); err != nil {
		return err
	}
	if err := d.store.BindTurnToProvider(ctx, id, id+"-provider", now); err != nil {
		return err
	}
	return d.store.AppendAssistantDelta(ctx, d.conversation, id+"-reply", id+"-provider", "retained follow-up output", id+"-assistant", now)
}
func (*followupDelivery) Steer(context.Context, domain.SessionID, string, string, domain.SessionID, bool, *domain.MessageMetadata) (string, error) {
	return "", errors.New("unexpected steer")
}

type followupSessions struct {
	store        *sqlite.Store
	caller, lead domain.SessionID
	stops        int
	resumed      []domain.SessionID
}

func (s *followupSessions) SpawnOrchestrator(context.Context, domain.ProjectID, bool, domain.SessionMode, domain.PermissionMode) (domain.Session, error) {
	return domain.Session{SessionRecord: domain.SessionRecord{ID: s.caller}, StatusReadiness: "ready"}, nil
}
func (s *followupSessions) Get(ctx context.Context, id domain.SessionID) (domain.Session, error) {
	r, _, err := s.store.GetSession(ctx, id)
	return domain.Session{SessionRecord: r, StatusReadiness: "ready"}, err
}
func (s *followupSessions) StopAgents(ctx context.Context, in sessionsvc.StopAgentsRequest) (sessionsvc.StopAgentsResult, error) {
	if in.Scope != "task" || in.SessionID != s.lead {
		return sessionsvc.StopAgentsResult{}, errors.New("stopped unrelated task")
	}
	s.stops++
	rows, err := s.store.ListSessions(ctx, "p")
	if err != nil {
		return sessionsvc.StopAgentsResult{}, err
	}
	for _, rec := range rows {
		if rec.ID != s.lead && rec.TaskParentID != s.lead || rec.TaskAgentArchived || rec.TaskAgentLocked || rec.IsTerminated {
			continue
		}
		if domain.NormalizeSessionMode(rec.Mode) == domain.SessionModeChat {
			c, err := s.store.ConversationForSession(ctx, rec.ID)
			if err != nil {
				return sessionsvc.StopAgentsResult{}, err
			}
			if _, err := s.store.CleanupOwnedControllerWork(ctx, rec.ID, c.ID, rec.Metadata.ControllerGeneration, true, time.Now()); err != nil {
				return sessionsvc.StopAgentsResult{}, err
			}
		}
		rec, _, err = s.store.GetSession(ctx, rec.ID)
		if err != nil {
			return sessionsvc.StopAgentsResult{}, err
		}
		rec.Activity.State = domain.ActivityExited
		if err := s.store.UpdateSession(ctx, rec); err != nil {
			return sessionsvc.StopAgentsResult{}, err
		}
	}
	return sessionsvc.StopAgentsResult{}, nil
}
func (s *followupSessions) ResumeAgent(ctx context.Context, id domain.SessionID) (sessionsvc.ResumeAgentOutcome, error) {
	s.resumed = append(s.resumed, id)
	rec, _, err := s.store.GetSession(ctx, id)
	if err != nil {
		return sessionsvc.ResumeAgentOutcome{}, err
	}
	rec.Activity.State = domain.ActivityIdle
	if err := s.store.UpdateSession(ctx, rec); err != nil {
		return sessionsvc.ResumeAgentOutcome{}, err
	}
	return sessionsvc.ResumeAgentOutcome{Session: domain.Session{SessionRecord: rec}}, nil
}

type followupRuntime struct {
	*fakeRuntime
	real SessionRuntime
}

func (r *followupRuntime) Capture(ctx context.Context, i domain.WorkQueueItem, g int64) error {
	return r.real.Capture(ctx, i, g)
}
func (r *followupRuntime) Stop(ctx context.Context, i domain.WorkQueueItem, g int64) error {
	return r.real.Stop(ctx, i, g)
}
func (r *followupRuntime) Resume(ctx context.Context, i domain.WorkQueueItem, g int64) error {
	return r.real.Resume(ctx, i, g)
}
func (r *followupRuntime) Cancel(ctx context.Context, id string) error { return r.real.Cancel(ctx, id) }
func (r *followupRuntime) Starting(ctx context.Context, item domain.WorkQueueItem) (bool, error) {
	return r.real.Starting(ctx, item)
}

func TestDeliveredCompletedFollowupStopsResumesAndCancelsWithoutLane(t *testing.T) {
	for _, test := range []struct {
		name                     string
		occupied, cancel, direct bool
	}{{"before PR", false, false, false}, {"occupied lane", true, false, false}, {"cancel before PR", false, true, false}, {"cancel occupied lane", true, true, false}, {"direct human", false, false, true}, {"Stop before shutdown", false, false, true}} {
		t.Run(test.name, func(t *testing.T) {
			s, st, base, initial := followupFixture(t)
			i := initial
			var next domain.WorkQueueItem
			if test.occupied {
				next = add(t, s, "occupied", view(t, s).Lanes[0].ID)
				sweep(t, s, 3)
			}
			conv, err := st.CreateConversation(t.Context(), "followup-conversation", domain.ConversationScopeSession, "p", i.LeadSessionID, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := st.ClaimChatControllerGeneration(t.Context(), i.LeadSessionID, "followup-generation"); err != nil {
				t.Fatal(err)
			}
			child, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", TaskParentID: i.LeadSessionID, Kind: domain.KindWorker, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityActive}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			stoppedChild, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", TaskParentID: i.LeadSessionID, Kind: domain.KindWorker, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			sessions := &followupSessions{store: st, caller: i.OrchestratorID, lead: i.LeadSessionID}
			delivery := &followupDelivery{store: st, conversation: conv.ID}
			c := coordination.New(coordination.Deps{Store: st, Messenger: delivery, HoldWork: s.HoldWork})
			runtime := SessionRuntime{Store: st, Sessions: sessions, Coordination: c}
			s.d.Runtime = &followupRuntime{fakeRuntime: base, real: runtime}
			var w domain.CoordinationWork
			if test.direct {
				delivery.human = true
				err = delivery.Submit(t.Context(), i.LeadSessionID, "human follow-up", "direct-human", "", nil)
			} else {
				w, err = runtime.Message(t.Context(), i, "delivered", "Implement follow-up", "queue")
			}
			if err != nil {
				t.Fatal(err)
			}
			turn, err := st.TurnByID(t.Context(), "followup-turn-1")
			if err != nil || turn.State != domain.TurnStateRunning || delivery.calls != 1 {
				t.Fatal("delivery did not start", w, turn, err)
			}
			if test.occupied {
				followupPR(t, st, i, 2)
				base.ready[i.ID], base.merged[i.ID] = false, false
			}
			sweep(t, s, 1)
			if read(t, s, i.ID).State != "completed" {
				t.Fatal("execution stole a lane before admission")
			}
			if !test.cancel && test.name != "Stop before shutdown" {
				if err := s.PrepareShutdown(t.Context()); err != nil {
					t.Fatal(err)
				}
				saved, found, err := st.GetWorkQueuePause(t.Context(), i.ID)
				if err != nil || !found || saved.Stopped || len(saved.Active) != 2 {
					t.Fatal("shutdown lost completed follow-up ownership", saved, err)
				}
				s = New(s.d)
				if err := s.Recover(t.Context()); err != nil {
					t.Fatal(err)
				}
				sweep(t, s, 1)
				if delivery.calls != 1 || sessions.stops != 0 || len(sessions.resumed) != 0 {
					t.Fatal("live recovery replayed or stopped follow-up")
				}
			}
			if test.cancel {
				err = s.Cancel(t.Context(), "p", i.ID, i.Revision)
			} else {
				_, err = s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false)
			}
			if err != nil {
				t.Fatal(err)
			}
			if test.name == "Stop before shutdown" {
				if err := s.PrepareShutdown(t.Context()); err != nil {
					t.Fatal(err)
				}
				pause, found, err := st.GetWorkQueuePause(t.Context(), i.ID)
				if err != nil || !found || len(pause.Active) != 2 {
					t.Fatal("stopped shutdown lost follow-up owners", pause, err)
				}
				s = New(s.d)
				if err := s.Recover(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			sweep(t, s, 2)
			got := read(t, s, i.ID)
			if got.State != "completed" || got.Outcome != initial.Outcome || !got.CompletedAt.Equal(*initial.CompletedAt) {
				t.Fatal("completed history rewritten", got)
			}
			if sessions.stops != 1 {
				t.Fatal("delivered follow-up escaped Stop", sessions.stops)
			}
			turn, err = st.TurnByID(t.Context(), turn.ID)
			if err != nil || turn.State != domain.TurnStateInterrupted {
				t.Fatal("follow-up kept running", turn, err)
			}
			for _, id := range []domain.SessionID{i.LeadSessionID, child.ID} {
				rec, _, _ := st.GetSession(t.Context(), id)
				if rec.Activity.State != domain.ActivityExited || !rec.ExecutionBlocked() {
					t.Fatal("owned agent not stopped/fenced", rec)
				}
				if blocked, err := st.TaskAgentInputBlocked(t.Context(), id); err != nil || !blocked {
					t.Fatal("new input bypassed Stop", id, err)
				}
			}
			if !test.direct {
				if err := c.Process(t.Context(), w.ID); err != nil {
					t.Fatal(err)
				}
			}
			if delivery.calls != 1 {
				t.Fatal("Stop allowed further publication/input")
			}
			if test.occupied && read(t, s, next.ID).State != "in_progress" {
				t.Fatal("follow-up stole occupied lane")
			}
			// A restart must retain confirmed shutdown, rather than stopping again or
			// losing who was active before the Stop.
			s = New(s.d)
			if err := s.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 3)
			if sessions.stops != 1 {
				t.Fatal("repeated Stop churned captured owners")
			}
			if test.cancel {
				if !got.CancelRequested {
					t.Fatal("follow-up cancellation missing")
				}
				start(t, s)
				sweep(t, s, 2)
				if len(sessions.resumed) != 0 {
					t.Fatal("cancelled follow-up resumed")
				}
				followupPR(t, st, i, 3)
				q := view(t, s).Queue
				if reopened, err := st.ReopenWorkQueueItemForPR(t.Context(), got, q.Generation, time.Now()); err != nil || reopened {
					t.Fatal("cancelled follow-up reopened", err)
				}
				return
			}
			pause, found, err := st.GetWorkQueuePause(t.Context(), i.ID)
			if err != nil || !found || !pause.Stopped || len(pause.Active) != 2 {
				t.Fatal("pause ownership not durable", pause, err)
			}
			start(t, s)
			childWork, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: "child-followup", RequestHash: "child-hash", CallerSessionID: i.LeadSessionID, TargetSessionID: child.ID, Operation: "send", PayloadJSON: "{}", CreatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			if held, err := s.HoldWork(t.Context(), childWork); err != nil || !held {
				t.Fatal("task-agent input bypassed ownership restoration", err)
			}
			if !test.direct {
				if err := c.Process(t.Context(), w.ID); err != nil {
					t.Fatal(err)
				}
				if err := st.FinishCoordinationWork(t.Context(), w.ID, "interrupted", "", "", time.Now()); err != nil {
					t.Fatal(err)
				}
				held, _, err := st.GetCoordinationWork(t.Context(), w.ID)
				if err != nil || held.Phase != "running" {
					t.Fatal("Start settled receipt before ownership restoration", held, err)
				}
			}
			sweep(t, s, 2)
			if len(sessions.resumed) != 2 {
				t.Fatal("captured agents not restored", sessions.resumed)
			}
			for _, id := range sessions.resumed {
				if id == stoppedChild.ID {
					t.Fatal("explicitly stopped child revived")
				}
			}
			if !test.direct {
				if _, linked, err := st.WorkQueueContinuation(t.Context(), w.ID); err != nil || !linked {
					t.Fatal("follow-up continuation lost", err)
				}
			} else {
				requests, err := st.ListWorkQueueOwnedRequests(t.Context(), i.ID)
				if err != nil {
					t.Fatal(err)
				}
				inputs := 0
				for _, w := range requests {
					if w.TargetSessionID == i.LeadSessionID && strings.HasPrefix(w.ID, "queue-resume-") {
						inputs++
					}
				}
				if inputs != 1 {
					t.Fatal("human follow-up was lost or replayed", inputs)
				}
			}
			if _, found, err := st.GetWorkQueuePause(t.Context(), i.ID); err != nil || found {
				t.Fatal("pause not consumed", err)
			}
			if test.occupied && read(t, s, i.ID).State != "completed" {
				t.Fatal("resume stole occupied lane")
			}
		})
	}
}

func TestLaterPRCycleKeepsFailedOriginalReceiptWithoutBlockingOrReplay(t *testing.T) {
	for _, outcome := range []string{"failed", "interrupted"} {
		t.Run(outcome, func(t *testing.T) {
			s, st, rt, original := followupFixtureRoot(t, outcome)
			if original.ResumeGeneration != 0 || original.PRCycle != 0 {
				t.Fatal("fixture did not preserve failed-root case", original)
			}
			rt.ready[original.ID], rt.merged[original.ID] = false, false
			pr := followupPR(t, st, original, 2)
			sweep(t, s, 3)
			i := read(t, s, original.ID)
			if i.State != "in_progress" || i.Phase != "running" || i.PRCycle != 1 || i.Error != "" {
				t.Fatal("old failure blocked next PR", i)
			}
			if err := st.SaveWorkQueuePause(t.Context(), i.ID, view(t, s).Queue.Generation, domain.WorkQueuePause{CapturedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			runtime := SessionRuntime{Store: st, Sessions: &followupSessions{store: st, caller: i.OrchestratorID, lead: i.LeadSessionID}, Coordination: coordination.New(coordination.Deps{Store: st})}
			if err := runtime.Resume(t.Context(), i, view(t, s).Queue.Generation); err != nil {
				t.Fatal(err)
			}
			requests, err := st.ListWorkQueueOwnedRequests(t.Context(), i.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range requests {
				if strings.HasPrefix(w.ID, "queue-retry-") {
					t.Fatal("original task replayed", w)
				}
			}
			receipt, found, err := st.GetCoordinationWork(t.Context(), domain.WorkQueueLeadRequestID(i.ID))
			if err != nil || !found || receipt.Outcome != outcome || receipt.ErrorMessage != "original receipt" {
				t.Fatal("historical failure rewritten", receipt, err)
			}
			rt.ready[i.ID], rt.merged[i.ID] = true, true
			if err := st.MarkPRMerged(t.Context(), pr.URL, pr.HeadSHA, "next-merge", time.Now()); err != nil {
				t.Fatal(err)
			}
			seedCycle(t, st, read(t, s, i.ID))
			sweep(t, s, 2)
			followupPR(t, st, read(t, s, i.ID), 3)
			rt.ready[i.ID], rt.merged[i.ID] = false, false
			sweep(t, s, 3)
			if next := read(t, s, i.ID); next.PRCycle != 2 || next.Phase != "running" {
				t.Fatal("later cycle inherited root failure", next)
			}
		})
	}
}
