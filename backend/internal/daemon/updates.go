package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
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

func startupIdentity(ctx context.Context, store *sqlite.Store, dataDir string, log *slog.Logger) (mobilebridge.Identity, error) {
	// A claimed switch belongs to this data directory even if the mobile
	// identity is lost. Never create or rewrite an identity during verification.
	hosts, err := store.DaemonUpdateSwitchHosts(ctx)
	if err != nil {
		return mobilebridge.Identity{}, fmt.Errorf("check outstanding daemon updates: %w", err)
	}
	if len(hosts) != 0 {
		data, err := os.ReadFile(mobilebridge.IdentityPath(dataDir))
		if err != nil {
			return mobilebridge.Identity{}, fmt.Errorf("read host identity during daemon update: %w", err)
		}
		var id mobilebridge.Identity
		if len(hosts) != 1 || json.Unmarshal(data, &id) != nil || id.HostID == "" || id.HostID != hosts[0] {
			return mobilebridge.Identity{}, errors.New("cannot confirm host identity for outstanding daemon update")
		}
		return id, nil
	}

	// Without an outstanding switch, preserve the existing fallback to a
	// 501 identity probe and pairing without identity verification.
	id, err := mobilebridge.EnsureLocalIdentity(dataDir)
	if err != nil {
		log.Warn("could not establish host identity; /api/v1/identity will report unimplemented", "error", err)
	}
	return id, nil
}
