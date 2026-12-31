package controllers

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

// TaskAgentMutationGuard covers the whole session API, including commands owned
// by other controllers. Reads remain available; terminal keystrokes are fenced
// separately at the runtime's session input lease.
func (c *SessionsController) TaskAgentMutationGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c != nil && caller.AgentSession(r.Context()) != "" {
			if guard, ok := c.Svc.(interface {
				CheckAgentRoute(context.Context, string, string) error
			}); ok {
				if err := guard.CheckAgentRoute(r.Context(), r.Method, r.URL.RequestURI()); err != nil {
					envelope.WriteError(w, r, err)
					return
				}
			}
		}
		if c == nil || c.Svc == nil || r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		parts := strings.Split(strings.Trim(r.URL.EscapedPath(), "/"), "/")
		if len(parts) < 4 || parts[0] != "api" || parts[1] != "v1" || parts[2] != "sessions" {
			next.ServeHTTP(w, r)
			return
		}
		if len(parts) == 4 && parts[3] == "cleanup" {
			next.ServeHTTP(w, r)
			return
		}
		id, err := url.PathUnescape(parts[3])
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		if strings.ContainsAny(id, "/\\") {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "INVALID_SESSION_ID", "Invalid session identity", nil)
			return
		}
		if len(parts) == 5 && parts[4] == "task-agent" {
			next.ServeHTTP(w, r)
			return
		}
		// Changing the policy is the recovery action for a reached cost limit.
		// Exempt only this exact route; it does not admit agent execution.
		if r.Method == http.MethodPut && len(parts) == 5 && parts[4] == "cost-limit" {
			next.ServeHTTP(w, r)
			return
		}
		// Revoking Auto Merge must remain available while execution is held.
		// Its handler checks this guard for enabling after decoding the policy;
		// the store still fences queue ownership, revision and active operations.
		if r.Method == http.MethodPut && len(parts) == 5 && parts[4] == "auto-merge" {
			next.ServeHTTP(w, r)
			return
		}
		// This preference admits no execution. Keep revocation available under
		// holds; storage retains root-type, revision and operation checks.
		if r.Method == http.MethodPatch && len(parts) == 6 && parts[4] == "workflow" && parts[5] == "review-settings" {
			next.ServeHTTP(w, r)
			return
		}
		// Input fences must not prevent stopping or archiving an agent. The
		// existing lifecycle handlers retain their ownership/worktree checks.
		if r.Method == http.MethodPost && len(parts) == 5 && (parts[4] == "kill" || parts[4] == "exit-agent") {
			next.ServeHTTP(w, r)
			return
		}

		if len(parts) > 4 {
			switch parts[4] {
			case "activity", "usage":
				next.ServeHTTP(w, r)
				return
			}
		}
		guard, ok := c.Svc.(interface {
			TaskAgentMutationAllowed(context.Context, domain.SessionID) error
		})
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if err := guard.TaskAgentMutationAllowed(r.Context(), domain.SessionID(id)); err != nil {
			if !errors.Is(err, domain.ErrTaskAgentReadOnly) {
				envelope.WriteError(w, r, err)
				return
			}
			// Closed task input must not prevent explicit lifecycle commands.
			// Only a human Resume or Reopen can release a settled cancellation.
			// The workflow checks the decoded command before using this scope.
			// Delivery must reach its atomic saved-receipt check even after a
			// hold or completion. New deliveries still validate lifecycle, cost,
			// queue, stop and pause guards in the store before writing evidence.
			lifecycleCommand := r.Method == http.MethodPost && ((len(parts) == 5 && (parts[4] == "workflow" || parts[4] == "archive-completed" || parts[4] == "restore" || parts[4] == "resume-agent")) || (len(parts) == 6 && parts[4] == "workflow" && (parts[5] == "recover" || parts[5] == "deliver")))
			deleteHistory := r.Method == http.MethodDelete && len(parts) == 4
			// Reviewer archival only stops owners and retains their history.
			archiveReview := r.Method == http.MethodPost && len(parts) == 6 && parts[4] == "reviews" && parts[5] == "kill"
			if lifecycleCommand || deleteHistory || archiveReview {
				rec, readErr := c.Svc.GetRecord(r.Context(), domain.SessionID(id))
				if readErr != nil {
					envelope.WriteError(w, r, readErr)
					return
				}
				resume := len(parts) == 5 && parts[4] == "resume-agent"
				workflow := len(parts) == 5 && parts[4] == "workflow"
				recoverLead := (resume || workflow) && rec.WorkQueueCancelled && !rec.TaskCostLimitReached &&
					!caller.HasAgentScope(r.Context()) && caller.From(r.Context()) == ""
				resumeHeld := resume && (rec.WorkQueueHeld && !recoverLead || rec.TaskAgentLocked || rec.TaskAgentArchived || rec.TaskAgentStopPending)
				closedReview := rec.IsTerminated || rec.TaskLifecycle == domain.TaskArchived || rec.TaskLifecycle == domain.TaskCompleted
				if rec.TaskParentID == "" && rec.Kind == domain.KindWorker && (!archiveReview || closedReview) && !resumeHeld && (!deleteHistory || !rec.WorkQueueHeld) {
					if recoverLead {
						r = r.WithContext(taskworkflow.WithCancelledLeadReopen(r.Context(), rec.ID))
					}
					next.ServeHTTP(w, r)
					return
				}
			}
			envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "TASK_AGENT_READ_ONLY", err.Error(), nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}
