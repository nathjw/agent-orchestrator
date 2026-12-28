package sessionmanager

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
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
