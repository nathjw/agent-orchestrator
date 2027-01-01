package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// TaskLifecycle describes a durable task outcome, independently of its agents'
// activity, PR presentation, and workspace cleanup.
type TaskLifecycle string

// Task lifecycles separate accepted completion from runtime activity.
const (
	TaskOpen      TaskLifecycle = "open"
	TaskOnHold    TaskLifecycle = "on_hold"
	TaskCompleted TaskLifecycle = "completed"
	TaskArchived  TaskLifecycle = "archived"
)

// TaskCommand names an explicit lifecycle transition.
type TaskCommand string

// Task commands preserve the distinction between history and execution.
const (
	TaskHold           TaskCommand = "hold"
	TaskReleaseHold    TaskCommand = "release_hold"
	TaskComplete       TaskCommand = "complete"
	TaskArchive        TaskCommand = "archive"
	TaskStopAndArchive TaskCommand = "stop_and_archive"
	TaskReopen         TaskCommand = "reopen"
	TaskRestore        TaskCommand = "restore"
)

// TaskOperationPhase records durable progress and recoverable uncertainty.
type TaskOperationPhase string

// Operation phases retain ownership until a proven terminal outcome.
const (
	TaskOperationRequested  TaskOperationPhase = "requested"
	TaskOperationDraining   TaskOperationPhase = "draining"
	TaskOperationStopping   TaskOperationPhase = "stopping"
	TaskOperationCommitting TaskOperationPhase = "committing"
	TaskOperationRecovery   TaskOperationPhase = "recovery_required"
	TaskOperationSucceeded  TaskOperationPhase = "succeeded"
	TaskOperationFailed     TaskOperationPhase = "failed"
	TaskOperationCancelled  TaskOperationPhase = "cancelled"
)

// Terminal reports whether operation ownership has been released.
func (p TaskOperationPhase) Terminal() bool {
	return p == TaskOperationSucceeded || p == TaskOperationFailed || p == TaskOperationCancelled
}

// Workflow errors distinguish stale commands, closed execution and uncertainty.
var (
	ErrTaskChanged            = errors.New("task changed since it was read")
	ErrTaskOperationActive    = errors.New("another task operation owns this task")
	ErrTaskRequestConflict    = errors.New("task request id was already used for different work")
	ErrTaskNotCompleted       = errors.New("task is not completed")
	ErrTaskStopUnconfirmed    = errors.New("task execution has not been confirmed stopped")
	ErrTaskUnsettled          = errors.New("task still has unsettled work")
	ErrTaskDeliveryUnaccepted = errors.New("task delivery has not been accepted")
	ErrTaskExecutionClosed    = errors.New("task execution is closed; release its hold or reopen it before starting work")
)

// TaskWorkflow is the authoritative lifecycle and current operation of a root task.
type TaskWorkflow struct {
	Executor                 string           `json:"executor,omitempty"`
	WorkflowRun              string           `json:"workflowRun,omitempty"`
	WaitReason               string           `json:"waitReason,omitempty"`
	NextAction               string           `json:"nextAction,omitempty"`
	WorkflowRef              string           `json:"workflowRef,omitempty"`
	ReviewAutoArchiveOnMerge bool             `json:"reviewAutoArchiveOnMerge"`
	ReviewTarget             *ReviewTarget    `json:"reviewTarget,omitempty"`
	ReviewRequests           []ReviewRequest  `json:"reviewRequests,omitempty"`
	PlanningResults          []PlanningResult `json:"planningResults,omitempty"`
	OutputReady              bool             `json:"outputReady"`
	TaskID                   SessionID        `json:"taskId"`
	Lifecycle                TaskLifecycle    `json:"lifecycle" enum:"open,on_hold,completed,archived"`
	PreviousLifecycle        TaskLifecycle    `json:"-"`
	Epoch                    int64            `json:"epoch"`
	Revision                 int64            `json:"revision"`
	CompletionReason         string           `json:"completionReason,omitempty"`
	CompletedAt              *time.Time       `json:"completedAt,omitempty"`
	UpdatedAt                time.Time        `json:"updatedAt"`
	Operation                *TaskOperation   `json:"operation,omitempty"`
}

// TaskCompletion is the minimum evidence needed to observe one accepted
// delivery after the task is reopened, archived or deleted.
type TaskCompletion struct {
	Sequence         int64
	TaskID           SessionID
	Epoch            int64
	TaskType         TaskType
	Reason           string
	AutomationOrigin bool
	CompletedAt      time.Time
}

// TaskOperation persists request identity and transition progress.
type TaskOperation struct {
	ID          string             `json:"id"`
	TaskID      SessionID          `json:"taskId"`
	RequestID   string             `json:"requestId"`
	RequestHash string             `json:"-"`
	Command     TaskCommand        `json:"command" enum:"hold,release_hold,complete,archive,stop_and_archive,reopen,restore"`
	Phase       TaskOperationPhase `json:"phase" enum:"requested,draining,stopping,committing,recovery_required,succeeded,failed,cancelled"`
	Epoch       int64              `json:"epoch"`
	Revision    int64              `json:"revision"`
	Reason      string             `json:"reason,omitempty"`
	Error       string             `json:"error,omitempty"`
	CreatedAt   time.Time          `json:"createdAt"`
	UpdatedAt   time.Time          `json:"updatedAt"`
}

// TaskTransition is a pure plan. Quiescence is a required proof before commit,
// never an instruction to assume that idle agents have already stopped.
type TaskTransition struct {
	Completes      bool // Fresh acceptance only. Restoring history does not complete work.
	Next           TaskLifecycle
	RequireStopped bool
	NewEpoch       bool
	Noop           bool
}

// PlanTaskTransition defines allowed commands and the evidence each requires.
func PlanTaskTransition(task TaskWorkflow, command TaskCommand) (TaskTransition, error) {
	if task.Lifecycle != TaskOpen && task.Lifecycle != TaskOnHold && task.Lifecycle != TaskCompleted && task.Lifecycle != TaskArchived {
		return TaskTransition{}, fmt.Errorf("unknown task lifecycle %q", task.Lifecycle)
	}
	switch command {
	case TaskHold:
		if task.Lifecycle == TaskOnHold {
			return TaskTransition{Next: TaskOnHold, Noop: true}, nil
		}
		if task.Lifecycle == TaskOpen {
			return TaskTransition{Next: TaskOnHold, RequireStopped: true}, nil
		}
	case TaskReleaseHold:
		if task.Lifecycle == TaskOpen {
			return TaskTransition{Next: TaskOpen, Noop: true}, nil
		}
		if task.Lifecycle == TaskOnHold {
			return TaskTransition{Next: TaskOpen}, nil
		}
	case TaskComplete:
		if task.Lifecycle == TaskCompleted {
			return TaskTransition{Next: TaskCompleted, Noop: true}, nil
		}
		if task.Lifecycle == TaskOpen {
			return TaskTransition{Next: TaskCompleted, RequireStopped: true, Completes: true}, nil
		}
	case TaskArchive:
		if task.Lifecycle == TaskArchived {
			return TaskTransition{Next: TaskArchived, Noop: true}, nil
		}
		if task.Lifecycle != TaskCompleted {
			return TaskTransition{}, ErrTaskNotCompleted
		}
		return TaskTransition{Next: TaskArchived}, nil
	case TaskStopAndArchive:
		if task.Lifecycle == TaskArchived {
			return TaskTransition{Next: TaskArchived, RequireStopped: true}, nil
		}
		return TaskTransition{Next: TaskArchived, RequireStopped: task.Lifecycle == TaskOpen}, nil
	case TaskReopen:
		if task.Lifecycle == TaskOpen {
			return TaskTransition{Next: TaskOpen, Noop: true}, nil
		}
		if task.Lifecycle == TaskCompleted {
			return TaskTransition{Next: TaskOpen, NewEpoch: true}, nil
		}
	case TaskRestore:
		if task.Lifecycle != TaskArchived {
			return TaskTransition{Next: task.Lifecycle, Noop: true}, nil
		}
		next := task.PreviousLifecycle
		if next != TaskCompleted && next != TaskOnHold {
			next = TaskOpen
		}
		return TaskTransition{Next: next, NewEpoch: true}, nil
	default:
		return TaskTransition{}, fmt.Errorf("unknown task command %q", command)
	}
	return TaskTransition{}, fmt.Errorf("cannot %s a task that is %s", command, task.Lifecycle)
}

// TaskStoppedMember is the reserved resource identity and its durable stop
// acknowledgement. A receipt for one generation cannot settle another launch.
type TaskStoppedMember struct {
	OperationID          string
	SessionID            SessionID
	RuntimeLaunchID      string
	ControllerGeneration string
	Stopped              bool
}

// ValidateTaskOperationAdvance guards operation progress independently of the
// lifecycle transition. Succeeded is reserved for the atomic lifecycle commit.
// Once stopping began, uncertainty retains ownership until recovery proves the
// outcome; cancellation cannot simply release a possibly live external effect.
func ValidateTaskOperationAdvance(from, to TaskOperationPhase) error {
	valid := false
	switch from {
	case TaskOperationRequested:
		valid = to == TaskOperationDraining || to == TaskOperationFailed || to == TaskOperationCancelled
	case TaskOperationDraining:
		valid = to == TaskOperationStopping || to == TaskOperationCommitting || to == TaskOperationFailed || to == TaskOperationCancelled
	case TaskOperationStopping:
		valid = to == TaskOperationCommitting || to == TaskOperationRecovery
	case TaskOperationCommitting:
		valid = to == TaskOperationRecovery
	case TaskOperationRecovery:
		valid = to == TaskOperationStopping || to == TaskOperationCommitting
	}
	if !valid {
		return fmt.Errorf("invalid task operation phase %s -> %s", from, to)
	}
	return nil
}

// TaskRequestHash identifies exact command retries, including their original
// expected revision. Both preflight and transactional admission use this format.
func TaskRequestHash(taskID SessionID, command TaskCommand, reason string, revision int64) string {
	payload, _ := json.Marshal(struct {
		Task     string
		Command  TaskCommand
		Reason   string
		Revision int64
	}{string(taskID), command, reason, revision})
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}
