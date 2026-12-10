package domain

// TaskReviewerSettings is a task-local roster for subsequent launches. IDs keep
// supporting reviewers distinct even when they use the same harness and model.
type TaskReviewerSettings struct {
	// PrimaryFromSession retains the public session setters' inheritance semantics.
	// It is storage metadata, not part of the editable HTTP roster.
	PrimaryFromSession bool           `json:"-"`
	Reviewers          []TaskReviewer `json:"reviewers"`
}

// TaskReviewer identifies a reviewer and its task-local launch settings.
type TaskReviewer struct {
	ID          string          `json:"id"`
	Harness     ReviewerHarness `json:"harness"`
	AgentConfig AgentConfig     `json:"agentConfig"`
	Disabled    bool            `json:"disabled"`
}
