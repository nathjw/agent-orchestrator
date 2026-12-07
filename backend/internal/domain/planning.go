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
const PlanningWorkflowInstructions = `Produce the requested plan, exploration or draft work proposals and explain decisions, dependencies, verification and risks. A PR is not required. Use the current chat, harness and permissions; the output preference does not restrict tools.

Register final artifacts with ao artifact add. Explicitly deliver results using ao session workflow SESSION deliver --request-id ID --summary TEXT with --artifact RELATIVE_PATH, --response MESSAGE_ID or --proposal DRAFT_ITEM_ID (repeatable). For a task agent artifact use --artifact-from SESSION=RELATIVE_PATH. A response must already be saved from a completed assistant turn; inspect conversation history for its message ID. Intermediate artifacts, idle turns, blockers, questions and cancelled attempts are not delivery. Do not declare delivery until the requested result is ready. Delivery records output-ready evidence; completion requires acceptance through the existing task lifecycle. Do not self-accept unless the user explicitly authorized acceptance.

Draft proposals remain subject to human approval before execution. Completion of proposed implementation work is not required to finish planning. A later authorized planning cycle requires reopening the task and delivering new results; earlier results remain history.`
