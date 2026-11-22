//go:build ao_local

package registry

import "github.com/aoagents/agent-orchestrator/backend/internal/adapters"

func embeddedAgents() []adapters.Adapter { return nil }
