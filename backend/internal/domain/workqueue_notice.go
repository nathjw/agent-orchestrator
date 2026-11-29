package domain

import "strings"

// WorkQueueStateNotice is the latest durable informational queue transition.
// Stage advances monotonically within an intent generation: stopping, failed,
// then confirmed stopped (or immediately started for running intent).
type WorkQueueStateNotice struct {
	ProjectID       ProjectID
	Generation      int64
	Running         bool
	Stage           int64
	RequestID       string
	TargetSessionID SessionID
	Message         string
	Affected        []WorkQueueNoticeTask
	Published       bool
}

// WorkQueueNoticeTask snapshots a queue-owned task at an intent transition.
type WorkQueueNoticeTask struct {
	ID     string                 `json:"id"`
	Title  string                 `json:"title"`
	Lead   SessionID              `json:"lead"`
	Agents []WorkQueueNoticeAgent `json:"agents"`
}

// WorkQueueNoticeAgent identifies an associated controller without granting ownership.
type WorkQueueNoticeAgent struct {
	ID   SessionID `json:"id"`
	Name string    `json:"name"`
}

// WorkQueueStateNoticeProject recognizes only the internal producer envelope,
// never a user-authored message whose text resembles a queue notice.
func WorkQueueStateNoticeProject(w CoordinationWork) (ProjectID, bool) {
	m := w.MessageMetadata
	if !strings.HasPrefix(w.ID, "queue-state-") || m == nil || m.SourceKind != MessageSourceQueue || m.WorkItemID != "" || m.Recipient == nil {
		return "", false
	}
	return m.Recipient.ProjectID, true
}
