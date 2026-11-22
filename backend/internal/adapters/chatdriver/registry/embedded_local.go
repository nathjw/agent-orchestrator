//go:build ao_local

package registry

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"log/slog"
)

func addEmbedded(func(ports.ChatDriver, any), *slog.Logger) {}
