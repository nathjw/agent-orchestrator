package sessionmanager

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// TaskLaunchDefaults excludes environment variables, scripts and instructions.
// Resolve against the chosen worker both at preview and after the upload.
type TaskLaunchDefaults struct {
	ProjectID            string                  `json:"projectId"`
	DefaultWorker        domain.AgentHarness     `json:"defaultWorker"`
	Worker               domain.AgentHarness     `json:"worker"`
	Config               domain.AgentConfig      `json:"config"`
	AutoReview           bool                    `json:"autoReview"`
	WorkersRequestReview bool                    `json:"workersRequestReview"`
	Reviewers            []domain.ReviewerConfig `json:"reviewers"`
	Key                  string                  `json:"key"`
	// Populated after computing Key so existing project reviews stay valid.
	Memories *LaunchMemories `json:"memories,omitempty"`
}

func LaunchDefaults(p domain.ProjectRecord, worker domain.AgentHarness) TaskLaunchDefaults {
	c := p.Config
	worker = effectiveHarness(worker, domain.KindWorker, c)
	defaults := TaskLaunchDefaults{
		ProjectID: p.ID, DefaultWorker: c.Worker.Harness, Worker: worker,
		Config:               EffectiveSpawnAgentConfig(ports.SpawnConfig{Harness: worker, Kind: domain.KindWorker}, c),
		AutoReview:           c.AutoReview,
		WorkersRequestReview: c.WorkersRequestReview,
		Reviewers:            append([]domain.ReviewerConfig{c.ResolveReviewer(worker)}, c.AdditionalReviewers...),
	}
	data, _ := json.Marshal(defaults)
	defaults.Key = fmt.Sprintf("%x", sha256.Sum256(data))
	return defaults
}

// AutomationKey uses the existing defaults digest, including the project value
// even for an explicit override. Hosts that ignore autoReview will compare this
// against the bare defaults digest and reject the launch.
func (d TaskLaunchDefaults) AutomationKey(review *bool, merge bool) string {
	return workflow.Identity("task-automation-v1", d.Key, review, merge)
}

// CheckLaunchDefaults reports whether the operator reviewed a specific policy.
// A bare defaults key is valid only for clients inheriting project review.
func CheckLaunchDefaults(project domain.ProjectRecord, cfg ports.SpawnConfig) (bool, error) {
	if cfg.ExpectedLaunchKey == "" {
		return false, nil
	}
	if cfg.ProjectID == "" || !project.ArchivedAt.IsZero() {
		return false, domain.ErrTaskChanged
	}
	defaults := LaunchDefaults(project, cfg.Harness)
	if cfg.AutoReviewOverride == nil && cfg.ExpectedLaunchKey == defaults.Key {
		return false, nil
	}
	if !cfg.PairedTaskLaunch || cfg.ExpectedLaunchKey != defaults.AutomationKey(cfg.AutoReviewOverride, cfg.AutoMergeEnabled) {
		return false, domain.ErrTaskChanged
	}
	return true, nil
}
