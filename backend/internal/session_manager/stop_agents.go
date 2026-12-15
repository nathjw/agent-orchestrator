package sessionmanager

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ErrInvalidStopScope rejects an ambiguous or unsupported stop selection.
var ErrInvalidStopScope = errors.New("invalid stop scope")

// StopAgentsSelection is a host-local selection, never a remote host address.
type StopAgentsSelection struct {
	Scope     string           `json:"scope" enum:"agent,task,project,host"`
	SessionID domain.SessionID `json:"sessionId,omitempty"`
	ProjectID domain.ProjectID `json:"projectId,omitempty"`
}

// StopAgentResult records one confirmed stop or its unconfirmed failure.
type StopAgentResult struct {
	SessionID      domain.SessionID
	AlreadyStopped bool
	Err            error
}

// StopAgents keeps all AO identities, workspaces, artifacts and conversations.
// Stop callers before children: their completion notifications must not wake a
// lead/orchestrator that the user just stopped. Exited callers are already
// fenced by coordination's durable wake dispatch rule.
func (m *Manager) StopAgents(ctx context.Context, selection StopAgentsSelection) ([]StopAgentResult, error) {
	var match func(domain.SessionRecord) bool
	switch selection.Scope {
	case "agent", "task":
		if selection.SessionID == "" || selection.ProjectID != "" {
			return nil, fmt.Errorf("%w: sessionId is required; projectId is not allowed", ErrInvalidStopScope)
		}
		root, found, err := m.store.GetSession(ctx, selection.SessionID)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, ErrNotFound
		}
		if selection.Scope == "task" && (root.Kind != domain.KindWorker || root.TaskParentID != "") {
			return nil, fmt.Errorf("%w: task scope requires a task lead", ErrInvalidStopScope)
		}
		if selection.Scope == "task" && root.TaskCostLimitReached {
			return m.stopCostHeldTask(ctx, root.ID)
		}
		match = func(rec domain.SessionRecord) bool {
			return rec.ID == root.ID || selection.Scope == "task" && rec.TaskParentID == root.ID
		}
	case "project":
		if selection.ProjectID == "" || selection.SessionID != "" {
			return nil, fmt.Errorf("%w: projectId is required; sessionId is not allowed", ErrInvalidStopScope)
		}
		if _, found, err := m.store.GetProject(ctx, string(selection.ProjectID)); err != nil {
			return nil, err
		} else if !found {
			return nil, ErrNotFound
		}
		match = func(rec domain.SessionRecord) bool { return rec.ProjectID == selection.ProjectID }
	case "host":
		if selection.SessionID != "" || selection.ProjectID != "" {
			return nil, fmt.Errorf("%w: host scope does not accept sessionId or projectId", ErrInvalidStopScope)
		}
		match = func(domain.SessionRecord) bool { return true }
	default:
		return nil, fmt.Errorf("%w: scope must be agent, task, project or host", ErrInvalidStopScope)
	}
	// Finish confirmed shutdown even if a menu closes or the connection drops.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	results := []StopAgentResult{}
	seen := map[domain.SessionID]bool{}
	// Refresh once after stopping callers to include children created just
	// before those callers stopped. New user-initiated starts remain explicit.
	for range 2 {
		rows, err := m.store.ListAllSessions(ctx)
		if err != nil {
			return results, err
		}
		sort.Slice(rows, func(i, j int) bool {
			rank := func(rec domain.SessionRecord) int {
				if rec.Kind == domain.KindOrchestrator {
					return 0
				}
				if rec.TaskParentID == "" {
					return 1
				}
				return 2
			}
			if a, b := rank(rows[i]), rank(rows[j]); a != b {
				return a < b
			}
			return rows[i].ID < rows[j].ID
		})
		for _, rec := range rows {
			if !match(rec) || seen[rec.ID] {
				continue
			}
			seen[rec.ID] = true
			result := StopAgentResult{SessionID: rec.ID, AlreadyStopped: rec.IsTerminated || rec.Activity.State == domain.ActivityExited && rec.HibernatedAt == nil}
			if !rec.IsTerminated {
				_, result.Err = m.exitAgent(ctx, rec.ID, true)
			}
			// A reviewer is independently owned; an exited lead does not prove
			// its reviewer stopped. Preserve its retained transcript and results.
			if selection.Scope != "agent" && rec.Kind == domain.KindWorker && rec.TaskParentID == "" {
				if err := m.terminateReviewer(ctx, rec.ID, "Stopped by user"); err != nil {
					result.Err = errors.Join(result.Err, fmt.Errorf("reviewer: %w", err))
				}
			}
			results = append(results, result)
		}
	}
	return results, nil
}

func (m *Manager) checkLaunchBudget(ctx context.Context, id domain.SessionID) error {
	rec, err := m.getRecord(ctx, id)
	if err != nil {
		return err
	}
	if rec.TaskCostLimitReached {
		return domain.ErrTaskCostLimitReached
	}
	return nil
}

// The durable budget hold already fences wakes and new owners, so sessions and
// reviewers can stop independently without the user-stop caller-first ordering.
func (m *Manager) stopCostHeldTask(ctx context.Context, id domain.SessionID) ([]StopAgentResult, error) {
	rows, err := m.store.ListAllSessions(ctx)
	if err != nil {
		return nil, err
	}
	var selected []domain.SessionRecord
	for _, rec := range rows {
		if rec.ID == id || rec.TaskParentID == id {
			selected = append(selected, rec)
		}
	}
	results := make([]StopAgentResult, len(selected))
	var wg sync.WaitGroup
	var mu sync.Mutex
	for index, rec := range selected {
		results[index] = StopAgentResult{SessionID: rec.ID, AlreadyStopped: rec.IsTerminated || rec.Activity.State == domain.ActivityExited && rec.HibernatedAt == nil}
		run := func(key string, stop func(context.Context) error) {
			wg.Go(func() {
				err := m.budgetStops.Do(ctx, key, 2*time.Minute, stop)
				mu.Lock()
				results[index].Err = errors.Join(results[index].Err, err)
				mu.Unlock()
			})
		}
		if !rec.IsTerminated {
			run("session:"+string(rec.ID), func(stopCtx context.Context) error {
				if rec.ProvisionState.IsProvisioning() {
					if err := m.cancelAsyncChatSpawn(stopCtx, rec.ID); err != nil {
						return err
					}
				}
				_, err := m.exitAgent(stopCtx, rec.ID, true)
				return err
			})
		}
		if rec.TaskParentID == "" {
			run("reviewers:"+string(rec.ID), func(stopCtx context.Context) error { return m.terminateReviewer(stopCtx, rec.ID, "Cost limit reached") })
		}
	}
	wg.Wait()
	return results, nil
}
