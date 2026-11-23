package daemon

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// Shell commands use routes outside /sessions, so their workspace locator also
// consults the durable fence. It is called again inside the shell creation gate.
func (l *sessionWorkspaceLocator) taskAgentShellInput(ctx context.Context, sess domain.Session) error {
	if sess.TaskParentID == "" {
		return nil
	}
	blocked := sess.ExecutionBlocked()
	if !blocked {
		if guard, ok := l.sessions.(interface {
			TaskAgentMutationAllowed(context.Context, domain.SessionID) error
		}); ok {
			err := guard.TaskAgentMutationAllowed(ctx, sess.ID)
			if err != nil && !errors.Is(err, domain.ErrTaskAgentReadOnly) {
				return err
			}
			blocked = err != nil
		}
	}
	if blocked {
		return apierr.Conflict("TASK_AGENT_READ_ONLY", domain.ErrTaskAgentReadOnly.Error(), nil)
	}
	return nil
}
