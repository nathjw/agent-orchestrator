package workqueue

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
)

type draftReviewRuntime struct {
	*fakeRuntime
	err   error
	calls int
}

func (r *draftReviewRuntime) ValidateReviewTarget(_ context.Context, project domain.ProjectID, review domain.ReviewLaunch) error {
	r.calls++
	if project != "p" || review.PR != "7" {
		return errors.New("wrong target")
	}
	return r.err
}
func TestReviewDraftValidatesProviderAndPreservesSettings(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	s, _, base := fixture(t)
	runtime := &draftReviewRuntime{fakeRuntime: base, err: errors.New("provider unavailable")}
	s.d.Runtime = runtime
	settings := settingsFixture()
	settings.TaskType = domain.TaskPRReview
	archive := false
	settings.Review = &domain.ReviewLaunch{PR: "7", Publish: false, AutoArchiveOnMerge: &archive}
	draft := true
	in := ItemInput{Title: "Test work", ClientRequestID: "review-create", LaneID: view(t, s).Lanes[0].ID, Prompt: "Check races", Draft: &draft, Settings: &settings}
	if _, err := s.Create(t.Context(), "p", in); err == nil {
		t.Fatal("unavailable target accepted")
	}
	runtime.err = nil
	item, err := s.Create(t.Context(), "p", in)
	if err != nil {
		t.Fatal(err)
	}
	saved := read(t, s, item.ID)
	if saved.Settings.Review == nil || saved.Settings.Review.PR != "7" || saved.Settings.Review.AutoArchiveOnMerge == nil || *saved.Settings.Review.AutoArchiveOnMerge {
		t.Fatal("settings lost", saved)
	}
	calls := runtime.calls
	if _, err = s.Create(t.Context(), "p", in); err != nil || runtime.calls != calls {
		t.Fatal("retry validated a different head", err)
	}
	runtime.err = errors.New("PR is closed")
	in.Revision = item.Revision
	if _, err = s.Edit(t.Context(), "p", item.ID, in); err == nil {
		t.Fatal("closed target accepted on edit")
	}
}

func TestDisabledPRReviewQueueAdmission(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, false)
	settings := settingsFixture()
	settings.TaskType = domain.TaskPRReview
	item := domain.WorkQueueItem{ID: "saved", Settings: settings}
	_, launchErr := (SessionRuntime{}).Launch(t.Context(), item)
	for _, err := range []error{settings.Validate(), launchErr} {
		if !errors.Is(err, domain.ErrTaskTypeIneligible) || !strings.Contains(err.Error(), "PR Review is temporarily disabled") {
			t.Fatalf("queue admission: %v", err)
		}
	}
}

func TestDisabledPRReviewKeepsSavedQueueItem(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	s, _, base := fixture(t)
	runtime := &draftReviewRuntime{fakeRuntime: base}
	s.d.Runtime = runtime
	settings := settingsFixture()
	settings.TaskType = domain.TaskPRReview
	settings.Review = &domain.ReviewLaunch{PR: "7"}
	in := ItemInput{Title: "Review", ClientRequestID: "saved", LaneID: view(t, s).Lanes[0].ID, Prompt: "Check races", Settings: &settings}
	item, err := s.Create(t.Context(), "p", in)
	if err != nil {
		t.Fatal(err)
	}

	testenv.SetPRReviewWorkflow(t, false)
	in.ClientRequestID = "new"
	_, createErr := s.Create(t.Context(), "p", in)
	in.Revision = item.Revision
	in.Settings = nil // An edit that keeps the saved workflow must still be rejected.
	_, editErr := s.Edit(t.Context(), "p", item.ID, in)
	saved := read(t, s, item.ID)
	if saved.Settings.TaskType != domain.TaskPRReview || saved.Settings.Review == nil || saved.Settings.Review.PR != "7" || saved.Revision != item.Revision {
		t.Fatalf("saved item changed: %+v", saved)
	}
	_, launchErr := (SessionRuntime{}).Launch(t.Context(), saved)
	for _, err := range []error{createErr, editErr, launchErr} {
		if err == nil || !strings.Contains(err.Error(), "PR Review is temporarily disabled") {
			t.Fatalf("expected disabled workflow: %v", err)
		}
	}
	if runtime.calls != 1 {
		t.Fatalf("unexpected provider lookups: %d", runtime.calls)
	}
}

func TestSchedulerSkipsDisabledPRReviewAtLaneHead(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	s, _, runtime := fixture(t)
	s.d.Runtime = &draftReviewRuntime{fakeRuntime: runtime}
	lane := view(t, s).Lanes[0].ID
	settings := settingsFixture()
	settings.TaskType = domain.TaskPRReview
	settings.Review = &domain.ReviewLaunch{PR: "7"}
	in := ItemInput{Title: "Review", ClientRequestID: "review", LaneID: lane, Prompt: "Check races", Settings: &settings}
	review, err := s.Create(t.Context(), "p", in)
	if err != nil {
		t.Fatal(err)
	}
	next := add(t, s, "next", lane)

	testenv.SetPRReviewWorkflow(t, false)
	start(t, s)
	sweep(t, s, 6)
	saved := read(t, s, review.ID)
	if saved.State != "pending" || saved.Revision != review.Revision || saved.Attempt != "" || saved.OrchestratorID != "" {
		t.Fatalf("disabled review was admitted: state=%s attempt=%q orchestrator=%q", saved.State, saved.Attempt, saved.OrchestratorID)
	}
	if got := read(t, s, next.ID); got.Phase != "running" || runtime.launches != 1 {
		t.Fatalf("eligible work blocked: phase=%s launches=%d", got.Phase, runtime.launches)
	}
	settings = settingsFixture()
	in.Revision = review.Revision
	if _, err := s.Edit(t.Context(), "p", review.ID, in); err != nil {
		t.Fatalf("cannot change the pending workflow: %v", err)
	}
}
