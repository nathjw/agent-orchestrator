package domain

import (
	"encoding/hex"
	"strings"
)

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

// WorkQueueMissingPRPrefix identifies the queue's one-shot publishing reminder.
const WorkQueueMissingPRPrefix = "queue-retry-missing-pr-"

// WorkQueueMissingPRReminder recognizes only a callback-free queue input to the lead.
func WorkQueueMissingPRReminder(w CoordinationWork) bool {
	return strings.HasPrefix(w.ID, WorkQueueMissingPRPrefix) && WorkQueueFollowup(w)
}

// WorkQueueFollowup identifies a daemon-owned, callback-free queue input.
func WorkQueueFollowup(w CoordinationWork) bool {
	m := w.MessageMetadata
	return w.Operation == "send" && w.WakeState == "unavailable" &&
		w.TargetSessionID != "" && w.CallerSessionID == w.TargetSessionID &&
		m != nil && m.SourceKind == MessageSourceQueue && m.Intent == MessageIntentWorkflowFollowup &&
		m.RequestID == w.ID && m.WorkItemID != ""
}

// WorkQueueAttentionItem identifies the callback-free orchestrator input created
// by NotifyAttention. Older receipts may lack metadata. Parse the entire 12-byte
// boundary from the right because item IDs themselves can contain hyphens.
func WorkQueueAttentionItem(w CoordinationWork) (string, bool) {
	id, ok := strings.CutPrefix(w.ID, "queue-attention-")
	if !ok || w.Operation != "send" || w.WakeState != "unavailable" || w.TargetSessionID == "" || w.CallerSessionID != w.TargetSessionID {
		return "", false
	}
	n := strings.LastIndexByte(id, '-')
	if n <= 0 || len(id[n+1:]) != 24 {
		return "", false
	}
	if _, err := hex.DecodeString(id[n+1:]); err != nil {
		return "", false
	}
	item := id[:n]
	if m := w.MessageMetadata; m != nil {
		if m.SourceKind != MessageSourceQueue || m.WorkItemID != "" && m.WorkItemID != item || m.RequestID != "" && m.RequestID != w.ID {
			return "", false
		}
	}
	return item, true
}
