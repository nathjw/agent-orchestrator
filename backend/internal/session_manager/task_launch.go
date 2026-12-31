package sessionmanager

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// TaskLaunchDefaults excludes environment variables, scripts and instructions.
// Resolve against the chosen worker both at preview and after the upload.
type TaskLaunchDefaults struct {
	domain.WorkerLaunchDefaults
	// Populated after computing Key so existing project reviews stay valid.
	Memories *LaunchMemories `json:"memories,omitempty"`
}

func LaunchDefaults(p domain.ProjectRecord, worker domain.AgentHarness) TaskLaunchDefaults {
	return TaskLaunchDefaults{WorkerLaunchDefaults: p.WorkerLaunchDefaults(worker)}
}

// AutomationKey uses the existing defaults digest, including the project value
// even for an explicit override. Hosts that ignore autoReview will compare this
// against the bare defaults digest and reject the launch.
func (d TaskLaunchDefaults) AutomationKey(review *bool, merge bool) string {
	return workflow.Identity("task-automation-v1", d.Key, review, merge)
}

// CheckLaunchDefaults returns the checked defaults for the creation transaction
// and reports whether the operator reviewed a specific policy.
// A bare defaults key is valid only for clients inheriting project review.
func CheckLaunchDefaults(project domain.ProjectRecord, cfg ports.SpawnConfig) (TaskLaunchDefaults, bool, error) {
	if cfg.TaskReviewers != nil && (!cfg.PairedTaskLaunch || cfg.ExpectedLaunchKey == "" || cfg.WorkflowReaderKey == "" || cfg.ReviewerOverride != nil) {
		return TaskLaunchDefaults{}, false, domain.ErrTaskChanged
	}
	if cfg.ExpectedLaunchKey == "" {
		return TaskLaunchDefaults{}, false, nil
	}
	if cfg.ProjectID == "" || !project.ArchivedAt.IsZero() {
		return TaskLaunchDefaults{}, false, domain.ErrTaskChanged
	}
	defaults := LaunchDefaults(project, cfg.Harness)
	if cfg.AutoReviewOverride == nil && cfg.TaskReviewers == nil && cfg.ExpectedLaunchKey == defaults.Key {
		return defaults, false, nil
	}
	if !cfg.PairedTaskLaunch || cfg.ExpectedLaunchKey != defaults.AutomationKey(cfg.AutoReviewOverride, cfg.AutoMergeEnabled) {
		return TaskLaunchDefaults{}, false, domain.ErrTaskChanged
	}
	return defaults, true, nil
}
