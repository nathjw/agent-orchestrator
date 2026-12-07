package domain

import (
	"errors"
	"fmt"
)

// TaskType is the root task's saved application workflow, independent of its
// harness, permissions, interface, role and requested or observed deliverables.
type TaskType string

// Supported application workflows. Omission always means Implementation.
const (
	TaskImplementation TaskType = "implementation"
	TaskPlanning       TaskType = "planning"
	TaskPRReview       TaskType = "pr_review"
)

// ErrTaskTypeIneligible rejects workflow actions without changing execution permissions.
var ErrTaskTypeIneligible = errors.New("action is not eligible for this task type")

// WithDefault preserves Implementation for omitted and legacy types.
func (t TaskType) WithDefault() TaskType {
	if t == "" {
		return TaskImplementation
	}
	return t
}

// Validate rejects unknown workflow names without interpreting task content.
func (t TaskType) Validate() error {
	switch t.WithDefault() {
	case TaskImplementation, TaskPlanning, TaskPRReview:
		return nil
	default:
		return fmt.Errorf("invalid task type %q: choose implementation, planning or pr_review", t)
	}
}

// TaskEligibility describes workflow capabilities, not runtime admission. All
// ordinary stop, lifecycle, pause, cost and ownership guards still apply.
// RequestedPRReview is reserved for the separate review-only workflow; it never
// authorizes the implementation review loop or feedback delivery.
type TaskEligibility struct {
	ImplementationReview  bool `json:"implementationReview"`
	AutoMerge             bool `json:"autoMerge"`
	AutoFixCI             bool `json:"autoFixCI"`
	AutoFixConflicts      bool `json:"autoFixConflicts"`
	AutoFixReviewComments bool `json:"autoFixReviewComments"`
	RequestedPRReview     bool `json:"requestedPrReview"`
	RequiresPR            bool `json:"requiresPr"`
}

// Eligibility returns daemon-owned workflow capabilities; unknown types fail closed.
func (t TaskType) Eligibility() TaskEligibility {
	switch t.WithDefault() {
	case TaskImplementation:
		return TaskEligibility{ImplementationReview: true, AutoMerge: true, AutoFixCI: true, AutoFixConflicts: true, AutoFixReviewComments: true, RequiresPR: true}
	case TaskPRReview:
		return TaskEligibility{RequestedPRReview: true, RequiresPR: true}
	default:
		return TaskEligibility{}
	}
}

// Require validates the type and rejects a capability it does not allow.
func (t TaskType) Require(allowed bool) error {
	if err := t.Validate(); err != nil {
		return err
	}
	if !allowed {
		return fmt.Errorf("%w: %s", ErrTaskTypeIneligible, t.WithDefault())
	}
	return nil
}

// ValidateAutomation rejects enabled implementation automation outside its workflow.
func (t TaskType) ValidateAutomation(review, merge, ci, comments bool) error {
	if err := t.Validate(); err != nil {
		return err
	}
	e := t.Eligibility()
	return t.Require((!review || e.ImplementationReview) && (!merge || e.AutoMerge) && (!ci || e.AutoFixCI) && (!comments || e.AutoFixReviewComments))
}

// ValidateKind keeps project Orchestrator sessions outside specialised task workflows.
// Additional agents inherit the type from their root; their role is unchanged.
func (t TaskType) ValidateKind(kind SessionKind) error {
	return t.Require(kind != KindOrchestrator || t.WithDefault() == TaskImplementation)
}
