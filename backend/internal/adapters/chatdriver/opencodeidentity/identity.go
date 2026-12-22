// Package opencodeidentity keeps saved OpenCode ACP conversation handles bound
// to the major-version harness that created them.
package opencodeidentity

import (
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

const prefix = "ao-harness:" + string(domain.HarnessOpenCodeV2) + ":"

// Encode records the harness beside an otherwise opaque provider conversation
// ID. The ACP transport continues to use the raw ID internally.
func Encode(providerID string) string {
	if providerID == "" {
		return ""
	}
	return prefix + providerID
}

// Decode verifies the durable harness identity and returns the provider's raw
// conversation ID.
func Decode(stored string) (string, error) {
	providerID, tagged := strings.CutPrefix(stored, prefix)
	if !tagged || providerID == "" {
		return "", fmt.Errorf("%w: invalid OpenCode provider conversation identity", ports.ErrChatResumeFailed)
	}
	return providerID, nil
}
