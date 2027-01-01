package workqueue

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestEndedWorkWithoutPRHoldsLaneAndRecoversOnRealProgress(t *testing.T) {
	s, _, rt := fixture(t)
	first := add(t, s, "first", view(t, s).Lanes[0].ID)
	next := add(t, s, "next", first.LaneID)
	start(t, s)
	sweep(t, s, 3)
	i := read(t, s, first.ID)
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	rt.progress = map[string]Progress{i.ID: {State: "needs_attention", Boundary: "turn-1", Reason: missingPRAttention}}
	sweep(t, s, 20)
	if got := read(t, s, i.ID); got.Phase != "blocked" || got.Error != missingPRAttention {
		t.Fatal("idle missing PR was not surfaced", got)
	}
	if read(t, s, next.ID).State != "pending" || len(rt.notices) != 1 {
		t.Fatal("attention released the lane or duplicated a notice", rt.notices)
	}
	rt.progress[i.ID] = Progress{State: "active"}
	sweep(t, s, 2)
	if got := read(t, s, i.ID); got.Phase != "running" || got.Error != "" {
		t.Fatal("corrective work did not clear this attention state", got)
	}
	rt.progress[i.ID] = Progress{State: "needs_attention", Boundary: "turn-2", Reason: missingPRAttention}
	sweep(t, s, 10)
	if len(rt.notices) != 2 {
		t.Fatal("new ended work did not get its own notice", rt.notices)
	}
	rt.progress[i.ID] = Progress{State: "waiting"}
	sweep(t, s, 2)
	if read(t, s, i.ID).Phase != "running" {
		t.Fatal("observed PR did not resume milestone checks")
	}
	rt.ready[i.ID] = true
	sweep(t, s, 2)
	if read(t, s, i.ID).State != "completed" {
		t.Fatal("normal milestone completion was lost")
	}
}

func TestStopDuringProgressReadCannotRecordOrSendAttention(t *testing.T) {
	s, st, rt := fixture(t)
	i := add(t, s, "item", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	rt.progress = map[string]Progress{i.ID: {State: "needs_attention", Boundary: "turn", Reason: missingPRAttention}}
	rt.progressHook = func() {
		q := view(t, s).Queue
		if _, err := st.SetWorkQueueRunning(t.Context(), "p", q.Revision, false, "ready", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	sweep(t, s, 1)
	if got := read(t, s, i.ID); got.Error == missingPRAttention || len(rt.notices) != 0 {
		t.Fatal("Stop lost to late progress read", got, rt.notices)
	}
}

type progressStore struct {
	readyStore
	work   domain.CoordinationWork
	latest domain.ConversationTurn
}

func (s progressStore) LatestConversationTurn(context.Context, string) (domain.ConversationTurn, error) {
	return s.latest, nil
}

func (s progressStore) GetCoordinationWork(context.Context, string) (domain.CoordinationWork, bool, error) {
	return s.work, s.work.ID != "", nil
}

func (s progressStore) WorkQueueSupervisor(context.Context, string) (domain.SessionID, error) {
	return "orchestrator", nil
}

func TestProgressRequiresDurableCompletionAndSettledOwnership(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*readySessions, *progressStore)
		want   string
	}{
		{"ended without PR", func(*readySessions, *progressStore) {}, "needs_attention"},
		{"active lead", func(s *readySessions, _ *progressStore) { s.task.Activity.State = domain.ActivityActive }, "active"},
		{"stopped lead", func(s *readySessions, _ *progressStore) { s.task.Activity.State = domain.ActivityExited }, "unknown"},
		{"unknown lead", func(s *readySessions, _ *progressStore) { s.task.Activity.State = "" }, "unknown"},
		{"recovering controller", func(s *readySessions, _ *progressStore) { s.task.StatusReadiness = "checking" }, "unknown"},
		{"pending approval", func(s *readySessions, _ *progressStore) { s.task.Activity.State = domain.ActivityBlocked }, "unknown"},
		{"locked lead", func(s *readySessions, _ *progressStore) { s.task.TaskAgentLocked = true }, "unknown"},
		{"unsettled checkpoint", func(s *readySessions, _ *progressStore) { s.task.Metadata.ConversationCheckpointUnsettled = true }, "unknown"},
		{"unsettled turn", func(_ *readySessions, s *progressStore) { s.settled = false }, "active"},
		{"human turn running", func(s *readySessions, st *progressStore) {
			s.task.Mode = domain.SessionModeChat
			st.latest = domain.ConversationTurn{ID: "human", State: domain.TurnStateRunning}
		}, "active"},
		{"human interrupted", func(s *readySessions, st *progressStore) {
			s.task.Mode = domain.SessionModeChat
			st.latest = domain.ConversationTurn{ID: "human", State: domain.TurnStateInterrupted}
		}, "unknown"},
		{"active child", func(_ *readySessions, s *progressStore) {
			s.agents = append(s.agents, domain.SessionRecord{ID: "child", TaskParentID: "lead", Activity: domain.Activity{State: domain.ActivityActive}})
		}, "active"},
		{"callback pending", func(_ *readySessions, s *progressStore) { s.requests[0].WakeState = "pending" }, "active"},
		{"follow-up pending", func(_ *readySessions, s *progressStore) {
			s.requests = append(s.requests, domain.CoordinationWork{ID: "followup", Phase: "dispatching"})
		}, "active"},
		{"PR observed", func(s *readySessions, _ *progressStore) {
			s.task.PRs = []domain.PRFacts{{URL: "https://example.test/pr/1"}}
		}, "waiting"},
		{"CI pending", func(s *readySessions, _ *progressStore) { s.task.PRs = []domain.PRFacts{{CI: domain.CIPending}} }, "waiting"},
		{"CI failed", func(s *readySessions, _ *progressStore) { s.task.PRs = []domain.PRFacts{{CI: domain.CIFailing}} }, "needs_attention"},
		{"draft PR", func(s *readySessions, _ *progressStore) { s.task.PRs = []domain.PRFacts{{Draft: true}} }, "needs_attention"},
		{"closed unmerged PR", func(s *readySessions, _ *progressStore) { s.task.PRs = []domain.PRFacts{{Closed: true}} }, "needs_attention"},
		{"changes requested", func(s *readySessions, st *progressStore) {
			s.task.Mode = domain.SessionModeChat
			st.latest = domain.ConversationTurn{ID: "turn-1", State: domain.TurnStateCompleted}
			st.runtimeStore = eligibleFeedbackStore(nil)
			s.task.PRs = []domain.PRFacts{{Review: domain.ReviewChangesRequest}}
		}, "waiting"},
		{"merge conflicts", func(s *readySessions, _ *progressStore) {
			s.task.PRs = []domain.PRFacts{{Mergeability: domain.MergeConflicting}}
		}, "needs_attention"},
		{"review running", func(s *readySessions, st *progressStore) {
			s.task.PRs = []domain.PRFacts{{}}
			s.task.AutoReviewEnabled = true
			st.reviews = []domain.CurrentHeadReviewRun{{Status: domain.ReviewRunRunning}}
		}, "active"},
		{"review retry pending", func(s *readySessions, st *progressStore) {
			s.task.PRs = []domain.PRFacts{{}}
			s.task.AutoReviewEnabled = true
			st.reviews = []domain.CurrentHeadReviewRun{{Status: domain.ReviewRunFailed, FailedAutoRuns: 1}}
		}, "waiting"},
		{"review retries exhausted", func(s *readySessions, st *progressStore) {
			s.task.PRs = []domain.PRFacts{{}}
			s.task.AutoReviewEnabled = true
			st.reviews = []domain.CurrentHeadReviewRun{{Status: domain.ReviewRunFailed, FailedAutoRuns: domain.AutoReviewFailedRetryLimit}}
		}, "manual_intervention"},
		{"review requests changes", func(s *readySessions, st *progressStore) {
			s.task.Mode = domain.SessionModeChat
			st.latest = domain.ConversationTurn{ID: "turn-1", State: domain.TurnStateCompleted}
			st.runtimeStore = eligibleFeedbackStore(nil)
			s.task.PRs = []domain.PRFacts{{}}
			s.task.AutoReviewEnabled = true
			st.reviews = []domain.CurrentHeadReviewRun{{Status: domain.ReviewRunComplete, Verdict: domain.VerdictChangesRequested}}
		}, "waiting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := domain.CoordinationWork{ID: "queue-lead-item", Phase: "finished", Outcome: "completed", TargetTurnID: "turn-1", WakeState: "accepted"}
			st := progressStore{readyStore: readyStore{settled: true, requests: []domain.CoordinationWork{root}, agents: []domain.SessionRecord{{ID: "lead", Mode: domain.SessionModeChat}}}, work: root}
			sessions := readySessions{task: domain.Session{SessionRecord: domain.SessionRecord{ID: "lead", Activity: domain.Activity{State: domain.ActivityIdle}}, StatusReadiness: "ready"}}
			tc.change(&sessions, &st)
			got, err := (SessionRuntime{Sessions: sessions, Store: st}).Progress(t.Context(), domain.WorkQueueItem{ID: "item", LeadSessionID: "lead"})
			if err != nil || got.State != tc.want {
				t.Fatal(got, err)
			}
		})
	}
}

func TestQueueCIWatchDoesNotOwnConflicts(t *testing.T) {
	task := domain.Session{SessionRecord: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityIdle}},
		PRs: []domain.PRFacts{{URL: "pr", HeadSHA: "A", CI: domain.CIFailing, Mergeability: domain.MergeConflicting}}}
	plan := planSupervision(task, true, false).WithFeedback("")
	got := plan.Attention(domain.WorkQueueItem{}, task, true, domain.ConversationTurn{State: domain.TurnStateCompleted}, nil)
	if got.State != "needs_attention" || !strings.Contains(got.Reason, "merge conflicts") {
		t.Fatal("CI handling masked a conflict with no stackConflict watch", got)
	}
}

func TestQueueDecisionsIgnoreUnrelatedChanges(t *testing.T) {
	item := domain.WorkQueueItem{Attempt: "one"}
	task := domain.Session{SessionRecord: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityIdle}},
		PRs: []domain.PRFacts{{URL: "first", HeadSHA: "A", Mergeability: domain.MergeConflicting}, {URL: "second", HeadSHA: "B"}}}
	progress := func(turn string) Progress {
		plan := planSupervision(task, true, true).WithFeedback("")
		return plan.Attention(item, task, true, domain.ConversationTurn{ID: turn, State: domain.TurnStateCompleted}, []domain.CoordinationWork{{ID: turn}})
	}
	if got := progress("initial"); got.State != "waiting" {
		t.Fatal("duplicated workflow conflict guidance", got)
	}
	task.PRs[1].Draft = true
	p := progress("one")
	task.PRs[0].LastReviewAt = time.Now()
	task.PRs[1].CIChangedAt = time.Now()
	if got := progress("two"); p.State != "needs_attention" || got.Boundary == "" || p.Boundary != got.Boundary {
		t.Fatal("unrelated facts masked or duplicated a draft decision", p, got)
	}
	task.PRs[1].Closed = true
	if got := progress("three"); got.State != "needs_attention" || got.Boundary == p.Boundary {
		t.Fatal("missed a closed PR", got)
	}
}

func TestAttentionNoticeIsDurableAndHeldByQueueStop(t *testing.T) {
	s, st, _ := fixture(t)
	i := add(t, s, "item", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	i.OrchestratorID = coordinationActor(t, st)
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	rt := SessionRuntime{Store: st, Sessions: readySessions{task: domain.Session{Mode: domain.SessionModeChat}}, Coordination: coordination.New(coordination.Deps{Store: st})}
	progress := Progress{State: "needs_attention", Reason: missingPRAttention, Boundary: "stable-boundary"}
	for range 10 {
		if err := rt.NotifyAttention(t.Context(), i, progress); !errors.Is(err, errRecoveryPending) {
			t.Fatal(err)
		}
	}
	rows, err := st.ListOutstandingCoordinationWork(t.Context(), 100)
	if err != nil || len(rows) != 1 {
		t.Fatal("notice was not idempotent", len(rows), err)
	}
	owned, found, err := st.WorkQueueItemForRequest(t.Context(), rows[0].ID)
	if err != nil || !found || owned.ID != i.ID {
		t.Fatal("attention is not owned for Stop/cancel fencing", owned, found, err)
	}
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	held, err := s.HoldWork(t.Context(), rows[0])
	if err != nil || !held {
		t.Fatal("stopped queue could wake its orchestrator", held, err)
	}
}

func TestImplementationLegacyAttentionReceipt(t *testing.T) {
	s, st, _ := fixture(t)
	item := domain.WorkQueueItem{ID: "legacy-item", OrchestratorID: coordinationActor(t, st)}
	rt := SessionRuntime{Store: st, Coordination: coordination.New(coordination.Deps{Store: st})}
	p := Progress{State: "needs_attention", Boundary: "0123456789abcdef01234567", Reason: missingPRAttention}
	work, err := rt.Coordination.TrackQueueInput(t.Context(), attentionID(item.ID, p.Boundary), item.OrchestratorID, "[AO project work queue: review feedback — NO ACTION NEEDED]\nold notice")
	if err != nil {
		t.Fatal(err)
	}
	release, current, err := s.QueueNoticeGate(t.Context(), work)
	if err != nil || current {
		t.Fatal("legacy attention may be redelivered without an owner", err)
	}
	release()
	if rt.AttentionScheduled(t.Context(), item, p.Boundary) {
		t.Fatal("informational notice used as an actionable receipt")
	}
	if err := rt.notifyAttention(t.Context(), item, p); !errors.Is(err, errRecoveryPending) {
		t.Fatal(err)
	}
	if !rt.AttentionScheduled(t.Context(), item, p.Boundary) {
		t.Fatal("missed actionable fallback receipt")
	}
}

func TestTerminalAttentionPinsCLIAndWaitsForLead(t *testing.T) {
	s, st, _ := fixture(t)
	i := add(t, s, "item", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	i.OrchestratorID = coordinationActor(t, st)
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	rt := SessionRuntime{Store: st, Sessions: readySessions{task: domain.Session{Mode: domain.SessionModeTUI}},
		CLIPath: "/tmp/owner's build/ao", Coordination: coordination.New(coordination.Deps{Store: st})}
	if err := rt.NotifyAttention(t.Context(), i, Progress{Boundary: "turn", Reason: missingPRAttention}); !errors.Is(err, errRecoveryPending) {
		t.Fatal(err)
	}
	work, found, err := st.GetCoordinationWork(t.Context(), "queue-attention-"+i.ID+"-turn")
	if err != nil || !found {
		t.Fatal(work, found, err)
	}
	var input coordination.Input
	if err := json.Unmarshal([]byte(work.PayloadJSON), &input); err != nil {
		t.Fatal(err)
	}
	command, err := rt.cliCommand()
	if err != nil || !strings.Contains(input.Message, command+" work-queue inspect "+i.ID+" --summary") || !strings.Contains(input.Message, "--delivery queue") || !strings.Contains(input.Message, "Ask the human") || strings.Contains(input.Message, "completion callback") || len(input.Message) > 800 {
		t.Fatal("Terminal attention did not pin CLI supervision", input.Message, err)
	}
}

type queueMessageSink struct{ calls int }

func (m *queueMessageSink) Submit(context.Context, domain.SessionID, string, string, domain.SessionID, *domain.MessageMetadata) error {
	m.calls++
	return nil
}
func (m *queueMessageSink) Steer(context.Context, domain.SessionID, string, string, domain.SessionID, bool, *domain.MessageMetadata) (string, error) {
	m.calls++
	return "steered-turn", nil
}

func TestCorrectiveMessageHasDurableCompletionAndKeepsItsIdentity(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	caller, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindOrchestrator, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	sink := &queueMessageSink{}
	rt := SessionRuntime{Store: st, Coordination: coordination.New(coordination.Deps{Store: st, Messenger: sink})}
	// Long valid IDs also leave the derived corrective request ID within its 96-byte limit.
	i := domain.WorkQueueItem{ID: "wq-" + strings.Repeat("i", 48), ProjectID: domain.ProjectID(strings.Repeat("p", 170)), OrchestratorID: caller.ID, LeadSessionID: lead.ID, Settings: domain.WorkQueueSettings{AutoMerge: true}}
	first, err := rt.Message(t.Context(), i, "fix-pr", "Push this branch and open its PR.", "steer")
	if err != nil {
		t.Fatal(err)
	}
	var input coordination.Input
	if err := json.Unmarshal([]byte(first.PayloadJSON), &input); err != nil {
		t.Fatal(err)
	}
	if input.NotificationPolicy != "on-completion" || input.Operation != "steer" || input.TargetSessionID != lead.ID || !strings.Contains(input.Message, "Auto merge is enabled") {
		t.Fatal("lost saved scope or callback", input)
	}
	again, err := rt.Message(t.Context(), i, "fix-pr", "Push this branch and open its PR.", "steer")
	if err != nil || again.ID != first.ID || sink.calls != 1 {
		t.Fatal("exact retry repeated work", err, sink.calls)
	}
	if _, err := rt.Message(t.Context(), i, "fix-pr", "Different work", "steer"); err == nil {
		t.Fatal("changed request reused identity")
	}
	t.Run("completed Auto Merge follow-up", func(t *testing.T) {
		completed := i
		completed.State, completed.Outcome = "completed", "completed"
		work, err := rt.Message(t.Context(), completed, "post-merge", "Implement the follow-up.", "queue")
		if err != nil {
			t.Fatal(err)
		}
		var followup coordination.Input
		if err := json.Unmarshal([]byte(work.PayloadJSON), &followup); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Unless directed otherwise", "fresh branch from the current default", "open and claim a new PR in this session namespace", "Implement the follow-up."} {
			if !strings.Contains(followup.Message, want) {
				t.Errorf("completed-item message missing %q", want)
			}
		}
	})
	for _, tc := range []struct {
		name, delivery string
		projectLength  int
	}{
		{"long-queue", "queue", 170},
		{"long-steer", "steer", 170},
		{"oversized-queue", "queue", 8192},
		{"oversized-steer", "steer", 8192},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := i
			item.ProjectID = domain.ProjectID(strings.Repeat("p", tc.projectLength))
			message := strings.Repeat("x", 2048)
			calls := sink.calls
			work, err := rt.Message(t.Context(), item, "max-length-"+tc.name, message, tc.delivery)
			if err != nil {
				t.Fatalf("documented message budget failed (%d composed bytes): %v", len(domain.WorkQueueWorkflowInstructions(item)+"\n\nFollow-up:\n"+message), err)
			}
			var input coordination.Input
			if err := json.Unmarshal([]byte(work.PayloadJSON), &input); err != nil {
				t.Fatal(err)
			}
			if len(input.Message) > 4096 || !strings.HasSuffix(input.Message, "\n\nFollow-up:\n"+message) || sink.calls != calls+1 {
				t.Fatal("full operator message was not delivered within the transport budget", len(input.Message), sink.calls-calls)
			}
		})
	}
}

func TestSavedQueueLaunchRetainsLegacyBytesAndRejectsForeignOwnership(t *testing.T) {
	for _, tc := range []struct {
		name      string
		caller    domain.SessionID
		project   domain.ProjectID
		wantError bool
	}{
		{"legacy launch", "orchestrator", "p", false},
		{"foreign caller", "other", "p", true},
		{"foreign project", "orchestrator", "other", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			caller := coordinationActor(t, st)
			expected := caller
			if tc.caller == "other" {
				expected = coordinationActor(t, st)
			}
			payload, _ := json.Marshal(coordination.Input{CallerSessionID: caller, Operation: "spawn", NotificationPolicy: "on-completion", Spawn: &coordination.SpawnSpec{ProjectID: tc.project, Prompt: "Original brief before queue context was added"}})
			_, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: "queue-lead-item", CallerSessionID: caller, Operation: "spawn", PayloadJSON: string(payload), RequestHash: "legacy-hash", CreatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			saved, err := (SessionRuntime{Store: st}).Launch(t.Context(), domain.WorkQueueItem{ID: "item", ProjectID: "p", OrchestratorID: expected})
			if (err != nil) != tc.wantError {
				t.Fatal(saved, err)
			}
			if !tc.wantError && (saved.PayloadJSON != string(payload) || saved.RequestHash != "legacy-hash") {
				t.Fatal("upgrade rewrote accepted work", saved)
			}
		})
	}
}

func TestSupervisionRejectsForeignCallersAndStoppedQueue(t *testing.T) {
	s, st, rt := fixture(t)
	item := add(t, s, "item", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	item = read(t, s, item.ID)
	caller, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindOrchestrator, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	item.OrchestratorID = caller.ID
	item.LeadSessionID = lead.ID
	item.Phase = "running"
	if err := st.UpdateWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.SessionID{caller.ID, lead.ID} {
		if _, err := s.Inspect(t.Context(), item.ID, id); err != nil {
			t.Fatal("owned read rejected", id, err)
		}
	}
	if _, err := s.Inspect(t.Context(), item.ID, other.ID); err == nil {
		t.Fatal("unrelated read allowed")
	}
	for _, id := range []domain.SessionID{lead.ID, other.ID, ""} {
		if _, err := s.Message(t.Context(), item.ID, id, "fix", "continue", "queue"); err == nil {
			t.Fatal("unrelated correction allowed", id)
		}
	}
	if _, err := s.Message(t.Context(), item.ID, caller.ID, "fix", "continue", "queue"); err != nil {
		t.Fatal(err)
	}
	if rt.messages != 1 {
		t.Fatal("scope failure reached runtime", rt.messages)
	}
	blocked := read(t, s, item.ID)
	blocked.Phase, blocked.Error = "blocked", manualInterventionPrefix+"review failed"
	if err := st.UpdateWorkQueueItem(t.Context(), blocked); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Message(t.Context(), item.ID, caller.ID, "diagnose", "Investigate reviewer failure", "queue"); err == nil || rt.messages != 1 {
		t.Fatal("manual block accepted diagnostic followup", err, rt.messages)
	}
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Message(t.Context(), item.ID, caller.ID, "fix-2", "continue", "queue"); err == nil {
		t.Fatal("stopped queue accepted new work")
	}
	if rt.messages != 1 {
		t.Fatal("Stop did not fence correction", rt.messages)
	}
}

func TestIdleTUIReviewFeedbackRequiresManualIntervention(t *testing.T) {
	for _, nativeOnly := range []bool{false, true} {
		task := domain.Session{StatusReadiness: "ready", SessionRecord: domain.SessionRecord{ID: "lead", Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle}}, PRs: []domain.PRFacts{{ReviewComments: true}}}
		st := progressStore{}
		if nativeOnly {
			task.PRs[0].ReviewComments = false
			task.AutoReviewEnabled = true
			st.reviews = []domain.CurrentHeadReviewRun{{Status: domain.ReviewRunComplete, Verdict: domain.VerdictChangesRequested}}
		}
		rt := SessionRuntime{Sessions: readySessions{task: task}, Store: st}
		got, err := rt.Progress(t.Context(), domain.WorkQueueItem{ID: "item", LeadSessionID: "lead"})
		if err != nil || got.State != "manual_intervention" || !strings.Contains(got.Reason, "requires a Chat lead") {
			t.Fatalf("unsupported feedback hidden: %+v %v", got, err)
		}
	}
}
