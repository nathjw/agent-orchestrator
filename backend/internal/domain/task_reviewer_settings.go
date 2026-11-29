package domain

// TaskReviewerSettings is a task-local roster for subsequent launches. IDs keep
// supporting reviewers distinct even when they use the same harness and model.
type TaskReviewerSettings struct {
	Reviewers []TaskReviewer `json:"reviewers"`
}

type TaskReviewer struct {
	ID          string          `json:"id"`
	Harness     ReviewerHarness `json:"harness"`
	AgentConfig AgentConfig     `json:"agentConfig"`
	Disabled    bool            `json:"disabled"`
}
