package workqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type stateNoticeRuntime struct {
	*fakeRuntime
	notice      SessionRuntime
	failPublish bool
}

func (r *stateNoticeRuntime) NotifyQueueState(ctx context.Context, n domain.WorkQueueStateNotice) error {
	// Exercise the crash window after outbox reservation but before publication.
	if err := r.notice.NotifyQueueState(ctx, n); err != nil {
		return err
	}
	if r.failPublish {
		return errors.New("publication interrupted")
	}
	return nil
}

type stateNoticeDelivery struct {
	coordination.Store
	conversation     string
	messages         []string
	entered, release chan struct{}
}

func (d *stateNoticeDelivery) UpsertActivity(ctx context.Context, conversation, turn string, a domain.ConversationActivity, now time.Time) error {
	if d.entered != nil {
		close(d.entered)
		<-d.release
		d.entered = nil
	}
	var detail struct {
		Text            string
		Event           string
		MessageMetadata *domain.MessageMetadata
	}
	if conversation != d.conversation || turn != "" || json.Unmarshal(a.Detail, &detail) != nil ||
		detail.Event != "agent.progress" || detail.MessageMetadata == nil || detail.MessageMetadata.SourceKind != domain.MessageSourceQueue {
		return errors.New("missing passive queue notice")
	}
	d.messages = append(d.messages, detail.Text)
	return d.Store.UpsertActivity(ctx, conversation, turn, a, now)
}

func stateNoticeFixture(t *testing.T) (*Service, *sqlite.Store, *stateNoticeRuntime, *coordination.Service, *stateNoticeDelivery, domain.SessionID) {
	t.Helper()
	s, st, fake := fixture(t)
	now := time.Now().UTC()
	orch, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindOrchestrator, Mode: domain.SessionModeChat, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateConversation(t.Context(), "state-conversation", domain.ConversationScopeSession, "p", orch.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimChatControllerGeneration(t.Context(), orch.ID, "state-generation"); err != nil {
		t.Fatal(err)
	}
	delivery := &stateNoticeDelivery{Store: st, conversation: conv.ID}
	c := coordination.New(coordination.Deps{Store: delivery, HoldWork: s.HoldWork, QueueNoticeGate: s.QueueNoticeGate})
	r := &stateNoticeRuntime{fakeRuntime: fake, notice: SessionRuntime{Store: st, Coordination: c}}
	s.d.Runtime = r
	return s, st, r, c, delivery, orch.ID
}
func currentStateNotice(t *testing.T, st *sqlite.Store) domain.WorkQueueStateNotice {
	t.Helper()
	n, found, err := st.GetWorkQueueStateNotice(t.Context(), "p")
	if err != nil || !found {
		t.Fatal(n, found, err)
	}
	return n
}
func stopQueue(t *testing.T, s *Service) {
	t.Helper()
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
}
func stateNoticeTask(t *testing.T, s *Service, st *sqlite.Store, r *stateNoticeRuntime, orch domain.SessionID) domain.WorkQueueItem {
	t.Helper()
	item := add(t, s, "state-task", view(t, s).Lanes[0].ID)
	claimed, found, err := st.ClaimWorkQueueItem(t.Context(), "p", "state-attempt", "state-dispatch", time.Now())
	if err != nil || !found || claimed.ID != item.ID {
		t.Fatal(claimed, found, err)
	}
	now := time.Now().UTC()
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, DisplayName: "Notice task", Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, Mode: domain.SessionModeChat, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle}, ClientRequestID: domain.CoordinationWorkDeliveryID(domain.WorkQueueLeadRequestID(item.ID)), ClientRequestCommitted: true, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CommitClientRequestSession(t.Context(), lead.ID); err != nil {
		t.Fatal(err)
	}
	lead, _, err = st.GetSession(t.Context(), lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindTaskAgent, TaskParentID: lead.ID, DisplayName: "Cross check", Mode: domain.SessionModeChat, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	claimed.LeadSessionID, claimed.OrchestratorID, claimed.Phase = lead.ID, orch, "running"
	if err := st.UpdateWorkQueueItem(t.Context(), claimed); err != nil {
		t.Fatal(err)
	}
	r.leads[item.ID] = lead
	return read(t, s, item.ID)
}

func TestQueueStateNoticesDeliverWhileOrdinaryWorkHeld(t *testing.T) {
	s, st, r, c, delivery, orch := stateNoticeFixture(t)
	start(t, s)
	sweep(t, s, 1)
	started := currentStateNotice(t, st)
	if err := c.Process(t.Context(), started.RequestID); err != nil {
		t.Fatal(err)
	}
	item := stateNoticeTask(t, s, st, r, orch)
	attention := SessionRuntime{Store: st, Coordination: c}
	if err := attention.NotifyAttention(t.Context(), item, Progress{Boundary: "ended", Reason: missingPRAttention}); !errors.Is(err, errRecoveryPending) {
		t.Fatal(err)
	}
	root := domain.CoordinationWork{ID: domain.WorkQueueLeadRequestID(item.ID), RequestHash: "root", CallerSessionID: orch, TargetSessionID: item.LeadSessionID, Operation: "spawn", PayloadJSON: "{}", WakeState: "pending", CreatedAt: time.Now()}
	if _, _, err := st.ReserveCoordinationWork(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCoordinationWork(t.Context(), root.ID, "interrupted", "", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	stopQueue(t, s)
	sweep(t, s, 1)
	stopped := currentStateNotice(t, st)
	for _, want := range []string{"Work queue stopped for p", item.ID, string(item.LeadSessionID), "Cross check", "no queue work will or should continue", "Do not message, restart or resume"} {
		if !strings.Contains(stopped.Message, want) {
			t.Errorf("missing %q in %s", want, stopped.Message)
		}
	}
	if len(stopped.Message) > 3000 || stopped.Stage != noticeSettled {
		t.Fatal(stopped)
	}
	for _, id := range []string{root.ID, "queue-attention-" + item.ID + "-ended"} {
		work, _, err := st.GetCoordinationWork(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if held, err := s.HoldWork(t.Context(), work); err != nil || !held {
			t.Fatal("ordinary work not held", id, held, err)
		}
		if err := c.Process(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Process(t.Context(), stopped.RequestID); err != nil {
		t.Fatal(err)
	}
	if len(delivery.messages) != 2 {
		t.Fatal("stop notice held or ordinary work delivered", delivery.messages)
	}
	stopQueue(t, s)
	sweep(t, s, 2)
	if currentStateNotice(t, st).RequestID != stopped.RequestID {
		t.Fatal("repeat stop duplicated notice")
	}
	start(t, s)
	// This message confirms scheduling intent, never successful restoration.
	if err := s.reconcileStateNotice(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	resumed := currentStateNotice(t, st)
	if err := c.Process(t.Context(), resumed.RequestID); err != nil {
		t.Fatal(err)
	}
	if len(delivery.messages) != 3 || !strings.Contains(resumed.Message, "can continue automatically under the existing queue controls") || !strings.Contains(resumed.Message, "Locks and lane pauses still apply") {
		t.Fatal(delivery.messages)
	}
	snapshot, err := st.LoadConversationSnapshot(t.Context(), delivery.conversation)
	if err != nil || len(snapshot.Messages) != 0 || len(snapshot.Turns) != 0 {
		t.Fatal("queue state changes created agent input", snapshot, err)
	}
}

func TestQueueStateNoticeSupersessionAndRecovery(t *testing.T) {
	s, st, r, _, delivery, _ := stateNoticeFixture(t)
	start(t, s)
	r.failPublish = true
	if err := s.reconcileStateNotice(t.Context(), "p"); err == nil {
		t.Fatal("missing simulated crash")
	}
	first := currentStateNotice(t, st)
	// Rebuild the service as recovery would, retaining only durable state.
	s = New(s.d)
	c := coordination.New(coordination.Deps{Store: delivery, HoldWork: s.HoldWork, QueueNoticeGate: s.QueueNoticeGate})
	r.notice.Coordination = c
	r.failPublish = false
	if err := s.reconcileStateNotice(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	rows, err := st.ListOutstandingCoordinationWork(t.Context(), 100)
	if err != nil || len(rows) != 1 {
		t.Fatal("reservation duplicated across recovery", rows, err)
	}
	if _, err := st.AdvanceWorkQueueEpoch(t.Context(), "p", time.Now()); err != nil {
		t.Fatal(err)
	}
	start(t, s)
	if err := s.reconcileStateNotice(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	if currentStateNotice(t, st).RequestID != first.RequestID {
		t.Fatal("recovery or repeated start created notice")
	}
	stopQueue(t, s)
	sweep(t, s, 1)
	stopped := currentStateNotice(t, st)
	start(t, s)
	sweep(t, s, 1)
	resumed := currentStateNotice(t, st)
	for _, n := range []domain.WorkQueueStateNotice{stopped, first, resumed} {
		if err := c.Process(t.Context(), n.RequestID); err != nil {
			t.Fatal(err)
		}
	}
	if len(delivery.messages) != 1 || delivery.messages[0] != resumed.Message {
		t.Fatal("stale/out-of-order notices delivered", delivery.messages)
	}
	for _, n := range []domain.WorkQueueStateNotice{first, stopped} {
		w, _, err := st.GetCoordinationWork(t.Context(), n.RequestID)
		if err != nil || w.Outcome != "cancelled" {
			t.Fatal("superseded notice not retired", w, err)
		}
	}
}

func TestQueueStopNoticeWaitsForDurableShutdownAndReportsFailure(t *testing.T) {
	s, st, r, _, _, orch := stateNoticeFixture(t)
	start(t, s)
	item := stateNoticeTask(t, s, st, r, orch)
	// A recovery pause is not confirmation that the controller stopped.
	item.Phase = "paused"
	if err := st.UpdateWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	stopQueue(t, s)
	r.stopError = errors.New("shutdown unavailable")
	now := time.Now().UTC()
	s.d.Now = func() time.Time { return now }
	sweep(t, s, 1)
	pending := currentStateNotice(t, st)
	if pending.Stage != noticeStopping || !strings.Contains(pending.Message, "Shutdown is not yet confirmed") {
		t.Fatal(pending)
	}
	for range 2 {
		now = now.Add(time.Minute)
		sweep(t, s, 1)
	}
	failed := currentStateNotice(t, st)
	if failed.Stage != noticeStopFailed || !strings.Contains(failed.Message, "may still be running") || strings.Contains(failed.Message, "Their work is stopped") {
		t.Fatal(failed)
	}
	r.stopError = nil
	item = read(t, s, item.ID)
	if err := s.Retry(t.Context(), "p", item.ID, item.Revision); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 1)
	stopped := currentStateNotice(t, st)
	if stopped.Stage != noticeSettled || stopped.RequestID == failed.RequestID {
		t.Fatal(stopped)
	}
}

// Observe the running sweep's final admission step immediately before deferred
// notice reconciliation, and the later durable shutdown of the active item.
type noticeSweepStore struct {
	Store
	item                    string
	reached, paused         chan struct{}
	reachedOnce, pausedOnce sync.Once
}

func (s *noticeSweepStore) ClaimWorkQueueItem(ctx context.Context, project domain.ProjectID, attempt, dispatch string, now time.Time) (domain.WorkQueueItem, bool, error) {
	item, found, err := s.Store.ClaimWorkQueueItem(ctx, project, attempt, dispatch, now)
	s.reachedOnce.Do(func() { close(s.reached) })
	return item, found, err
}
func (s *noticeSweepStore) UpdateWorkQueueItem(ctx context.Context, item domain.WorkQueueItem) error {
	err := s.Store.UpdateWorkQueueItem(ctx, item)
	if err == nil && item.ID == s.item && item.Phase == "paused" {
		s.pausedOnce.Do(func() { close(s.paused) })
	}
	return err
}

func TestQueueNoticeDeliveryPreservesOrderWithoutDelayingStop(t *testing.T) {
	s, st, r, c, delivery, orch := stateNoticeFixture(t)
	start(t, s)
	sweep(t, s, 1)
	first := currentStateNotice(t, st)
	item := stateNoticeTask(t, s, st, r, orch)
	delivery.entered, delivery.release = make(chan struct{}), make(chan struct{})
	processDone := make(chan struct{})
	var processErr error
	go func() { processErr = c.Process(t.Context(), first.RequestID); close(processDone) }()
	<-delivery.entered
	observed := &noticeSweepStore{Store: st, item: item.ID, reached: make(chan struct{}), paused: make(chan struct{})}
	s.d.Store = observed
	ctx, cancel := context.WithCancel(t.Context())
	schedulerDone := s.Start(ctx)
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(delivery.release) }) }
	defer func() { cancel(); release(); <-processDone; <-schedulerDone }()
	select {
	case <-observed.reached:
	case <-time.After(2 * time.Second):
		t.Fatal("running sweep never reached deferred notice reconciliation")
	}
	// Stop arrives while the running sweep is finishing and the activity write still owns
	// the notice lock. Both durable intent and actual shutdown must proceed.
	if _, err := s.SetRunning(t.Context(), "p", 0, false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-observed.paused:
	case <-time.After(2 * time.Second):
		t.Fatal("informational delivery blocked scheduler shutdown")
	}
	cancel()
	<-schedulerDone
	if r.stops != 1 {
		t.Fatal("Runtime.Stop did not run before the activity write was released", r.stops)
	}
	pause, found, err := st.GetWorkQueuePause(t.Context(), item.ID)
	if err != nil || !found || !pause.Stopped {
		t.Fatal("shutdown was not durably confirmed", pause, err)
	}
	release()
	<-processDone
	if processErr != nil {
		t.Fatal(processErr)
	}
	sweep(t, s, 1)
	last := currentStateNotice(t, st)
	if err := c.Process(t.Context(), last.RequestID); err != nil {
		t.Fatal(err)
	}
	if len(delivery.messages) != 2 || delivery.messages[0] != first.Message || delivery.messages[1] != last.Message {
		t.Fatal(delivery.messages)
	}
}

func TestQueueStateNoticeContextIsBoundedAndScoped(t *testing.T) {
	s, st, r, c, delivery, orch := stateNoticeFixture(t)
	start(t, s)
	item := stateNoticeTask(t, s, st, r, orch)
	if err := s.SetLanePaused(t.Context(), "p", item.LaneID, true); err != nil {
		t.Fatal(err)
	}
	sessions, err := st.ListSessions(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	var child domain.SessionID
	for _, rec := range sessions {
		if rec.TaskParentID == item.LeadSessionID {
			child = rec.ID
			if err := st.SetTaskAgentState(t.Context(), rec.ID, true, false, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, err = st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, DisplayName: "Unrelated manual work", CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	stopQueue(t, s)
	sweep(t, s, 1)
	n := currentStateNotice(t, st)
	if strings.Contains(n.Message, "Unrelated manual work") {
		t.Fatal("notice escaped queue scope", n.Message)
	}
	if err := c.Process(t.Context(), n.RequestID); err != nil {
		t.Fatal(err)
	}
	start(t, s)
	if err := s.reconcileStateNotice(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	n = currentStateNotice(t, st)
	if err := c.Process(t.Context(), n.RequestID); err != nil {
		t.Fatal(err)
	}
	rec, _, err := st.GetSession(t.Context(), child)
	if err != nil || !rec.TaskAgentLocked || !view(t, s).Lanes[0].Paused || r.resumes != 0 || len(delivery.messages) != 2 {
		t.Fatalf("notice controls: locked=%v lanePaused=%v resumes=%d messages=%v err=%v", rec.TaskAgentLocked, view(t, s).Lanes[0].Paused, r.resumes, delivery.messages, err)
	}
	// Long labels/large queues must retain the policy and complete IDs, with
	// explicit counts for context omitted from the concise message.
	n.Running = false
	n.Affected = nil
	for index := range 80 {
		task := domain.WorkQueueNoticeTask{ID: fmt.Sprintf("task-%03d", index), Title: strings.Repeat("name ", 24)}
		for agent := range 12 {
			task.Agents = append(task.Agents, domain.WorkQueueNoticeAgent{ID: domain.SessionID(fmt.Sprintf("agent-%03d-%03d", index, agent)), Name: strings.Repeat("agent ", 20)})
		}
		n.Affected = append(n.Affected, task)
	}
	message, err := s.stateNoticeMessage(t.Context(), n, nil)
	if err != nil || len(message) > 3000 || !strings.Contains(message, "more queue-owned tasks") || !strings.Contains(message, "other associated agents") || !strings.Contains(message, "Do not message, restart or resume them") {
		t.Fatal(message, err)
	}
}

func TestPendingStopNoticeStaysScheduledAfterOwnersRetire(t *testing.T) {
	s, st, r, _, _, orch := stateNoticeFixture(t)
	start(t, s)
	item := stateNoticeTask(t, s, st, r, orch)
	stopQueue(t, s)
	r.stopError = errors.New("still stopping")
	sweep(t, s, 1)
	if !currentStateNotice(t, st).Published {
		t.Fatal("stopping notice not reserved")
	}
	// Crash after durable cancellation released the last lane, before a final
	// notice could be reserved. Recovery must still reconcile this project.
	item = read(t, s, item.ID)
	now := time.Now().UTC()
	item.State, item.Phase, item.Outcome, item.CompletedAt = "completed", "completed", "cancelled", &now
	if err := st.UpdateWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	queues, err := st.ListScheduledWorkQueues(t.Context())
	if err != nil || len(queues) != 1 {
		t.Fatal("lost pending confirmed-stop notice", queues, err)
	}
	s = New(s.d)
	sweep(t, s, 1)
	if currentStateNotice(t, st).Stage != noticeSettled {
		t.Fatal("recovery did not finalize stopped notice")
	}
}

func TestQueueStopNoticeUsesRuntimeConfirmation(t *testing.T) {
	s, st, r, c, delivery, orch := stateNoticeFixture(t)
	start(t, s)
	item := stateNoticeTask(t, s, st, r, orch)
	sessions, err := st.ListSessions(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range sessions {
		if rec.ID == item.LeadSessionID || rec.TaskParentID == item.LeadSessionID {
			if _, err := st.CreateConversation(t.Context(), "stop-"+string(rec.ID), domain.ConversationScopeSession, "p", rec.ID, time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := st.ClaimChatControllerGeneration(t.Context(), rec.ID, "stop-generation"); err != nil {
				t.Fatal(err)
			}
		}
	}
	controllers := &unconfirmedFollowupSessions{followupSessions: &followupSessions{store: st, caller: orch, lead: item.LeadSessionID}, refuse: true}
	r.notice.Sessions = controllers
	stopQueue(t, s)
	generation := view(t, s).Queue.Generation
	if err := r.notice.Stop(t.Context(), item, generation); err == nil {
		t.Fatal("partial shutdown succeeded")
	}
	if err := s.reconcileStateNotice(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	pending := currentStateNotice(t, st)
	if pending.Stage != noticeStopping {
		t.Fatal("capture alone proved shutdown", pending)
	}
	if err := c.Process(t.Context(), pending.RequestID); err != nil {
		t.Fatal(err)
	}
	controllers.refuse = false
	if err := r.notice.Stop(t.Context(), item, generation); err != nil {
		t.Fatal(err)
	}
	if err := s.reconcileStateNotice(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	stopped := currentStateNotice(t, st)
	if stopped.Stage != noticeSettled {
		t.Fatal(stopped)
	}
	if err := c.Process(t.Context(), stopped.RequestID); err != nil {
		t.Fatal(err)
	}
	if len(delivery.messages) != 2 || !strings.Contains(delivery.messages[0], "not yet confirmed") || !strings.Contains(delivery.messages[1], "Their work is stopped") {
		t.Fatal(delivery.messages)
	}
}

type noticeAdmissionRaceStore struct {
	coordination.Store
	stop func()
}

func (s noticeAdmissionRaceStore) BeginCoordinationDispatch(ctx context.Context, id string, mode domain.SessionMode, launch string, now time.Time) (bool, error) {
	s.stop()
	return s.Store.BeginCoordinationDispatch(ctx, id, mode, launch, now)
}

func TestQueueNoticeDispatchTransactionFencesLateStop(t *testing.T) {
	s, st, _, _, delivery, _ := stateNoticeFixture(t)
	start(t, s)
	sweep(t, s, 1)
	first := currentStateNotice(t, st)
	raceStore := noticeAdmissionRaceStore{Store: delivery, stop: func() { stopQueue(t, s) }}
	c := coordination.New(coordination.Deps{Store: raceStore, HoldWork: s.HoldWork, QueueNoticeGate: s.QueueNoticeGate})
	if err := c.Process(t.Context(), first.RequestID); err != nil {
		t.Fatal(err)
	}
	if len(delivery.messages) != 0 {
		t.Fatal("late Stop lost to notice admission", delivery.messages)
	}
	if err := c.Process(t.Context(), first.RequestID); err != nil {
		t.Fatal(err)
	}
	work, _, err := st.GetCoordinationWork(t.Context(), first.RequestID)
	if err != nil || work.Outcome != "cancelled" {
		t.Fatal(work, err)
	}
}

type stopDuringReadyRuntime struct {
	*stateNoticeRuntime
	queue *Service
}

func (r stopDuringReadyRuntime) Ready(ctx context.Context, _ domain.WorkQueueItem) (bool, error) {
	_, err := r.queue.SetRunning(ctx, "p", 0, false)
	return err == nil, err
}

func TestQueueStopNoticeSettlesSuccessfulCompletionWithoutOwnership(t *testing.T) {
	s, st, r, c, delivery, orch := stateNoticeFixture(t)
	start(t, s)
	item := stateNoticeTask(t, s, st, r, orch)
	s.d.Runtime = stopDuringReadyRuntime{stateNoticeRuntime: r, queue: s}
	sweep(t, s, 1)
	current := read(t, s, item.ID)
	if current.State != "completed" || current.Outcome != "completed" || view(t, s).Queue.Running {
		t.Fatal("Ready did not finish across Stop", current)
	}
	owners, err := st.ListWorkQueueFollowupOwners(t.Context(), "p")
	if err != nil || len(owners) != 0 {
		t.Fatal("completed item retained execution ownership", owners, err)
	}
	n := currentStateNotice(t, st)
	if len(n.Affected) != 1 || n.Affected[0].ID != item.ID {
		t.Fatal("Stop did not snapshot the still-active item", n)
	}
	if n.Stage != noticeSettled || !n.Published {
		t.Fatal("successful completion left Stop permanently stopping", n)
	}
	if err := c.Process(t.Context(), n.RequestID); err != nil {
		t.Fatal(err)
	}
	if len(delivery.messages) != 1 || !strings.Contains(delivery.messages[0], "Work queue stopped") {
		t.Fatal(delivery.messages)
	}
	queues, err := st.ListScheduledWorkQueues(t.Context())
	if err != nil || len(queues) != 0 {
		t.Fatal("settled queue remained scheduled", queues, err)
	}
	s = New(s.d)
	seq, err := st.LatestSeq(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	if after, err := st.LatestSeq(t.Context()); err != nil || after != seq || currentStateNotice(t, st).RequestID != n.RequestID {
		t.Fatal("recovery replayed settled completion", seq, after, err)
	}
}

func TestQueueStopNoticeRequiresShutdownForCompletedFollowupOwner(t *testing.T) {
	s, st, r, item := followupFixture(t, func(settings *domain.WorkQueueSettings) { settings.Mode = domain.SessionModeTUI })
	lead, _, err := st.GetSession(t.Context(), item.LeadSessionID)
	if err != nil {
		t.Fatal(err)
	}
	lead.Activity.State = domain.ActivityActive
	if err := st.UpdateSession(t.Context(), lead); err != nil {
		t.Fatal(err)
	}
	stopQueue(t, s)
	owners, err := st.ListWorkQueueFollowupOwners(t.Context(), "p")
	if err != nil || len(owners) != 1 {
		t.Fatal("fixture lacks live follow-up ownership", owners, err)
	}
	if err := s.reconcileStateNotice(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	if n := currentStateNotice(t, st); n.Stage != noticeStopping {
		t.Fatal("completed history hid live ownership", n)
	}
	controllers := &unconfirmedFollowupSessions{followupSessions: &followupSessions{store: st, caller: item.OrchestratorID, lead: item.LeadSessionID}, refuse: true}
	s.d.Runtime = &followupRuntime{fakeRuntime: r, real: SessionRuntime{Store: st, Sessions: controllers, Coordination: coordination.New(coordination.Deps{Store: st})}}
	sweep(t, s, 1)
	if n := currentStateNotice(t, st); n.Stage != noticeStopFailed || strings.Contains(n.Message, "Their work is stopped") {
		t.Fatal("failed follow-up shutdown was reported stopped", n)
	}
	controllers.refuse = false
	item = read(t, s, item.ID)
	if err := s.Cancel(t.Context(), "p", item.ID, item.Revision); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 1)
	if n := currentStateNotice(t, st); n.Stage != noticeSettled {
		t.Fatal("confirmed follow-up cancellation did not settle notice", n)
	}
}
