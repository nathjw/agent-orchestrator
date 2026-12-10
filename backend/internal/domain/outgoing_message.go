package domain

import (
	"encoding/json"
	"strconv"
	"unicode/utf8"
)

// OutgoingMessageDetail is the message.outgoing ao_action payload. Acceptance
// is a delivery fact, independent of the requested turn's eventual outcome.
// Source-backed activities also retain their original record references.
type OutgoingMessageDetail struct {
	Version         int              `json:"version"`
	Action          string           `json:"action"`
	SourceKind      string           `json:"sourceKind"`
	SourceID        string           `json:"sourceId"`
	MessageMetadata *MessageMetadata `json:"messageMetadata"`
	Text            string           `json:"text"`
	DeliveryMode    string           `json:"deliveryMode"`
	State           string           `json:"state"`
	AcceptedAt      json.RawMessage  `json:"acceptedAt,omitempty"`
	OutboxID        int64            `json:"outboxId,omitempty"`
	TransitionID    string           `json:"transitionId,omitempty"`
	ClientMessageID string           `json:"clientMessageId,omitempty"`
	RuntimeLaunchID string           `json:"runtimeLaunchId,omitempty"`
	Diagnostic      string           `json:"diagnostic,omitempty"`
}

// OutgoingDeliveryActivityID identifies a delivery activity without collisions across recipients.
func OutgoingDeliveryActivityID(target SessionID, deliveryID string) string {
	// Length-prefix the target so opaque IDs cannot collide across recipients.
	return "ao-outgoing:delivery:" + strconv.Itoa(utf8.RuneCountInString(string(target))) + ":" + string(target) + ":" + deliveryID
}
