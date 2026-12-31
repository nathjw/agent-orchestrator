package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

const (
	catchupLimit      = 3
	dueScanLimit      = 100
	dispatchScanLimit = 100
	spawnLease        = 2 * time.Minute
	maxRunErrorBytes  = 512
)

// SessionSpawner is the existing user-facing session launch boundary.
type SessionSpawner interface {
	LaunchInFlight(domain.SessionID) bool
	Spawn(context.Context, ports.SpawnConfig) (domain.Session, int, int, error)
	Kill(context.Context, domain.SessionID) (bool, error)
}

// schedulerStore is deliberately separate from CRUD Store so focused CRUD
// tests and alternate read adapters need not implement daemon-only operations.
type schedulerStore interface {
	ListDueAutomations(context.Context, time.Time, int64) ([]domain.Automation, error)
	GetAutomationDispatch(context.Context, domain.AutomationRunID) (domain.AutomationVersion, bool, error)
	MaterializeAutomationRuns(context.Context, domain.Automation, []domain.AutomationRun, time.Time, time.Time) (bool, error)
	ClaimNextAutomationRun(context.Context, time.Time, time.Time) (domain.AutomationRun, bool, error)
	ListActiveAutomationRuns(context.Context) ([]domain.AutomationRun, error)
	GetSessionByAutomationRunID(context.Context, domain.AutomationRunID) (domain.SessionRecord, bool, error)
	GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
	MarkAutomationRunRunning(context.Context, domain.AutomationRunID, domain.SessionID, time.Time) (bool, error)
	CompleteAutomationRun(context.Context, domain.AutomationRunID, time.Time) (bool, error)
	FailAutomationRun(context.Context, domain.AutomationRunID, string, time.Time) (bool, error)
	ReleaseAutomationRun(context.Context, domain.AutomationRunID, string, time.Time) (bool, error)
}

func (s *Service) schedulerStore() (schedulerStore, error) {
	store, ok := s.store.(schedulerStore)
	if !ok {
		return nil, fmt.Errorf("automation scheduler storage is unavailable")
	}
	return store, nil
}

// Tick performs one bounded materialization, lifecycle projection, claim, and
// dispatch pass. One bad definition is joined into the returned diagnostic but
// does not prevent other definitions from progressing.
func (s *Service) Tick(ctx context.Context, at time.Time) error {
	if !s.DispatchGate.Enter() {
		return nil
	}
	defer s.DispatchGate.Leave()
	store, err := s.schedulerStore()
	if err != nil {
		return err
	}
	now := at.UTC()
	var problems []error
	if err := s.completeAndAdoptActive(ctx, store, now); err != nil {
		problems = append(problems, err)
	}
	due, err := store.ListDueAutomations(ctx, now, dueScanLimit)
	if err != nil {
		problems = append(problems, err)
	} else {
		for _, definition := range due {
			if err := s.materializeDefinition(ctx, store, definition, now); err != nil {
				problems = append(problems, fmt.Errorf("automation %s: %w", definition.ID, err))
			}
		}
	}

	// Claim the batch before launching anything. Each spawning claim blocks its
	// siblings, which guarantees at most one dispatch per definition this poll.
	claims := make([]domain.AutomationRun, 0)
	for len(claims) < dispatchScanLimit && ctx.Err() == nil {
		run, ok, claimErr := store.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
		if claimErr != nil {
			problems = append(problems, claimErr)
			break
		}
		if !ok {
			break
		}
		claims = append(claims, run)
	}
	for _, run := range claims {
		if err := s.dispatch(ctx, store, run, now); err != nil {
			problems = append(problems, fmt.Errorf("automation run %s: %w", run.ID, err))
		}
	}
	if ctx.Err() != nil {
		problems = append(problems, ctx.Err())
	}
	return errors.Join(problems...)
}

func (s *Service) materializeDefinition(ctx context.Context, store schedulerStore, definition domain.Automation, now time.Time) error {
	if !definition.Enabled || definition.NextRunAt.After(now) {
		return nil
	}
	occurrence := definition.NextRunAt.UTC()
	runs := make([]domain.AutomationRun, 0, catchupLimit)
	var last time.Time
	for !occurrence.After(now) && len(runs) < catchupLimit {
		runs = append(runs, domain.AutomationRun{
			ID: domain.AutomationRunID("automation-run-" + s.newID()), AutomationID: definition.ID,
			ScheduledFor: occurrence, Status: domain.AutomationRunPending,
			CreatedAt: now, UpdatedAt: now,
		})
		last = occurrence
		next, err := NextOccurrence(definition.RRuleText, definition.Timezone, occurrence)
		if err != nil {
			return err
		}
		occurrence = next
	}
	if !occurrence.After(now) {
		var err error
		occurrence, err = NextOccurrence(definition.RRuleText, definition.Timezone, now)
		if err != nil {
			return err
		}
	}
	if len(runs) == 0 {
		return nil
	}
	_, err := store.MaterializeAutomationRuns(ctx, definition, runs, last, occurrence)
	return err
}

func (s *Service) dispatch(ctx context.Context, store schedulerStore, run domain.AutomationRun, now time.Time) error {
	// A claim can wait behind other launches. Check revocations again here,
	// but never substitute the current prompt or launch settings.
	definition, allowed, err := store.GetAutomationDispatch(ctx, run.ID)
	if run.Restricted() {
		st, ok := store.(invocationStore)
		if !ok {
			return errors.New("restricted scheduler storage is unavailable")
		}
		if err != nil || !allowed {
			return errors.Join(err, st.RecoverInvocationClaim(context.WithoutCancel(ctx), run, now))
		}
		return s.dispatchInvocation(ctx, st, definition, run, now)
	}
	if err != nil || !allowed {
		message := "Automation dispatch revoked"
		if err != nil {
			message = runError(err)
		}
		_, releaseErr := store.ReleaseAutomationRun(context.WithoutCancel(ctx), run.ID, message, now)
		return errors.Join(err, releaseErr)
	}
	if s.spawner == nil {
		err := fmt.Errorf("session spawner is unavailable")
		_, releaseErr := store.ReleaseAutomationRun(context.WithoutCancel(ctx), run.ID, runError(err), now)
		return errors.Join(err, releaseErr)
	}
	cfg := ports.SpawnConfig{
		ProjectID: definition.ProjectID, Kind: definition.Kind, Harness: definition.Harness,
		AgentConfig:    ports.AgentConfig{Model: definition.Model, Mode: definition.Mode, Effort: definition.Effort},
		EffortOverride: definition.Model != "" || definition.Effort != "",
		Prompt:         definition.Prompt, DisplayName: definition.DisplayName, DisplayNameExplicit: definition.DisplayName != "", AutomationRunID: &run.ID,
	}
	spawn := s.spawner.Spawn
	if definition.AutomationWorker {
		isolated, ok := s.spawner.(interface {
			SpawnAutomationWorker(context.Context, ports.SpawnConfig) (domain.Session, int, int, error)
		})
		if !ok {
			err := errors.New("session service cannot enforce isolated automation workers")
			_, markErr := store.FailAutomationRun(context.WithoutCancel(ctx), run.ID, err.Error(), now)
			return errors.Join(err, markErr)
		}
		cfg = WorkerConfig(definition, run)
		spawn = isolated.SpawnAutomationWorker
	} else {
		// A synchronous terminal launch reserves the session before it can
		// publish the runtime handle. Drain this entire dispatch before Kill
		// reads that owner. Isolated workers have their own cancellable launch.
		done := make(chan struct{})
		if _, busy := s.projectLaunches.LoadOrStore(run.ID, done); busy {
			return nil
		}
		defer s.projectLaunches.Delete(run.ID)
		defer close(done)
	}
	session, _, _, spawnErr := spawn(ctx, cfg)
	if spawnErr != nil {
		var apiError *apierr.Error
		if session, ok, lookupErr := store.GetSessionByAutomationRunID(context.WithoutCancel(ctx), run.ID); lookupErr != nil {
			return errors.Join(spawnErr, lookupErr)
		} else if ok {
			if session.AutomationLaunchCompleted && session.ProvisionState.WithDefault() == domain.SessionProvisionReady {
				_, markErr := store.MarkAutomationRunRunning(context.WithoutCancel(ctx), run.ID, session.ID, now)
				return errors.Join(spawnErr, markErr)
			}
			if !session.IsTerminated {
				_, killErr := s.spawner.Kill(context.WithoutCancel(ctx), session.ID)
				if killErr != nil {
					return errors.Join(spawnErr, killErr)
				}
			}
			_, markErr := store.FailAutomationRun(context.WithoutCancel(ctx), run.ID, runError(spawnErr), now)
			return errors.Join(spawnErr, markErr)
		}
		// A paused project fails this occurrence rather than re-queueing it: the
		// pause holds until a person starts a session or changes its settings.
		permanent := errors.As(spawnErr, &apiError) && (apiError.Kind == apierr.KindInvalid || apiError.Kind == apierr.KindNotFound || apiError.Code == "AUTO_SPAWN_PAUSED")
		if permanent {
			_, markErr := store.FailAutomationRun(context.WithoutCancel(ctx), run.ID, runError(spawnErr), now)
			return errors.Join(spawnErr, markErr)
		}
		_, releaseErr := store.ReleaseAutomationRun(context.WithoutCancel(ctx), run.ID, runError(spawnErr), now)
		return errors.Join(spawnErr, releaseErr)
	}
	// Async Chat may have returned only a durable queue reservation. Let
	// reconciliation adopt the launch once the controller drains that queue.
	if session.ProvisionState.WithDefault() != domain.SessionProvisionReady {
		return nil
	}
	_, err = store.MarkAutomationRunRunning(context.WithoutCancel(ctx), run.ID, session.ID, now)
	return err
}

// Reconcile repairs crash-interrupted claims, projects durable completion, and
// materializes a bounded startup catch-up. Dispatch begins in the observer's
// immediate Tick after reconciliation.
func (s *Service) Reconcile(ctx context.Context) error {
	store, err := s.schedulerStore()
	if err != nil {
		return err
	}
	now := s.clock().UTC()
	var problems []error
	if err := s.completeAndAdoptActive(ctx, store, now); err != nil {
		problems = append(problems, err)
	}
	due, err := store.ListDueAutomations(ctx, now, dueScanLimit)
	if err != nil {
		problems = append(problems, err)
	} else {
		for _, definition := range due {
			if err := s.materializeDefinition(ctx, store, definition, now); err != nil {
				problems = append(problems, err)
			}
		}
	}
	return errors.Join(problems...)
}

func (s *Service) completeAndAdoptActive(ctx context.Context, store schedulerStore, now time.Time) error {
	runs, err := store.ListActiveAutomationRuns(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, run := range runs {
		if run.StopRequested {
			if err := s.stopAttempt(ctx, run); err != nil {
				problems = append(problems, err)
			}
			continue
		}
		if run.Restricted() {
			st, ok := store.(invocationStore)
			if !ok {
				problems = append(problems, errors.New("restricted scheduler storage is unavailable"))
				continue
			}
			if err := s.reconcileInvocation(ctx, st, run, now, nil); err != nil {
				problems = append(problems, fmt.Errorf("automation run %s: %w", run.ID, err))
			}
			continue
		}
		if _, launching := s.projectLaunches.Load(run.ID); launching {
			continue
		}
		if run.Status == domain.AutomationRunSpawning {
			expired := run.LeaseExpiresAt != nil && !run.LeaseExpiresAt.After(now)
			session, ok, lookupErr := store.GetSessionByAutomationRunID(ctx, run.ID)
			if lookupErr == nil && ok && expired && !session.IsTerminated && (session.AutomationWorker || session.ProvisionState.IsProvisioning()) {
				// A slow start can outlast the lease. A provisioning row alone
				// can also survive a failed startup scan with no live owner.
				if s.spawner != nil && s.spawner.LaunchInFlight(session.ID) {
					continue
				}
				// The controller may have drained the queue and exited the
				// launch registry between the durable read and the live check.
				session, ok, lookupErr = store.GetSessionByAutomationRunID(ctx, run.ID)
			}
			if lookupErr != nil {
				problems = append(problems, lookupErr)
			} else if ok && session.AutomationLaunchCompleted && session.ProvisionState.WithDefault() == domain.SessionProvisionReady {
				_, lookupErr = store.MarkAutomationRunRunning(ctx, run.ID, session.ID, now)
				if lookupErr != nil {
					problems = append(problems, lookupErr)
				} else if session.IsTerminated {
					if _, lookupErr = store.CompleteAutomationRun(ctx, run.ID, now); lookupErr != nil {
						problems = append(problems, lookupErr)
					}
				}
			} else if ok && expired {
				if lookupErr = s.rollbackIncompleteLaunch(ctx, store, run, session, now); lookupErr != nil {
					problems = append(problems, lookupErr)
				}
			} else if !ok && expired {
				// The daemon died between claiming and session creation, and
				// startup reconciliation ran before the lease expired. Release
				// the claim so later occurrences are not blocked forever.
				if _, lookupErr = store.ReleaseAutomationRun(ctx, run.ID, "Recovered expired spawn claim", now); lookupErr != nil {
					problems = append(problems, lookupErr)
				}
			}
			continue
		}
		var session domain.SessionRecord
		var ok bool
		if run.SessionID != nil {
			session, ok, err = store.GetSession(ctx, *run.SessionID)
		} else {
			session, ok, err = store.GetSessionByAutomationRunID(ctx, run.ID)
		}
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if !ok {
			_, failErr := store.FailAutomationRun(ctx, run.ID, "Linked session is missing", now)
			if failErr != nil {
				problems = append(problems, failErr)
			}
			continue
		}
		if run.SessionID == nil {
			if _, err := store.MarkAutomationRunRunning(ctx, run.ID, session.ID, now); err != nil {
				problems = append(problems, err)
			}
		}
		if session.IsTerminated {
			if _, err := store.CompleteAutomationRun(ctx, run.ID, now); err != nil {
				problems = append(problems, err)
			}
		}
	}
	return errors.Join(problems...)
}

func (s *Service) rollbackIncompleteLaunch(ctx context.Context, store schedulerStore, run domain.AutomationRun, session domain.SessionRecord, now time.Time) error {
	if s.spawner == nil {
		return fmt.Errorf("cannot roll back incomplete automation session %s: session spawner is unavailable", session.ID)
	}
	if _, err := s.spawner.Kill(ctx, session.ID); err != nil {
		return fmt.Errorf("roll back incomplete automation session %s: %w", session.ID, err)
	}
	_, err := store.FailAutomationRun(ctx, run.ID, "Recovered incomplete session launch", now)
	return err
}

func runError(err error) string {
	message := strings.Join(strings.Fields(err.Error()), " ")
	if len(message) > maxRunErrorBytes {
		message = message[:maxRunErrorBytes]
	}
	return message
}
