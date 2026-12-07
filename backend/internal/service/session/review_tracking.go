package session

import (
	"context"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type reviewTrackingStore interface {
	ListOpenReviewTargets(context.Context) ([]domain.ReviewTarget, error)
	ObserveReviewTarget(context.Context, domain.ReviewTarget) error
	RecordReviewObservationUnavailable(context.Context, domain.SessionID, time.Time) error
}

// ReconcileReviewTargets observes independent targets without calling lifecycle
// PR reactions, review dispatch, ownership attribution or implementation fixes.
// The observer supplies a fetcher under its credential and provider cooldown
// policy. A nil fetcher still reconciles locally saved merge evidence.
func (s *Service) ReconcileReviewTargets(ctx context.Context, fetch func(context.Context, ports.SCMPRRef) (ports.SCMObservation, error)) error {
	st, ok := s.store.(reviewTrackingStore)
	if !ok {
		return nil
	}
	targets, err := st.ListOpenReviewTargets(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.refreshReviewTarget(ctx, st, target, fetch)
		if err != nil && !errors.Is(err, domain.ErrTaskOperationActive) && !errors.Is(err, domain.ErrTaskExecutionClosed) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
func (s *Service) refreshReviewTarget(ctx context.Context, st reviewTrackingStore, target domain.ReviewTarget, fetch func(context.Context, ports.SCMPRRef) (ports.SCMObservation, error)) error {
	fetchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if target.PR.Merged {
		return s.archiveReviewTarget(fetchCtx, target.TaskID)
	}
	if fetch == nil {
		return nil
	}
	repo, err := scmRepoForClaim(target.PR.URL)
	if err != nil {
		return err
	}
	observedAt := s.clock().UTC()
	obs, err := fetch(fetchCtx, ports.SCMPRRef{Repo: repo, Number: target.PR.Number, URL: target.PR.URL})
	cancel()
	// A provider timeout must not cancel its own failure record. Bound persistence
	// separately while still respecting cancellation of the reconciliation itself.
	ctx, persistCancel := context.WithTimeout(ctx, 30*time.Second)
	defer persistCancel()
	if err != nil {
		return errors.Join(err, st.RecordReviewObservationUnavailable(ctx, target.TaskID, observedAt))
	}
	if obs.Error != nil {
		return errors.Join(obs.Error, st.RecordReviewObservationUnavailable(ctx, target.TaskID, observedAt))
	}
	if !obs.Fetched {
		return st.RecordReviewObservationUnavailable(ctx, target.TaskID, observedAt)
	}
	// Require exact identity. Missing/unavailable responses never imply closure or merge.
	canonical, number, err := normalizePRRef(firstNonEmpty(obs.PR.HTMLURL, obs.PR.URL), "")
	if err != nil || canonical != target.PR.URL || number != target.PR.Number {
		return errors.Join(ErrInvalidPRRef, st.RecordReviewObservationUnavailable(ctx, target.TaskID, observedAt))
	}
	obs.PR.URL, obs.PR.Number = canonical, number
	obs.Provider, obs.Host, obs.Repo = repo.Provider, repo.Host, repo.Repo
	pr, _, _, _, _ := claimRowsFromSCM("", obs, ports.ReviewWritePreserve, observedAt, domain.SessionRecord{})
	// Aggregate review metadata is evidence from this successful observation;
	// this does not claim a complete thread fetch or dispatch feedback.
	if obs.Review.Decision != "" {
		pr.ReviewObservedAt = observedAt
		pr.ReviewPartial = obs.Review.Partial
	}
	if err := st.ObserveReviewTarget(ctx, domain.NewReviewTarget(target.TaskID, target.ProjectID, pr, observedAt)); err != nil {
		return err
	}
	return s.archiveReviewTarget(ctx, target.TaskID)
}

func (s *Service) archiveReviewTarget(ctx context.Context, id domain.SessionID) error {
	if archiver, ok := s.manager.(interface {
		ArchiveReviewedTarget(context.Context, domain.SessionID) error
	}); ok {
		// Storage rechecks saved merge evidence and preferences at transition time.
		err := archiver.ArchiveReviewedTarget(ctx, id)
		if errors.Is(err, domain.ErrTaskUnsettled) || errors.Is(err, domain.ErrTaskDeliveryUnaccepted) || errors.Is(err, domain.ErrTaskCostLimitReached) || errors.Is(err, domain.ErrTaskChanged) {
			return nil
		}
		return err
	}
	return nil
}

// SetReviewAutoArchive updates the saved review preference without admitting execution.
func (s *Service) SetReviewAutoArchive(ctx context.Context, id domain.SessionID, enabled bool, revision int64) (domain.TaskWorkflow, error) {
	st, ok := s.store.(interface {
		SetReviewAutoArchive(context.Context, domain.SessionID, bool, int64) (domain.TaskWorkflow, error)
	})
	if !ok {
		return domain.TaskWorkflow{}, ErrSCMUnavailable
	}
	task, err := st.SetReviewAutoArchive(ctx, id, enabled, revision)
	return task, toAPIError(err)
}
