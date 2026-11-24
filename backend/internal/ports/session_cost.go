package ports

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// SessionCostRequest carries daemon-resolved native identity and environment;
// clients never supply executable paths, credentials or transcript locations.
type SessionCostRequest struct {
	NativeSessionID     string
	DataDir             string
	WorkspacePath       string
	Env                 map[string]string
	NativeCost          *float64
	Running             bool
	SubscriptionMetered bool
}

// AgentSessionCostReader is an optional, read-only harness capability.
type AgentSessionCostReader interface {
	ReadSessionCost(context.Context, SessionCostRequest) (domain.SessionCost, error)
}
