package domain

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

// WorkerLaunchDefaults is the project snapshot shared by launch preview and
// the session insert. Preserve field order and the empty key in the v1 digest.
type WorkerLaunchDefaults struct {
	ProjectID            string           `json:"projectId"`
	DefaultWorker        AgentHarness     `json:"defaultWorker"`
	Worker               AgentHarness     `json:"worker"`
	Config               AgentConfig      `json:"config"`
	AutoReview           bool             `json:"autoReview"`
	WorkersRequestReview bool             `json:"workersRequestReview"`
	Reviewers            []ReviewerConfig `json:"reviewers"`
	Key                  string           `json:"key"`
}

func (p ProjectRecord) WorkerLaunchDefaults(worker AgentHarness) WorkerLaunchDefaults {
	c := p.Config
	if worker == "" {
		worker = c.Worker.Harness
	}
	config := c.AgentConfig.WithRole(worker, c.Worker)
	if config.Permissions == "" {
		config.Permissions = PermissionModeAuto
	}
	defaults := WorkerLaunchDefaults{
		ProjectID: p.ID, DefaultWorker: c.Worker.Harness, Worker: worker,
		Config:               config,
		AutoReview:           c.AutoReview,
		WorkersRequestReview: c.WorkersRequestReview,
		Reviewers:            append([]ReviewerConfig{c.ResolveReviewer(worker)}, c.AdditionalReviewers...),
	}
	data, _ := json.Marshal(defaults)
	defaults.Key = fmt.Sprintf("%x", sha256.Sum256(data))
	return defaults
}
