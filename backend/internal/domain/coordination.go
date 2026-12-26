package domain

import (
	"errors"
	"strings"
	"time"
)

// CoordinationWork is one explicitly requested turn and its durable callback.
// PayloadJSON and RequestHash are internal replay data, never exposed by the API.
type CoordinationWork struct {
	WorkflowGeneration   int64                    `json:"-"` // checked only at reservation
	BlockedReason        string                   `json:"blockedReason,omitempty"`
	MessageMetadata      *MessageMetadata         `json:"messageMetadata,omitempty"`
	ID                   string                   `json:"id"`
	RequestHash          string                   `json:"-"`
	CallerSessionID      SessionID                `json:"callerSessionId"`
	Operation            string                   `json:"operation"`
	PayloadJSON          string                   `json:"-"`
	DispatchMessage      string                   `json:"-"`
	TargetSessionID      SessionID                `json:"targetSessionId,omitempty"`
	TargetMode           SessionMode              `json:"targetMode,omitempty"`
	Phase                string                   `json:"phase"`
	TargetTurnID         string                   `json:"turnId,omitempty"`
	TargetLaunchID       string                   `json:"-"`
	TargetNativeID       string                   `json:"-"`
	TargetProviderTurnID string                   `json:"-"`
	Outcome              string                   `json:"outcome,omitempty"`
	ResultExcerpt        string                   `json:"resultExcerpt,omitempty"`
	ErrorMessage         string                   `json:"errorMessage,omitempty"`
	WakeState            string                   `json:"wakeState"`
	WakeError            string                   `json:"wakeError,omitempty"`
	CreatedAt            time.Time                `json:"createdAt"`
	UpdatedAt            time.Time                `json:"updatedAt"`
	AcceptedAt           *time.Time               `json:"acceptedAt,omitempty"`
	DispatchStartedAt    *time.Time               `json:"dispatchStartedAt,omitempty"`
	CompletedAt          *time.Time               `json:"completedAt,omitempty"`
	WakeAcceptedAt       *time.Time               `json:"wakeAcceptedAt,omitempty"`
	Callback             *CoordinationCallback    `json:"callback,omitempty"`
	Artifacts            []CoordinationArtifact   `json:"artifacts,omitempty"`
	JoinedBy             string                   `json:"joinedBy,omitempty"`
	AfterRequests        []string                 `json:"afterRequests,omitempty"`
	Dependencies         []CoordinationDependency `json:"dependencies,omitempty"`
}

// CoordinationDependency describes a declared child's durable outcome or missing submission.
type CoordinationDependency struct {
	BlockedReason string    `json:"blockedReason,omitempty"`
	RequestID     string    `json:"requestId"`
	SessionID     SessionID `json:"sessionId,omitempty"`
	Phase         string    `json:"phase"`
	Outcome       string    `json:"outcome,omitempty"`
}

// CoordinationCallback is derived from the callback's exact durable Chat turn.
// Acceptance into a queue is distinct from model processing and completion.
type CoordinationCallback struct {
	State       string     `json:"state" enum:"pending,accepted,queued,processing,finished,joined,unavailable,delivery_unknown"`
	TurnID      string     `json:"turnId,omitempty"`
	QueuedAt    *time.Time `json:"queuedAt,omitempty"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	CompletedAt *time.Time `json:"completedAt,omitempty"`
}

// CoordinationArtifact identifies a registered deliverable on the same host.
type CoordinationArtifact struct {
	Path string `json:"path"`
	Href string `json:"href"`
}

// ErrCoordinationRequestConflict rejects one ID reused for different work.
var ErrCoordinationRequestConflict = errors.New("coordination request id belongs to different work")

// ValidCoordinationOutcome reports whether a request has a supported final outcome.
func ValidCoordinationOutcome(outcome string) bool {
	switch outcome {
	case "completed", "failed", "interrupted", "cancelled", "delivery_unknown":
		return true
	default:
		return false
	}
}

// BoundCoordinationText retains useful response context without unbounded
// provider output or terminal control characters in a wakeup message.
func BoundCoordinationText(text string, limit int) string {
	runes := []rune(SanitizeControlChars(strings.TrimSpace(text)))
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return string(runes)
}

// ValidCoordinationRequestID admits safe CLI arguments and prompt-envelope keys.
func ValidCoordinationRequestID(id string) bool {
	if len(id) < 1 || len(id) > 96 {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

// Workflow delivery decisions before provider input. A hold keeps the
// original queue position. Revocation consumes only the named assignment.
var (
	ErrWorkflowTurnDeferred = errors.New("workflow assignment temporarily held")
	ErrWorkflowTurnRevoked  = errors.New("workflow assignment revoked before provider dispatch")
)

// WorkflowRefusalReason extracts only an explicitly user-facing diagnosis.
// Storage and provider errors may include private details.
func WorkflowRefusalReason(err error, fallback string) string {
	var refusal interface{ WorkflowRefusalReason() string }
	if errors.As(err, &refusal) {
		return refusal.WorkflowRefusalReason()
	}
	return fallback
}

// WorkflowAgentRequest identifies the reserved request namespace. The ID is
// a selector, never a credential.
func WorkflowAgentRequest(id string) bool {
	return strings.HasPrefix(id, "wf-agent-") && ValidCoordinationRequestID(id)
}

// CoordinationWorkDeliveryID names the idempotent input delivery for a request.
func CoordinationWorkDeliveryID(id string) string { return "work:" + id }

// CoordinationWakeDeliveryID names the idempotent callback for a request.
func CoordinationWakeDeliveryID(id string) string { return "work-wake:" + id }

// CoordinationWorkID decodes a work delivery's request ID.
func CoordinationWorkID(deliveryID string) (string, bool) {
	id, found := strings.CutPrefix(deliveryID, "work:")
	return id, found && ValidCoordinationRequestID(id)
}

// CoordinationWakeID decodes a callback delivery's request ID.
func CoordinationWakeID(deliveryID string) (string, bool) {
	id, found := strings.CutPrefix(deliveryID, "work-wake:")
	return id, found && ValidCoordinationRequestID(id)
}

// CoordinationChatOutcome maps a proven turn end to the durable receipt.
// Queued and running turns have no outcome, even if their session has exited.
func CoordinationChatOutcome(turn ConversationTurn) (outcome, message string) {
	if ValidCoordinationOutcome(string(turn.State)) {
		return string(turn.State), turn.ErrorMessage
	}
	if turn.State == TurnStateRecovered {
		return "delivery_unknown", "The requested turn ended, but recovered provider history did not prove its outcome. Inspect its history before requesting more work."
	}
	return "", ""
}
