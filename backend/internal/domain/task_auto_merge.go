package domain

// TaskAutoMerge is explicit daemon permission for all current and future PRs of
// a task. Queue ownership always supersedes the direct-task setting.
type TaskAutoMerge struct {
	TaskID   SessionID `json:"taskId"`
	Enabled  bool      `json:"enabled"`
	Revision int64     `json:"revision"`
	Owner    string    `json:"owner" enum:"task,queue"`
	State    string    `json:"state" enum:"off,pending,blocked,merged"`
	Reason   string    `json:"reason"`
}
