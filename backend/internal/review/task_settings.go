package review

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type taskReviewerSettingsStore interface {
	GetTaskReviewerSettings(context.Context, domain.SessionID) (domain.TaskReviewerSettings, bool, error)
	CheckTaskReviewerPanel(context.Context, domain.SessionID, []domain.TaskReviewer) (bool, error)
	SaveTaskReviewerSettings(context.Context, domain.SessionID, domain.TaskReviewerSettings, map[string]string, []string) error
}

func (e *Engine) savedTaskReviewerSettings(ctx context.Context, id domain.SessionID) (domain.TaskReviewerSettings, bool, error) {
	if store, ok := e.store.(taskReviewerSettingsStore); ok {
		return store.GetTaskReviewerSettings(ctx, id)
	}
	return domain.TaskReviewerSettings{}, false, nil
}

func (e *Engine) taskReviewerSettings(ctx context.Context, worker domain.SessionRecord) (domain.TaskReviewerSettings, error) {
	if settings, found, err := e.savedTaskReviewerSettings(ctx, worker.ID); found || err != nil {
		if err == nil && settings.PrimaryFromSession {
			harness, config, err := e.defaultReviewerSelection(ctx, worker)
			if err != nil {
				return domain.TaskReviewerSettings{}, err
			}
			settings.Reviewers[0].Harness, settings.Reviewers[0].AgentConfig = harness, config
		}
		return settings, err
	}
	harness, config, err := e.defaultReviewerSelection(ctx, worker)
	if err != nil {
		return domain.TaskReviewerSettings{}, err
	}
	roster, err := e.defaultAdditionalReviewers(ctx, worker)
	if err != nil {
		return domain.TaskReviewerSettings{}, err
	}
	settings := domain.TaskReviewerSettings{Reviewers: []domain.TaskReviewer{{ID: "primary", Harness: harness, AgentConfig: config}}}
	for index, member := range roster {
		settings.Reviewers = append(settings.Reviewers, domain.TaskReviewer{ID: fmt.Sprintf("additional-%d", index+1), Harness: member.Harness, AgentConfig: member.AgentConfig})
	}
	return settings, nil
}

// TaskReviewerSettings resolves the task-local roster or its inherited defaults.
func (e *Engine) TaskReviewerSettings(ctx context.Context, id domain.SessionID) (domain.TaskReviewerSettings, error) {
	worker, found, err := e.sessions.GetSession(ctx, id)
	if err != nil {
		return domain.TaskReviewerSettings{}, err
	}
	if !found {
		return domain.TaskReviewerSettings{}, fmt.Errorf("%w: worker session %q", ErrNotFound, id)
	}
	return e.taskReviewerSettings(ctx, worker)
}

func workflowReviewRunning(runs []domain.ReviewRun) bool {
	for _, run := range runs {
		if run.ParentRunID == "" && run.Status == domain.ReviewRunRunning && strings.HasPrefix(run.ID, WorkflowPrefix) {
			return true
		}
	}
	return false
}

// TaskReviewerMode tells editors which controls apply to this roster. A
// reservation protects the whole batch even if Auto Review has since changed.
func (e *Engine) TaskReviewerMode(ctx context.Context, id domain.SessionID) (string, error) {
	runs, err := e.store.ListReviewRunsBySession(ctx, id)
	if err != nil {
		return "", err
	}
	if workflowReviewRunning(runs) {
		return "reserved", nil
	}
	if store, ok := e.store.(taskReviewerSettingsStore); ok {
		pinned, err := store.CheckTaskReviewerPanel(ctx, id, nil)
		if err != nil {
			return "", err
		}
		if pinned {
			return "panel", nil
		}
	}
	return "native", nil
}

// SaveTaskReviewerSettings changes future launches without replacing any live
// runtime. A user's explicit skip also releases that member's waiting barrier.
func (e *Engine) SaveTaskReviewerSettings(ctx context.Context, id domain.SessionID, settings domain.TaskReviewerSettings) (domain.TaskReviewerSettings, error) {
	unlock := e.lockWorker(id)
	defer unlock()
	current, err := e.TaskReviewerSettings(ctx, id)
	if err != nil {
		return domain.TaskReviewerSettings{}, err
	}
	if len(settings.Reviewers) < len(current.Reviewers) || len(settings.Reviewers) == 0 {
		return domain.TaskReviewerSettings{}, fmt.Errorf("%w: preserve existing reviewers when appending to the task roster", ErrInvalid)
	}
	disabled := map[string]bool{}
	var additional []domain.ReviewerConfig
	for index, member := range settings.Reviewers {
		_, duplicate := disabled[member.ID]
		if member.ID == "" || strings.TrimSpace(member.ID) != member.ID || duplicate ||
			index < len(current.Reviewers) && member.ID != current.Reviewers[index].ID ||
			!member.Harness.IsKnown() || index == 0 && member.Disabled {
			return domain.TaskReviewerSettings{}, fmt.Errorf("%w: invalid reviewer or skipped primary", ErrInvalid)
		}
		if err := member.AgentConfig.Validate(); err != nil {
			return domain.TaskReviewerSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		disabled[member.ID] = member.Disabled
		if index > 0 {
			additional = append(additional, domain.ReviewerConfig{Harness: member.Harness, AgentConfig: member.AgentConfig})
		}
	}
	if err := domain.ValidateAdditionalReviewers(additional); err != nil {
		return domain.TaskReviewerSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	store, ok := e.store.(taskReviewerSettingsStore)
	if !ok {
		return domain.TaskReviewerSettings{}, fmt.Errorf("task reviewer settings storage unavailable")
	}
	runs, err := e.store.ListReviewRunsBySession(ctx, id)
	if err != nil {
		return domain.TaskReviewerSettings{}, err
	}
	// Serialize with ReserveWorkflowPass. Its batch includes every reviewer
	// field, even ones that do not affect role matching.
	if workflowReviewRunning(runs) {
		return domain.TaskReviewerSettings{}, ErrReviewAlreadyRunning
	}
	if _, err := store.CheckTaskReviewerPanel(ctx, id, settings.Reviewers); err != nil {
		return domain.TaskReviewerSettings{}, err
	}
	rows, err := e.store.ListReviewsBySession(ctx, id)
	if err != nil {
		return domain.TaskReviewerSettings{}, err
	}
	snapshots := map[string]string{}
	var skipped []string
	for _, run := range runs {
		if run.ParentRunID != "" || run.Status != domain.ReviewRunRunning || run.PanelDispatched || run.PanelSnapshot == "" {
			continue
		}
		var snapshot panelSnapshot
		if err := json.Unmarshal([]byte(run.PanelSnapshot), &snapshot); err != nil {
			return domain.TaskReviewerSettings{}, err
		}
		// Older in-flight panels did not snapshot setting IDs. Match their
		// frozen harness/config to the inherited roster once, before editing it.
		if len(snapshot.MemberSettings) == 0 {
			snapshot.MemberSettings = map[string]string{}
			used := map[string]bool{}
			for _, report := range runs {
				if report.ParentRunID != snapshot.Main.RunID {
					continue
				}
				for _, row := range rows {
					if row.ID != report.ReviewID || row.Slot == "" || snapshot.MemberSettings[row.ID] != "" {
						continue
					}
					for _, member := range current.Reviewers[1:] {
						if !used[member.ID] && member.Harness == row.Harness && member.AgentConfig.Equal(row.AgentConfig) {
							snapshot.MemberSettings[row.ID], used[member.ID] = member.ID, true
							break
						}
					}
				}
			}
		}
		if snapshot.SkippedReviewers == nil {
			snapshot.SkippedReviewers = map[string]bool{}
		}
		for reviewID, settingID := range snapshot.MemberSettings {
			if settingID != "primary" && disabled[settingID] {
				snapshot.SkippedReviewers[reviewID] = true
				skipped = append(skipped, reviewID)
			}
		}
		encoded, err := json.Marshal(snapshot)
		if err != nil {
			return domain.TaskReviewerSettings{}, err
		}
		snapshots[run.ID] = string(encoded)
	}
	if err := store.SaveTaskReviewerSettings(ctx, id, settings, snapshots, skipped); err != nil {
		return domain.TaskReviewerSettings{}, err
	}
	settings.PrimaryFromSession = false
	return settings, nil
}
