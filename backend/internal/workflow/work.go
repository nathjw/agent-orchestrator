package workflow

import (
	"slices"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// SettlementSession holds the persisted facts for checking task members
// and identifying retired supervisors in the same snapshot.
type SettlementSession struct {
	ID                domain.SessionID
	ProjectID         domain.ProjectID
	Kind              domain.SessionKind
	TaskParentID      domain.SessionID
	IsTerminated      bool
	TaskAgentLocked   bool
	TaskAgentArchived bool
	Mode              domain.SessionMode
	Activity          domain.ActivityState
	Checkpoint        bool
}

// RequestSettlement preserves receipt order, including the first pending
// request masking later uncertain deliveries until it settles.
func RequestSettlement(item domain.WorkQueueItem, requests []domain.CoordinationWork, sessions []SettlementSession) Check {
	if len(requests) > 1000 {
		return Check{State: Failed, Reason: "request_limit"}
	}
	for _, w := range requests {
		switch {
		case w.Phase != "finished":
			return Check{State: Blocked, Reason: "request_active", Evidence: w.ID}
		case w.Outcome == "delivery_unknown" || w.WakeState == "delivery_unknown":
			return Check{State: Unknown, Reason: "delivery_unknown", Evidence: w.ID}
		case item.ID != "" && w.ID == domain.WorkQueueLeadRequestID(item.ID) && w.Operation == "spawn" && w.CallerSessionID == item.OrchestratorID && w.TargetSessionID == item.LeadSessionID:
			// The launch result notice is informational.
			continue
		case w.WakeState == "pending" && w.Outcome != "failed" && retiredSupervisorFollowup(item, w, sessions):
			// Keep the original callback. Failures must wait for the queue's
			// human intervention path even after the supervisor retires.
			continue
		case w.WakeState == "pending" || w.WakeState == "dispatching":
			return Check{State: Blocked, Reason: "wake_pending", Evidence: w.ID}
		}
	}
	return Check{State: Ready, Reason: "requests_settled"}
}

func retiredSupervisorFollowup(item domain.WorkQueueItem, w domain.CoordinationWork, sessions []SettlementSession) bool {
	m := w.MessageMetadata
	if item.ID == "" || item.LeadSessionID == "" || w.TargetSessionID != item.LeadSessionID ||
		(w.Operation != "send" && w.Operation != "steer") || !strings.HasPrefix(w.ID, "queue-followup-"+item.ID+"-") ||
		m == nil || m.SourceKind != domain.MessageSourceQueue || m.Intent != domain.MessageIntentWorkflowFollowup ||
		m.WorkItemID != item.ID || m.RequestID != w.ID {
		return false
	}
	return slices.ContainsFunc(sessions, func(s SettlementSession) bool {
		return s.ID == w.CallerSessionID && s.ProjectID == item.ProjectID && s.Kind == domain.KindOrchestrator && s.IsTerminated
	})
}

func Activity(id domain.SessionID, state domain.ActivityState, checkpoint bool) Check {
	if checkpoint || state == domain.ActivityActive || state == domain.ActivityBlocked || state == domain.ActivityWaitingInput {
		return Check{State: Blocked, Reason: "member_active", Evidence: string(id)}
	}
	return Check{State: Ready, Reason: "idle"}
}

func DirectRuntime(id, observed domain.SessionID, readiness string) Check {
	if id != observed || readiness != "ready" {
		return Check{State: Unknown, Reason: "runtime_unverified", Evidence: string(id)}
	}
	return Check{State: Ready, Reason: "runtime_ready"}
}

func Consent(revision int64, current domain.TaskAutoMerge) Check {
	if !current.Enabled || current.Owner != string(Direct) || current.Revision != revision {
		return Check{State: Blocked, Reason: "consent_changed"}
	}
	return Check{State: Ready, Reason: "consented"}
}

func QueueGeneration(expected int64, current domain.ProjectWorkQueue) Check {
	if !current.Running || current.Generation != expected {
		return Check{State: Blocked, Reason: "queue_changed"}
	}
	return Check{State: Ready, Reason: "queue_running"}
}

// DirectAdmission classifies the fresh session read after aggregate
// readiness. Even on a pass, the service must repeat execution and consent.
func DirectAdmission(ready bool, task domain.Session) Check {
	switch {
	case !ready && len(task.PRs) == 0:
		return Check{State: Blocked, Reason: "no_pr"}
	case !ready && task.DisplayStatus != "":
		return Check{State: Blocked, Reason: "display_status", Evidence: string(task.DisplayStatus)}
	case !ready:
		return Check{State: Blocked, Reason: "merge_guards"}
	case task.StatusReadiness != "" && task.StatusReadiness != "ready":
		return Check{State: Unknown, Reason: "runtime_unverified", Evidence: string(task.ID)}
	}
	return Check{State: Ready, Reason: "ready"}
}

func DirectMember(rec domain.SessionRecord) Check {
	// An exited controller is stopped. Idle Chat hibernation remains eligible.
	if rec.IsTerminated || rec.ExecutionBlocked() || rec.Activity.State == domain.ActivityExited {
		return Check{State: Blocked, Reason: "member_stopped", Evidence: string(rec.ID)}
	}
	return Activity(rec.ID, rec.Activity.State, rec.Metadata.ConversationCheckpointUnsettled)
}

func QueueItem(expected, current domain.WorkQueueItem) Check {
	if current.State != "in_progress" || current.Phase != "running" || current.CancelRequested || current.Revision != expected.Revision || current.LeadSessionID != expected.LeadSessionID || !current.Settings.AutoMerge {
		return Check{State: Blocked, Reason: "item_changed", Evidence: expected.ID}
	}
	return Check{State: Ready, Reason: "item_running"}
}

// OwnedWork contains the ordered request result and the active membership
// snapshot. An absent conversation does not create a pending Chat turn.
type OwnedWork struct {
	Requests Check
	Members  []Member
}

type Member struct {
	ID                      domain.SessionID
	Activity                domain.ActivityState
	Checkpoint, TurnPending bool
}

func (m Member) Settlement() Check {
	if c := Activity(m.ID, m.Activity, m.Checkpoint); !c.OK() {
		return c
	}
	if m.TurnPending {
		return Check{State: Blocked, Reason: "turn_pending", Evidence: string(m.ID)}
	}
	return Check{State: Ready, Reason: "settled"}
}

func (w OwnedWork) Settlement() Check {
	if w.Requests.State == "" {
		return Check{State: Unknown, Reason: "work_unknown"}
	}
	if !w.Requests.OK() {
		return w.Requests
	}
	for _, m := range w.Members {
		if c := m.Settlement(); !c.OK() {
			return c
		}
	}
	return Check{State: Ready, Reason: "settled"}
}
