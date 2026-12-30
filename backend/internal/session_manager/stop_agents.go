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
	ReviewerErr    error
	Err            error
}

// StopAgents keeps all AO identities, workspaces, artifacts and conversations.
// Stop callers before children: their completion notifications must not wake a
// lead/orchestrator that the user just stopped. Exited callers are already
// fenced by coordination's durable wake dispatch rule.
func (m *Manager) StopAgents(ctx context.Context, selection StopAgentsSelection) ([]StopAgentResult, error) {
	guarded := ExpectedAgentRevision(ctx) != ""
	rootID := selection.SessionID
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
		if err := checkAgentRevision(ctx, root); err != nil {
			return nil, err
		}
		if selection.Scope == "task" && root.TaskCostLimitReached {
			return m.stopCostHeldTask(ctx, root.ID)
		}
		match = func(rec domain.SessionRecord) bool {
			return rec.ID == root.ID || selection.Scope == "task" && rec.TaskParentID == root.ID && rec.ProjectID == root.ProjectID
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
		if guarded {
			return nil, ErrInvalidStopScope
		}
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
	for pass := range 2 {
		rows, err := m.store.ListAllSessions(ctx)
		if err != nil {
			return results, err
		}
		// Check the selected root before touching any member or reviewer.
		if guarded && pass == 0 {
			roots := 0
			for _, rec := range rows {
				if rec.ID == selection.SessionID || selection.Scope == "project" && match(rec) && rec.Kind == domain.KindOrchestrator && !rec.IsTerminated {
					if err := checkAgentRevision(ctx, rec); err != nil {
						return nil, err
					}
					rootID = rec.ID
					roots++
				}
			}
			if roots != 1 {
				return nil, domain.ErrTaskChanged
			}
		}
		sort.Slice(rows, func(i, j int) bool {
			rank := func(rec domain.SessionRecord) int {
				if guarded && rec.ID == rootID {
					return -1
				}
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
				stopCtx := ctx
				var member *domain.SessionRecord
				if guarded && rec.ID != rootID && rec.Kind != domain.KindOrchestrator {
					stopCtx = WithAgentRevision(ctx, AgentRevision(rec))
					member = &rec
				}
				var validated bool
				if guarded && ExpectedAgentRevision(stopCtx) == "" {
					// Missing runtime identity must not disable the lease check.
					result.Err = domain.ErrTaskChanged
				} else {
					// The list can predate another stop. A restart needs proof
					// that this call stopped the selected running generation.
					single := guarded && selection.Scope == "agent"
					_, validated, result.Err = m.exitAgentWithValidation(stopCtx, rec.ID, !single, member)
					if single && errors.Is(result.Err, ErrAgentExited) {
						result.AlreadyStopped, result.Err = true, nil
					}
				}
				if guarded && !validated {
					if rec.ID == rootID && (errors.Is(result.Err, domain.ErrTaskChanged) ||
						errors.Is(result.Err, ErrTerminated) || errors.Is(result.Err, ErrNotFound)) {
						return nil, domain.ErrTaskChanged
					}
					if rec.ID == rootID && selection.Scope != "agent" {
						return nil, result.Err
					}
					// A stale lead cannot authorize stopping its reviewer.
					results = append(results, result)
					continue
				}
			}
			// A reviewer is independently owned; an exited lead does not prove
			// its reviewer stopped. Preserve its retained transcript and results.
			if selection.Scope != "agent" && rec.Kind == domain.KindWorker && rec.TaskParentID == "" {
				if err := m.terminateReviewer(ctx, rec.ID, "Stopped by user"); err != nil {
					result.ReviewerErr = err
				}
			}
			results = append(results, result)
		}
	}
	return results, nil
}

// Called under the agent lease. An execution fence alone is not evidence
// that the retained generation finished shutting down.
func (m *Manager) checkRetainedStop(ctx context.Context, listed, current domain.SessionRecord) error {
	settled := func(r domain.SessionRecord) bool {
		return !r.IsTerminated && r.Activity.State == domain.ActivityExited && r.HibernatedAt == nil &&
			!r.TaskAgentStopPending && r.TaskOperationID == "" && !r.ProvisionState.IsProvisioning()
	}
	if !settled(listed) || !settled(current) || ExpectedAgentRevision(ctx) == "" || AgentRevision(current) != ExpectedAgentRevision(ctx) ||
		current.TaskLifecycle != listed.TaskLifecycle || current.TaskAgentArchived != listed.TaskAgentArchived ||
		current.TaskAgentLocked != listed.TaskAgentLocked || current.TaskCostLimitReached != listed.TaskCostLimitReached ||
		listed.WorkQueueHeld && !current.WorkQueueHeld || listed.WorkQueueCancelled && !current.WorkQueueCancelled {
		return domain.ErrTaskChanged
	}
	switch current.TaskLifecycle {
	case "", domain.TaskOpen, domain.TaskOnHold, domain.TaskCompleted, domain.TaskArchived:
	default:
		return domain.ErrTaskChanged
	}
	lead := current.ID
	if current.TaskParentID != "" {
		lead = current.TaskParentID
	}
	if current.TaskCostLimitReached {
		store, ok := m.store.(interface {
			ShutdownBudget(context.Context, domain.SessionID) (domain.TaskCostLimit, error)
		})
		if !ok {
			return domain.ErrTaskChanged
		}
		budget, err := store.ShutdownBudget(ctx, lead)
		if err != nil {
			return err
		}
		if budget.TaskID != lead || budget.StopPending || budget.GroupStopID != "" ||
			!(budget.Reached || budget.GroupReached || budget.GroupResumeRequired) {
			return domain.ErrTaskChanged
		}
	}
	if current.WorkQueueHeld || current.WorkQueueCancelled {
		return m.checkQueueStop(ctx, current, lead)
	}
	return nil
}

func (m *Manager) checkQueueStop(ctx context.Context, current domain.SessionRecord, lead domain.SessionID) error {
	store, ok := m.store.(interface {
		WorkQueueItemForSession(context.Context, domain.SessionID) (domain.WorkQueueItem, bool, error)
		GetWorkQueuePause(context.Context, string) (domain.WorkQueuePause, bool, error)
	})
	if !ok || !current.WorkQueueOwned {
		return domain.ErrTaskChanged
	}
	item, found, err := store.WorkQueueItemForSession(ctx, current.ID)
	if err != nil {
		return err
	}
	if !found || item.ID == "" || item.ProjectID != current.ProjectID || item.LeadSessionID != lead {
		return domain.ErrTaskChanged
	}
	if item.CancelRequested && item.State == "completed" && item.Phase == "completed" && item.Outcome == "cancelled" {
		return nil
	}
	// A pause captures only previously active controllers, but Stopped
	// confirms the entire team, including members that were already idle.
	pause, found, err := store.GetWorkQueuePause(ctx, item.ID)
	if err != nil {
		return err
	}
	if !found || !pause.Stopped || current.WorkQueueCancelled || item.CancelRequested && !pause.Cancelled {
		return domain.ErrTaskChanged
	}
	return nil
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
	for index, rec := range selected {
		results[index] = StopAgentResult{SessionID: rec.ID, AlreadyStopped: rec.IsTerminated || rec.Activity.State == domain.ActivityExited && rec.HibernatedAt == nil}
		run := func(key string, dst *error, stop func(context.Context) error) {
			wg.Go(func() {
				err := m.budgetStops.Do(ctx, key, 2*time.Minute, stop)
				*dst = err
			})
		}
		if !rec.IsTerminated {
			run("session:"+string(rec.ID), &results[index].Err, func(stopCtx context.Context) error {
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
			run("reviewers:"+string(rec.ID), &results[index].ReviewerErr, func(stopCtx context.Context) error { return m.terminateReviewer(stopCtx, rec.ID, "Cost limit reached") })
		}
	}
	wg.Wait()
	return results, nil
}
