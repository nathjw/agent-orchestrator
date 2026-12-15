package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sync/atomic"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type updateActivity struct {
	reconciled atomic.Bool
	store      interface {
		DaemonUpdateBlockers(context.Context) ([]domain.UpdateBlocker, error)
		DaemonUpdateTerminals(context.Context) (map[string]domain.UpdateBlocker, error)
		DaemonUpdateChatOwners(context.Context) (domain.UpdateOwners, error)
	}
	runtime ports.RuntimeChildInspector
	auth    interface{ ActiveLogins() []domain.UpdateBlocker }
	jobs    interface{ ActiveJobs() []domain.UpdateBlocker }
	chat    interface {
		UpdateIdle(context.Context, domain.UpdateOwners) []domain.UpdateBlocker
	}
}

func (a *updateActivity) blockers(ctx context.Context) []domain.UpdateBlocker {
	var out []domain.UpdateBlocker
	appendRows := func(rows ...domain.UpdateBlocker) {
		now := time.Now().UnixMilli()
		for _, b := range rows {
			if b.EvaluatedAt == 0 {
				b.EvaluatedAt = now
			}
			out = append(out, b)
		}
	}
	unknown := func(source string) { appendRows(domain.UpdateBlocker{Kind: "unknown", State: source}) }
	if !a.reconciled.Load() {
		appendRows(domain.UpdateBlocker{Kind: "startup"})
	}
	rows, err := a.store.DaemonUpdateBlockers(ctx)
	if err != nil {
		unknown("database")
	} else {
		appendRows(rows...)
	}
	appendRows(a.jobs.ActiveJobs()...)
	appendRows(a.auth.ActiveLogins()...)

	// Read both inventories before external I/O. Give terminals and providers
	// separate budgets so a stalled terminal doesn't mask a provider finding.
	terminals, err := a.store.DaemonUpdateTerminals(ctx)
	if err != nil {
		unknown("terminal-inventory")
	}
	owners, err := a.store.DaemonUpdateChatOwners(ctx)
	if err != nil {
		unknown("chat-inventory")
	}
	terminalCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var found domain.UpdateFindings
	for _, id := range slices.Sorted(maps.Keys(terminals)) {
		b := terminals[id]
		if terminalCtx.Err() != nil {
			unknown("terminal-timeout")
			break
		}
		alive, err := a.runtime.IsChildAlive(terminalCtx, ports.RuntimeHandle{ID: id})
		b.EvaluatedAt = time.Now().UnixMilli()
		switch {
		case terminalCtx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
			b.Kind, b.Probe = "terminal-unknown", "timeout"
		case err != nil:
			b.Kind, b.Probe = "terminal-unknown", "probe-error"
		case alive:
			b.Kind = "terminal-live"
		default:
			continue
		}
		found.Add(b)
	}
	appendRows(found.Rows...)
	appendRows(a.chat.UpdateIdle(ctx, owners)...)
	return out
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
