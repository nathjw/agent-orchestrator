//go:build !ao_local

package registry

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/unrealagent"
)

func embeddedAgents() []adapters.Adapter { return []adapters.Adapter{unrealagent.New()} }
