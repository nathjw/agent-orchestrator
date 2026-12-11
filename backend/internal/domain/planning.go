package domain

import (
	"errors"
	"strings"
	"time"
)

// PlanningReference identifies evidence on the responding daemon host. Consumers
// must retain that host identity when navigating these project/session IDs.
type PlanningReference struct {
	Caption        string              `json:"caption,omitempty" maxLength:"200"`
	Group          string              `json:"group,omitempty" maxLength:"100"`
	Version        int64               `json:"version,omitempty"`
	Fingerprint    string              `json:"fingerprint,omitempty"`
	Supporting     []PlanningReference `json:"supporting,omitempty"`
	Kind           string              `json:"kind" enum:"artifact,response,proposal"`
	SessionID      SessionID           `json:"sessionId,omitempty"`
	ProjectID      ProjectID           `json:"projectId,omitempty"`
	Reference      string              `json:"reference"`
	ArtifactID     string              `json:"artifactId,omitempty"`
	ConversationID string              `json:"conversationId,omitempty"`
	TurnID         string              `json:"turnId,omitempty"`
}

// PlanningDelivery explicitly declares final results, independently of acceptance.
type PlanningDelivery struct {
	RequestID        string              `json:"requestId" maxLength:"200"`
	ExpectedRevision int64               `json:"expectedRevision"`
	Summary          string              `json:"summary" maxLength:"1000"`
	References       []PlanningReference `json:"references"`
}

// ErrPlanningResultInvalid rejects declarations without valid final evidence.
var ErrPlanningResultInvalid = errors.New("planning delivery requires valid registered artifacts, completed assistant responses or attributed draft proposals")

// Validate bounds explicit delivery declarations before persistence.
func (d PlanningDelivery) Validate() error {
	if strings.TrimSpace(d.RequestID) == "" || len(d.RequestID) > 200 || d.ExpectedRevision < 1 || strings.TrimSpace(d.Summary) == "" || len([]rune(d.Summary)) > 1000 || len(d.References) == 0 || len(d.References) > 100 {
		return ErrPlanningResultInvalid
	}
	return ValidateResultReferences(d.References)
}

// ValidateResultReferences bounds authored hierarchy to one primary level and 100 references.
func ValidateResultReferences(refs []PlanningReference) error {
	count := 0
	var check func([]PlanningReference, bool) error
	check = func(refs []PlanningReference, nested bool) error {
		for _, ref := range refs {
			count++
			if count > 100 || len([]rune(ref.Caption)) > 200 || len([]rune(ref.Group)) > 100 || ref.Version < 0 || (nested && len(ref.Supporting) > 0) {
				return ErrPlanningResultInvalid
			}
			if err := check(ref.Supporting, true); err != nil {
				return err
			}
			if strings.TrimSpace(ref.Reference) == "" {
				return ErrPlanningResultInvalid
			}
			switch ref.Kind {
			case "artifact", "response", "proposal":
			default:
				return ErrPlanningResultInvalid
			}
		}
		return nil
	}
	return check(refs, false)
}

// PlanningResult retains attribution and evidence across restart and new cycles.
// Current is derived from the workflow's delivery boundary, never agent idleness.
type PlanningResult struct {
	PresentationOnly bool                `json:"presentationOnly,omitempty"`
	TurnID           string              `json:"turnId,omitempty"`
	ID               string              `json:"id"`
	TaskID           SessionID           `json:"taskId"`
	Epoch            int64               `json:"epoch"`
	Summary          string              `json:"summary"`
	References       []PlanningReference `json:"references"`
	DeliveredAt      time.Time           `json:"deliveredAt"`
	Current          bool                `json:"current"`
}

// PlanningWorkflowInstructions applies on launch, restore and queue continuation.
const PlanningWorkflowInstructions = "Produce the requested plan, exploration or draft proposals, with decisions, dependencies, verification and risks. A PR is not required; implementation/publication need explicit authority. Output preference does not change tools or permissions. Before completion read `ao guide planning`: explicitly deliver final results and verify outputReady: true. Artifact registration and ao report --done do not deliver results. Leave acceptance to the human; do not self-accept unless authorized. Draft proposals require human approval before execution."
