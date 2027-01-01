package automation

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

type controlStore interface {
	ControlReceipt(context.Context, domain.AutomationRequest) (domain.AutomationControlResult, bool, error)
	ApplyAutomationControl(context.Context, domain.AutomationRequest, domain.AutomationControl, domain.AutomationRun, time.Time) (domain.AutomationControlResult, bool, error)
	AutomationFeed(context.Context, int64, int64) ([]domain.AutomationRun, error)
}

func archivedConflict() error {
	return apierr.Conflict("AUTOMATION_ARCHIVED", "Restore this automation before changing it", nil)
}

func controlError(err error) error {
	if errors.Is(err, domain.ErrCheckpointMissing) {
		return apierr.Conflict("CHECKPOINT_MISSING", "The captured checkpoint is missing or invalid", nil)
	}
	if errors.Is(err, domain.ErrAutomationChanged) {
		return apierr.Conflict("AUTOMATION_STATE_CONFLICT", "Automation or attempt changed. Refresh before trying again.", nil)
	}
	return requestError(err)
}

// Control never dispatches a new session. The normal poller claims all sources.
func (s *Service) Control(ctx context.Context, key string, cmd domain.AutomationControl) (domain.AutomationControlResult, error) {
	var empty domain.AutomationControlResult
	store, ok := s.store.(controlStore)
	if !ok {
		return empty, requestError(nil)
	}
	req, err := requestIdentity(key, cmd.AutomationID, cmd)
	if err != nil {
		return empty, err
	}
	saved, replay, err := store.ControlReceipt(ctx, req)
	if err != nil {
		return empty, controlError(err)
	}
	if replay {
		return s.controlResult(ctx, cmd, saved)
	}

	if err := validateControl(&cmd); err != nil {
		return empty, err
	}
	a, err := s.readDefinition(ctx, cmd.AutomationID)
	if err != nil {
		return empty, err
	}
	if a.Revision != cmd.ExpectedRevision {
		// A concurrent identical archive/restore may just have committed.
		saved, found, err := store.ControlReceipt(ctx, req)
		if err != nil {
			return empty, controlError(err)
		}
		if found {
			return s.controlResult(ctx, cmd, saved)
		}
		return empty, revisionConflict(a.Revision)
	}
	if a.ArchivedAt != nil && cmd.Action != domain.AutomationRestore && cmd.Action != domain.AutomationStop {
		return empty, archivedConflict()
	}
	next, err := s.prepareControl(ctx, cmd, a)
	if err != nil {
		return empty, err
	}
	saved, replay, err = store.ApplyAutomationControl(ctx, req, cmd, next, s.clock().UTC())
	if err != nil {
		return empty, controlError(err)
	}
	if cmd.Action == domain.AutomationStop && saved.Run.Status != domain.AutomationRunCancelled && !replay {
		// Intent is durable before a potentially blocking kill. Startup and
		// subsequent ticks finish the same attempt if the caller disconnects.
		if err := s.stopAttempt(ctx, *saved.Run); err != nil {
			return empty, apierr.Internal("AUTOMATION_STOP_FAILED", "Failed to verify automation stop")
		}
	}
	return s.controlResult(ctx, cmd, saved)
}

func validateControl(cmd *domain.AutomationControl) error {
	invalid := apierr.Invalid("INVALID_AUTOMATION_CONTROL", "Provide the confirmed revision, selected attempt for run operations and a reason only for skip", nil)
	if cmd.MarkPendingOverride != nil && cmd.Action != domain.AutomationRunNow && cmd.Action != domain.AutomationRetryRun {
		return invalid
	}
	if cmd.ExpectedRevision < 1 || cmd.Action != domain.AutomationSkip && cmd.Reason != "" {
		return invalid
	}
	checkpoint := cmd.Action == domain.AutomationResetCheckpoint || cmd.Action == domain.AutomationRetryFinalization
	if checkpoint != (cmd.ExpectedGeneration != nil) || checkpoint && *cmd.ExpectedGeneration < 0 {
		return invalid
	}
	switch cmd.Action {
	case domain.AutomationResetCheckpoint, domain.AutomationRunNow, domain.AutomationArchive, domain.AutomationRestore:
		if cmd.RunID != "" || cmd.ExpectedAttempt != nil {
			return invalid
		}
	case domain.AutomationRetryFinalization, domain.AutomationRetryRun, domain.AutomationStop, domain.AutomationRelease, domain.AutomationSkip:
		if cmd.RunID == "" || cmd.ExpectedAttempt == nil || *cmd.ExpectedAttempt < 0 {
			return invalid
		}
		cmd.Reason = strings.TrimSpace(cmd.Reason)
		if cmd.Action == domain.AutomationSkip && (cmd.Reason == "" || len(cmd.Reason) > maxRunErrorBytes) {
			return invalid
		}
	default:
		return invalid
	}
	return nil
}

func (s *Service) prepareControl(ctx context.Context, cmd domain.AutomationControl, a domain.Automation) (domain.AutomationRun, error) {
	var next domain.AutomationRun
	if cmd.MarkPendingOverride != nil && (!domain.RestrictedAutomation(a.Target) || a.DraftGrant == nil || *cmd.MarkPendingOverride && !a.Enabled) {
		return next, apierr.Invalid("INVALID_DRAFT_GRANT", "Pending overrides require a reviewed draft grant on this schedule and an enabled schedule to opt in", nil)
	}
	if cmd.Action == domain.AutomationRunNow || cmd.Action == domain.AutomationRetryRun || cmd.Action == domain.AutomationRelease {
		if domain.RestrictedAutomation(a.Target) {
			if err := s.validateRestricted(ctx, a); err != nil {
				return next, err
			}
		} else {
			project, found, err := s.store.GetProject(ctx, string(a.ProjectID))
			if err != nil {
				return next, requestError(err)
			}
			if !found || !project.ArchivedAt.IsZero() {
				return next, apierr.NotFound("PROJECT_NOT_FOUND", "Unknown project")
			}
		}
	}
	if cmd.Action == domain.AutomationRetryRun || cmd.Action == domain.AutomationRelease {
		detail, err := s.Detail(ctx, a.ID, cmd.RunID)
		if err != nil {
			return next, err
		}
		if cmd.Action == domain.AutomationRelease {
			// Archive can hold a queued retry. Refresh its comparison against
			// the newly confirmed settings without changing its source.
			if detail.Run.RetryOf == "" {
				return next, nil
			}
			prior := detail.Run.RetryContext
			if prior == nil {
				return next, controlError(domain.ErrAutomationChanged)
			}
			original, err := s.Detail(ctx, a.ID, prior.OriginalRunID)
			if err != nil {
				return next, err
			}
			// The source session may have been deleted since the retry
			// was queued. Its effects and trigger are immutable evidence.
			prior.ChangedFields = changedFields(a, original.Version)
			next.RetryContext = prior
			return next, nil
		}
		if detail.Run.Revision == nil || (detail.Run.Status != domain.AutomationRunFailed && detail.Run.Status != domain.AutomationRunCancelled) {
			return next, controlError(domain.ErrAutomationChanged)
		}
		next.RetryContext, err = s.retryContext(ctx, a, detail)
		if err != nil {
			return next, err
		}
	}
	if cmd.Action == domain.AutomationRunNow || cmd.Action == domain.AutomationRetryRun {
		next.ID = domain.AutomationRunID("automation-run-" + s.newID())
	}
	return next, nil
}

// A stop receipt acknowledges intent. A replay can observe newer proof for
// that same attempt but must never issue another kill.
func (s *Service) controlResult(ctx context.Context, cmd domain.AutomationControl, saved domain.AutomationControlResult) (domain.AutomationControlResult, error) {
	if cmd.Action == domain.AutomationStop && saved.Run.Status != domain.AutomationRunCancelled {
		detail, err := s.Detail(ctx, cmd.AutomationID, cmd.RunID)
		if err != nil {
			return domain.AutomationControlResult{}, err
		}
		if detail.Run.AttemptCount == *cmd.ExpectedAttempt {
			saved.Run = &detail.Run
		}
	}
	return saved, nil
}

func (s *Service) retryContext(ctx context.Context, a domain.Automation, previous RunDetail) (*domain.AutomationRetry, error) {
	original := previous
	if prior := previous.Run.RetryContext; prior != nil {
		var err error
		original, err = s.Detail(ctx, a.ID, prior.OriginalRunID)
		if err != nil {
			return nil, err
		}
	}
	v := original.Version
	r := &domain.AutomationRetry{OriginalRunID: original.Run.ID, OriginalRevision: v.Revision, OriginalScheduledFor: original.Run.ScheduledFor,
		ChangedFields: changedFields(a, v), PriorStatus: previous.Run.Status, PriorEffects: "Earlier effects may persist. Retrying does not undo them."}
	if previous.Run.SessionID != nil {
		r.PriorSessionID = *previous.Run.SessionID
	}
	if previous.Turn != nil {
		r.PriorTurnOutcome = previous.Turn.Outcome
		r.PriorArtifactCount = len(previous.Turn.Artifacts)
		r.PriorSessionID = previous.Turn.SessionID
	}
	return r, nil
}

func changedFields(a domain.Automation, v domain.AutomationVersion) []string {
	changed := []string{}
	for _, field := range []struct {
		name    string
		changed bool
	}{
		{"draftGrant", !reflect.DeepEqual(a.DraftGrant, v.DraftGrant)}, {"target", a.Target != v.Target}, {"projectId", a.ProjectID != v.ProjectID},
		{"compactAfterSuccess", a.CompactAfterSuccess != v.CompactAfterSuccess}, {"continueConversation", a.ContinueConversation != v.ContinueConversation}, {"checkpointName", a.CheckpointName != v.CheckpointName}, {"displayName", a.DisplayName != v.DisplayName}, {"prompt", a.Prompt != v.Prompt}, {"kind", a.Kind != v.Kind},
		{"harness", a.Harness != v.Harness}, {"model", a.Model != v.Model}, {"mode", a.Mode != v.Mode}, {"effort", a.Effort != v.Effort},
		{"approvalMode", a.ApprovalMode != v.ApprovalMode}, {"useMemories", a.UseMemories != v.UseMemories}, {"memoryScope", a.MemoryScope != v.MemoryScope},
		{"accountId", a.AccountID != v.AccountID}, {"useCase", a.UseCase != v.UseCase}, {"rrule", a.RRuleText != v.RRuleText},
		{"trigger", !reflect.DeepEqual(a.Trigger, v.Trigger)}, {"timezone", a.Timezone != v.Timezone}, {"enabled", a.Enabled != v.Enabled},
	} {
		if field.changed {
			changed = append(changed, field.name)
		}
	}
	return changed
}

// Feed pages by insertion sequence. A later catch-up can have an earlier
// scheduled time, and status, ownership and update times all change in place.
func (s *Service) Feed(ctx context.Context, before, limit int64) ([]domain.AutomationRun, int64, error) {
	if before < 0 || limit < 1 || limit > 100 {
		return nil, 0, apierr.Invalid("INVALID_PAGINATION", "Invalid automation run page", nil)
	}
	if before == 0 {
		before = math.MaxInt64
	}
	store, ok := s.store.(controlStore)
	failure := apierr.Internal("AUTOMATION_RUN_LIST_FAILED", "Failed to read automation runs")
	if !ok {
		return nil, 0, failure
	}
	rows, err := store.AutomationFeed(ctx, before, limit+1)
	if err != nil {
		return nil, 0, failure
	}
	if int64(len(rows)) > limit {
		return rows[:limit], rows[limit-1].Sequence, nil
	}
	return rows, 0, nil
}
