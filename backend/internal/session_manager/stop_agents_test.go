package sessionmanager

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/taskbudget"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func stopFixture(t *testing.T) (*Manager, *fakeStore, *fakeRuntime, *fakeWorkspace) {
	t.Helper()
	m, st, rt, ws := newManager()
	m.store = &taskAgentTestStore{st}
	rt.aliveByHandle = map[string]bool{}
	for _, item := range []struct {
		id              string
		kind            domain.SessionKind
		project, parent string
	}{
		{"orch", domain.KindOrchestrator, "mer", ""}, {"lead", domain.KindWorker, "mer", ""},
		{"child", domain.KindTaskAgent, "mer", "lead"}, {"other", domain.KindWorker, "other", ""}, {"solo", domain.KindWorker, "", ""},
	} {
		rec := domain.SessionRecord{ID: domain.SessionID(item.id), ProjectID: domain.ProjectID(item.project), Kind: item.kind, TaskParentID: domain.SessionID(item.parent), Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityActive}, Metadata: domain.SessionMetadata{RuntimeHandleID: item.id, RuntimeLaunchID: "launch-" + item.id, WorkspacePath: "/keep/" + item.id, AgentSessionID: "native-" + item.id}}
		st.sessions[rec.ID] = rec
		rt.aliveByHandle[item.id] = true
	}
	return m, st, rt, ws
}

func TestStopAgentsScopesAndPreservesHistory(t *testing.T) {
	for _, tc := range []struct {
		name      string
		selection StopAgentsSelection
		want      []string
	}{
		{"agent", StopAgentsSelection{Scope: "agent", SessionID: "lead"}, []string{"lead"}},
		{"task", StopAgentsSelection{Scope: "task", SessionID: "lead"}, []string{"lead", "child"}},
		{"project", StopAgentsSelection{Scope: "project", ProjectID: "mer"}, []string{"orch", "lead", "child"}},
		{"host", StopAgentsSelection{Scope: "host"}, []string{"orch", "lead", "other", "solo", "child"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, st, rt, ws := stopFixture(t)
			reviewers := &fakeReviewerTerminator{}
			m.SetReviewerTerminator(reviewers)
			results, err := m.StopAgents(t.Context(), tc.selection)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(rt.destroyedIDs, tc.want) {
				t.Fatalf("order/scope: %v want %v", rt.destroyedIDs, tc.want)
			}
			for _, result := range results {
				if result.Err != nil {
					t.Fatal(result.SessionID, result.Err)
				}
				rec := st.sessions[result.SessionID]
				if rec.IsTerminated || rec.Activity.State != domain.ActivityExited || rec.Metadata.WorkspacePath != "/keep/"+string(rec.ID) || rec.Metadata.AgentSessionID != "native-"+string(rec.ID) {
					t.Fatalf("lost retained history: %+v", rec)
				}
			}
			if len(st.sessions) != 5 || ws.destroyed != 0 {
				t.Fatal("removed session or checkout")
			}
			if tc.name == "agent" && len(reviewers.calls) != 0 {
				t.Fatal("single stop included reviewer")
			}
			if tc.name == "task" && !reflect.DeepEqual(reviewers.calls, []domain.SessionID{"lead"}) {
				t.Fatalf("reviewers: %v", reviewers.calls)
			}
		})
	}
}

func TestStopAgentsIncludesLastChildAndReportsUnconfirmedStop(t *testing.T) {
	m, st, rt, _ := stopFixture(t)
	rt.onDestroy = func(_ int, handle ports.RuntimeHandle) {
		if handle.ID == "lead" {
			rec := st.sessions["child"]
			rec.ID = "late"
			rec.Metadata.RuntimeHandleID = "late"
			rec.Metadata.RuntimeLaunchID = "launch-late"
			st.sessions[rec.ID] = rec
			rt.aliveByHandle["late"] = true
		}
	}
	results, err := m.StopAgents(t.Context(), StopAgentsSelection{Scope: "task", SessionID: "lead"})
	if err != nil || len(results) != 3 || st.sessions["late"].Activity.State != domain.ActivityExited {
		t.Fatal("missed child", results, err)
	}
	m, st, rt, _ = stopFixture(t)
	rt.destroyErrSequence = []error{errors.New("runtime did not stop"), errors.New("runtime did not stop")}
	rt.fencedResult = ports.FencedProbeResult{Liveness: ports.FencedUnknown, Reason: "probe unavailable"}
	results, err = m.StopAgents(t.Context(), StopAgentsSelection{Scope: "task", SessionID: "lead"})
	if err != nil || len(results) != 2 || results[0].Err == nil || results[1].Err != nil {
		t.Fatalf("partial failure: %+v %v", results, err)
	}
	if st.sessions["lead"].Activity.State == domain.ActivityExited {
		t.Fatal("unknown probe claimed agent stopped")
	}
}

type stopQueueChat struct {
	*recordingLauncher
	cancelled []domain.SessionID
}

func (c *stopQueueChat) CancelTaskAgentWork(_ context.Context, id domain.SessionID) error {
	c.cancelled = append(c.cancelled, id)
	return nil
}

func TestStopAgentsClosesSleepingProviderAndCancelsQueueOnRetry(t *testing.T) {
	m, st, _, _ := newManager()
	chat := &stopQueueChat{recordingLauncher: &recordingLauncher{}}
	m.chat = chat
	rec := domain.SessionRecord{ID: "chat", Kind: domain.KindWorker, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityExited}, Metadata: domain.SessionMetadata{ControllerGeneration: "owner-1", AgentSessionID: "native-1"}}
	st.sessions[rec.ID] = rec
	for range 2 {
		results, err := m.StopAgents(t.Context(), StopAgentsSelection{Scope: "agent", SessionID: rec.ID})
		if err != nil || len(results) != 1 || results[0].Err != nil {
			t.Fatalf("stop: %+v %v", results, err)
		}
	}
	if len(chat.stopped) != 2 || len(chat.cancelled) != 2 || st.sessions[rec.ID].Metadata.AgentSessionID != "native-1" {
		t.Fatal("stop failed to close retained provider/cancel queue")
	}
}

func TestStopAgentsRejectsAmbiguousSelections(t *testing.T) {
	m, _, rt, _ := stopFixture(t)
	for _, selection := range []StopAgentsSelection{{}, {Scope: "all"}, {Scope: "host", SessionID: "lead"}, {Scope: "project"}, {Scope: "agent"}, {Scope: "task", SessionID: "child"}, {Scope: "agent", SessionID: "lead", ProjectID: "mer"}} {
		if _, err := m.StopAgents(t.Context(), selection); !errors.Is(err, ErrInvalidStopScope) {
			t.Fatal(selection, err)
		}
	}
	if _, err := m.StopAgents(t.Context(), StopAgentsSelection{Scope: "agent", SessionID: "missing"}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if rt.destroyed != 0 {
		t.Fatal("invalid selection stopped agents")
	}
}

func TestTaskCostRestartStopsChildWithoutArchiving(t *testing.T) {
	for _, startup := range []bool{true, false} {
		for _, intent := range []struct {
			name             string
			locked, archived bool
		}{{"ordinary", false, false}, {"locked", true, false}, {"archived", false, true}, {"both", true, true}} {
			t.Run(fmt.Sprintf("startup=%t/%s", startup, intent.name), func(t *testing.T) {
				m, st, chat, ids, _ := archiveChatFixture(t)
				if err := st.SetTaskAgentState(t.Context(), ids[1], intent.locked, intent.archived, time.Now()); err != nil {
					t.Fatal(err)
				}
				zero := int64(0)
				if _, err := st.SetTaskCostLimit(t.Context(), ids[0], &zero); err != nil {
					t.Fatal(err)
				}
				restarted := New(Deps{Store: st, Chat: integrationChatLauncher{chat}, Lifecycle: m.lcm, Runtime: m.runtime, Workspace: m.workspace, Messenger: &fakeMessenger{}, DataDir: t.TempDir()})
				if startup {
					if err := restarted.ReconcileStartupSafety(t.Context()); err != nil {
						t.Fatal(err)
					}
				} else {
					rows, err := st.ListAllSessions(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					restarted.reconcileTaskAgentStops(t.Context(), rows)
				}
				child, _, err := st.GetSession(t.Context(), ids[1])
				if err != nil {
					t.Fatal(err)
				}
				if child.Activity.State != domain.ActivityExited || child.TaskAgentArchived != intent.archived || child.TaskAgentLocked != intent.locked || child.TaskAgentStopPending {
					t.Fatalf("cost recovery changed agent intent: %+v", child)
				}
			})
		}
	}
}

func TestTaskCostStopConfirmsProviderHostsBeforeReleasingPending(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	provider := newIntegrationChatConversation("budget-provider")
	fail := true
	hostCalls := 0
	life := lifecycle.New(st, nil)
	chat := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Activity: life, NewID: uuid.NewString,
		Drivers:          integrationChatRegistry{domain.HarnessCodex: integrationChatDriver{harness: domain.HarnessCodex, start: func() ports.ChatConversation { return provider }}},
		StopProviderHost: func(context.Context, domain.SessionID) error { return nil },
		StopTaskProviderHosts: func(context.Context, domain.SessionID) error {
			hostCalls++
			if fail {
				return errors.New("side provider host still running")
			}
			return nil
		},
	})
	t.Cleanup(func() { chat.StopAll(context.Background()) })
	rec, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = chat.StartChat(t.Context(), ChatStart{SessionID: rec.ID, Harness: domain.HarnessCodex}); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{Store: st, Chat: integrationChatLauncher{chat}, Lifecycle: life, Runtime: &fakeRuntime{}, Messenger: &fakeMessenger{}, DataDir: t.TempDir()})
	zero := int64(0)
	if _, err = st.SetTaskCostLimit(t.Context(), rec.ID, &zero); err != nil {
		t.Fatal(err)
	}
	svc := &taskbudget.Service{Store: st, Stop: func(ctx context.Context, id domain.SessionID) error {
		results, err := m.StopAgents(ctx, StopAgentsSelection{Scope: "task", SessionID: id})
		if err != nil {
			return err
		}
		for _, r := range results {
			if r.Err != nil {
				return r.Err
			}
		}
		return nil
	}}
	if err = errors.Join(svc.Reconcile(t.Context()), svc.Wait(t.Context())); err == nil {
		t.Fatal("provider-host failure was not propagated")
	}
	b, err := st.TaskCostLimit(t.Context(), rec.ID)
	if err != nil || !b.StopPending || hostCalls != 1 {
		t.Fatalf("unconfirmed stop lost pending state: %+v calls=%d err=%v", b, hostCalls, err)
	}
	if chat.HasLiveChatController(rec.ID) {
		t.Fatal("main controller did not stop before provider-host failure")
	}
	fail = false
	if err = errors.Join(svc.Reconcile(t.Context()), svc.Wait(t.Context())); err != nil {
		t.Fatal(err)
	}
	b, err = st.TaskCostLimit(t.Context(), rec.ID)
	if err != nil || b.StopPending || !b.Reached || hostCalls != 2 {
		t.Fatalf("retry failed: %+v calls=%d err=%v", b, hostCalls, err)
	}
	current, _, err := st.GetSession(t.Context(), rec.ID)
	if err != nil || current.IsTerminated || current.TaskAgentArchived {
		t.Fatalf("stop archived task: %+v %v", current, err)
	}
}

type blockedBudgetChat struct {
	ChatLauncher
	lead             domain.SessionID
	entered, release chan struct{}
}

func (c *blockedBudgetChat) StopTaskChat(ctx context.Context, id domain.SessionID) error {
	if id == c.lead {
		close(c.entered)
		<-c.release
	}
	return c.ChatLauncher.(interface {
		StopTaskChat(context.Context, domain.SessionID) error
	}).StopTaskChat(ctx, id)
}

type signalledBudgetReviewer struct {
	fakeReviewerTerminator
	stopped chan struct{}
}

func (r *signalledBudgetReviewer) TerminateReviewer(context.Context, domain.SessionID, string) error {
	close(r.stopped)
	return nil
}
func TestTaskCostBlockedLeadDoesNotDelayReviewers(t *testing.T) {
	m, st, _, ids, _ := archiveChatFixture(t)
	zero := int64(0)
	if _, err := st.SetTaskCostLimit(t.Context(), ids[0], &zero); err != nil {
		t.Fatal(err)
	}
	blocker := &blockedBudgetChat{ChatLauncher: m.chat, lead: ids[0], entered: make(chan struct{}), release: make(chan struct{})}
	m.chat = blocker
	reviewer := &signalledBudgetReviewer{stopped: make(chan struct{})}
	m.SetReviewerTerminator(reviewer)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = m.StopAgents(t.Context(), StopAgentsSelection{Scope: "task", SessionID: ids[0]})
	}()
	defer func() { close(blocker.release); <-done }()
	select {
	case <-blocker.entered:
	case <-time.After(time.Second):
		t.Fatal("lead did not enter stop")
	}
	select {
	case <-reviewer.stopped:
	case <-time.After(time.Second):
		t.Fatal("blocked lead prevented reviewer shutdown")
	}
	budget, err := st.TaskCostLimit(t.Context(), ids[0])
	if err != nil || !budget.StopPending {
		t.Fatalf("unconfirmed lead lost pending: %+v %v", budget, err)
	}
}

func TestGroupBudgetOnlyStopsTeamAndReviewers(t *testing.T) {
	ctx := t.Context()
	m, st, chat, ids, _ := archiveChatFixture(t)
	g, err := st.CreateTaskGroup(ctx, "mer", "Feature", "budget")
	if err != nil {
		t.Fatal(err)
	}
	ref := domain.TaskGroupRef{ID: g.ID, Revision: g.Revision}
	if err = st.SetTaskGroup(ctx, "mer", ids[0], 0, ref); err != nil {
		t.Fatal(err)
	}
	zero := int64(0)
	if err = st.SetTaskGroupLimit(ctx, "mer", ref, &zero); err != nil {
		t.Fatal(err)
	}
	reviewer := &signalledBudgetReviewer{stopped: make(chan struct{})}
	m.SetReviewerTerminator(reviewer)
	results, err := m.StopAgents(ctx, StopAgentsSelection{Scope: "task", SessionID: ids[0]})
	if err != nil || len(results) != 2 {
		t.Fatal(results, err)
	}
	for _, result := range results {
		if result.Err != nil || chat.HasLiveChatController(result.SessionID) {
			t.Fatal("controller still active", result)
		}
	}
	select {
	case <-reviewer.stopped:
	default:
		t.Fatal("review panel was not stopped")
	}
}

func TestAndroidAgentRevision(t *testing.T) {
	for _, tc := range []StopAgentsSelection{
		{Scope: "agent", SessionID: "child"}, {Scope: "task", SessionID: "lead"},
		{Scope: "project", ProjectID: "mer"},
	} {
		m, st, rt, _ := stopFixture(t)
		id := tc.SessionID
		if id == "" {
			id = "orch"
		}
		rec := st.sessions[id]
		ctx := WithAgentRevision(t.Context(), AgentRevision(rec))
		rec.Metadata.RuntimeLaunchID += "-replacement"
		st.sessions[id] = rec
		if _, err := m.StopAgents(ctx, tc); !errors.Is(err, domain.ErrTaskChanged) || len(rt.destroyedIDs) != 0 {
			t.Fatalf("stale %s stop: %v, destroyed %v", tc.Scope, err, rt.destroyedIDs)
		}
		ctx = WithAgentRevision(t.Context(), AgentRevision(rec))
		results, err := m.StopAgents(ctx, tc)
		if err != nil || len(results) == 0 || results[0].Err != nil || AgentRevision(rec) != AgentRevision(st.sessions[id]) {
			t.Fatalf("%s stop: %+v, %v", tc.Scope, results, err)
		}
	}
	m, st, _, _ := stopFixture(t)
	child := st.sessions["child"]
	child.Mode = domain.SessionModeChat
	child.Metadata.RuntimeLaunchID = ""
	child.Metadata.ControllerGeneration = "chat-1"
	child.TaskLifecycle = domain.TaskOpen
	ctx := WithAgentRevision(t.Context(), AgentRevision(child))
	if err := m.checkOpenResume(ctx, child, nil); err != nil {
		t.Fatal(err)
	}
	child.Metadata.ControllerGeneration = "chat-2"
	if err := m.checkOpenResume(ctx, child, nil); !errors.Is(err, domain.ErrTaskChanged) {
		t.Fatal(err)
	}
	ctx = WithAgentRevision(t.Context(), AgentRevision(child))
	child.TaskLifecycle = domain.TaskCompleted
	st.sessions[child.ID] = child
	if _, err := m.ResumeTaskWithMode(ctx, child.ID); !errors.Is(err, domain.ErrTaskChanged) && !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatal(err)
	}
	lead := st.sessions["lead"]
	if err := m.checkOpenResume(WithAgentRevision(t.Context(), AgentRevision(lead)), lead, nil); !errors.Is(err, domain.ErrTaskChanged) {
		t.Fatal("guarded worker omitted open revision", err)
	}
}

func TestStopAgentsGuardedPartial(t *testing.T) {
	m, st, rt, _ := stopFixture(t)
	ctx := WithAgentRevision(t.Context(), AgentRevision(st.sessions["lead"]))
	m.SetReviewerTerminator(&fakeReviewerTerminator{err: errors.New("reviewer busy")})
	child := st.sessions["child"]
	child.Metadata.RuntimeLaunchID = ""
	st.sessions["child"] = child
	results, err := m.StopAgents(ctx, StopAgentsSelection{Scope: "task", SessionID: "lead"})
	if err != nil || len(results) != 2 || results[0].ReviewerErr == nil || results[0].Err != nil ||
		!errors.Is(results[1].Err, domain.ErrTaskChanged) || !reflect.DeepEqual(rt.destroyedIDs, []string{"lead"}) {
		t.Fatalf("partial stop: %+v, %v, destroyed %v", results, err, rt.destroyedIDs)
	}
}

type changeOrchestratorAfterList struct {
	*taskAgentTestStore
	retire bool
}

func (s *changeOrchestratorAfterList) ListAllSessions(ctx context.Context) ([]domain.SessionRecord, error) {
	rows, err := s.fakeStore.ListAllSessions(ctx)
	rec := s.sessions["orch"]
	rec.IsTerminated = s.retire
	rec.Metadata.RuntimeLaunchID = "replacement"
	s.sessions["orch"] = rec
	return rows, err
}

func TestStopAgentsGuardedProjectLosesReviewedRoot(t *testing.T) {
	for _, retire := range []bool{false, true} {
		m, st, rt, _ := stopFixture(t)
		old := st.sessions["orch"]
		old.ID, old.IsTerminated = "earlier", true
		st.sessions[old.ID] = old
		m.store = &changeOrchestratorAfterList{&taskAgentTestStore{st}, retire}
		reviewer := &fakeReviewerTerminator{}
		m.SetReviewerTerminator(reviewer)
		ctx := WithAgentRevision(t.Context(), AgentRevision(st.sessions["orch"]))
		_, err := m.StopAgents(ctx, StopAgentsSelection{Scope: "project", ProjectID: "mer"})
		if !errors.Is(err, domain.ErrTaskChanged) || len(rt.destroyedIDs)+len(reviewer.calls) != 0 {
			t.Errorf("retired=%t err=%v destroyed=%v reviewers=%v", retire, err, rt.destroyedIDs, reviewer.calls)
		}
	}
}

func TestStopAgentsGuardedArchivedMember(t *testing.T) {
	for _, pending := range []bool{false, true} {
		m, st, rt, _ := stopFixture(t)
		child := st.sessions["child"]
		child.TaskAgentArchived, child.TaskAgentStopPending = true, pending
		child.Activity.State = domain.ActivityExited
		st.sessions["child"] = child
		ctx := WithAgentRevision(t.Context(), AgentRevision(st.sessions["lead"]))
		results, err := m.StopAgents(ctx, StopAgentsSelection{Scope: "task", SessionID: "lead"})
		if err != nil || len(results) != 2 || results[0].Err != nil || !results[1].AlreadyStopped || (results[1].Err != nil) != pending || !reflect.DeepEqual(rt.destroyedIDs, []string{"lead"}) {
			t.Errorf("pending=%t results=%+v err=%v", pending, results, err)
		}
	}
}

type staleProjectList struct {
	*taskAgentTestStore
	rows []domain.SessionRecord
}

func (s *staleProjectList) ListAllSessions(context.Context) ([]domain.SessionRecord, error) {
	return append([]domain.SessionRecord(nil), s.rows...), nil
}

type retiringWorkspace struct {
	*fakeWorkspace
	duringTeardown func()
}

func (w *retiringWorkspace) ForceDestroy(ctx context.Context, info ports.WorkspaceInfo) error {
	w.duringTeardown()
	return w.fakeWorkspace.ForceDestroy(ctx, info)
}

func TestStopAgentsGuardedProjectDuringRetirement(t *testing.T) {
	m, st, rt, ws := stopFixture(t)
	orch := st.sessions["orch"]
	orch.Metadata.Branch = "orch"
	st.sessions[orch.ID] = orch
	rows, err := st.ListAllSessions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m.store = &staleProjectList{&taskAgentTestStore{st}, rows}
	reviewer := &fakeReviewerTerminator{}
	m.SetReviewerTerminator(reviewer)
	ctx := WithAgentRevision(t.Context(), AgentRevision(orch))
	checked := false
	m.workspace = &retiringWorkspace{ws, func() {
		checked = true
		if !st.sessions[orch.ID].IsTerminated {
			t.Fatal("expected retirement before teardown")
		}
		results, err := m.StopAgents(ctx, StopAgentsSelection{Scope: "project", ProjectID: "mer"})
		if !errors.Is(err, ErrAgentExitInProgress) || len(results) != 0 || !reflect.DeepEqual(rt.destroyedIDs, []string{"orch"}) || len(reviewer.calls) != 0 {
			t.Fatalf("busy root: results=%+v err=%v destroyed=%v reviewers=%v", results, err, rt.destroyedIDs, reviewer.calls)
		}
	}}
	if err := m.RetireForReplacement(ctx, orch.ID); err != nil || !checked {
		t.Fatalf("retirement: %v checked=%t", err, checked)
	}
}

func TestStopAgentsGuardedProjectValidatedRootShutdownFailure(t *testing.T) {
	m, st, rt, _ := stopFixture(t)
	reviewer := &fakeReviewerTerminator{}
	m.SetReviewerTerminator(reviewer)
	rt.destroyErrSequence = []error{errors.New("runtime did not stop"), errors.New("runtime did not stop")}
	rt.fencedResult = ports.FencedProbeResult{Liveness: ports.FencedUnknown, Reason: "probe unavailable"}
	ctx := WithAgentRevision(t.Context(), AgentRevision(st.sessions["orch"]))
	results, err := m.StopAgents(ctx, StopAgentsSelection{Scope: "project", ProjectID: "mer"})
	if err != nil || len(results) != 3 || results[0].Err == nil || results[1].Err != nil || results[2].Err != nil ||
		!reflect.DeepEqual(reviewer.calls, []domain.SessionID{"lead"}) || st.sessions["child"].Activity.State != domain.ActivityExited {
		t.Fatalf("validated root: results=%+v err=%v destroyed=%v reviewers=%v", results, err, rt.destroyedIDs, reviewer.calls)
	}
}

func TestStopAgentsGuardedProjectRetainedTeam(t *testing.T) {
	for _, tc := range []struct {
		name   string
		state  domain.TaskLifecycle
		change func(*domain.SessionRecord)
	}{
		{"held", domain.TaskOnHold, nil},
		{"completed", domain.TaskCompleted, nil},
		{"pending", domain.TaskOnHold, func(r *domain.SessionRecord) { r.TaskAgentStopPending = true }},
		{"in progress", domain.TaskCompleted, func(r *domain.SessionRecord) { r.TaskOperationID = "reopen" }},
		{"reopened", domain.TaskCompleted, func(r *domain.SessionRecord) { r.TaskLifecycle = domain.TaskOpen }},
		{"missing generation", domain.TaskOnHold, func(r *domain.SessionRecord) { r.Metadata.RuntimeLaunchID = "" }},
		{"replacement", domain.TaskOnHold, func(r *domain.SessionRecord) { r.Metadata.RuntimeLaunchID = "replacement" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, st, rt, _ := stopFixture(t)
			for _, id := range []domain.SessionID{"lead", "child"} {
				r := st.sessions[id]
				r.TaskLifecycle, r.Activity.State = tc.state, domain.ActivityExited
				st.sessions[id] = r
				rt.aliveByHandle[string(id)] = false
			}
			rt.onDestroy = func(_ int, h ports.RuntimeHandle) {
				if h.ID == "orch" && tc.change != nil {
					r := st.sessions["child"]
					tc.change(&r)
					st.sessions["child"] = r
				}
			}
			ctx := WithAgentRevision(t.Context(), AgentRevision(st.sessions["orch"]))
			results, err := m.StopAgents(ctx, StopAgentsSelection{Scope: "project", ProjectID: "mer"})
			if err != nil || len(results) != 3 || results[0].Err != nil || results[1].Err != nil || !results[1].AlreadyStopped ||
				!results[2].AlreadyStopped || (results[2].Err != nil) != (tc.change != nil) || !reflect.DeepEqual(rt.destroyedIDs, []string{"orch"}) {
				t.Fatalf("results=%+v err=%v destroyed=%v", results, err, rt.destroyedIDs)
			}
		})
	}
}

type retainedTeamStore struct {
	*taskAgentTestStore
	budget domain.TaskCostLimit
	item   domain.WorkQueueItem
	pause  domain.WorkQueuePause
}

func (s *retainedTeamStore) ListAllSessions(ctx context.Context) ([]domain.SessionRecord, error) {
	// SQLite projects queue ownership and holds only on the individual read.
	rows, err := s.fakeStore.ListAllSessions(ctx)
	for i := range rows {
		rows[i].WorkQueueOwned, rows[i].WorkQueueHeld, rows[i].WorkQueueCancelled = false, false, false
	}
	return rows, err
}

func (s *retainedTeamStore) ShutdownBudget(_ context.Context, id domain.SessionID) (domain.TaskCostLimit, error) {
	if id != "lead" {
		return domain.TaskCostLimit{}, ErrNotFound
	}
	return s.budget, nil
}

func (s *retainedTeamStore) WorkQueueItemForSession(context.Context, domain.SessionID) (domain.WorkQueueItem, bool, error) {
	return s.item, s.item.ID != "", nil
}

func (s *retainedTeamStore) GetWorkQueuePause(_ context.Context, id string) (domain.WorkQueuePause, bool, error) {
	return s.pause, id == "item" && s.pause.Generation != 0, nil
}

func TestStopAgentsGuardedProjectRetainedShutdownProof(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kind   string
		change func(*retainedTeamStore)
	}{
		{"archived task", "archive", nil},
		{"locked member", "lock", nil},
		{"pending lock", "lock", func(s *retainedTeamStore) {
			r := s.sessions["child"]
			r.TaskAgentStopPending = true
			s.sessions[r.ID] = r
		}},
		{"unlocked", "lock", func(s *retainedTeamStore) {
			r := s.sessions["child"]
			r.TaskAgentLocked = false
			s.sessions[r.ID] = r
		}},
		{"budget", "budget", nil},
		{"budget pending", "budget", func(s *retainedTeamStore) { s.budget.StopPending = true }},
		{"budget released", "budget", func(s *retainedTeamStore) { s.budget.Reached = false }},
		{"shared budget", "group", nil},
		{"shared budget pending", "group", func(s *retainedTeamStore) { s.budget.GroupStopID = "pending" }},
		{"queue stopped", "queue", nil},
		{"queue pending", "queue", func(s *retainedTeamStore) { s.pause.Stopped = false }},
		{"queue missing receipt", "queue", func(s *retainedTeamStore) { s.pause = domain.WorkQueuePause{} }},
		{"queue changed owner", "queue", func(s *retainedTeamStore) { s.item.LeadSessionID = "other" }},
		{"queue cancelled", "cancel", nil},
		{"queue cancellation pending", "cancel", func(s *retainedTeamStore) {
			s.item.State = "in_progress"
			s.item.Phase = "stopping"
			s.item.Outcome = ""
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, st, rt, _ := stopFixture(t)
			store := &retainedTeamStore{taskAgentTestStore: &taskAgentTestStore{st}}
			m.store = store
			lead, child := st.sessions["lead"], st.sessions["child"]
			lead.TaskLifecycle, child.TaskLifecycle = domain.TaskOpen, domain.TaskOpen
			lead.Activity.State, child.Activity.State = domain.ActivityExited, domain.ActivityExited
			rt.aliveByHandle["lead"], rt.aliveByHandle["child"] = false, false
			want := []string{"orch"}
			switch tc.kind {
			case "archive":
				lead.TaskLifecycle, child.TaskLifecycle = domain.TaskArchived, domain.TaskArchived
				lead.IsTerminated = true
			case "lock":
				lead.Activity.State = domain.ActivityActive
				rt.aliveByHandle["lead"] = true
				want = append(want, "lead")
				child.TaskAgentLocked = true
			case "budget", "group":
				lead.TaskCostLimitReached, child.TaskCostLimitReached = true, true
				store.budget = domain.TaskCostLimit{TaskID: lead.ID, Reached: tc.kind == "budget", GroupReached: tc.kind == "group"}
			case "queue", "cancel":
				lead.WorkQueueOwned, child.WorkQueueOwned = true, true
				lead.WorkQueueHeld, child.WorkQueueHeld = true, true
				store.item = domain.WorkQueueItem{ID: "item", ProjectID: lead.ProjectID, LeadSessionID: lead.ID, State: "in_progress", Phase: "paused"}
				store.pause = domain.WorkQueuePause{Generation: 2, Stopped: true}
				if tc.kind == "cancel" {
					lead.WorkQueueCancelled = true
					store.item.CancelRequested = true
					store.item.State, store.item.Phase, store.item.Outcome = "completed", "completed", "cancelled"
					store.pause = domain.WorkQueuePause{}
				}
			}
			st.sessions["lead"], st.sessions["child"] = lead, child
			rt.onDestroy = func(_ int, h ports.RuntimeHandle) {
				if h.ID == "orch" && tc.change != nil {
					tc.change(store)
				}
			}
			ctx := WithAgentRevision(t.Context(), AgentRevision(st.sessions["orch"]))
			results, err := m.StopAgents(ctx, StopAgentsSelection{Scope: "project", ProjectID: "mer"})
			if err != nil || len(results) != 3 || results[0].Err != nil || !reflect.DeepEqual(rt.destroyedIDs, want) {
				t.Fatalf("results=%+v err=%v destroyed=%v", results, err, rt.destroyedIDs)
			}
			for _, r := range results[1:] {
				active := tc.kind == "lock" && r.SessionID == "lead"
				if r.AlreadyStopped == active || (r.Err != nil) != (tc.change != nil && !active) {
					t.Errorf("unexpected stop: %+v", r)
				}
			}
		})
	}
}

func TestStopAgentsGuardedProjectSQLiteBudgetReceipt(t *testing.T) {
	m, st, chat, ids, _ := archiveChatFixture(t)
	ctx := t.Context()
	orch, _, _, err := m.Spawn(ctx, ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindOrchestrator, Harness: domain.HarnessCodex, RequestedMode: domain.SessionModeChat})
	if err != nil {
		t.Fatal(err)
	}
	zero := int64(0)
	budget, err := st.SetTaskCostLimit(ctx, ids[0], &zero)
	if err != nil || !budget.StopPending {
		t.Fatal(budget, err)
	}
	stops, err := m.StopAgents(ctx, StopAgentsSelection{Scope: "task", SessionID: ids[0]})
	if err != nil || len(stops) != 2 {
		t.Fatal(stops, err)
	}
	for _, stop := range stops {
		if stop.Err != nil || chat.HasLiveChatController(stop.SessionID) {
			t.Fatal(stop)
		}
	}
	// The real Chat sessions have exited, but the budget stop still needs
	// its durable acknowledgement before a project stop can trust it.
	for _, confirmed := range []bool{false, true} {
		if confirmed {
			if err := st.ConfirmTaskCostStop(ctx, budget); err != nil {
				t.Fatal(err)
			}
		}
		current, err := m.getRecord(ctx, orch.ID)
		if err != nil {
			t.Fatal(err)
		}
		results, err := m.StopAgents(WithAgentRevision(ctx, AgentRevision(current)), StopAgentsSelection{Scope: "project", ProjectID: "mer"})
		if err != nil || len(results) != 3 || results[0].Err != nil {
			t.Fatalf("project: %+v %v", results, err)
		}
		for _, row := range results[1:] {
			if !row.AlreadyStopped || (row.Err == nil) != confirmed {
				t.Fatalf("confirmed=%t row=%+v", confirmed, row)
			}
		}
	}
}
