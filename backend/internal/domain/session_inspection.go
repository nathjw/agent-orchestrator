package domain

import (
	"encoding/json"
	"time"
)

// ConversationUsageSample is an observed provider reading. It never changes
// session status. Cost is cumulative only within a known provider source epoch;
// a daemon/controller restart is not evidence of a new billing epoch.
type ConversationUsageSample struct {
	ID                   string            `json:"id"`
	ConversationID       string            `json:"conversationId"`
	Owner                ConversationOwner `json:"owner"`
	BranchID             string            `json:"branchId,omitempty"`
	TurnID               string            `json:"turnId,omitempty"`
	ControllerGeneration string            `json:"controllerGeneration"`
	Harness              AgentHarness      `json:"harness"`
	ModelID              string            `json:"modelId,omitempty"`
	SampledAt            time.Time         `json:"sampledAt"`
	SourceEpoch          string            `json:"sourceEpoch,omitempty"`
	EpochKnown           bool              `json:"epochKnown"`
	ContextReported      bool              `json:"contextReported"`
	CostReported         bool              `json:"costReported"`
	Usage                ConversationUsage `json:"usage"`
	ContextDetails       json.RawMessage   `json:"contextDetails,omitempty"`
}

// ContextSource is model-visible text retained by the harness. Bytes describe
// text size, never an invented token allocation. Opaque/thinking blocks may be
// summarized explicitly; their encoded data is not sent to the desktop.
type ContextSource struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Role      string `json:"role,omitempty"`
	Text      string `json:"text"`
	Bytes     int64  `json:"bytes"`
	Truncated bool   `json:"truncated"`
}

// NativeContextSnapshot is the latest recorded model request, not an AO replay
// of the visible chat. Missing references/bounded reads remain explicit.
type NativeContextSnapshot struct {
	Source     string          `json:"source"`
	ModelID    string          `json:"modelId,omitempty"`
	ObservedAt time.Time       `json:"observedAt"`
	Complete   bool            `json:"complete"`
	Sources    []ContextSource `json:"sources"`
	Warnings   []string        `json:"warnings,omitempty"`
}
