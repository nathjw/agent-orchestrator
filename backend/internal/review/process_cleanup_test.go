package review

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestPanelFailureDoesNotBlockUnrelatedReviewerRetirement(t *testing.T) {
	st := newSQLiteReviewStore(t)
	good, bad := liveWorker(), liveWorker()
	bad.ID = "mer-2"
	for _, worker := range []domain.SessionRecord{good, bad} {
		seedReviewWorker(t, st, worker)
	}
	now := time.Now().UTC()
	for _, worker := range []domain.SessionRecord{good, bad} {
		id := string(worker.ID) + "-review"
		if err := st.UpsertReview(t.Context(), domain.Review{ID: id, SessionID: worker.ID, ProjectID: worker.ProjectID,
			Harness: domain.ReviewerCodex, InterfaceMode: domain.ReviewerInterfaceChat,
			ProviderConversationID: id + "-native", ControllerGeneration: id + "-generation",
			ReviewerHandleID: reviewerChatHandlePrefix + id, ReviewerActivityState: domain.ActivityIdle,
			CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		run := domain.ReviewRun{ID: id + "-run", ReviewID: id, SessionID: worker.ID, Harness: domain.ReviewerCodex,
			BatchID: id + "-batch", PRURL: "https://github.com/o/r/pull/1", TargetSHA: "sha1",
			Status: domain.ReviewRunComplete, Body: "saved result", CreatedAt: now}
		if worker.ID == bad.ID {
			run.Status, run.PanelSnapshot = domain.ReviewRunRunning, "{"
		}
		if err := st.InsertReviewRun(t.Context(), run); err != nil {
			t.Fatal(err)
		}
	}
	launcher := &fakeLauncher{interfaceMode: domain.ReviewerInterfaceChat}
	engine := newEngineForTest(st, fakeSessions{rec: good, ok: true}, prAt("sha1"), fakeProjects{}, launcher)
	for range 2 {
		err := engine.ReconcileReviewPanels(t.Context())
		var malformed *json.SyntaxError
		if !errors.As(err, &malformed) {
			t.Fatalf("panel error was lost: %v", err)
		}
		retired, _, err := st.GetReviewByID(t.Context(), string(good.ID)+"-review")
		if err != nil || retired.ReviewerHandleID != "" || retired.ControllerGeneration != "" || retired.IsArchived || retired.ProviderConversationID == "" {
			t.Fatalf("failed panel blocked unrelated cleanup/history: %+v, %v", retired, err)
		}
		active, _, err := st.GetReviewByID(t.Context(), string(bad.ID)+"-review")
		if err != nil || active.ControllerGeneration == "" || active.ReviewerHandleID == "" {
			t.Fatalf("failed panel lost active ownership: %+v, %v", active, err)
		}
	}
	if launcher.destroyCalls != 1 {
		t.Fatalf("retirement was repeated: %d", launcher.destroyCalls)
	}
}

func TestUnverifiedReviewerBackgroundWorkRetainsOwnershipWithoutRecovery(t *testing.T) {
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	now := time.Now().UTC()
	review := domain.Review{ID: "unverified", SessionID: worker.ID, ProjectID: worker.ProjectID,
		Harness: domain.ReviewerCodex, InterfaceMode: domain.ReviewerInterfaceChat,
		ReviewerHandleID: reviewerChatHandlePrefix + "unverified", ReviewerActivityState: domain.ActivityIdle,
		ControllerGeneration: "surviving-generation", ProviderConversationID: "saved-native-thread", CreatedAt: now, UpdatedAt: now}
	if err := st.UpsertReview(t.Context(), review); err != nil {
		t.Fatal(err)
	}
	launcher := &fakeLauncher{interfaceMode: domain.ReviewerInterfaceChat, retireErr: ports.ErrChatRecoveryInconclusive}
	engine := newEngineForTest(st, fakeSessions{rec: worker, ok: true}, prAt("sha1"), fakeProjects{}, launcher)
	for _, sweep := range []func() error{
		func() error { return engine.RecoverChatReviewers(t.Context()) },
		func() error { return engine.ReconcileReviewPanels(t.Context()) },
	} {
		if err := sweep(); err != nil {
			t.Fatal(err)
		}
		saved, _, err := st.GetReviewByID(t.Context(), review.ID)
		if err != nil || saved.ControllerGeneration != review.ControllerGeneration || saved.ReviewerHandleID != review.ReviewerHandleID ||
			saved.ControllerError != "" || saved.ProviderConversationID != review.ProviderConversationID || launcher.restored || launcher.destroyed {
			t.Fatalf("unverified cleanup lost ownership or started a completed runtime: %+v, %v", saved, err)
		}
	}
}

func TestRecoverChatReviewersRetiresFinishedProviders(t *testing.T) {
	for _, status := range []domain.ReviewRunStatus{"", domain.ReviewRunComplete, domain.ReviewRunDelivered, domain.ReviewRunFailed, domain.ReviewRunCancelled, domain.ReviewRunRunning} {
		t.Run(string(status), func(t *testing.T) {
			review := domain.Review{ID: "saved-review", SessionID: "mer-1", Harness: domain.ReviewerCodex,
				InterfaceMode: domain.ReviewerInterfaceChat, ProviderConversationID: "native-thread",
				ReviewerHandleID: reviewerChatHandlePrefix + "saved-review", ReviewerActivityState: domain.ActivityIdle}
			st := &fakeStore{review: &review, recoverableReviews: []domain.Review{review}}
			if status != "" {
				st.runs = []domain.ReviewRun{{ID: "saved-run", ReviewID: review.ID, SessionID: review.SessionID, Harness: review.Harness, Status: status, Body: "saved result"}}
			}
			launcher := &fakeLauncher{interfaceMode: domain.ReviewerInterfaceChat, handle: review.ReviewerHandleID}
			eng := newEngineForTest(st, fakeSessions{rec: liveWorker(), ok: true}, prAt("sha1"), fakeProjects{}, launcher)
			if err := eng.RecoverChatReviewers(t.Context()); err != nil {
				t.Fatal(err)
			}
			if status == domain.ReviewRunRunning {
				if !launcher.restored || launcher.destroyed {
					t.Fatal("unfinished reviewer was not recovered")
				}
				return
			}
			if launcher.restored || !launcher.destroyed || launcher.destroyedHandle != review.ReviewerHandleID {
				t.Fatalf("finished reviewer runtime: restored=%v destroyed=%q", launcher.restored, launcher.destroyedHandle)
			}
			if st.review.ReviewerHandleID != "" || st.review.ReviewerActivityState != domain.ActivityExited || st.review.IsArchived || st.review.ProviderConversationID != "native-thread" {
				t.Fatalf("retirement lost history/surface or retained runtime: %+v", st.review)
			}
			if status != "" && (st.runs[0].Status != status || st.runs[0].Body != "saved result") {
				t.Fatalf("retirement changed saved result: %+v", st.runs[0])
			}
		})
	}
}

func TestReviewerCleanupRechecksInterfaceUnderWorkerLock(t *testing.T) {
	for _, recovery := range []bool{false, true} {
		t.Run(map[bool]string{false: "sweep", true: "recovery"}[recovery], func(t *testing.T) {
			candidate := domain.Review{ID: "changed-review", SessionID: "mer-1", Harness: domain.ReviewerCodex,
				InterfaceMode: domain.ReviewerInterfaceChat, ProviderConversationID: "old-chat"}
			current := candidate
			current.InterfaceMode, current.ProviderConversationID = domain.ReviewerInterfaceTUI, ""
			current.ReviewerHandleID, current.ReviewerActivityState = "terminal-generation", domain.ActivityIdle
			st := &fakeStore{review: &current, recoverableReviews: []domain.Review{candidate}}
			launcher := &fakeLauncher{}
			eng := newEngineForTest(st, fakeSessions{rec: liveWorker(), ok: true}, prAt("sha1"), fakeProjects{}, launcher)
			var err error
			if recovery {
				err = eng.RecoverChatReviewers(t.Context())
			} else {
				err = eng.reapFinishedChatReviewers(t.Context())
			}
			if err != nil || launcher.destroyed || launcher.restored || st.review.ReviewerHandleID != "terminal-generation" {
				t.Fatalf("stale Chat snapshot changed Terminal ownership: %+v, %v", st.review, err)
			}
		})
	}
}

func TestExplicitReviewerResumeIsBoundToLiveGeneration(t *testing.T) {
	for _, alive := range []bool{false, true} {
		t.Run(map[bool]string{false: "new launch", true: "already alive"}[alive], func(t *testing.T) {
			review := domain.Review{ID: "resumed", SessionID: "mer-1", Harness: domain.ReviewerCodex,
				InterfaceMode: domain.ReviewerInterfaceChat, ProviderConversationID: "native-thread",
				AgentSessionID: "native-thread", ReviewerActivityState: domain.ActivityExited}
			st := &fakeStore{review: &review, recoverableReviews: []domain.Review{review}, runs: []domain.ReviewRun{{
				ID: "pass-1", ReviewID: review.ID, SessionID: review.SessionID, Harness: review.Harness, Status: domain.ReviewRunComplete,
			}}}
			if alive {
				review.ReviewerHandleID = reviewerChatHandlePrefix + review.ID
				review.ReviewerLaunchID = "live-launch"
			}
			launcher := &fakeLauncher{alive: alive, interfaceMode: domain.ReviewerInterfaceChat, handle: reviewerChatHandlePrefix + review.ID}
			worker := liveWorker()
			worker.ReviewerHarness = domain.ReviewerCodex
			eng := newEngineForTest(st, fakeSessions{rec: worker, ok: true}, prAt("sha1"), fakeProjects{}, launcher)
			if _, err := eng.ResumeReviewer(t.Context(), worker.ID); err != nil {
				t.Fatal(err)
			}
			if err := eng.reapFinishedChatReviewers(t.Context()); err != nil || launcher.destroyed {
				t.Fatalf("explicit Resume was not preserved: %v", err)
			}
			st.runs = append(st.runs, domain.ReviewRun{ID: "pass-2", ReviewID: review.ID,
				SessionID: review.SessionID, Harness: review.Harness, Status: domain.ReviewRunComplete})
			if err := eng.reapFinishedChatReviewers(t.Context()); err != nil || launcher.destroyed {
				t.Fatalf("a reused automatic pass discarded the human follow-up: %v", err)
			}
			replacement := *st.review
			replacement.ReviewerLaunchID = "replacement"
			st.recoverableReviews = []domain.Review{replacement}
			if err := st.UpsertReview(t.Context(), replacement); err != nil {
				t.Fatal(err)
			}
			if err := eng.reapFinishedChatReviewers(t.Context()); err != nil || !launcher.destroyed || st.review.ReviewerHandleID != "" {
				t.Fatalf("explicit Resume retained a replacement generation: %v", err)
			}
		})
	}
}

func TestReviewerSwitchDoesNotGrantRetirementHold(t *testing.T) {
	for _, alive := range []bool{false, true} {
		t.Run(map[bool]string{false: "new launch", true: "already alive"}[alive], func(t *testing.T) {
			st := newSQLiteReviewStore(t)
			worker := liveWorker()
			worker.ReviewerHarness = domain.ReviewerCodex
			seedReviewWorker(t, st, worker)
			now := time.Now().UTC()
			review := domain.Review{ID: "switch-review", SessionID: worker.ID, ProjectID: worker.ProjectID,
				Harness: domain.ReviewerCodex, InterfaceMode: domain.ReviewerInterfaceChat,
				AgentSessionID: "native-thread", ProviderConversationID: "native-thread",
				ReviewerLaunchID: "existing-launch", CreatedAt: now, UpdatedAt: now}
			if alive {
				review.ReviewerHandleID = reviewerChatHandlePrefix + review.ID
			}
			if err := st.UpsertReview(t.Context(), review); err != nil {
				t.Fatal(err)
			}
			if err := st.InsertReviewRun(t.Context(), domain.ReviewRun{ID: "completed-switch", ReviewID: review.ID,
				SessionID: worker.ID, Harness: review.Harness, PRURL: "https://github.com/o/r/pull/1", TargetSHA: "sha1",
				Status: domain.ReviewRunComplete, Body: "saved report", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			launcher := &fakeLauncher{interfaceMode: domain.ReviewerInterfaceChat, alive: alive,
				handle: reviewerChatHandlePrefix + review.ID}
			engine := newEngineForTest(st, fakeSessions{rec: worker, ok: true}, prAt("sha1"), fakeProjects{}, launcher)
			if _, err := engine.SwitchReviewer(t.Context(), worker.ID, review.Harness, domain.AgentConfig{}); err != nil {
				t.Fatal(err)
			}
			if err := engine.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			saved, _, err := st.GetReviewByID(t.Context(), review.ID)
			if err != nil || saved.ReviewerHandleID != "" || saved.IsArchived || !launcher.destroyed {
				t.Fatalf("reviewer selection granted an interactive hold: %+v, %v", saved, err)
			}
		})
	}
}

func TestReviewSweepRetiresFinishedChatAfterTurnAndRetriesShutdown(t *testing.T) {
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	now := time.Now().UTC()
	review := domain.Review{ID: "finished-primary", SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: domain.ReviewerCodex,
		InterfaceMode: domain.ReviewerInterfaceChat, ProviderConversationID: "native-thread", ReviewerHandleID: reviewerChatHandlePrefix + "finished-primary",
		ControllerGeneration: "review-generation", ReviewerActivityState: domain.ActivityActive, CreatedAt: now, UpdatedAt: now}
	if err := st.UpsertReview(t.Context(), review); err != nil {
		t.Fatal(err)
	}
	run := domain.ReviewRun{ID: "report", ReviewID: review.ID, SessionID: worker.ID, BatchID: "batch", Harness: review.Harness,
		PRURL: "https://github.com/o/r/pull/1", TargetSHA: "sha1", Status: domain.ReviewRunComplete,
		Verdict: domain.VerdictApproved, Body: "saved approval", CreatedAt: now}
	if err := st.InsertReviewRun(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	launcher := &fakeLauncher{interfaceMode: domain.ReviewerInterfaceChat, chatBusy: true}
	eng := newEngineForTest(st, fakeSessions{rec: worker, ok: true}, prAt("sha1"), fakeProjects{}, launcher)
	if err := eng.ReconcileReviewPanels(t.Context()); err != nil || launcher.destroyed {
		t.Fatalf("stopped reviewer before its final response ended: %v", err)
	}
	launcher.chatBusy = false
	launcher.destroyErr = errors.New("host still alive")
	if err := eng.ReconcileReviewPanels(t.Context()); !errors.Is(err, launcher.destroyErr) {
		t.Fatalf("unconfirmed shutdown = %v", err)
	}
	saved, _, err := st.GetReviewByID(t.Context(), review.ID)
	if err != nil || saved.ReviewerHandleID != review.ReviewerHandleID || saved.ReviewerActivityState != domain.ActivityActive || saved.ControllerGeneration != review.ControllerGeneration {
		t.Fatalf("failed shutdown lost runtime ownership: %+v, %v", saved, err)
	}
	launcher.destroyErr = nil
	if err := eng.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	saved, _, err = st.GetReviewByID(t.Context(), review.ID)
	if err != nil || saved.ReviewerHandleID != "" || saved.ControllerGeneration != "" || saved.IsArchived || saved.ProviderConversationID != review.ProviderConversationID {
		t.Fatalf("confirmed shutdown retained ownership or lost history: %+v, %v", saved, err)
	}
	listed, err := eng.List(t.Context(), worker.ID)
	if err != nil || len(listed.ActiveReviewers) != 1 || len(listed.Runs) != 1 || listed.Runs[0].Body != run.Body {
		t.Fatalf("retired reviewer history unavailable: %+v, %v", listed, err)
	}
	if err := eng.ReconcileReviewPanels(t.Context()); err != nil || launcher.destroyCalls != 2 {
		t.Fatalf("settled reviewer shutdown repeated: calls=%d, err=%v", launcher.destroyCalls, err)
	}
}
