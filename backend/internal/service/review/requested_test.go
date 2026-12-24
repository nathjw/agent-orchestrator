package review

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
)

type requestedStore struct {
	*fakeStore
	ports.ReviewTargetStore
	record           *domain.SessionRecord
	request          domain.ReviewRequest
	publicationID    string
	publicationError string
}

func (s *requestedStore) GetSession(_ context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	if s.record != nil {
		return *s.record, true, nil
	}
	return domain.SessionRecord{ID: id, TaskType: domain.TaskPRReview, TaskLifecycle: domain.TaskOpen, AutoInjectReview: true, Metadata: domain.SessionMetadata{WorkspacePath: "/repo"}}, true, nil
}
func (s *requestedStore) GetReviewRequest(_ context.Context, id string) (domain.ReviewRequest, bool, error) {
	return s.request, s.request.ID == id, nil
}
func (s *requestedStore) RecordReviewPublication(_ context.Context, _ string, id, message string) error {
	s.publicationID = id
	s.publicationError = message
	return nil
}
func TestRequestedReviewPublicationFailureAndInternalCompletion(t *testing.T) {
	for _, tc := range []struct {
		name      string
		publish   bool
		id        string
		verifyErr error
		status    domain.ReviewRunStatus
		wantErr   bool
	}{
		{"internal changes requested", false, "", nil, domain.ReviewRunRunning, false},
		{"publication absent", true, "", nil, domain.ReviewRunRunning, true},
		{"publication uncertain", true, "42", errors.New("provider unavailable"), domain.ReviewRunRunning, true},
		{"publication verified", true, "42", nil, domain.ReviewRunRunning, false},
		{"cancelled", true, "42", nil, domain.ReviewRunCancelled, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &requestedStore{fakeStore: &fakeStore{ok: true, run: domain.ReviewRun{ID: "request", SessionID: "task", Status: tc.status, TargetSHA: "sha1"}}, request: domain.ReviewRequest{ID: "request", Publish: tc.publish}}
			svc := New(nil, st, WithPublicationVerifier(func(_ context.Context, run domain.ReviewRun, id string, _ ports.SCMReviewPublicationVerifier) error {
				if run.TargetSHA != "sha1" {
					t.Fatal("lost target SHA")
				}
				return tc.verifyErr
			}))
			run, err := svc.Submit(t.Context(), "task", "request", domain.VerdictChangesRequested, "findings", tc.id)
			if (err != nil) != tc.wantErr {
				t.Fatalf("run=%+v err=%v", run, err)
			}
			if !tc.wantErr && (run.Status != domain.ReviewRunComplete || run.AutoInjectReview || run.GithubReviewID != tc.id) {
				t.Fatalf("wrong result: %+v", run)
			}
			if tc.wantErr && st.updateCalls != 0 {
				t.Fatal("failed or cancelled review completed")
			}
			if tc.verifyErr != nil && (st.publicationID != "42" || st.publicationError == "") {
				t.Fatal("uncertain publication evidence lost")
			}
			if len(st.autoInjectSets) != 0 {
				t.Fatal("review enabled fixing")
			}
		})
	}
}

func (s *requestedStore) ListPendingReviewRequests(context.Context) ([]domain.ReviewRequest, error) {
	return []domain.ReviewRequest{s.request}, nil
}
func (s *requestedStore) FailReviewRequest(_ context.Context, _ string, state, message string) error {
	s.request.Status = state
	s.request.Error = message
	return nil
}

func TestRequestedReviewDispatchRetainsHoldsAndBoundsFailures(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	for _, err := range []error{domain.ErrTaskUnsettled, domain.ErrTaskCostLimitReached, domain.ErrTaskOperationActive, errors.New("launcher unavailable")} {
		st := &requestedStore{fakeStore: &fakeStore{}, request: domain.ReviewRequest{ID: "request", TaskID: "task", Status: "pending"}}
		svc := New(nil, st)
		calls := 0
		svc.engineTrigger = func(context.Context, domain.SessionID, reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
			calls++
			return reviewcore.TriggerResult{}, err
		}
		if e := svc.reconcileRequestedReviews(t.Context()); e != nil {
			t.Fatal(e)
		}
		want := "pending"
		if err.Error() == "launcher unavailable" {
			want = "failed"
		}
		if calls != 1 || st.request.Status != want {
			t.Fatalf("dispatch %v: %+v", err, st.request)
		}
	}
}

func TestInitialReviewWaitsForCommittedWorkspace(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	for _, state := range []string{"provisioning", "uncommitted", "failed", "ready"} {
		t.Run(state, func(t *testing.T) {
			rec := domain.SessionRecord{ID: "task", TaskType: domain.TaskPRReview, Metadata: domain.SessionMetadata{WorkspacePath: "/repo"}, ClientRequestID: "create", ClientRequestCommitted: true}
			switch state {
			case "provisioning":
				rec.ProvisionState = domain.SessionProvisionProvisioning
			case "uncommitted":
				rec.ClientRequestCommitted = false
			case "failed":
				rec.ProvisionState = domain.SessionProvisionFailed
			}
			st := &requestedStore{fakeStore: &fakeStore{}, record: &rec, request: domain.ReviewRequest{ID: "request", TaskID: "task", Status: "pending"}}
			svc := New(nil, st)
			calls := 0
			svc.engineTrigger = func(context.Context, domain.SessionID, reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
				calls++
				return reviewcore.TriggerResult{}, nil
			}
			if err := svc.reconcileRequestedReviews(t.Context()); err != nil {
				t.Fatal(err)
			}
			if (calls == 1) != (state == "ready") {
				t.Fatal("review raced creation", calls, state)
			}
			if state == "failed" && st.request.Status != "failed" {
				t.Fatal("provision failure left review pending")
			}
		})
	}
}

func TestDisabledPRReviewCancelsPendingAndRejectsNewPass(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, false)
	st := &requestedStore{fakeStore: &fakeStore{}, request: domain.ReviewRequest{ID: "request", TaskID: "task", Status: "pending"}}
	svc := New(nil, st, WithReviewTargetResolver(func(context.Context, domain.SessionID, string, string, bool) (domain.ReviewRequest, error) {
		t.Fatal("resolved a new review")
		return domain.ReviewRequest{}, nil
	}))
	svc.engineTrigger = func(context.Context, domain.SessionID, reviewcore.TriggerOptions) (reviewcore.TriggerResult, error) {
		t.Fatal("dispatched a pending review")
		return reviewcore.TriggerResult{}, nil
	}
	_, err := svc.TriggerRequested(t.Context(), "task", TriggerRequest{RequestID: "new"})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "PR Review is temporarily disabled") {
		t.Fatalf("new pass: %v", err)
	}
	if err := svc.reconcileRequestedReviews(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st.request.Status != "cancelled" || st.request.Error != "PR Review workflow is temporarily disabled" {
		t.Fatalf("pending request: %+v", st.request)
	}
}
