package workqueue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

const (
	noticeStopping   int64 = 1
	noticeStopFailed int64 = 2
	noticeSettled    int64 = 3
)

func (s *Service) noticeLock(project domain.ProjectID) *sync.Mutex {
	lock, _ := s.noticeLocks.LoadOrStore(project, &sync.Mutex{})
	mutex, ok := lock.(*sync.Mutex)
	if !ok {
		panic("work queue notice lock has unexpected type")
	}
	return mutex
}

func matchesStateNotice(w domain.CoordinationWork, notice domain.WorkQueueStateNotice) bool {
	var input coordination.Input
	return w.ID == notice.RequestID && w.TargetSessionID == notice.TargetSessionID &&
		w.CallerSessionID == notice.TargetSessionID && w.Operation == "send" &&
		json.Unmarshal([]byte(w.PayloadJSON), &input) == nil && input.Message == notice.Message
}

// QueueNoticeGate serializes notice delivery so a newer notice cannot overtake
// one already being admitted. The store atomically fences dispatch against newer
// intent; SetRunning never waits for this lock or provider I/O. Stale pending
// notices retire without waking an agent or relaxing ordinary queue holds.
func (s *Service) QueueNoticeGate(ctx context.Context, w domain.CoordinationWork) (func(), bool, error) {
	if strings.HasPrefix(w.ID, domain.WorkQueueMissingPRPrefix) && w.MessageMetadata != nil && w.MessageMetadata.SourceKind == domain.MessageSourceQueue &&
		(w.Phase == "pending" || w.Phase == "dispatching") {
		current, err := s.missingPRCurrent(ctx, w)
		return func() {}, current, err
	}
	// A pending attention message from an unbound Implementation lead
	// cannot be reissued on restart. Let coordination reconcile any delivery
	// receipt and retire only the unaccepted request.
	if id, attention := domain.WorkQueueAttentionItem(w); attention && (w.Phase == "pending" || w.Phase == "dispatching") {
		item, found, err := s.d.Store.GetWorkQueueItem(ctx, id)
		if err != nil {
			return nil, false, err
		}
		return func() {}, found && (item.Settings.TaskType.WithDefault() != domain.TaskImplementation || item.Settings.WorkflowRef != ""), nil
	}
	project, notice := domain.WorkQueueStateNoticeProject(w)
	if !notice {
		return func() {}, true, nil
	}
	// Receipt observation cannot submit input and must not delay a new Stop.
	if w.Phase == "running" || w.Phase == "finished" {
		return func() {}, true, nil
	}
	lock := s.noticeLock(project)
	lock.Lock()
	current, found, err := s.d.Store.GetWorkQueueStateNotice(ctx, project)
	if err != nil {
		lock.Unlock()
		return nil, false, err
	}
	return lock.Unlock, found && matchesStateNotice(w, current), nil
}

func (s *Service) reconcileStateNotice(ctx context.Context, project domain.ProjectID) error {
	lock := s.noticeLock(project)
	// A slow notice send must not retain the scheduler's project worker and
	// delay actual shutdown. The durable pending transition is retried by the
	// coordination completion wake or the scheduler's safety sweep.
	if !lock.TryLock() {
		return nil
	}
	defer lock.Unlock()
	notice, found, err := s.d.Store.GetWorkQueueStateNotice(ctx, project)
	if err != nil || !found {
		return err
	}
	if notice.Published && notice.Stage == noticeSettled {
		return nil
	}
	stage := noticeSettled
	if !notice.Running {
		stage, err = s.stopNoticeStage(ctx, notice)
		if err != nil {
			return err
		}
	}
	if stage > notice.Stage {
		sessions, err := s.d.Store.ListSessions(ctx, project)
		if err != nil {
			return err
		}
		// Inform an existing project orchestrator. A notice must never create or
		// restore a controller, especially while the project queue is stopped.
		for _, rec := range sessions {
			if rec.Kind == domain.KindOrchestrator && !rec.IsTerminated {
				notice.TargetSessionID = rec.ID
				break
			}
		}
		if notice.TargetSessionID == "" {
			return nil
		}
		notice.Stage = stage
		hash := sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%d", project, notice.Generation, stage)))
		notice.RequestID = "queue-state-" + hex.EncodeToString(hash[:20])
		notice.Message, err = s.stateNoticeMessage(ctx, notice, sessions)
		if err != nil {
			return err
		}
		if err := s.d.Store.PrepareWorkQueueStateNotice(ctx, notice); err != nil {
			return err
		}
		notice.Published = false
	}
	if notice.Published {
		return nil
	}
	if err := s.d.Runtime.NotifyQueueState(ctx, notice); err != nil {
		return err
	}
	return s.d.Store.PublishWorkQueueStateNotice(ctx, project, notice.RequestID)
}

func (s *Service) stopNoticeStage(ctx context.Context, notice domain.WorkQueueStateNotice) (int64, error) {
	stage := noticeSettled
	for _, task := range notice.Affected {
		item, found, err := s.d.Store.GetWorkQueueItem(ctx, task.ID)
		if err != nil {
			return 0, err
		}
		if !found || item.State == "pending" {
			continue
		}
		if item.State == "completed" && item.Outcome == "completed" {
			// Ready can finish after Stop captures this item. Successful history
			// retires execution only when no live follow-up ownership remains.
			owners, err := s.d.Store.ListWorkQueueFollowupOwners(ctx, notice.ProjectID)
			if err != nil {
				return 0, err
			}
			owned := false
			for _, owner := range owners {
				owned = owned || owner.ID == item.ID
			}
			if !owned {
				continue
			}
		}
		pause, paused, err := s.d.Store.GetWorkQueuePause(ctx, item.ID)
		if err != nil {
			return 0, err
		}
		stopped := paused && pause.Stopped || item.State == "completed" && item.Outcome == "cancelled" || item.Phase == "paused" && item.LeadSessionID == ""
		if stopped {
			continue
		}
		if item.RuntimeFailures >= runtimeRetryLimit || strings.Contains(item.Error, "Follow-up stop failed:") || strings.Contains(item.Error, "Follow-up delivery failed:") {
			return noticeStopFailed, nil
		}
		stage = noticeStopping
	}
	return stage, nil
}

func (s *Service) stateNoticeMessage(ctx context.Context, notice domain.WorkQueueStateNotice, sessions []domain.SessionRecord) (string, error) {
	project, _, err := s.d.Store.GetProject(ctx, string(notice.ProjectID))
	if err != nil {
		return "", err
	}
	label := string(notice.ProjectID)
	if project.DisplayName != "" {
		label = compactNoticeName(project.DisplayName) + " (" + label + ")"
	}
	if notice.Running {
		return "NO ACTION NEEDED — Work queue started/resumed. Project: " + label + ". Eligible queued work and previously stopped tasks/agents can continue automatically under the existing queue controls. No manual restart or messages are needed. Existing locks, lane pauses and stop/resume safeguards still apply.", nil
	}
	var tasks []string
	for _, task := range notice.Affected {
		title := task.ID
		if task.Title != "" {
			title = compactNoticeName(task.Title) + " (" + task.ID + ")"
		}
		current, found, err := s.d.Store.GetWorkQueueItem(ctx, task.ID)
		if err != nil {
			return "", err
		}
		if found && current.LeadSessionID != "" {
			task.Lead = current.LeadSessionID
		}
		agents := make(map[domain.SessionID]bool)
		var names []string
		add := func(id domain.SessionID, name string) {
			if id == "" || agents[id] {
				return
			}
			agents[id] = true
			label := string(id)
			if name != "" {
				label = compactNoticeName(name) + " (" + label + ")"
			}
			names = append(names, label)
		}
		for _, a := range task.Agents {
			add(a.ID, a.Name)
		}
		for _, rec := range sessions {
			if task.Lead != "" && (rec.ID == task.Lead || rec.TaskParentID == task.Lead) {
				add(rec.ID, rec.DisplayName)
			}
		}
		add(task.Lead, "")
		if len(names) > 4 {
			extra := len(names) - 4
			names = append(names[:4], fmt.Sprintf("(+%d other associated agents)", extra))
		}
		if len(names) > 0 {
			title += ": " + strings.Join(names, ", ")
		}
		if len(strings.Join(tasks, "; "))+len(title) > 1900 {
			tasks = append(tasks, fmt.Sprintf("(+%d more queue-owned tasks)", len(notice.Affected)-len(tasks)))
			break
		}
		tasks = append(tasks, title)
	}
	taskContext := "none"
	if len(tasks) > 0 {
		taskContext = strings.Join(tasks, "; ")
	}
	state, fact := "stopping", "Shutdown is not yet confirmed; queue work must not continue."
	switch notice.Stage {
	case noticeSettled:
		state, fact = "stopped", "Their work is stopped; no queue work will or should continue."
	case noticeStopFailed:
		state, fact = "stop not confirmed", "Shutdown failed for some queue-owned work; it may still be running. No queue work should continue. A person must resolve the shutdown failure."
	}
	return fmt.Sprintf("NO ACTION NEEDED — Work queue %s. Project: %s. Affected queue-owned tasks/sessions and associated agents: %s. %s Do not message, restart or resume them. You will be notified when the queue resumes.", state, label, taskContext, fact), nil
}

func compactNoticeName(name string) string {
	return domain.BoundCoordinationText(strings.Join(strings.Fields(name), " "), 60)
}

// NotifyQueueState tracks an informational queue notice with its durable delivery identity.
func (r SessionRuntime) NotifyQueueState(ctx context.Context, notice domain.WorkQueueStateNotice) error {
	metadata := domain.NewMessageMetadata(domain.MessageSourceQueue, domain.CoordinationWorkDeliveryID(notice.RequestID), domain.MessagePurpose{Intent: domain.MessageIntentProgress}, domain.DaemonMessageIdentity())
	reason := "The work queue is stopping. Shutdown is not yet confirmed; queue work must not continue."
	if notice.Running {
		reason = "The work queue started or resumed. Eligible saved work can continue automatically; no manual restart or messages are needed."
	} else if notice.Stage == noticeSettled {
		reason = "Queue-owned work is stopped; no queue work should continue."
	} else if notice.Stage == noticeStopFailed {
		reason = "Queue shutdown is not confirmed. Some work may still be running; a person must resolve the shutdown failure."
	}
	metadata.Workflow = &domain.MessageWorkflowContext{State: "queue_state", Reason: reason}
	metadata.Recipient = &domain.MessageIdentity{Kind: "session", SessionID: notice.TargetSessionID, ProjectID: notice.ProjectID}
	_, err := r.Coordination.TrackQueueInput(ctx, notice.RequestID, notice.TargetSessionID, notice.Message, metadata)
	return err
}
