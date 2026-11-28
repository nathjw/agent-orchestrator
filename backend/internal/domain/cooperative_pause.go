package domain

import (
	"crypto/sha256"
	"fmt"
	"time"
)

// CooperativePause records an explicit checkpoint handoff, independent of task
// completion and controller Stop. Acknowledgement alone does not prove quiescence.
type CooperativePause struct {
	ID                 string    `json:"id"`
	CallerSessionID    SessionID `json:"callerSessionId"`
	TargetSessionID    SessionID `json:"targetSessionId"`
	Checkpoint         string    `json:"checkpoint"`
	Reason             string    `json:"reason"`
	State              string    `json:"state" enum:"requested,acknowledged,paused,resuming,resumed,cancelled"`
	AcknowledgedTurnID string    `json:"acknowledgedTurnId,omitempty"`
	ResumeMessage      string    `json:"resumeMessage,omitempty"`
	DeliveryRequestID  string    `json:"deliveryRequestId,omitempty"`
	DeliveryPhase      string    `json:"deliveryPhase,omitempty"`
	DeliveryOutcome    string    `json:"deliveryOutcome,omitempty"`
	DeliveryError      string    `json:"deliveryError,omitempty"`
	PublishedState     string    `json:"-"`
	CreatedAt          time.Time `json:"createdAt"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

// PauseDeliveryID identifies one daemon-authored protocol transition.
func PauseDeliveryID(id, stage string) string {
	return fmt.Sprintf("pause-%x-%s", sha256.Sum256([]byte(id)), stage)
}
