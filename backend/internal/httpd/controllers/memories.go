package controllers

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/memories"
)

// MemoriesController serves host-qualified Markdown management requests.
type MemoriesController struct{ Svc *memories.Service }

// Register mounts the memory management routes.
func (c *MemoriesController) Register(r chi.Router) {
	r.Get("/memories", c.ready(c.collection))
	r.Get("/memories/file", c.ready(c.read))
	r.Put("/memories/file", c.ready(c.save))
	r.Post("/memories/delete", c.ready(c.delete))
	r.Post("/memories/sync", c.ready(c.sync))
}
func (c *MemoriesController) ready(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c.Svc == nil {
			envelope.WriteError(w, r, apierr.NotImplemented("MEMORIES_UNAVAILABLE", "Memory management is unavailable"))
			return
		}
		next(w, r)
	}
}
func (c *MemoriesController) collection(w http.ResponseWriter, r *http.Request) {
	value, err := c.Svc.Collection(r.Context(), r.URL.Query().Get("projectId"))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, MemoryCollectionResponse{Directory: value.Directory, Scope: value.Scope, Files: value.Files, Repository: value.Repository, SyncError: value.SyncError, LastSync: value.LastSync})
}
func memoryFileResponse(value memories.File) ManagedMemoryFileResponse {
	return ManagedMemoryFileResponse{Path: value.Path, Content: value.Content, Revision: value.Revision}
}
func (c *MemoriesController) read(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("directory") == "" {
		envelope.WriteError(w, r, apierr.Invalid("MEMORY_ROOT_REQUIRED", "The opened memory folder is required", nil))
		return
	}
	value, err := c.Svc.Read(r.Context(), q.Get("projectId"), q.Get("directory"), q.Get("path"))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, memoryFileResponse(value))
}
func (c *MemoriesController) save(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	var req SaveMemoryRequest
	if err := decodeJSONStrict(r, &req); err != nil || req.Content == nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_JSON", "A memory path, content and revision are required", nil))
		return
	}
	value, err := c.Svc.Save(r.Context(), req.ProjectID, req.Directory, req.Path, *req.Content, req.Revision)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, memoryFileResponse(value))
}
func (c *MemoriesController) delete(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var req DeleteMemoryRequest
	if err := decodeJSONStrict(r, &req); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_JSON", "Invalid memory deletion", nil))
		return
	}
	if err := c.Svc.Delete(r.Context(), req.ProjectID, req.Directory, req.Path, req.Revision); err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (c *MemoriesController) sync(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var req SyncMemoriesRequest
	if err := decodeJSONStrict(r, &req); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_JSON", "Invalid memory sync request", nil))
		return
	}
	if err := c.Svc.Sync(r.Context(), req.ProjectID, req.Directory); err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
