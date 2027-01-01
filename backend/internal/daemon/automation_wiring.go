package daemon

import (
	"context"
	"log/slog"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"

	automationobserver "github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/providers"
	automationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

// startAutomations repairs crash-interrupted durable state before launching the
// cadence-only observer. Reconciliation is best effort so one malformed legacy
// row cannot prevent daemon readiness.
func startAutomations(ctx context.Context, store *sqlite.Store, sessions *sessionsvc.Service, cfg automationobserver.Config, gate *dispatch.Gate, agents automationsvc.AgentSettings, readers ...automationsvc.EventReader) (*automationsvc.Service, <-chan struct{}) {
	service := automationsvc.New(automationsvc.Deps{
		ProjectReaders: map[string]func(string) automationsvc.EventReader{
			domain.TaskCompletionSource: func(scope string) automationsvc.EventReader {
				return automationobserver.TaskCompletions{Scope: scope, Store: store}
			},
		},
		Readers: append(readers, automationobserver.RunEvents{Store: store}),
		Store:   store, Spawner: sessions, Agents: agents, Clock: cfg.Clock,
	})
	service.DispatchGate = gate
	if err := service.Reconcile(ctx); err != nil {
		cfg.Logger.Warn("automation startup reconciliation completed with errors", "err", err)
	}
	observer := automationobserver.New(service, cfg)
	return service, observer.Start(ctx)
}

func providerReaders(ctx context.Context, store *sqlite.Store, dir, hostID string, log *slog.Logger) []automationsvc.EventReader {
	installed, err := providers.Load(dir, hostID)
	if err != nil {
		log.Warn("automation provider readers disabled: invalid host configuration")
		return nil
	}
	readers := make([]automationsvc.EventReader, 0, len(installed))
	for _, reader := range installed {
		health, err := store.AutomationSourceHealth(ctx, reader.Describe().Stream())
		if err != nil {
			log.Warn("automation provider readers disabled: source health unavailable")
			return nil
		}
		reader.RestoreBackoff(health)
		readers = append(readers, reader)
	}
	return readers
}
