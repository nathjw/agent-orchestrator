package review

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func (e *Engine) releaseReviewer(ctx context.Context, r domain.Review, archive bool) error {
	return e.store.SettleReviewerStop(ctx, r.SessionID, domain.ReviewerStop{Reviews: []domain.Review{r}, Archive: archive}, e.clock())
}

// Probe the whole pane, not just an old supervised launch within it.
func (e *Engine) confirmPaneAbsent(ctx context.Context, r domain.Review) error {
	handle := reviewerSpecHandleID(LaunchSpec{WorkerID: r.SessionID, ReviewSessionID: r.ID, ReviewerSlot: r.Slot})
	for _, candidate := range ports.MissingRuntimeHandles(handle) {
		alive, err := e.launcher.Alive(ctx, candidate, "")
		if err != nil {
			return err
		}
		if alive {
			return fmt.Errorf("reviewer pane %s is still live: %w", candidate, ports.ErrRuntimeProbeInconclusive)
		}
	}
	return nil
}

// Old stop operations cleared handles without settling the reviewer. A closed
// worker alone cannot prove its independently owned provider or pane stopped.
// Probe without launching, adopting or destroying anything; storage rechecks
// the receipt and owner after the probe, including unfinished turns and runs.
func (e *Engine) recoverStoppedTaskReviewers(ctx context.Context) error {
	rows, err := e.store.ListStoppedTaskReviewers(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, r := range rows {
		unlock := e.lockWorker(r.SessionID)
		err := e.recoverStoppedReviewer(ctx, r)
		unlock()
		if err != nil && !errors.Is(err, domain.ErrTaskChanged) && !errors.Is(err, domain.ErrTaskOperationActive) {
			failures = append(failures, fmt.Errorf("recover stopped reviewer %s: %w", r.ID, err))
		}
	}
	return errors.Join(failures...)
}

func (e *Engine) recoverStoppedReviewer(ctx context.Context, r domain.Review) error {
	switch r.InterfaceMode {
	case domain.ReviewerInterfaceChat:
		if e.chatHostAbsent == nil || !e.chatHostAbsent(r.ID) {
			return nil
		}
	case domain.ReviewerInterfaceTUI:
		if err := e.confirmPaneAbsent(ctx, r); err != nil {
			return nil
		}
	default:
		return nil
	}
	return e.store.SettleReviewerStop(ctx, r.SessionID, domain.ReviewerStop{Reviews: []domain.Review{r}, RecoverTaskStop: true}, e.clock())
}

func (e *Engine) recordFailedLaunch(ctx context.Context, workerID domain.SessionID, reviewID string, launch LaunchResult, restore *domain.Review) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	mode := domain.ReviewerInterfaceTUI
	if _, chat := reviewerChatID(launch.HandleID); chat {
		mode = domain.ReviewerInterfaceChat
	}
	return e.store.RecordFailedReviewerLaunch(cleanup, workerID, domain.ReviewerLaunchFailure{
		ReviewID: reviewID, LaunchID: launch.LaunchID, HandleID: launch.HandleID, InterfaceMode: mode,
		ControllerGeneration: launch.ControllerGeneration,
		StopConfirmed:        launch.StopConfirmed, Restore: restore,
	}, e.clock())
}
