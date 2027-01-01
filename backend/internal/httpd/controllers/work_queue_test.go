package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	workqueuesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
)

type queueHTTPFake struct {
	WorkQueueService
	attachment     workqueuesvc.AttachmentSnapshot
	project        domain.ProjectID
	id, attempt    string
	caller         domain.SessionID
	input          workqueuesvc.ItemInput
	calls          int
	err            error
	inspection     *domain.WorkQueueItem
	paused         bool
	maxConcurrency int
}

func (f *queueHTTPFake) AddLane(ctx context.Context, project domain.ProjectID, name string) (domain.WorkQueueLane, error) {
	return f.AddLaneWithConcurrency(ctx, project, name, domain.DefaultWorkQueueLaneConcurrency)
}
func (f *queueHTTPFake) AddLaneWithConcurrency(_ context.Context, project domain.ProjectID, name string, maxConcurrency int) (domain.WorkQueueLane, error) {
	f.project, f.maxConcurrency = project, maxConcurrency
	f.calls++
	return domain.WorkQueueLane{ID: "lane", ProjectID: project, Name: name, MaxConcurrency: maxConcurrency}, f.err
}
func (f *queueHTTPFake) SetLaneConcurrency(_ context.Context, project domain.ProjectID, id string, maxConcurrency int) error {
	f.project, f.id, f.maxConcurrency = project, id, maxConcurrency
	f.calls++
	return f.err
}

func (f *queueHTTPFake) SetLanePaused(_ context.Context, project domain.ProjectID, id string, paused bool) error {
	f.project, f.id, f.paused = project, id, paused
	f.calls++
	return f.err
}

func TestWorkQueueHTTPLanePauseRequiresExplicitBooleanAndProjectScope(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	for _, body := range []string{`{}`, `{"paused":null}`, `{"paused":"true"}`, `{"paused":true,"projectId":"forged"}`} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/projects/p/work-queue/lanes/lane/paused", strings.NewReader(body)))
		if w.Code != 400 || f.calls != 0 {
			t.Fatal("invalid lane pause reached service", body, w.Code, f.calls)
		}
	}
	for _, paused := range []bool{true, false} {
		body := `{"paused":false}`
		if paused {
			body = `{"paused":true}`
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/projects/p/work-queue/lanes/lane/paused", strings.NewReader(body)))
		if w.Code != 200 || f.project != "p" || f.id != "lane" || f.paused != paused {
			t.Fatal("lane pause lost scope or state", w.Code, f)
		}
	}
	f.err = apierr.Conflict("WORK_QUEUE_CHANGED", "Refresh the queue", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/projects/p/work-queue/lanes/lane/paused", strings.NewReader(`{"paused":true}`)))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "WORK_QUEUE_CHANGED") {
		t.Fatal("lane pause lost error envelope", w.Code, w.Body.String())
	}
}

func TestWorkQueueHTTPLaneConcurrencyRequiresExplicitValueAndScope(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	for _, body := range []string{`{}`, `{"maxConcurrency":null}`, `{"maxConcurrency":"2"}`, `{"maxConcurrency":2,"projectId":"forged"}`} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/projects/p/work-queue/lanes/lane/concurrency", strings.NewReader(body)))
		if w.Code != 400 || f.calls != 0 {
			t.Fatal("invalid lane concurrency reached service", body, w.Code, f.calls)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/projects/p/work-queue/lanes/lane/concurrency", strings.NewReader(`{"maxConcurrency":5}`)))
	if w.Code != 200 || f.project != "p" || f.id != "lane" || f.maxConcurrency != 5 {
		t.Fatal("lane concurrency lost scope or state", w.Code, f)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/projects/p/work-queue/lanes", strings.NewReader(`{"name":"Wide","maxConcurrency":4}`)))
	if w.Code != 201 || f.project != "p" || f.maxConcurrency != 4 || !strings.Contains(w.Body.String(), `"maxConcurrency":4`) {
		t.Fatal("lane creation lost max concurrency", w.Code, w.Body.String(), f)
	}
	f.err = apierr.Conflict("WORK_QUEUE_CHANGED", "Refresh the queue", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/projects/p/work-queue/lanes/lane/concurrency", strings.NewReader(`{"maxConcurrency":3}`)))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "WORK_QUEUE_CHANGED") {
		t.Fatal("lane concurrency lost error envelope", w.Code, w.Body.String())
	}
}

func TestWorkQueueHTTPRenameRejectsConcurrencyFields(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/projects/p/work-queue/lanes/lane", strings.NewReader(`{"name":"Renamed","maxConcurrency":4}`)))
	if w.Code != 400 || f.calls != 0 {
		t.Fatal("rename accepted lane concurrency field", w.Code, f.calls, w.Body.String())
	}
}

func TestWorkflowPublisherQueueRequiresOperator(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		t.Run(method, func(t *testing.T) {
			f := &queueHTTPFake{}
			r := chi.NewRouter()
			r.Use(caller.Middleware)
			(&WorkQueueController{Svc: f}).Register(r)
			path, status := "/projects/p/work-queue/items", http.StatusCreated
			if method == http.MethodPut {
				path, status = path+"/item", http.StatusOK
			}
			send := func(session string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(method, path, strings.NewReader(`{"draft":false,"settings":{"workflowRef":"team.panel@1","autoReview":true,"workflowPublisher":{"id":7,"login":"owner"}}}`))
				if session != "" {
					req.Header.Set(caller.Header, session)
				}
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				return w
			}
			if w := send("agent"); w.Code != http.StatusForbidden || f.input.Settings != nil || !strings.Contains(w.Body.String(), "WORKFLOW_CONTROL") {
				t.Fatal("caller could confirm a publisher", w.Code, w.Body.String())
			}
			if w := send(""); w.Code != status || f.input.Settings == nil || f.input.Settings.WorkflowPublisher == nil || f.input.Settings.WorkflowPublisher.ID != 7 {
				t.Fatal("operator confirmation lost", w.Code, w.Body.String())
			}
		})
	}
}

func TestWorkQueueHTTPAcceptsParallelisable(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		path := "/projects/p/work-queue/items"
		status := 201
		if method == http.MethodPut {
			path += "/item"
			status = 200
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(`{"title":"Parallel work","prompt":"Run alongside","laneId":"lane","parallelisable":true,"revision":1}`)))
		if w.Code != status || f.input.Parallelisable == nil || !*f.input.Parallelisable || !strings.Contains(w.Body.String(), `"parallelisable":true`) {
			t.Fatal("parallelisable flag lost at HTTP boundary", method, w.Code, w.Body.String(), f.input)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/projects/p/work-queue/items", strings.NewReader(`{"title":"Plain work","prompt":"Run alone","laneId":"lane","parallelisable":"yes","clientRequestId":"plain"}`)))
	if w.Code != 400 {
		t.Fatal("malformed parallelisable accepted", w.Code)
	}
}

func (f *queueHTTPFake) Inspect(_ context.Context, id string, caller domain.SessionID) (workqueuesvc.Inspection, error) {
	f.id = id
	f.caller = caller
	f.calls++
	item := domain.WorkQueueItem{ID: id, State: "in_progress"}
	if f.inspection != nil {
		item = *f.inspection
	}
	return workqueuesvc.Inspection{Item: item, Requests: []domain.CoordinationWork{}}, f.err
}

func TestCompletedAutoMergeInspectionPreservesFollowupWorkflow(t *testing.T) {
	for _, tc := range []struct {
		name, outcome                            string
		autoMerge, cancelRequested, wantWorkflow bool
	}{
		{name: "merged", outcome: "completed", autoMerge: true, wantWorkflow: true},
		{name: "cancelled", outcome: "cancelled", autoMerge: true},
		{name: "cancellation requested", outcome: "completed", autoMerge: true, cancelRequested: true},
		{name: "manual merge", outcome: "completed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := domain.WorkQueueItem{
				ID: "item", State: "completed", Phase: "completed", Outcome: tc.outcome,
				Settings: domain.WorkQueueSettings{AutoMerge: tc.autoMerge}, CancelRequested: tc.cancelRequested,
			}
			r := chi.NewRouter()
			(&WorkQueueController{Svc: &queueHTTPFake{inspection: &item}}).Register(r)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/work-queue/items/item/inspect", nil))
			require.Equal(t, http.StatusOK, w.Code)
			var response WorkQueueInspectionResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			if tc.wantWorkflow {
				require.NotEmpty(t, response.Workflow)
				require.Equal(t, domain.WorkQueueWorkflowInstructions(item), response.Workflow)
			} else {
				require.Empty(t, response.Workflow)
			}
		})
	}
}

func (f *queueHTTPFake) Message(_ context.Context, id string, caller domain.SessionID, requestID, message, delivery string) (domain.CoordinationWork, error) {
	f.id = id
	f.caller = caller
	f.calls++
	return domain.CoordinationWork{ID: requestID, TargetSessionID: "saved-lead", RequestHash: "private-hash", PayloadJSON: "private-payload"}, f.err
}

func TestQueueSupervisionHTTPUsesCallerContextAndStrictMessages(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	r.Use(caller.Middleware)
	(&WorkQueueController{Svc: f}).Register(r)
	for _, body := range []string{`{"requestId":"fix","message":"continue","delivery":"queue","callerSessionId":"forged"}`, `{"requestId":"fix","message":"continue","delivery":"queue","targetSessionId":"other"}`} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/work-queue/items/item/message", strings.NewReader(body)))
		if w.Code != 400 || f.calls != 0 {
			t.Fatal("forged scope reached service", w.Code, f.calls)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		path := "/work-queue/items/item/inspect"
		body := ""
		if method == http.MethodPost {
			path = "/work-queue/items/item/message"
			body = `{"requestId":"fix","message":"continue","delivery":"queue"}`
		}
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set(caller.Header, "saved-orchestrator")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, request)
		if (w.Code != 200 && w.Code != 202) || f.caller != "saved-orchestrator" || strings.Contains(w.Body.String(), "private-") {
			t.Fatal("scope or redaction lost", w.Code, w.Body.String(), f.caller)
		}
	}
	f.err = apierr.Forbidden("WORK_QUEUE_SCOPE", "Unrelated session")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/work-queue/items/item/inspect", nil))
	if w.Code != 403 || !strings.Contains(w.Body.String(), "WORK_QUEUE_SCOPE") {
		t.Fatal("scope envelope lost", w.Code, w.Body.String())
	}
}

func (f *queueHTTPFake) Launch(_ context.Context, id, attempt string, caller domain.SessionID) (domain.WorkQueueItem, error) {
	f.id, f.attempt, f.caller = id, attempt, caller
	f.calls++
	return domain.WorkQueueItem{ID: id, Attempt: "private-token", DispatchID: "private-dispatch", CreationHash: "private-hash"}, f.err
}
func (f *queueHTTPFake) Cancel(_ context.Context, p domain.ProjectID, id string, _ int64) error {
	f.project = p
	f.id = id
	f.calls++
	return f.err
}
func TestWorkQueueHTTPFencesInternalStartupAndPreservesEnvelope(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	for _, body := range []string{`{"attempt":"token","callerSessionId":"orch","execute":"shell"}`, strings.Repeat("x", 200000)} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/work-queue/items/wq-item/launch", strings.NewReader(body)))
		if w.Code != 400 || f.calls != 0 {
			t.Fatal("invalid launch reached service", w.Code, f.calls)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/work-queue/items/wq-item/launch", strings.NewReader(`{"attempt":"token","callerSessionId":"orch"}`)))
	if w.Code != 202 || f.id != "wq-item" || f.attempt != "token" || f.caller != "orch" || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Code, w.Body.String())
	}
	f.err = apierr.Conflict("WORK_QUEUE_LAUNCH_FENCED", "Startup was stopped", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/work-queue/items/wq-item/launch", strings.NewReader(`{"attempt":"token","callerSessionId":"orch"}`)))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "WORK_QUEUE_LAUNCH_FENCED") {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestWorkQueueHTTPCancelKeepsProjectScope(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/projects/project/work-queue/items/item/cancel", strings.NewReader(`{"revision":3}`)))
	if w.Code != http.StatusAccepted || f.project != "project" || f.id != "item" {
		t.Fatal(w.Code, f.project, f.id)
	}
}

func (f *queueHTTPFake) Create(_ context.Context, project domain.ProjectID, in workqueuesvc.ItemInput) (domain.WorkQueueItem, error) {
	f.project = project
	f.input = in
	category := "other"
	if in.Category != nil {
		category = *in.Category
	}
	return domain.WorkQueueItem{Category: category, ID: "item", Title: in.Title, Prompt: in.Prompt, Draft: in.Draft != nil && *in.Draft, Parallelisable: in.Parallelisable != nil && *in.Parallelisable}, f.err
}
func (f *queueHTTPFake) Edit(ctx context.Context, project domain.ProjectID, _ string, in workqueuesvc.ItemInput) (domain.WorkQueueItem, error) {
	return f.Create(ctx, project, in)
}

func TestWorkQueueHTTPAcceptsAndReturnsTitle(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		path := "/projects/p/work-queue/items"
		if method == http.MethodPut {
			path += "/item"
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(`{"title":"Cancel safely","prompt":"Keep task history","laneId":"lane","revision":1}`)))
		if (w.Code != 200 && w.Code != 201) || f.project != "p" || !strings.Contains(w.Body.String(), `"title":"Cancel safely"`) || !strings.Contains(w.Body.String(), `"prompt":"Keep task history"`) {
			t.Fatal("title or prompt lost at HTTP boundary", w.Code, w.Body.String())
		}
	}
}

func TestWorkQueueHTTPAcceptsAndReturnsDraft(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		path := "/projects/p/work-queue/items"
		if method == http.MethodPut {
			path += "/item"
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(`{"prompt":"Plan first","laneId":"lane","draft":true,"revision":1}`)))
		if (w.Code != 200 && w.Code != 201) || !strings.Contains(w.Body.String(), `"draft":true`) {
			t.Fatal("draft lost at HTTP boundary", w.Code, w.Body.String())
		}
	}
}

func TestWorkQueueHTTPValidatesAttachmentUploads(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"upload", `{"mimeType":"text/plain","name":"spec.txt","data":"c3BlYw=="}`, 201},
		{"retained", `{"path":"attachment-saved.txt"}`, 201},
		{"base64", `{"mimeType":"text/plain","data":"not-base64"}`, 400},
		{"empty", `{"mimeType":"text/plain","data":""}`, 400},
		{"svg", `{"mimeType":" IMAGE/SVG+XML ","data":"c3BlYw=="}`, 400},
		{"forged decoded bytes", `{"content":"c3BlYw==","ext":".txt"}`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &queueHTTPFake{}
			r := chi.NewRouter()
			(&WorkQueueController{Svc: f}).Register(r)
			body := `{"clientRequestId":"file","laneId":"lane","prompt":"Implement","attachments":[` + tc.body + `]}`
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/projects/p/work-queue/items", strings.NewReader(body)))
			if w.Code != tc.status {
				t.Fatal(w.Code, w.Body.String())
			}
			if tc.name == "upload" && (f.input.Attachments == nil || string((*f.input.Attachments)[0].Content) != "spec" || (*f.input.Attachments)[0].Ext != ".txt") {
				t.Fatal("upload was not decoded", f.input)
			}
		})
	}
}

func TestWorkQueueHTTPAcceptsAndReturnsCategory(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		path := "/projects/p/work-queue/items"
		status := 201
		if method == http.MethodPut {
			path += "/item"
			status = 200
		}
		for _, category := range []string{"feature", "bug", "chore", "other"} {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(`{"category":"`+category+`","prompt":"Categorized work","laneId":"lane","revision":1}`)))
			if w.Code != status || f.input.Category == nil || *f.input.Category != category || !strings.Contains(w.Body.String(), `"category":"`+category+`"`) {
				t.Fatal(method, category, w.Code, w.Body.String(), f.input)
			}
		}
	}
}

func (f *queueHTTPFake) Raise(_ context.Context, project domain.ProjectID, actor domain.SessionID, in workqueuesvc.AgentDraftInput) (domain.WorkQueueItem, error) {
	f.project, f.caller = project, actor
	f.calls++
	f.input = workqueuesvc.ItemInput{Title: in.Title, Prompt: in.Description, LaneID: in.LaneID, Attachments: in.Attachments, DependencyIDs: in.DependencyIDs}
	return domain.WorkQueueItem{Draft: true, RaisedByAgent: &domain.WorkQueueAgent{SessionID: actor, Name: "Agent"}}, f.err
}

func TestQueueRaiseRestrictsFieldsAndUsesTransportCaller(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	r.Use(caller.Middleware)
	(&WorkQueueController{Svc: f}).Register(r)
	for _, field := range []string{`"settings":{}`, `"draft":false`, `"raisedByAgent":{"sessionId":"forged"}`, `"callerSessionId":"forged"`, `"state":"pending"`, `"revision":1`} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/projects/p/work-queue/raise", strings.NewReader(`{"clientRequestId":"proposal","description":"Fix reconnect",`+field+`}`)))
		if w.Code != 400 || f.calls != 0 {
			t.Fatal("unsafe field reached service", field, w.Code, f.calls)
		}
	}
	request := httptest.NewRequest(http.MethodPost, "/projects/p/work-queue/raise", strings.NewReader(`{"clientRequestId":"proposal","title":"Reconnect","description":"Fix reconnect","dependencyIds":["wq-a"],"laneId":"main","category":"bug","attachments":[{"name":"notes.txt","mimeType":"text/plain","data":"Tm90ZXM="}]}`))
	request.Header.Set(caller.Header, "agent-session")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, request)
	if w.Code != 201 || f.caller != "agent-session" || f.project != "p" || f.input.Prompt != "Fix reconnect" || len(f.input.DependencyIDs) != 1 || f.input.DependencyIDs[0] != "wq-a" || f.input.Attachments == nil || string((*f.input.Attachments)[0].Content) != "Notes" {
		t.Fatal(w.Code, w.Body.String(), f)
	}
	f.err = apierr.Forbidden("WORK_QUEUE_AGENT_REQUIRED", "A live agent is required")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/projects/p/work-queue/raise", strings.NewReader(`{"clientRequestId":"proposal","description":"Fix"}`)))
	if w.Code != 403 || !strings.Contains(w.Body.String(), "WORK_QUEUE_AGENT_REQUIRED") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestWorkQueueHTTPDependencyEditsPreserveOmissionAndClear(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	for _, tc := range []struct {
		body    string
		count   int
		omitted bool
	}{
		{`{"prompt":"Build","laneId":"lane","revision":1}`, 0, true},
		{`{"prompt":"Build","laneId":"lane","revision":1,"dependencyIds":[]}`, 0, false},
		{`{"prompt":"Build","laneId":"lane","revision":1,"dependencyIds":["a","b"]}`, 2, false},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/projects/p/work-queue/items/item", strings.NewReader(tc.body)))
		if w.Code != 200 || len(f.input.DependencyIDs) != tc.count || (f.input.DependencyIDs == nil) != tc.omitted {
			t.Fatalf("dependency intent lost: %s %d %+v", tc.body, w.Code, f.input)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/projects/p/work-queue/items/item", strings.NewReader(`{"prompt":"Build","laneId":"lane","dependencyIds":"a"}`)))
	if w.Code != 400 {
		t.Fatalf("malformed dependencies accepted: %d", w.Code)
	}
}

func (f *queueHTTPFake) ReadAttachment(context.Context, domain.ProjectID, string, workqueuesvc.AttachmentReview) (workqueuesvc.AttachmentSnapshot, error) {
	return f.attachment, f.err
}

func TestWorkQueueHTTPAttachmentStorageFailure(t *testing.T) {
	cause := &fs.PathError{Op: "open", Path: "private-store", Err: fs.ErrPermission}
	router := chi.NewRouter()
	(&WorkQueueController{Svc: &queueHTTPFake{err: cause}}).Register(router)
	req := httptest.NewRequest("GET", "/projects/p/work-queue/items/wq-item/attachment?revision=1&createdAt=2026-01-01T00:00:00Z&attachmentId=attachment-"+strings.Repeat("a", 64)+".txt", nil)
	req, captured := envelope.WithErrorCapture(req)
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusInternalServerError || !errors.Is(captured().Err, cause) {
		t.Fatal("storage failure did not retain its cause with HTTP 500")
	}
	body := res.Body.String()
	if !strings.Contains(body, "WORK_QUEUE_ATTACHMENT_FAILED") || strings.Contains(body, cause.Path) || res.Header().Get("ETag") != "" {
		t.Fatal("storage failure must return a sanitized API error without attachment headers")
	}
}

func TestWorkQueueHTTPAttachmentStreamFailure(t *testing.T) {
	const block = 64 << 10
	for _, tc := range []struct {
		name   string
		offset int64
		status int
		code   string
	}{
		{"changed first block", 0, 409, "WORK_QUEUE_ATTACHMENT_CHANGED"},
		{"read failure", -1, 500, "WORK_QUEUE_ATTACHMENT_FAILED"},
		{"changed second block", block, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			store := attachmentstore.New(dir)
			data := make([]byte, block+1)
			copy(data, "%PDF-1.7")
			file := attachmentstore.Uploaded("survey.pdf", "survey.pdf", "application/pdf", ".pdf", data).Saved
			require.NoError(t, store.PutCanonical(t.Context(), "item", file.Path, data))
			stream, err := store.OpenPreview(t.Context(), "item", file.Path, file)
			require.NoError(t, err)
			t.Cleanup(stream.Close)
			// Change the already verified descriptor before the controller starts streaming.
			path := filepath.Join(dir, "attachments", "item", file.Path)
			if tc.offset < 0 {
				require.NoError(t, os.Truncate(path, 0))
			} else {
				f, err := os.OpenFile(path, os.O_WRONLY, 0)
				require.NoError(t, err)
				_, err = f.WriteAt([]byte("!"), tc.offset)
				require.NoError(t, f.Close())
				require.NoError(t, err)
			}
			svc := &queueHTTPFake{attachment: workqueuesvc.AttachmentSnapshot{Stream: stream, Fingerprint: stream.Fingerprint}}
			router := chi.NewRouter()
			(&WorkQueueController{Svc: svc}).Register(router)
			req := httptest.NewRequest("GET", "/projects/p/work-queue/items/item/attachment?revision=1&createdAt=2026-01-01T00:00:00Z&attachmentId="+file.Path, nil)
			res := httptest.NewRecorder()
			if tc.status == 0 {
				require.PanicsWithValue(t, http.ErrAbortHandler, func() { router.ServeHTTP(res, req) })
				require.Equal(t, data[:block], res.Body.Bytes())
				return
			}
			router.ServeHTTP(res, req)
			require.Equal(t, tc.status, res.Code)
			require.Contains(t, res.Body.String(), tc.code)
			for _, header := range []string{"Content-Length", "ETag", "Content-Disposition"} {
				require.Empty(t, res.Header().Get(header))
			}
		})
	}
}
