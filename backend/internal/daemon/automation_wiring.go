package daemon

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"

	automationobserver "github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	automationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

// startAutomations repairs crash-interrupted durable state before launching the
// cadence-only observer. Reconciliation is best effort so one malformed legacy
// row cannot prevent daemon readiness.
func startAutomations(ctx context.Context, store *sqlite.Store, sessions *sessionsvc.Service, cfg automationobserver.Config, gate *dispatch.Gate, agents automationsvc.AgentSettings) (*automationsvc.Service, <-chan struct{}) {
	service := automationsvc.New(automationsvc.Deps{Readers: []automationsvc.EventReader{automationobserver.RunEvents{Store: store}}, Store: store, Spawner: sessions, Agents: agents, Clock: cfg.Clock})
	service.DispatchGate = gate
	if err := service.Reconcile(ctx); err != nil {
		cfg.Logger.Warn("automation startup reconciliation completed with errors", "err", err)
	}
	observer := automationobserver.New(service, cfg)
	return service, observer.Start(ctx)
}
