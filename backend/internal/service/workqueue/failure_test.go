package workqueue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/notify"
	notificationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/notification"
)

type flakyRuntime struct {
	*fakeRuntime
	calls int
	fail  bool
}

func (r *flakyRuntime) Orchestrator(ctx context.Context, project domain.ProjectID) (domain.SessionID, error) {
	r.calls++
	if r.fail {
		return "", errors.New("provider unavailable")
	}
	return r.fakeRuntime.Orchestrator(ctx, project)
}

func TestRuntimeRetriesAreBoundedBackedOffAndDurable(t *testing.T) {
	for _, recovers := range []bool{true, false} {
		t.Run(map[bool]string{true: "transient", false: "persistent"}[recovers], func(t *testing.T) {
			s, st, rt := fixture(t)
			s.d.Notifications = notify.New(notify.Deps{Store: st})
			now := time.Now().UTC()
			s.d.Now = func() time.Time { return now }
			flaky := &flakyRuntime{fakeRuntime: rt, fail: true}
			s.d.Runtime = flaky
			i := add(t, s, "item", view(t, s).Lanes[0].ID)
			next := add(t, s, "next", i.LaneID)
			start(t, s)
			sweep(t, s, 2)
			if flaky.calls != 1 || read(t, s, i.ID).RuntimeFailures != 1 {
				t.Fatal("first failure not persisted", flaky.calls, read(t, s, i.ID))
			}
			s = New(s.d)
			sweep(t, s, 10)
			if flaky.calls != 1 {
				t.Fatal("restart/CDC bypassed backoff", flaky.calls)
			}
			now = now.Add(30 * time.Second)
			sweep(t, s, 1)
			if flaky.calls != 2 {
				t.Fatal("second attempt missing", flaky.calls)
			}
			flaky.fail = !recovers
			now = now.Add(60 * time.Second)
			sweep(t, s, 1)
			item := read(t, s, i.ID)
			if flaky.calls != 3 {
				t.Fatal("third attempt missing", flaky.calls)
			}
			if recovers {
				if item.Phase != "starting" || item.Error != "" || item.RuntimeFailures != 0 {
					t.Fatal("recovery did not clear retry state", item)
				}
			} else {
				if item.Phase != "blocked" || !strings.HasPrefix(item.Error, manualInterventionPrefix) || item.RuntimeFailures != runtimeRetryLimit {
					t.Fatal("persistent failure not blocked", item)
				}
				s = New(s.d)
				now = now.Add(time.Hour)
				sweep(t, s, 10)
				if flaky.calls != 3 || len(rt.notices) != 0 || rt.messages != 0 {
					t.Fatal("broken item spent more agent/runtime work", flaky.calls, rt.notices, rt.messages)
				}
				page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
				if err != nil || len(page.Notifications) != 1 || page.Notifications[0].Type != domain.NotificationWorkQueueFailed || page.Notifications[0].Target.Kind != notificationsvc.TargetWorkQueue {
					t.Fatal("human notice missing", page, err)
				}
			}
			if read(t, s, next.ID).State != "pending" || view(t, s).Queue.Error != "" {
				t.Fatal("retry released lane or poisoned entire queue")
			}
		})
	}
}

func TestBrokenReviewNeverWakesAgentsAndSurvivesQueueRestart(t *testing.T) {
	s, st, rt := fixture(t)
	s.d.Notifications = notify.New(notify.Deps{Store: st})
	i := add(t, s, "item", view(t, s).Lanes[0].ID)
	next := add(t, s, "next", i.LaneID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	rt.progress = map[string]Progress{i.ID: {State: "manual_intervention", Reason: manualInterventionPrefix + "review failed after three attempts"}}
	sweep(t, s, 10)
	item := read(t, s, i.ID)
	if item.Phase != "blocked" || len(rt.notices) != 0 || rt.messages != 0 || read(t, s, next.ID).State != "pending" {
		t.Fatal("failure delegated diagnosis or released lane", item, rt.notices)
	}
	// A late readiness fact and Stop/Start do not acknowledge a hard failure.
	rt.ready[i.ID] = true
	s = New(s.d)
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	if !strings.HasPrefix(read(t, s, i.ID).Error, manualInterventionPrefix) {
		t.Fatal("Stop lost hard-failure fact")
	}
	start(t, s)
	sweep(t, s, 10)
	if read(t, s, i.ID).Phase != "blocked" || rt.resumes != 0 {
		t.Fatal("queue restart resumed broken task", read(t, s, i.ID), rt.resumes)
	}
	// Attention notices saved by an older daemon cannot wake an orchestrator.
	runtime := SessionRuntime{Store: st}
	if err := runtime.NotifyAttention(t.Context(), item, rt.progress[i.ID]); err == nil {
		t.Fatal("manual failure could become an agent input")
	}
	id := "queue-attention-" + i.ID + "-old"
	caller := coordinationActor(t, st)
	if _, _, err := st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: id, CallerSessionID: caller, TargetSessionID: caller, Operation: "send", PayloadJSON: "{}", RequestHash: "old", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	held, err := s.HoldWork(t.Context(), domain.CoordinationWork{ID: id})
	if err != nil || !held {
		t.Fatal("late attention callback not held", held, err)
	}
	page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
	if err != nil || len(page.Notifications) != 1 || !strings.Contains(page.Notifications[0].Title, "manual intervention") {
		t.Fatal("human notification missing/duplicated", page, err)
	}
	if _, _, err := st.DeleteNotification(t.Context(), page.Notifications[0].ID); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	page, err = notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
	if err != nil || len(page.Notifications) != 0 {
		t.Fatal("dismissed failure resurrected", page, err)
	}
}

func TestReviewInfrastructureFailureTakesPriorityOverCodeFollowup(t *testing.T) {
	for _, ci := range []domain.CIState{domain.CIPassing, domain.CIFailing} {
		sessions := readySessions{task: domain.Session{SessionRecord: domain.SessionRecord{ID: "lead", AutoReviewEnabled: true, ReviewerHarness: domain.ReviewerCodex, Activity: domain.Activity{State: domain.ActivityIdle}}, PRs: []domain.PRFacts{{CI: ci}}}}
		st := progressStore{readyStore: readyStore{reviews: []domain.CurrentHeadReviewRun{{Harness: domain.ReviewerCodex, Status: domain.ReviewRunFailed, FailedAutoRuns: domain.AutoReviewFailedRetryLimit}}}}
		got, err := (SessionRuntime{Store: st, Sessions: sessions}).Progress(t.Context(), domain.WorkQueueItem{LeadSessionID: "lead"})
		if err != nil || got.State != "manual_intervention" || !strings.HasPrefix(got.Reason, manualInterventionPrefix) {
			t.Fatal(ci, got, err)
		}
	}
}

func TestFailedOwnedCallbackRequiresHumanWithoutWakingLead(t *testing.T) {
	s, st, rt := fixture(t)
	s.d.Notifications = notify.New(notify.Deps{Store: st})
	i := add(t, s, "callback", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	w := domain.CoordinationWork{ID: domain.WorkQueueLeadRequestID(i.ID), CallerSessionID: coordinationActor(t, st), Operation: "spawn", RequestHash: "failed", PayloadJSON: "{}", CreatedAt: time.Now()}
	if _, _, err := st.ReserveCoordinationWork(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCoordinationWork(t.Context(), w.ID, "failed", "", "provider crashed", time.Now()); err != nil {
		t.Fatal(err)
	}
	w, _, _ = st.GetCoordinationWork(t.Context(), w.ID)
	held, err := s.HoldWork(t.Context(), w)
	if err != nil || !held || !strings.HasPrefix(read(t, s, i.ID).Error, manualInterventionPrefix) {
		t.Fatal("failed callback was not diverted", held, err, read(t, s, i.ID))
	}
	if len(rt.notices) != 0 || rt.messages != 0 {
		t.Fatal("diagnostic work dispatched")
	}
	saved, _, err := st.GetCoordinationWork(t.Context(), w.ID)
	if err != nil || saved.WakeState != "unavailable" {
		t.Fatal("old failed callback was not retired", saved, err)
	}
	item := read(t, s, i.ID)
	if err := s.Retry(t.Context(), "p", item.ID, item.Revision); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	if read(t, s, i.ID).Phase == "blocked" {
		t.Fatal("human Retry replayed the failure")
	}
}

type flakyAttentionRuntime struct {
	*fakeRuntime
	progressErr, noticeErr     error
	progressCalls, noticeCalls int
}

func (r *flakyAttentionRuntime) Progress(ctx context.Context, item domain.WorkQueueItem) (Progress, error) {
	r.progressCalls++
	if r.progressErr != nil {
		return Progress{}, r.progressErr
	}
	return r.fakeRuntime.Progress(ctx, item)
}
func (r *flakyAttentionRuntime) NotifyAttention(ctx context.Context, item domain.WorkQueueItem, progress Progress) error {
	r.noticeCalls++
	if r.noticeErr != nil {
		return r.noticeErr
	}
	return r.fakeRuntime.NotifyAttention(ctx, item, progress)
}

func TestAttentionRuntimeRetriesRecoverOrEscalate(t *testing.T) {
	for _, stage := range []string{"progress", "notification"} {
		for _, outcome := range []string{"attention", "active", "persistent"} {
			t.Run(stage+"/"+outcome, func(t *testing.T) {
				s, _, base := fixture(t)
				now := time.Now().UTC()
				s.d.Now = func() time.Time { return now }
				i := add(t, s, "attention-retry", view(t, s).Lanes[0].ID)
				next := add(t, s, "next", i.LaneID)
				start(t, s)
				sweep(t, s, 3)
				i = read(t, s, i.ID)
				if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
					t.Fatal(err)
				}
				base.progress = map[string]Progress{i.ID: {State: "needs_attention", Boundary: "ended-turn", Reason: missingPRAttention}}
				sweep(t, s, 1)
				if read(t, s, i.ID).Phase != "blocked" {
					t.Fatal("attention was not saved before the failure")
				}
				flaky := &flakyAttentionRuntime{fakeRuntime: base}
				if stage == "progress" {
					flaky.progressErr = errors.New("progress unavailable")
				} else {
					flaky.noticeErr = errors.New("notice unavailable")
				}
				s.d.Runtime = flaky
				sweep(t, s, 1)
				if read(t, s, i.ID).RuntimeFailures != 1 {
					t.Fatal("first attention failure was not counted")
				}
				s = New(s.d)
				sweep(t, s, 3)
				if flaky.progressCalls != 1 {
					t.Fatal("restart bypassed attention retry backoff", flaky.progressCalls)
				}
				if outcome != "persistent" {
					flaky.progressErr, flaky.noticeErr = nil, nil
				}
				if outcome == "active" {
					base.progress[i.ID] = Progress{State: "active"}
				}
				now = now.Add(30 * time.Second)
				sweep(t, s, 1)
				item := read(t, s, i.ID)
				switch outcome {
				case "attention":
					if item.Phase != "blocked" || item.Error != missingPRAttention || item.RuntimeFailures != 0 || len(base.notices) != 1 {
						t.Fatal("attention delivery did not recover", item, base.notices)
					}
				case "active":
					if item.Phase != "running" || item.Error != "" || item.RuntimeFailures != 0 || len(base.notices) != 0 {
						t.Fatal("active lead stayed stranded after a transient error", item)
					}
				case "persistent":
					now = now.Add(60 * time.Second)
					sweep(t, s, 1)
					item = read(t, s, i.ID)
					if item.Phase != "blocked" || !strings.HasPrefix(item.Error, manualInterventionPrefix) || item.RuntimeFailures != runtimeRetryLimit {
						t.Fatal("attention failures did not exhaust their budget", item)
					}
					now = now.Add(time.Hour)
					sweep(t, s, 5)
					if flaky.progressCalls != runtimeRetryLimit || len(base.notices) != 0 {
						t.Fatal("broken attention kept retrying or woke an agent", flaky.progressCalls, base.notices)
					}
				}
				if read(t, s, next.ID).State != "pending" {
					t.Fatal("attention recovery released the lane")
				}
			})
		}
	}
}

func TestManualBlockSurvivesTransientStopFailure(t *testing.T) {
	s, _, rt := fixture(t)
	now := time.Now().UTC()
	s.d.Now = func() time.Time { return now }
	i := add(t, s, "stop-failure", view(t, s).Lanes[0].ID)
	next := add(t, s, "next", i.LaneID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	reason := manualInterventionPrefix + "review exhausted its retry budget"
	rt.progress = map[string]Progress{i.ID: {State: "manual_intervention", Reason: reason}}
	sweep(t, s, 1)
	rt.stopError = errors.New("provider stop temporarily unavailable")
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 1)
	stopped := read(t, s, i.ID)
	if stopped.Phase != "stopping" || !strings.HasPrefix(stopped.Error, reason) {
		t.Fatal("Stop failure erased the manual intervention fact", stopped)
	}
	sweep(t, s, 1)
	if read(t, s, i.ID).Revision != stopped.Revision {
		t.Fatal("unchanged Stop failure churned the saved state")
	}
	s = New(s.d)
	rt.stopError = nil
	now = now.Add(30 * time.Second)
	sweep(t, s, 1)
	if paused := read(t, s, i.ID); paused.Phase != "paused" || paused.Error != reason {
		t.Fatal("Stop recovery cleared or polluted the manual block", paused)
	}
	rt.ready[i.ID] = true
	start(t, s)
	sweep(t, s, 5)
	if item := read(t, s, i.ID); item.Phase != "blocked" || item.Error != reason || rt.resumes != 0 || len(rt.notices) != 0 || read(t, s, next.ID).State != "pending" {
		t.Fatal("Stop/Start bypassed human Retry", item, rt.resumes, rt.notices)
	}
}
