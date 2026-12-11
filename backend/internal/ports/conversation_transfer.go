package ports

import (
	"context"
	"encoding/json"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ConversationExport is a loss-accounted active lineage, never a display projection.
// RawSource preserves native evidence; it is not a target instruction or tool schema.
type ConversationExport struct {
	Version     int                 `json:"version"`
	Harness     domain.AgentHarness `json:"harness"`
	NativeID    string              `json:"nativeId"`
	Workspace   string              `json:"workspace"`
	AccountRoot string              `json:"accountRoot"`
	Leaf        string              `json:"leaf"`
	Digest      string              `json:"digest"`
	RawSource   []byte              `json:"rawSource"`
	Messages    []TransferMessage   `json:"messages"`
	Provenance  []string            `json:"provenance"`
	// HistoryBytes ends at the last non-bookkeeping source record. A settled
	// capture with the same boundary may append bookkeeping after an unchanged
	// raw prefix. Zero means the exporter provides no such proof.
	HistoryBytes int `json:"historyBytes,omitempty"`
}

// TransferMessage retains one complete source message and its contributing native records.
type TransferMessage struct {
	Model     string          `json:"model,omitempty"`
	ID        string          `json:"id"`
	RecordIDs []string        `json:"recordIds"`
	Role      string          `json:"role"`
	Timestamp string          `json:"timestamp"`
	Blocks    []TransferBlock `json:"blocks"`
}

// TransferText retains a text block without joining block boundaries.
type TransferText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// TransferBlock represents a portable text or completed tool exchange block.
type TransferBlock struct {
	Content []TransferText  `json:"content,omitempty"`
	Type    string          `json:"type"`
	Text    string          `json:"text,omitempty"`
	ID      string          `json:"id,omitempty"`
	Name    string          `json:"name,omitempty"`
	Input   json.RawMessage `json:"input,omitempty"`
	IsError bool            `json:"isError,omitempty"`
}

// ConversationExportRequest binds extraction to a native account, session and workspace.
type ConversationExportRequest struct {
	NativeSessionRef
	Workspace string
}

// AgentConversationExporter exports retained native lineage with explicit loss refusals.
type AgentConversationExporter interface {
	ExportConversation(context.Context, ConversationExportRequest) (ConversationExport, error)
}

// ChatConversationExporter uses the same resolved account/environment as resume.
type ChatConversationExporter interface {
	ExportConversation(context.Context, ChatResumeConfig) (ConversationExport, error)
}

// ConversationSeedRequest binds a deterministic import to its selected task and model.
type ConversationSeedRequest struct {
	OperationID string
	Export      ConversationExport
	Target      ChatStartConfig
}

// ConversationSeed records verified native persistence and immutable source provenance.
type ConversationSeed struct {
	ConversionVersion int    `json:"conversionVersion"`
	DSHVersion        string `json:"dshVersion"`
	FormatVersion     int    `json:"formatVersion"`
	SourceNativeID    string `json:"sourceNativeId"`
	SourceLeaf        string `json:"sourceLeaf"`
	NativeID          string `json:"nativeId"`
	BundlePath        string `json:"bundlePath"`
	BundleDigest      string `json:"bundleDigest"`
	SourceDigest      string `json:"sourceDigest"`
	ProjectionDigest  string `json:"projectionDigest"`
	Events            int    `json:"events"`
	Messages          int    `json:"messages"`
}

// ChatConversationSeeder prepares and verifies native history without sending a turn.
type ChatConversationSeeder interface {
	PreflightConversationTransfer(context.Context, ChatStartConfig) error
	ImportConversation(context.Context, ConversationSeedRequest) (ConversationSeed, error)
}
