package controllers

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	workqueuesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
)

// WorkQueueService owns saved briefs and admission; controllers never run agents.
type WorkQueueService interface {
	ReadDraft(context.Context, domain.ProjectID, string, domain.SessionID) (domain.WorkQueueItem, error)
	EditDraft(context.Context, domain.ProjectID, string, domain.SessionID, workqueuesvc.AgentDraftEdit) (workqueuesvc.AgentDraftEditResult, error)
	DeleteDraft(context.Context, domain.ProjectID, string, domain.SessionID, int64) (workqueuesvc.AgentDraftDeleteResult, error)
	View(context.Context, domain.ProjectID) (domain.WorkQueueView, error)
	ReadAttachment(context.Context, domain.ProjectID, string, workqueuesvc.AttachmentReview) (workqueuesvc.AttachmentSnapshot, error)
	Item(context.Context, domain.ProjectID, string) (domain.WorkQueueItem, error)
	Raise(context.Context, domain.ProjectID, domain.SessionID, workqueuesvc.AgentDraftInput) (domain.WorkQueueItem, error)
	Create(context.Context, domain.ProjectID, workqueuesvc.ItemInput) (domain.WorkQueueItem, error)
	Edit(context.Context, domain.ProjectID, string, workqueuesvc.ItemInput) (domain.WorkQueueItem, error)
	Delete(context.Context, domain.ProjectID, string, int64) error
	Move(context.Context, domain.ProjectID, string, string, string, string, int64) error
	AddLane(context.Context, domain.ProjectID, string) (domain.WorkQueueLane, error)
	AddLaneWithConcurrency(context.Context, domain.ProjectID, string, int) (domain.WorkQueueLane, error)
	UpdateLane(context.Context, domain.WorkQueueLane, domain.WorkQueueLaneSettings) error
	RenameLane(context.Context, domain.ProjectID, string, string) error
	SetLanePaused(context.Context, domain.ProjectID, string, bool) error
	SetLaneConcurrency(context.Context, domain.ProjectID, string, int) error
	DeleteLane(context.Context, domain.ProjectID, string) error
	SetRunning(context.Context, domain.ProjectID, int64, bool) (domain.ProjectWorkQueue, error)
	Cancel(context.Context, domain.ProjectID, string, int64) error
	Retry(context.Context, domain.ProjectID, string, int64) error
	Launch(context.Context, string, string, domain.SessionID) (domain.WorkQueueItem, error)
	Presets(context.Context, domain.SessionID) ([]domain.AgentPreset, bool, error)
	Inspect(context.Context, string, domain.SessionID) (workqueuesvc.Inspection, error)
	Message(context.Context, string, domain.SessionID, string, string, string) (domain.CoordinationWork, error)
}

// WorkQueueController exposes authenticated queue administration and launch routes.
type WorkQueueController struct{ Svc WorkQueueService }

// Register mounts queue routes on the existing app API.
func (c *WorkQueueController) Register(r chi.Router) {
	r.Get("/projects/{projectId}/work-queue", c.view)
	r.Put("/projects/{projectId}/work-queue", c.running)
	r.Post("/projects/{projectId}/work-queue/lanes", c.lane)
	r.Put("/projects/{projectId}/work-queue/lanes/{laneId}", c.lane)
	r.Put("/projects/{projectId}/work-queue/lanes/{laneId}/settings", c.updateLane)
	r.Put("/projects/{projectId}/work-queue/lanes/{laneId}/paused", c.lanePaused)
	r.Put("/projects/{projectId}/work-queue/lanes/{laneId}/concurrency", c.laneConcurrency)
	r.Delete("/projects/{projectId}/work-queue/lanes/{laneId}", c.lane)
	r.Post("/projects/{projectId}/work-queue/raise", c.raise)
	r.Get("/projects/{projectId}/work-queue/drafts/{itemId}", c.draft)
	r.Put("/projects/{projectId}/work-queue/drafts/{itemId}", c.draft)
	r.Delete("/projects/{projectId}/work-queue/drafts/{itemId}", c.draft)
	r.Post("/projects/{projectId}/work-queue/items", c.item)
	r.Get("/projects/{projectId}/work-queue/items/{itemId}", c.item)
	r.Get("/projects/{projectId}/work-queue/items/{itemId}/attachment", c.attachment)
	r.Put("/projects/{projectId}/work-queue/items/{itemId}", c.item)
	r.Delete("/projects/{projectId}/work-queue/items/{itemId}", c.item)
	r.Post("/projects/{projectId}/work-queue/items/{itemId}/move", c.move)
	r.Post("/projects/{projectId}/work-queue/items/{itemId}/cancel", c.action)
	r.Post("/projects/{projectId}/work-queue/items/{itemId}/retry", c.action)
	r.Post("/work-queue/items/{itemId}/launch", c.launch)
	r.Get("/work-queue/items/{itemId}/inspect", c.inspect)
	r.Post("/work-queue/items/{itemId}/message", c.message)
	r.Get("/sessions/{sessionId}/work-queue-presets", c.presets)
}
func (c *WorkQueueController) available(w http.ResponseWriter, r *http.Request) bool {
	if c.Svc != nil {
		return true
	}
	apispec.NotImplemented(w, r, r.Method, r.URL.Path)
	return false
}
func queueProject(r *http.Request) domain.ProjectID {
	return domain.ProjectID(chi.URLParam(r, "projectId"))
}
func queueReply(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		envelope.WriteErrorWithCode(w, r, err, "WORK_QUEUE_FAILED", "Unable to update the work queue")
		return
	}
	envelope.WriteJSON(w, status, v)
}
func queueDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 196608)
	if err := decodeJSONStrict(r, v); err != nil {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_JSON", "Invalid work queue request", nil)
		return false
	}
	return true
}
func (c *WorkQueueController) view(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	v, err := c.Svc.View(r.Context(), queueProject(r))
	queueReply(w, r, 200, WorkQueueResponse(v), err)
}
func (c *WorkQueueController) running(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	var in WorkQueueRunningRequest
	if !queueDecode(w, r, &in) {
		return
	}
	if in.Revision < 1 {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_REVISION", "A queue revision is required", nil)
		return
	}
	v, err := c.Svc.SetRunning(r.Context(), queueProject(r), in.Revision, in.Running)
	queueReply(w, r, 202, WorkQueueStateResponse{Queue: v}, err)
}
func (c *WorkQueueController) item(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	p, id := queueProject(r), chi.URLParam(r, "itemId")
	var v domain.WorkQueueItem
	var err error
	status := 200
	switch r.Method {
	case http.MethodGet:
		v, err = c.Svc.Item(r.Context(), p, id)
	case http.MethodDelete:
		revision, _ := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
		err = c.Svc.Delete(r.Context(), p, id, revision)
		queueReply(w, r, 200, WorkQueueActionResponse{OK: err == nil}, err)
		return
	default:
		var in WorkQueueItemRequest
		r.Body = http.MaxBytesReader(w, r.Body, maxSpawnBodyBytes)
		if err := decodeJSONStrict(r, &in); err != nil {
			envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_JSON", "Invalid work queue request", nil)
			return
		}
		if in.Settings != nil && (in.Settings.WorkflowPublisher != nil || in.Settings.WorkflowPanelKey != "") && !allowWorkflowPublisher(w, r) {
			return
		}
		if !decodeQueueAttachments(w, r, in.Attachments) {
			return
		}

		if r.Method == http.MethodPost {
			status = 201
			v, err = c.Svc.Create(r.Context(), p, workqueuesvc.ItemInput(in))
		} else {
			v, err = c.Svc.Edit(r.Context(), p, id, workqueuesvc.ItemInput(in))
		}
	}
	queueReply(w, r, status, WorkQueueItemResponse{Item: v}, err)
}

func (c *WorkQueueController) attachment(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !c.available(w, r) {
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	revision, revErr := strconv.ParseInt(q.Get("revision"), 10, 64)
	created, timeErr := time.Parse(time.RFC3339Nano, q.Get("createdAt"))
	original := q.Get("original") == "true"
	fields := 3
	if len(q["original"]) == 1 && (original || q.Get("original") == "false") {
		fields++
	}
	if err != nil || revErr != nil || timeErr != nil || len(q) != fields || len(q["revision"]) != 1 ||
		len(q["createdAt"]) != 1 || len(q["attachmentId"]) != 1 || r.ContentLength != 0 {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_ATTACHMENT_REVIEW", "Provide createdAt, revision, attachmentId and optionally original", nil)
		return
	}
	review := WorkQueueAttachmentQuery{Original: original, CreatedAt: created, Revision: revision, AttachmentID: q.Get("attachmentId")}
	file, err := c.Svc.ReadAttachment(r.Context(), queueProject(r), chi.URLParam(r, "itemId"), workqueuesvc.AttachmentReview(review))
	if file.Stream != nil {
		defer file.Stream.Close()
	}
	if r.Context().Err() == context.Canceled {
		return
	}
	if err == nil {
		err = writeAttachment(w, r, file)
		if errors.Is(err, fs.ErrInvalid) {
			envelope.WriteAPIError(w, r, 409, "conflict", "WORK_QUEUE_ATTACHMENT_CHANGED", "Saved attachment no longer matches the reviewed file", nil)
			return
		}
	}
	if err != nil {
		envelope.WriteErrorWithCode(w, r, err, "WORK_QUEUE_ATTACHMENT_FAILED", "Unable to read the saved attachment")
	}
}

// Commit download headers only once the first block has passed its second
// integrity check. Until then the caller can still return a JSON error.
type attachmentWriter struct {
	w           http.ResponseWriter
	fingerprint string
	size        int64
	started     bool
}

func (a *attachmentWriter) Write(block []byte) (int, error) {
	if !a.started {
		h := a.w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", "attachment")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("ETag", strconv.Quote(a.fingerprint))
		h.Set("Content-Length", strconv.FormatInt(a.size, 10))
		a.started = true
	}
	return a.w.Write(block)
}

func writeAttachment(w http.ResponseWriter, r *http.Request, file workqueuesvc.AttachmentSnapshot) error {
	out := &attachmentWriter{w: w, fingerprint: file.Fingerprint, size: int64(len(file.Content))}
	if file.Stream != nil {
		out.size = file.Stream.Size
		err := file.Stream.Write(r.Context(), out)
		if err != nil && out.started {
			// A JSON error would corrupt the partially written attachment.
			panic(http.ErrAbortHandler)
		}
		return err
	}
	for len(file.Content) > 0 && r.Context().Err() == nil {
		n := min(len(file.Content), 64*1024)
		if _, err := out.Write(file.Content[:n]); err != nil {
			panic(http.ErrAbortHandler)
		}
		file.Content = file.Content[n:]
	}
	return nil
}

func (c *WorkQueueController) lane(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	p, id := queueProject(r), chi.URLParam(r, "laneId")
	if r.Method == http.MethodDelete {
		err := c.Svc.DeleteLane(r.Context(), p, id)
		queueReply(w, r, 200, WorkQueueActionResponse{OK: err == nil}, err)
		return
	}
	if r.Method == http.MethodPost {
		var in WorkQueueLaneCreateRequest
		if !queueDecode(w, r, &in) {
			return
		}
		var v domain.WorkQueueLane
		var err error
		if in.MaxConcurrency != nil {
			v, err = c.Svc.AddLaneWithConcurrency(r.Context(), p, in.Name, *in.MaxConcurrency)
		} else {
			v, err = c.Svc.AddLane(r.Context(), p, in.Name)
		}
		queueReply(w, r, 201, WorkQueueLaneResponse{Lane: v}, err)
		return
	}
	var in WorkQueueLaneRequest
	if !queueDecode(w, r, &in) {
		return
	}
	err := c.Svc.RenameLane(r.Context(), p, id, in.Name)
	queueReply(w, r, 200, WorkQueueActionResponse{OK: err == nil}, err)
}

func (c *WorkQueueController) updateLane(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	var in WorkQueueLaneUpdateRequest
	if !queueDecode(w, r, &in) {
		return
	}
	v := in.Reviewed
	if v.ProjectID != queueProject(r) || v.ID != chi.URLParam(r, "laneId") ||
		v.CreatedAt.IsZero() || v.Name == "" || v.MaxConcurrency < 1 || v.Paused == nil {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_LANE_REVIEW", "Provide the reviewed lane for this project", nil)
		return
	}
	reviewed := domain.WorkQueueLane{ProjectID: v.ProjectID, ID: v.ID, CreatedAt: v.CreatedAt, Name: v.Name, MaxConcurrency: v.MaxConcurrency, Paused: *v.Paused}
	var next domain.WorkQueueLaneSettings
	switch {
	case in.Paused != nil && in.Name == nil && in.MaxConcurrency == nil:
		next = domain.WorkQueueLaneSettings{Name: v.Name, MaxConcurrency: v.MaxConcurrency, Paused: *in.Paused}
	case in.Paused == nil && in.Name != nil && in.MaxConcurrency != nil:
		next = domain.WorkQueueLaneSettings{Name: *in.Name, MaxConcurrency: *in.MaxConcurrency, Paused: *v.Paused}
	default:
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_LANE_UPDATE", "Provide name and concurrency together or paused alone", nil)
		return
	}
	err := c.Svc.UpdateLane(r.Context(), reviewed, next)
	queueReply(w, r, 200, WorkQueueActionResponse{OK: err == nil}, err)
}

func (c *WorkQueueController) lanePaused(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	var in WorkQueueLanePauseRequest
	if !queueDecode(w, r, &in) {
		return
	}
	if in.Paused == nil {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_LANE_PAUSE", "A paused boolean is required", nil)
		return
	}
	err := c.Svc.SetLanePaused(r.Context(), queueProject(r), chi.URLParam(r, "laneId"), *in.Paused)
	queueReply(w, r, 200, WorkQueueActionResponse{OK: err == nil}, err)
}

func (c *WorkQueueController) laneConcurrency(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	var in WorkQueueLaneConcurrencyRequest
	if !queueDecode(w, r, &in) {
		return
	}
	if in.MaxConcurrency == nil {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_LANE_CONCURRENCY", "A max concurrency is required", nil)
		return
	}
	err := c.Svc.SetLaneConcurrency(r.Context(), queueProject(r), chi.URLParam(r, "laneId"), *in.MaxConcurrency)
	queueReply(w, r, 200, WorkQueueActionResponse{OK: err == nil}, err)
}

func (c *WorkQueueController) move(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	var in WorkQueueMoveRequest
	if !queueDecode(w, r, &in) {
		return
	}
	err := c.Svc.Move(r.Context(), queueProject(r), chi.URLParam(r, "itemId"), in.LaneID, in.BeforeID, in.AfterID, in.Revision)
	queueReply(w, r, 200, WorkQueueActionResponse{OK: err == nil}, err)
}
func (c *WorkQueueController) action(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	var in WorkQueueRevisionRequest
	if !queueDecode(w, r, &in) {
		return
	}
	p, id := queueProject(r), chi.URLParam(r, "itemId")
	var err error
	if strings.HasSuffix(r.URL.Path, "/cancel") {
		err = c.Svc.Cancel(r.Context(), p, id, in.Revision)
	} else {
		err = c.Svc.Retry(r.Context(), p, id, in.Revision)
	}
	queueReply(w, r, 202, WorkQueueActionResponse{OK: err == nil}, err)
}
func (c *WorkQueueController) launch(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	var in WorkQueueLaunchRequest
	if !queueDecode(w, r, &in) {
		return
	}
	v, err := c.Svc.Launch(r.Context(), chi.URLParam(r, "itemId"), in.Attempt, in.CallerSessionID)
	queueReply(w, r, 202, WorkQueueItemResponse{Item: v}, err)
}

func (c *WorkQueueController) inspect(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	out, err := c.Svc.Inspect(r.Context(), chi.URLParam(r, "itemId"), domain.SessionID(caller.From(r.Context())))
	response := WorkQueueInspectionResponse{Item: out.Item, Queue: out.Queue, Requests: out.Requests}
	response.Reviews = make([]WorkQueueReviewView, 0, len(out.Reviews))
	for _, review := range out.Reviews {
		response.Reviews = append(response.Reviews, WorkQueueReviewView{ID: review.ID, PRURL: review.PRURL, Harness: review.Harness, Status: review.Status, Verdict: review.Verdict, FailedAutoRuns: review.FailedAutoRuns, RetryBlocked: review.AutoRetryBlocked})
	}
	if out.Item.State == "in_progress" || (out.Item.Outcome == "completed" && out.Item.Settings.AutoMerge && !out.Item.CancelRequested) {
		response.Workflow = domain.WorkQueueWorkflowInstructions(out.Item)
	}
	if out.Lead != nil {
		view := sessionView(r, *out.Lead)
		response.Lead = &view
	}
	queueReply(w, r, 200, response, err)
}

func (c *WorkQueueController) message(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	var in WorkQueueMessageRequest
	if !queueDecode(w, r, &in) {
		return
	}
	work, err := c.Svc.Message(r.Context(), chi.URLParam(r, "itemId"), domain.SessionID(caller.From(r.Context())), in.RequestID, in.Message, in.Delivery)
	queueReply(w, r, 202, CoordinationWorkResponse{Request: work}, err)
}
func (c *WorkQueueController) presets(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	v, found, err := c.Svc.Presets(r.Context(), domain.SessionID(chi.URLParam(r, "sessionId")))
	queueReply(w, r, 200, WorkQueuePresetsResponse{Found: found, Agents: v}, err)
}

func (c *WorkQueueController) raise(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	var in WorkQueueAgentDraftRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxSpawnBodyBytes)
	if err := decodeDraftBody(r.Body, &in); err != nil {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_JSON", "Invalid agent draft request", nil)
		return
	}
	if !decodeQueueAttachments(w, r, in.Attachments) {
		return
	}
	v, err := c.Svc.Raise(r.Context(), queueProject(r), domain.SessionID(caller.From(r.Context())), workqueuesvc.AgentDraftInput(in))
	if caller.HasAutomationScope(r.Context()) {
		queueReply(w, r, 201, WorkQueueRaiseResponse{Receipt: v.DraftReceipt}, err)
		return
	}
	queueReply(w, r, 201, WorkQueueItemResponse{Item: v}, err)
}

func decodeQueueAttachments(w http.ResponseWriter, r *http.Request, attachments *[]workqueuesvc.AttachmentInput) bool {
	if attachments != nil {
		if len(*attachments) > maxAttachments {
			envelope.WriteAPIError(w, r, 400, "bad_request", "TOO_MANY_ATTACHMENTS", "too many attachments", nil)
			return false
		}
		total := 0
		for index := range *attachments {
			a := &(*attachments)[index]
			if a.Path != "" {
				continue
			}
			decoded, err := decodeAttachment(AttachmentInput{MimeType: a.MimeType, Data: a.Data}, maxAttachmentBytes)
			if err != nil {
				envelope.WriteAPIError(w, r, 400, "bad_request", err.code, err.message, nil)
				return false
			}
			total += len(decoded.Data)
			if total > maxAttachmentsBytes {
				envelope.WriteAPIError(w, r, 400, "bad_request", "ATTACHMENTS_TOO_LARGE", "attachments are too large", nil)
				return false
			}
			a.Content, a.Ext = decoded.Data, decoded.Ext
		}
	}
	return true
}

func (c *WorkQueueController) draft(w http.ResponseWriter, r *http.Request) {
	if !c.available(w, r) {
		return
	}
	project, id, actor := queueProject(r), chi.URLParam(r, "itemId"), domain.SessionID(caller.From(r.Context()))
	scheduled := caller.HasAutomationScope(r.Context()) && r.Method == http.MethodPut && actor != "" && string(actor) == caller.AgentSession(r.Context())
	if !scheduled && !caller.AgentScopeMatches(r.Context(), string(actor), string(project)) {
		envelope.WriteAPIError(w, r, 403, "forbidden", "WORK_QUEUE_AGENT_REQUIRED", "A scoped agent CLI connection in this project is required", nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		item, err := c.Svc.ReadDraft(r.Context(), project, id, actor)
		queueReply(w, r, 200, WorkQueueItemResponse{Item: item}, err)
	case http.MethodPut:
		var in WorkQueueDraftEditRequest
		r.Body = http.MaxBytesReader(w, r.Body, maxSpawnBodyBytes)
		if err := decodeDraftBody(r.Body, &in); err != nil {
			envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_JSON", "Invalid draft edit request", nil)
			return
		}
		if !decodeQueueAttachments(w, r, in.Attachments) {
			return
		}
		out, err := c.Svc.EditDraft(r.Context(), project, id, actor, workqueuesvc.AgentDraftEdit(in))
		response := WorkQueueDraftEditResponse{ChangedFields: out.ChangedFields}
		if scheduled {
			response.Receipt = out.Item.DraftReceipt
		} else {
			response.Item = &out.Item
		}
		queueReply(w, r, 200, response, err)
	case http.MethodDelete:
		revision, err := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
		if err != nil || revision < 1 || len(r.URL.Query()) != 1 || len(r.URL.Query()["revision"]) != 1 || r.ContentLength != 0 {
			envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_REVISION", "Only a positive revision query parameter is accepted", nil)
			return
		}
		out, err := c.Svc.DeleteDraft(r.Context(), project, id, actor, revision)
		queueReply(w, r, 200, WorkQueueDraftDeleteResponse(out), err)
	}
}
