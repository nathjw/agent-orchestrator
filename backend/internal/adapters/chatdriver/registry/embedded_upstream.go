//go:build !ao_local

package registry

import (
	"log/slog"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/unrealagent"
	unrealchat "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/unrealagent"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func addEmbedded(add func(ports.ChatDriver, any), log *slog.Logger) {
	plugin := unrealagent.New()
	add(unrealchat.New(plugin, log), plugin)
}
