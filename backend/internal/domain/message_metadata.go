package domain

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// MessageIntent describes purpose, independently of transport and outcomes.
// Unknown future values remain readable; producers validate authored inputs.
type MessageIntent string

// Supported purposes for newly authored messages.
const (
	MessageIntentUnknown          MessageIntent = "unknown"
	MessageIntentRequest          MessageIntent = "request"
	MessageIntentGuidance         MessageIntent = "guidance"
	MessageIntentDecisionRequest  MessageIntent = "decision_request"
	MessageIntentAnswer           MessageIntent = "answer"
	MessageIntentProgress         MessageIntent = "progress"
	MessageIntentReport           MessageIntent = "report"
	MessageIntentResponseResult   MessageIntent = "response_result"
	MessageIntentCombinedResult   MessageIntent = "combined_result"
	MessageIntentTaskStartRequest MessageIntent = "task_start_request"
	MessageIntentWorkflowFollowup MessageIntent = "workflow_followup"
)

// MessagePurpose is the only message metadata an external caller may declare.
// It is a claim of intent, never trusted daemon provenance.
type MessagePurpose struct {
	Intent  MessageIntent `json:"intent,omitempty"`
	Summary string        `json:"summary,omitempty" maxLength:"280"`
}

// Validate checks authored inputs without rewriting content.
func (p MessagePurpose) Validate() error {
	switch p.Intent {
	case "", MessageIntentUnknown, MessageIntentRequest, MessageIntentGuidance, MessageIntentDecisionRequest, MessageIntentAnswer, MessageIntentProgress, MessageIntentReport, MessageIntentResponseResult, MessageIntentCombinedResult, MessageIntentTaskStartRequest, MessageIntentWorkflowFollowup:
	default:
		return fmt.Errorf("unsupported message intent %q", p.Intent)
	}
	if utf8.RuneCountInString(p.Summary) > 280 {
		return fmt.Errorf("message summary must be at most 280 characters")
	}
	return nil
}

// MessageSourceKind is assigned by a trusted producer, never inferred from text.
type MessageSourceKind string

// Known trusted producer families.
const (
	MessageSourceAgent    MessageSourceKind = "agent_message"
	MessageSourceProgress MessageSourceKind = "agent_progress"
	MessageSourceReport   MessageSourceKind = "worker_report"
	MessageSourceResult   MessageSourceKind = "work_result"
	MessageSourceQueue    MessageSourceKind = "queue_notice"
	MessageSourcePause    MessageSourceKind = "pause_notice"
	MessageSourceJoin     MessageSourceKind = "joined_request"
)

// MessageIdentity is scoped to the owning daemon host, supplied by the API client
// connection. DisplayName is a recorded snapshot, not a navigation key.
type MessageIdentity struct {
	Kind        string    `json:"kind"`
	SessionID   SessionID `json:"sessionId,omitempty"`
	ProjectID   ProjectID `json:"projectId,omitempty"`
	DisplayName string    `json:"displayName,omitempty"`
}

// SessionMessageIdentity snapshots a stored session identity.
func SessionMessageIdentity(s SessionRecord) MessageIdentity {
	return MessageIdentity{Kind: "session", SessionID: s.ID, ProjectID: s.ProjectID, DisplayName: s.DisplayName}
}

// DaemonMessageIdentity identifies generated content independently of its subject.
func DaemonMessageIdentity() MessageIdentity { return MessageIdentity{Kind: "daemon"} }

// RequestedTurnOutcome is an earlier requested turn's outcome, never delivery
// of this message or authoritative task/PR completion.
type RequestedTurnOutcome string

// MessageMetadata v1 records provenance without deriving delivery state/times.
// ID uses the existing source/client ID. Contained sources retain their IDs.
type MessageMetadata struct {
	Version              int                     `json:"version"`
	ID                   string                  `json:"id,omitempty"`
	SourceKind           MessageSourceKind       `json:"sourceKind"`
	Intent               MessageIntent           `json:"intent"`
	Summary              string                  `json:"summary,omitempty"`
	Emitter              MessageIdentity         `json:"emitter"`
	Sender               *MessageIdentity        `json:"sender,omitempty"`
	Recipient            *MessageIdentity        `json:"recipient,omitempty"`
	Subject              *MessageIdentity        `json:"subject,omitempty"`
	RequestID            string                  `json:"requestId,omitempty"`
	ReplyTo              string                  `json:"replyTo,omitempty"`
	ReportID             string                  `json:"reportId,omitempty"`
	WorkItemID           string                  `json:"workItemId,omitempty"`
	RelatedRequestIDs    []string                `json:"relatedRequestIds,omitempty"`
	ReportState          ReportState             `json:"reportState,omitempty"`
	RequestedTurnOutcome RequestedTurnOutcome    `json:"requestedTurnOutcome,omitempty"`
	Result               *MessageResultContext   `json:"result,omitempty"`
	Workflow             *MessageWorkflowContext `json:"workflow,omitempty"`
	Pause                *MessagePauseContext    `json:"pause,omitempty"`
	Sources              []MessageMetadata       `json:"sources,omitempty"`
}

// MessageResultContext retains the producer's bounded excerpt and exact references.
// It describes an earlier response, never delivery of this notice.
type MessageResultContext struct {
	Text       string                   `json:"text"`
	Diagnostic string                   `json:"diagnostic,omitempty"`
	Artifacts  []CoordinationArtifact   `json:"artifacts,omitempty"`
	Children   []CoordinationDependency `json:"children,omitempty"`
}

// MessageWorkflowContext describes a saved task and the reason for this notice.
// State is a producer fact (start_requested, started, followup), not a UI inference.
type MessageWorkflowContext struct {
	Title  string `json:"title,omitempty"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// MessagePauseContext snapshots the cooperative protocol at emission.
// resuming is a release request, not proof that the lead has resumed.
type MessagePauseContext struct {
	ID           string `json:"id"`
	State        string `json:"state"`
	Checkpoint   string `json:"checkpoint"`
	Reason       string `json:"reason"`
	Continuation string `json:"continuation,omitempty"`
}

// NewMessageMetadata constructs v1 producer metadata without delivery claims.
func NewMessageMetadata(source MessageSourceKind, id string, purpose MessagePurpose, emitter MessageIdentity) *MessageMetadata {
	intent := purpose.Intent
	if intent == "" {
		intent = MessageIntentUnknown
	}
	return &MessageMetadata{Version: 1, ID: id, SourceKind: source, Intent: intent, Summary: purpose.Summary, Emitter: emitter}
}

// JSON stores absence as an empty string for pre-contract rows. The schema has
// no arbitrary payload fields, so marshaling cannot fail.
func (m *MessageMetadata) JSON() string {
	if m == nil {
		return ""
	}
	raw, _ := json.Marshal(m)
	return string(raw)
}

// ParseMessageMetadata preserves unknown versions and kinds, with absent or invalid data returning nil.
func ParseMessageMetadata(raw string) *MessageMetadata {
	var m MessageMetadata
	if json.Unmarshal([]byte(raw), &m) != nil || m.Version == 0 {
		return nil
	}
	return &m
}
