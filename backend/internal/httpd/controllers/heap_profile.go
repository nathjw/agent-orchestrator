package controllers

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/requestscope"
)

type HeapProfileService interface {
	Start(owner string) (HeapProfileStatus, error)
	Stop(owner string) (HeapProfileStatus, error)
	Status() HeapProfileStatus
}

type HeapProfileController struct {
	Service HeapProfileService
	Local   func(*http.Request) bool
}

func (c HeapProfileController) Register(r chi.Router) {
	const path = "/dev/heap-profile"
	r.Post(path, c.handle)
	r.Get(path, c.handle)
	r.Delete(path, c.handle)
}

func (c HeapProfileController) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	owner := caller.AgentSession(ctx)
	if c.Local == nil || !c.Local(r) || requestscope.IsLAN(ctx) || caller.HasAutomationScope(ctx) ||
		(caller.HasAgentScope(ctx) && (owner == "" || owner != caller.From(ctx))) ||
		(!caller.HasAgentScope(ctx) && (owner != "" || r.Header.Get(caller.Header) != "")) {
		envelope.WriteAPIError(w, r, 403, "forbidden", "HEAP_LOCAL_ONLY", "Use the local AO CLI to manage heap profiling", nil)
		return
	}
	if r.ContentLength != 0 || r.URL.RawQuery != "" {
		envelope.WriteAPIError(w, r, 400, "validation", "HEAP_BAD_REQUEST", "Heap profiling accepts no parameters or body", nil)
		return
	}
	if c.Service == nil {
		envelope.WriteAPIError(w, r, 503, "unavailable", "HEAP_UNAVAILABLE", "Heap profiling is unavailable", nil)
		return
	}

	var status HeapProfileStatus
	var err error
	switch r.Method {
	case http.MethodPost:
		status, err = c.Service.Start(owner)
	case http.MethodDelete:
		status, err = c.Service.Stop(owner)
	default:
		status = c.Service.Status()
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, status)
}
