package sessionmanager

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/pkg/contract"
)

// ErrTaskNotSafelyCompleted keeps live or unverified work out of bulk archival.
var ErrTaskNotSafelyCompleted = errors.New("task is not verified inactive and completed")

// RequestArchiveCompleted applies the bulk action's condition under the same
// fences as teardown. Client snapshots are never authority to stop live work.
func (m *Manager) RequestArchiveCompleted(ctx context.Context, id domain.SessionID, projectID domain.ProjectID) (KillResult, error) {
	if projectID == "" {
		return KillResult{}, ErrTaskNotSafelyCompleted
	}
	return m.kill(ctx, id, true, projectID)
}

// The lead's operation fence is already held. It also drains child creation.
// Reserve all existing children before checking any facts or stopping anyone;
// admitted input drains first, while later sends/resumes remain rejected until
// parent archival has committed. A failed verification releases every fence.
func (m *Manager) fenceCompletedTask(ctx context.Context, parent domain.SessionRecord, projectID domain.ProjectID) (func(), []domain.SessionRecord, error) {
	release, agents, err := m.fenceQuiescentTask(ctx, parent, projectID)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (func(), []domain.SessionRecord, error) { release(); return nil, nil, err }

	reader, ok := m.store.(interface {
		ListPRFactsForSession(context.Context, domain.SessionID) ([]domain.PRFacts, error)
	})
	if !ok {
		return fail(ErrTaskNotSafelyCompleted)
	}
	prs, err := reader.ListPRFactsForSession(ctx, parent.ID)
	if err != nil {
		return fail(err)
	}
	facts := make([]contract.PRFacts, len(prs))
	for i, pr := range prs {
		facts[i] = contract.PRFacts{Merged: pr.Merged, Closed: pr.Closed}
	}
	if contract.DeriveSCMStatus(facts) != contract.StatusMerged {
		return fail(ErrTaskNotSafelyCompleted)
	}
	return release, agents, nil
}

func (m *Manager) fenceQuiescentTask(ctx context.Context, parent domain.SessionRecord, projectID domain.ProjectID) (func(), []domain.SessionRecord, error) {
	var releases []func()
	release := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}
	fail := func(err error) (func(), []domain.SessionRecord, error) { release(); return nil, nil, err }
	if parent.ProjectID != projectID || parent.Kind != domain.KindWorker || parent.TaskParentID != "" || parent.IsTerminated || parent.IsTaskPreparation || parent.ProvisionState.WithDefault() != domain.SessionProvisionReady {
		return fail(ErrTaskNotSafelyCompleted)
	}
	rows, err := m.store.ListSessions(ctx, projectID)
	if err != nil {
		return fail(err)
	}
	var agents []domain.SessionRecord
	for _, row := range rows {
		if row.TaskParentID == parent.ID {
			agents = append(agents, row)
		}
	}
	sort.Slice(agents, func(i, j int) bool { return agents[i].ID < agents[j].ID })
	for _, agent := range agents {
		if err := m.beginAgentOperation(ctx, agent.ID, agentOperationTaskAgent); err != nil {
			return fail(fmt.Errorf("verify task agent %s: %w", agent.ID, ErrTaskNotSafelyCompleted))
		}
		id := agent.ID
		releases = append(releases, func() { m.endAgentOperation(id, agentOperationTaskAgent) })
	}
	for _, candidate := range append([]domain.SessionRecord{parent}, agents...) {
		// A child may have completed a mode switch between roster discovery and
		// acquiring its operation fence. Choose its intake gate from a fresh row.
		row, found, err := m.store.GetSession(ctx, candidate.ID)
		if err != nil {
			return fail(err)
		}
		if !found || row.ProjectID != projectID || row.TaskParentID != candidate.TaskParentID {
			return fail(ErrTaskNotSafelyCompleted)
		}
		if domain.NormalizeSessionMode(row.Mode) == domain.SessionModeChat && !row.IsTerminated {
			fencer, ok := m.chat.(interface {
				FenceIdleChat(context.Context, domain.SessionID) (func(), error)
			})
			if !ok {
				return fail(ErrTaskNotSafelyCompleted)
			}
			endFence, err := fencer.FenceIdleChat(ctx, row.ID)
			if err != nil {
				return fail(fmt.Errorf("verify Chat intake %s: %w: %w", row.ID, ErrTaskNotSafelyCompleted, err))
			}
			releases = append(releases, endFence)
		}
		lastInput, endDrain := m.beginTerminalInputDrain(row)
		if submission := m.lastTerminalSubmissionAt(row); submission.After(lastInput) {
			lastInput = submission
		}
		if endDrain != nil {
			releases = append(releases, endDrain)
		}
		current, found, err := m.store.GetSession(ctx, row.ID)
		if err != nil {
			return fail(err)
		}
		if !found || current.ProjectID != projectID || current.TaskParentID != row.TaskParentID || current.TaskAgentStopPending {
			return fail(ErrTaskNotSafelyCompleted)
		}
		if row.ID != parent.ID {
			if current.Kind != domain.KindTaskAgent {
				return fail(ErrTaskNotSafelyCompleted)
			}
			if current.IsTerminated {
				continue
			}
		}
		if current.IsTaskPreparation || current.ProvisionState.WithDefault() != domain.SessionProvisionReady {
			return fail(ErrTaskNotSafelyCompleted)
		}
		if current.IsTerminated || m.SessionStatusReadiness(current) != "ready" ||
			(current.Activity.State != domain.ActivityIdle && current.Activity.State != domain.ActivityExited) {
			return fail(ErrTaskNotSafelyCompleted)
		}
		if domain.NormalizeSessionMode(current.Mode) == domain.SessionModeTUI && current.Activity.State == domain.ActivityIdle && (current.FirstSignalAt.IsZero() || !tuiIdleAfterInput(current, lastInput)) {
			return fail(ErrTaskNotSafelyCompleted)
		}
		if active, err := m.hasActiveInterfaceTransition(ctx, current.ID); err != nil {
			return fail(err)
		} else if active {
			return fail(ErrTaskNotSafelyCompleted)
		}
	}
	return release, agents, nil
}
