package domain

import (
	"encoding/json"
	"time"
)

// ConversationUsageSample is an observed provider reading. It never changes
// session status. SourceEpoch identifies a provider query, not a fresh bill:
// Claude restores cumulative native-session cost when that query is resumed.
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
// text size, never an invented token allocation. Raw retains the recorded JSON;
// semantic Kind and Role need not match a provider's transport envelope role.
type ContextSource struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	Title      string          `json:"title"`
	Role       string          `json:"role,omitempty"`
	NativeRole string          `json:"nativeRole,omitempty"`
	Raw        json.RawMessage `json:"raw,omitempty"`
	RawSource  string          `json:"rawSource,omitempty"`
	Text       string          `json:"text"`
	Bytes      int64           `json:"bytes"`
	Truncated  bool            `json:"truncated"`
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

// InspectionOwnerCost is one cumulative maximum for a native conversation.
// Reopened SDK queries can restore the same counters and must never be summed.
type InspectionOwnerCost struct {
	NativeID    string
	Owner       ConversationOwner
	Amount      float64
	EpochsKnown bool
}

// InspectionTimelineItem is one timed recorded request, response or tool span.
// Native children use explicit parent tool IDs. Thinking is included when recorded.
type InspectionTimelineItem struct {
	ID        string          `json:"id"`
	NativeID  string          `json:"nativeId,omitempty"`
	ParentID  string          `json:"parentId,omitempty"`
	Kind      string          `json:"kind"`
	Title     string          `json:"title"`
	Status    string          `json:"status"`
	StartedAt time.Time       `json:"startedAt"`
	EndedAt   *time.Time      `json:"endedAt,omitempty"`
	Text      string          `json:"text,omitempty"`
	Detail    json.RawMessage `json:"detail,omitempty"`
	Raw       json.RawMessage `json:"raw,omitempty"`
	RawSource string          `json:"rawSource,omitempty"`
	Role      string          `json:"role,omitempty"`
	Truncated bool            `json:"truncated"`
}

// NativeTimelineSnapshot contains bounded native spans and explicit gaps.
type NativeTimelineSnapshot struct {
	BindingID string                   `json:"-"`
	Items     []InspectionTimelineItem `json:"items"`
	Warnings  []string                 `json:"warnings"`
}

// ChatCostReading pairs a reported cumulative USD amount with its turn lineage.
// A zero StartedAt means the reading cannot be attributed to a started turn.
type ChatCostReading struct {
	BranchID, TurnID, PreviousID string
	RootBranch                   bool
	StartedAt, SampledAt         time.Time
	USD                          float64
}
