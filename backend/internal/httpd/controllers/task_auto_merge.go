package controllers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
)

// TaskAutoMergeStore reads effective policy and updates task-owned opt-in.
type TaskAutoMergeStore interface {
	TaskAutoMerge(context.Context, domain.SessionID) (domain.TaskAutoMerge, error)
	SetTaskAutoMerge(context.Context, domain.SessionID, bool, int64) (domain.TaskAutoMerge, error)
}

func (c *SessionsController) taskAutoMerge(w http.ResponseWriter, r *http.Request) {
	if c.AutoMerge == nil {
		envelope.WriteError(w, r, apierr.Conflict("AUTO_MERGE_UNAVAILABLE", "Daemon Auto Merge is unavailable", nil))
		return
	}
	var out domain.TaskAutoMerge
	var err error
	if r.Method == http.MethodPut {
		var in struct {
			Enabled  *bool  `json:"enabled"`
			Revision *int64 `json:"revision"`
		}
		if err := decodeJSONStrict(r, &in); err != nil || in.Enabled == nil || in.Revision == nil || *in.Revision < 0 {
			envelope.WriteError(w, r, apierr.Invalid("INVALID_AUTO_MERGE", "Explicit enabled and current revision are required", nil))
			return
		}
		if *in.Enabled {
			if guard, ok := c.Svc.(interface {
				TaskAgentMutationAllowed(context.Context, domain.SessionID) error
			}); ok {
				if err := guard.TaskAgentMutationAllowed(r.Context(), sessionID(r)); err != nil {
					if errors.Is(err, domain.ErrTaskAgentReadOnly) {
						envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "TASK_AGENT_READ_ONLY", err.Error(), nil)
					} else {
						envelope.WriteError(w, r, err)
					}
					return
				}
			}
		}
		out, err = c.AutoMerge.SetTaskAutoMerge(r.Context(), sessionID(r), *in.Enabled, *in.Revision)
	} else {
		out, err = c.AutoMerge.TaskAutoMerge(r.Context(), sessionID(r))
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = apierr.NotFound("TASK_NOT_FOUND", "Task not found")
	}
	if errors.Is(err, domain.ErrWorkQueueConflict) {
		err = apierr.Conflict("AUTO_MERGE_CONFLICT", "Policy changed or this task is managed by the work queue; refresh before editing", nil)
	}
	if errors.Is(err, domain.ErrTaskOperationActive) {
		err = apierr.Conflict("TASK_OPERATION_ACTIVE", err.Error(), nil)
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, out)
}
