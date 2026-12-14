package daemon

import (
	"context"
	"sync/atomic"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type updateActivity struct {
	reconciled atomic.Bool
	store      interface {
		DaemonUpdateBlocker(context.Context) (string, error)
		DaemonUpdateTerminals(context.Context) ([]string, error)
		DaemonUpdateChatOwners(context.Context) ([]domain.SessionID, error)
	}
	runtime ports.RuntimeChildInspector
	auth    interface{ ActiveLogins() bool }
	jobs    interface{ ActiveJobs() bool }
	chat    interface {
		UpdateIdle(context.Context, []domain.SessionID) bool
	}
}

func (a *updateActivity) blocker(ctx context.Context) string {
	const unknown = "Activity unknown"
	if !a.reconciled.Load() {
		return "Startup reconciliation incomplete"
	}
	reason, err := a.store.DaemonUpdateBlocker(ctx)
	if err != nil {
		return unknown
	}
	if reason != "" {
		return reason
	}
	if a.jobs.ActiveJobs() {
		return "Install job in progress"
	}
	if a.auth.ActiveLogins() {
		return "Sign-in in progress"
	}
	terminals, err := a.store.DaemonUpdateTerminals(ctx)
	if err != nil {
		return unknown
	}
	for _, id := range terminals {
		// A retained terminal row may only contain scrollback. A live shell or
		// TUI cannot be assumed quiet from its last input timestamp.
		alive, err := a.runtime.IsChildAlive(ctx, ports.RuntimeHandle{ID: id})
		if err != nil {
			return "Terminal activity unknown"
		}
		if alive {
			return "Live terminal or command"
		}
	}
	owners, err := a.store.DaemonUpdateChatOwners(ctx)
	if err != nil {
		return unknown
	}
	if !a.chat.UpdateIdle(ctx, owners) {
		return "Provider busy or activity unknown"
	}
	return ""
}
