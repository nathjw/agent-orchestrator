package controllers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	coordinationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

type coordinationHTTPFake struct {
	input coordinationsvc.Input
	work  domain.CoordinationWork
	err   error
	calls int
}

func (f *coordinationHTTPFake) Submit(_ context.Context, input coordinationsvc.Input) (domain.CoordinationWork, error) {
	f.calls++
	f.input = input
	return f.work, f.err
}

func (f *coordinationHTTPFake) Get(context.Context, string) (domain.CoordinationWork, error) {
	return f.work, f.err
}
func (f *coordinationHTTPFake) List(context.Context, domain.SessionID, int) ([]domain.CoordinationWork, error) {
	f.calls++
	return nil, f.err
}

func coordinationHTTPRouter(service CoordinationService) http.Handler {
	r := chi.NewRouter()
	(&CoordinationController{Svc: service}).Register(r)
	return r
}

func TestCoordinationHTTPSubmitMapsTypedRequestAndHidesInternalReplayData(t *testing.T) {
	fake := &coordinationHTTPFake{work: domain.CoordinationWork{ID: "r1", CallerSessionID: "p-1", TargetSessionID: "p-2", Phase: "pending", WakeState: "pending",
		PayloadJSON: `{"private":"prompt replay"}`, DispatchMessage: "private-dispatch-frame", RequestHash: "private-fingerprint", TargetNativeID: "private-provider-identity"}}
	response := httptest.NewRecorder()
	coordinationHTTPRouter(fake).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/work-requests", strings.NewReader(`{"requestId":"r1","callerSessionId":"p-1","notificationPolicy":"on-completion","operation":"spawn","spawn":{"taskType":"planning","projectId":"p","harness":"opencode-v2","mode":"chat","prompt":"Review concurrency","model":"local/model","effort":"max","approvalMode":"bypass-permissions","displayName":"Cross check"}}`)))
	if response.Code != http.StatusAccepted || fake.calls != 1 || fake.input.Spawn == nil || fake.input.Spawn.TaskType != domain.TaskPlanning || fake.input.Spawn.Effort != "max" || fake.input.Spawn.ApprovalMode != domain.PermissionModeBypassPermissions {
		t.Fatalf("typed work request lost settings: code=%d body=%s input=%+v", response.Code, response.Body.String(), fake.input)
	}
	if strings.Contains(response.Body.String(), "private") || !strings.Contains(response.Body.String(), `"targetSessionId":"p-2"`) {
		t.Fatalf("response exposed internal replay data or lost target: %s", response.Body.String())
	}
}

func TestCoordinationHTTPRejectsUnknownJSONBeforeService(t *testing.T) {
	fake := &coordinationHTTPFake{}
	response := httptest.NewRecorder()
	coordinationHTTPRouter(fake).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/work-requests", strings.NewReader(`{"requestId":"r1","unknownExecutionHook":"run"}`)))
	if response.Code != http.StatusBadRequest || fake.calls != 0 {
		t.Fatalf("unknown input reached service: code=%d calls=%d", response.Code, fake.calls)
	}
}

func TestCoordinationHTTPPreservesAcceptedRequestHandleOnRetryableFailure(t *testing.T) {
	fake := &coordinationHTTPFake{work: domain.CoordinationWork{ID: "durable-request"}, err: errors.New("delivery currently unavailable")}
	response := httptest.NewRecorder()
	coordinationHTTPRouter(fake).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/work-requests", strings.NewReader(`{"requestId":"durable-request"}`)))
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), `"code":"WORK_ACCEPTED_PENDING"`) || !strings.Contains(response.Body.String(), `"workRequestId":"durable-request"`) {
		t.Fatalf("accepted work looked unrecorded: code=%d body=%s", response.Code, response.Body.String())
	}
}

func TestCoordinationHTTPListValidationAndMissingRecordEnvelope(t *testing.T) {
	fake := &coordinationHTTPFake{}
	router := coordinationHTTPRouter(fake)
	for _, path := range []string{"/work-requests", "/work-requests?callerSessionId=p-1&limit=0", "/work-requests?callerSessionId=p-1&limit=1001", "/work-requests?callerSessionId=p-1&limit=bad"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusBadRequest || fake.calls != 0 {
			t.Fatalf("invalid list accepted: path=%s code=%d calls=%d", path, response.Code, fake.calls)
		}
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/work-requests?callerSessionId=p-1", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"requests":[]`) {
		t.Fatalf("empty history=%d %s", response.Code, response.Body.String())
	}
	fake.err = apierr.NotFound("WORK_REQUEST_NOT_FOUND", "Unknown work request")
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/work-requests/missing", nil))
	if response.Code != http.StatusNotFound || !strings.Contains(response.Body.String(), `"code":"WORK_REQUEST_NOT_FOUND"`) {
		t.Fatalf("missing work=%d %s", response.Code, response.Body.String())
	}
}

func TestCoordinationPurposeCannotSupplyProducerProvenance(t *testing.T) {
	for _, extra := range []string{`,"messageMetadata":{"version":1,"sourceKind":"work_result"}`, `,"producerMetadata":{"version":1}`, `,"purpose":{"intent":"guidance","sourceKind":"work_result"}`} {
		fake := &coordinationHTTPFake{}
		response := httptest.NewRecorder()
		coordinationHTTPRouter(fake).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/work-requests", strings.NewReader(`{"requestId":"r1","callerSessionId":"caller"`+extra+`}`)))
		if response.Code != http.StatusBadRequest || fake.calls != 0 {
			t.Fatalf("forged provenance reached producer: %s %d", extra, response.Code)
		}
	}
	fake := &coordinationHTTPFake{work: domain.CoordinationWork{ID: "r1"}}
	response := httptest.NewRecorder()
	coordinationHTTPRouter(fake).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/work-requests", strings.NewReader(`{"requestId":"r1","callerSessionId":"caller","purpose":{"intent":"guidance","summary":"Keep scope"}}`)))
	if response.Code != http.StatusAccepted || fake.input.Purpose.Intent != domain.MessageIntentGuidance || fake.input.Purpose.Summary != "Keep scope" || fake.input.ProducerMetadata != nil {
		t.Fatalf("input=%+v code=%d", fake.input, response.Code)
	}
}

func TestCoordinationHTTPMemoryIntent(t *testing.T) {
	for _, choice := range []string{"", "true", "false"} {
		t.Run(choice, func(t *testing.T) {
			fake := &coordinationHTTPFake{}
			field := ""
			if choice != "" {
				field = `,"useMemories":` + choice
			}
			response := httptest.NewRecorder()
			coordinationHTTPRouter(fake).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/work-requests", strings.NewReader(`{"requestId":"r1","callerSessionId":"p-1","notificationPolicy":"on-completion","operation":"spawn","spawn":{"taskParentId":"p-1","displayName":"Helper"`+field+`}}`)))
			if response.Code != http.StatusAccepted || fake.input.Spawn == nil {
				t.Fatalf("memory request rejected: %d %s", response.Code, response.Body.String())
			}
			got := fake.input.Spawn.UseMemories
			if choice == "" {
				if got != nil {
					t.Fatal("default lost")
				}
			} else if got == nil || *got != (choice == "true") {
				t.Fatalf("memory intent %s lost: %v", choice, got)
			}
		})
	}
}
