package acp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestUsageInspectionMetadataIsBoundedAndKeepsProviderFacts(t *testing.T) {
	u := &ports.ChatUsage{}
	applyUsageInspection(map[string]any{"_ao/usageEpoch": "claude-sdk:query", "_ao/usageObservedAt": "2026-11-25T10:00:00Z", "_ao/contextUsage": map[string]any{"categories": []any{map[string]any{"name": "Messages", "tokens": 1000}}}}, u)
	if u.SourceEpoch != "claude-sdk:query" || u.ObservedAt.IsZero() || !json.Valid(u.ContextDetails) {
		t.Fatal(u)
	}
	u = &ports.ChatUsage{}
	applyUsageInspection(map[string]any{"_ao/usageEpoch": "unrelated", "_ao/usageObservedAt": "invalid", "_ao/contextUsage": map[string]any{"unbounded": strings.Repeat("x", 256<<10)}}, u)
	if u.SourceEpoch != "" || !u.ObservedAt.IsZero() || len(u.ContextDetails) != 0 {
		t.Fatal("accepted invalid/unbounded metadata", u)
	}
}
