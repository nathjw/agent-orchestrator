package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func applyUsageInspection(meta map[string]any, usage *ports.ChatUsage) {
	if epoch, ok := meta["_ao/usageEpoch"].(string); ok && len(epoch) <= 160 && strings.HasPrefix(epoch, "claude-sdk:") {
		usage.SourceEpoch = epoch
	}
	if stamp, ok := meta["_ao/usageObservedAt"].(string); ok {
		if at, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
			usage.ObservedAt = at
		}
	}
	if details, ok := meta["_ao/contextUsage"].(map[string]any); ok {
		if data, err := json.Marshal(details); err == nil && len(data) <= 256<<10 {
			usage.ContextDetails = data
		}
	}
}

// InspectContext uses the private bounded SDK read on a live Claude bridge.
// Other ACP harnesses retain their recorded/native-history inspection path.
func (c *conversation) InspectContext(ctx context.Context) (ports.ChatUsage, error) {
	if c.harness != domain.HarnessClaudeCode {
		return ports.ChatUsage{}, fmt.Errorf("context detail is unavailable for this harness")
	}
	c.mu.Lock()
	id := c.sessionID
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	raw, err := c.conn.CallExtension(ctx, "_ao/session/context_usage", map[string]any{"sessionId": id})
	if err != nil {
		return ports.ChatUsage{}, err
	}
	if len(raw) > 256<<10 {
		return ports.ChatUsage{}, fmt.Errorf("context detail exceeds its size limit")
	}
	var response struct {
		ContextUsage json.RawMessage `json:"contextUsage"`
		SourceEpoch  string          `json:"sourceEpoch"`
		ObservedAt   time.Time       `json:"observedAt"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return ports.ChatUsage{}, err
	}
	var position struct {
		TotalTokens  int64 `json:"totalTokens"`
		RawMaxTokens int64 `json:"rawMaxTokens"`
	}
	if err := json.Unmarshal(response.ContextUsage, &position); err != nil || position.TotalTokens < 0 || position.RawMaxTokens <= 0 {
		return ports.ChatUsage{}, fmt.Errorf("provider context position is unavailable")
	}
	return ports.ChatUsage{ContextKnown: true, ContextUsed: position.TotalTokens, ContextWindow: position.RawMaxTokens, ContextDetails: response.ContextUsage, SourceEpoch: response.SourceEpoch, ObservedAt: response.ObservedAt}, nil
}
