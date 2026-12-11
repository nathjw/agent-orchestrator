package workqueue

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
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
