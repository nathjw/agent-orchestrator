package domain

import "time"

// MessagePresentation is a read-only interpretation of trusted producer facts.
// Identities and all references belong to the daemon serving the conversation.
// Full text/content stay on the referenced row, avoiding duplicate large bodies.
type MessagePresentation struct {
	Version   int                           `json:"version"`
	Direction string                        `json:"direction" enum:"incoming,outgoing"`
	Metadata  *MessageMetadata              `json:"metadata"`
	Source    MessagePresentationReference  `json:"source"`
	Text      MessagePresentationReference  `json:"text"`
	Content   *MessagePresentationReference `json:"content,omitempty"`
	// Embedded sources describe report context, never the human carrier's text.
	Reports          []MessagePresentationReport `json:"reports,omitempty"`
	ReportsTruncated bool                        `json:"reportsTruncated,omitempty"`
	Embedded         bool                        `json:"embedded,omitempty"`
	Delivery         MessageDelivery             `json:"delivery"`
}

// MessagePresentationReference identifies existing retained data, not a new URL.
// Field is a field/path within that source. Consumers retain owning host identity.
type MessagePresentationReference struct {
	Kind  string `json:"kind" enum:"conversation_message,conversation_activity,report"`
	ID    string `json:"id"`
	Field string `json:"field,omitempty"`
}

// MessageDelivery separates input inclusion from response/task lifecycle.
// Processed means recorded inclusion, never understanding or completion.
type MessageDelivery struct {
	State       string     `json:"state" enum:"queued,processed,sent,recorded,unknown,unconfirmed,cancelled,failed"`
	QueuedAt    *time.Time `json:"queuedAt,omitempty"`
	ProcessedAt *time.Time `json:"processedAt,omitempty"`
	SentAt      *time.Time `json:"sentAt,omitempty"`
	RecordedAt  *time.Time `json:"recordedAt,omitempty"`
	// Evidence names the durable boundary supplying the delivery state/time.
	Evidence        string `json:"evidence,omitempty"`
	CarrierTurnID   string `json:"carrierTurnId,omitempty"`
	SteerActivityID string `json:"steerActivityId,omitempty"`
}

// MessagePresentationReport retains each report's own text and bounded output
// references, including when a human prompt carries the report into input.
type MessagePresentationReport struct {
	ID               string                      `json:"id"`
	Text             string                      `json:"text"`
	Outputs          []MessagePresentationOutput `json:"outputs,omitempty"`
	OutputsTruncated bool                        `json:"outputsTruncated,omitempty"`
}

// MessagePresentationOutput is a host-owned artifact or provider PR reference.
type MessagePresentationOutput struct {
	Kind      string `json:"kind"`
	Reference string `json:"reference"`
	Label     string `json:"label,omitempty"`
}
