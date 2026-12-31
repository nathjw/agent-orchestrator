package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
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

// PRReviewWorkflowEnabled gates the PR Review workflow while it is under repair.
// This is a source-level toggle: change it to true and rebuild the daemon to
// re-enable creation and dispatch. Existing PR Review tasks remain readable.
var PRReviewWorkflowEnabled = false

// ErrTaskTypeIneligible rejects workflow actions without changing execution permissions.
var ErrTaskTypeIneligible = errors.New("action is not eligible for this task type")

// WithDefault defaults an omitted type to Implementation.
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

// Available reports whether this workflow may be created or dispatched.
func (t TaskType) Available() bool {
	return t.WithDefault() != TaskPRReview || PRReviewWorkflowEnabled
}

// ValidateCreation rejects a workflow that is temporarily unavailable.
func (t TaskType) ValidateCreation() error {
	if err := t.Validate(); err != nil {
		return err
	}
	if !t.Available() {
		return fmt.Errorf("%w: PR Review is temporarily disabled", ErrTaskTypeIneligible)
	}
	return nil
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

// TaskTypeOption describes a saved workflow available at creation.
type TaskTypeOption struct {
	WorkflowRefs []string        `json:"workflowRefs,omitempty"`
	Type         TaskType        `json:"type" enum:"implementation,planning,pr_review"`
	Eligibility  TaskEligibility `json:"eligibility"`
}

// TaskTypeOptions lists the workflows supported by this daemon.
func TaskTypeOptions() []TaskTypeOption {
	out := make([]TaskTypeOption, 0, 3)
	for _, t := range []TaskType{TaskImplementation, TaskPlanning, TaskPRReview} {
		if !t.Available() {
			continue
		}
		option := TaskTypeOption{Type: t, Eligibility: t.Eligibility()}
		if t == TaskImplementation {
			option.WorkflowRefs = []string{ImplementationWorkflow}
		}
		out = append(out, option)
	}
	return out
}

// ReviewLaunch is an explicit initial review request, independent of implementation automation.
type ReviewLaunch struct {
	// Brief is populated from the ordinary task prompt before execution.
	Brief              string          `json:"-"`
	PR                 string          `json:"pr" minLength:"1" maxLength:"2048"`
	Publish            bool            `json:"publish"`
	AutoArchiveOnMerge *bool           `json:"autoArchiveOnMerge,omitempty"`
	Reviewer           *ReviewerConfig `json:"reviewer,omitempty"`
}

// Validate rejects review settings outside the PR Review workflow.
func (r *ReviewLaunch) Validate(t TaskType) error {
	if r == nil {
		return nil
	}
	if t != TaskPRReview {
		return fmt.Errorf("review settings require a PR Review task")
	}
	if err := t.ValidateCreation(); err != nil {
		return err
	}
	if strings.TrimSpace(r.PR) == "" {
		return fmt.Errorf("enter a target pull request URL or number")
	}
	if len(r.PR) > 2048 {
		return fmt.Errorf("target pull request is too long")
	}
	if r.Reviewer != nil {
		if !r.Reviewer.Harness.IsKnown() {
			return fmt.Errorf("choose a supported reviewer harness")
		}
		return r.Reviewer.AgentConfig.Validate()
	}
	return nil
}

const ImplementationWorkflow = "ao.implementation@1"

// WorkflowPublisher identifies the GitHub account authorised for panel comments.
// The login is displayed to the operator. Its numeric ID prevents login reuse.
type WorkflowPublisher struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

var (
	ErrPanelChanged          = errors.New("Review panel changed or unavailable. Refresh the preview and check the reviewers again")
	ErrPublisherVerification = errors.New("GitHub review verification failed. Check the approved account and PR access, then recheck the original receipt")
	ErrPublisherUnavailable  = errors.New("GitHub publisher unavailable. Restore GitHub sign-in on the host and refresh the preview")
	ErrPublisherMissing      = errors.New("no approved GitHub publisher. Preview and authorise a new automatic panel or leave Auto Review off")
	ErrPublisherChanged      = errors.New("GitHub publisher changed. Restore the approved account or preview and authorise a new selection")
)

func (p WorkflowPublisher) Approved() bool { return p.ID > 0 && p.Login != "" }
func (p WorkflowPublisher) Check(current WorkflowPublisher) error {
	if !p.Approved() {
		return ErrPublisherMissing
	}
	if !current.Approved() {
		return ErrPublisherUnavailable
	}
	if p.ID != current.ID || !strings.EqualFold(p.Login, current.Login) {
		return ErrPublisherChanged
	}
	return nil
}

// WorkflowLaunch is daemon-only. The public request selects a revision,
// never a graph, queue binding or assignment flag.
type WorkflowLaunch struct {
	// NativeReviewers marks a checked direct selection outside an active workflow panel.
	NativeReviewers                         bool
	Reviewers                               *TaskReviewerSettings
	Publisher                               WorkflowPublisher
	ReserveChatOpening                      bool
	ManualPanelFork                         bool
	Sender                                  SessionID
	Files                                   []WorkflowInput
	Snapshot, Graph, Item, Brief, RequestID string
}

const PlanningWorkflow = "ao.planning@1"

var workflowRevision = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,100}@[1-9][0-9]{0,8}$`)

// ValidWorkflowRevision checks reference syntax before the task type is known.
func ValidWorkflowRevision(ref string) bool { return workflowRevision.MatchString(ref) }

func (t TaskType) ValidateWorkflow(ref string) error {
	if ref == "" {
		return nil
	}
	if !ValidWorkflowRevision(ref) || t.WithDefault() != TaskImplementation && t != TaskPlanning || strings.HasPrefix(ref, "ao.") && !(ref == ImplementationWorkflow && t.WithDefault() == TaskImplementation || ref == PlanningWorkflow && t == TaskPlanning) {
		return fmt.Errorf("%w: unsupported workflow %q", ErrTaskTypeIneligible, ref)
	}
	return nil
}

type WorkflowInput struct {
	Path    string
	Content []byte
}
