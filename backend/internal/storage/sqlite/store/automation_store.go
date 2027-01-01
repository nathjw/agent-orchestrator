package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// CreateAutomation persists a validated automation definition.
func (s *Store) CreateAutomation(ctx context.Context, rec domain.Automation) (domain.Automation, error) {
	if rec.Target == "" {
		rec.Target = domain.AutomationProject
	}
	if rec.TemplateID == "" {
		rec.TemplateID = domain.AutomationTemplateCustom
	}
	if rec.UseCase == "" {
		rec.UseCase = domain.AutomationUseCaseUnknown
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.qw.InsertAutomation(ctx, automationToInsert(rec)); err != nil {
		return domain.Automation{}, fmt.Errorf("insert automation %s: %w", rec.ID, err)
	}
	rec.Revision = 1
	return rec, nil
}

// GetAutomation returns one automation definition by id.
func (s *Store) GetAutomation(ctx context.Context, id domain.AutomationID) (domain.Automation, bool, error) {
	row, err := s.qr.GetAutomation(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Automation{}, false, nil
	}
	if err != nil {
		return domain.Automation{}, false, fmt.Errorf("get automation %s: %w", id, err)
	}
	return automationFromGen(row), true, nil
}

// ListAutomations returns a stable filtered page and its filtered total.
func (s *Store) ListAutomations(ctx context.Context, filter domain.AutomationFilter) (domain.AutomationPage, error) {
	projectID := filter.ProjectID
	enabledFilter := int64(-1)
	if filter.Enabled != nil {
		if *filter.Enabled {
			enabledFilter = 1
		} else {
			enabledFilter = 0
		}
	}
	params := gen.ListAutomationsParams{
		Archived: filter.Archived, ProjectID: projectID, EnabledFilter: enabledFilter,
		PageLimit: filter.Limit, PageOffset: filter.Offset,
	}
	rows, err := s.qr.ListAutomations(ctx, params)
	if err != nil {
		return domain.AutomationPage{}, fmt.Errorf("list automations: %w", err)
	}
	total, err := s.qr.CountAutomations(ctx, gen.CountAutomationsParams{
		Archived: filter.Archived, ProjectID: projectID, EnabledFilter: enabledFilter,
	})
	if err != nil {
		return domain.AutomationPage{}, fmt.Errorf("count automations: %w", err)
	}
	items := make([]domain.Automation, 0, len(rows))
	for _, row := range rows {
		items = append(items, automationFromGen(row))
	}
	return domain.AutomationPage{Items: items, Total: total}, nil
}

// ListLatestAutomationRuns loads at most one newest run per requested
// definition in a single query.
func (s *Store) ListLatestAutomationRuns(ctx context.Context, ids []domain.AutomationID) (map[domain.AutomationID]domain.AutomationRun, error) {
	out := make(map[domain.AutomationID]domain.AutomationRun)
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.qr.ListLatestAutomationRuns(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list latest automation runs: %w", err)
	}
	for _, row := range rows {
		run := automationRunFromGen(row)
		out[run.AutomationID] = run
	}
	return out, nil
}

// UpdateAutomation compares the configuration revision on every edit. Only
// a reschedule also compares and replaces the scheduler's next occurrence.
func (s *Store) UpdateAutomation(ctx context.Context, rec domain.Automation, expectedNext *time.Time) (domain.Automation, bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return updateAutomation(ctx, s.qw, rec, expectedNext)
}

func updateAutomation(ctx context.Context, q *gen.Queries, rec domain.Automation, expectedNext *time.Time) (domain.Automation, bool, error) {
	var newNext sql.NullTime
	if expectedNext != nil {
		newNext = timePtrToNullTime(&rec.NextRunAt)
	}
	if rec.Target == "" {
		rec.Target = domain.AutomationProject
	}
	row, err := q.UpdateAutomation(ctx, gen.UpdateAutomationParams{
		EventTrigger: encodeTrigger(rec.Trigger),
		DraftGrant:   encodeDraftGrant(rec.DraftGrant), ContinueConversation: rec.ContinueConversation, CompactAfterSuccess: rec.CompactAfterSuccess, CheckpointName: rec.CheckpointName, CheckpointGeneration: rec.CheckpointGeneration, FenceCheckpoint: boolInt(rec.FenceCheckpoint),
		Target: rec.Target, ProjectID: optionalProjectID(rec.ProjectID),
		AccountID: rec.AccountID, ApprovalMode: string(rec.ApprovalMode), UseMemories: rec.UseMemories, MemoryScope: rec.MemoryScope,
		DisplayName: rec.DisplayName, Prompt: rec.Prompt, UseCase: rec.UseCase,
		Kind: rec.Kind, Harness: rec.Harness, Model: rec.Model, Mode: rec.Mode, Effort: rec.Effort,
		RruleText: rec.RRuleText, Timezone: rec.Timezone, Enabled: rec.Enabled,
		UpdatedAt: rec.UpdatedAt, ID: rec.ID, Revision: rec.Revision,
		ExpectedNext: timePtrToNullTime(expectedNext), NewNext: newNext,
	})
	if errors.Is(err, sql.ErrNoRows) {
		if rec.Enabled {
			held, err := q.HasHeldAutomationRuns(ctx, rec.ID)
			if err != nil {
				return domain.Automation{}, false, err
			}
			if held {
				return domain.Automation{}, false, domain.ErrAutomationHeld
			}
		}
		return domain.Automation{}, false, nil
	}
	if err != nil {
		return domain.Automation{}, false, fmt.Errorf("update automation %s: %w", rec.ID, err)
	}
	return automationFromGen(row), true, nil
}

func automationVersionFromGen(row gen.AutomationVersion) domain.AutomationVersion {
	return domain.AutomationVersion{
		Trigger:    decodeTrigger(row.EventTrigger),
		DraftGrant: decodeDraftGrant(row.DraftGrant), ContinueConversation: row.ContinueConversation, CompactAfterSuccess: row.CompactAfterSuccess, CheckpointName: row.CheckpointName,
		ApprovalMode: domain.PermissionMode(row.ApprovalMode), UseMemories: row.UseMemories, MemoryScope: row.MemoryScope, Target: row.Target, AccountID: row.AccountID,

		AutomationID: domain.AutomationID(row.AutomationID), Revision: row.Revision, ProjectID: domain.ProjectID(row.ProjectID),
		DisplayName: row.DisplayName, Prompt: row.Prompt, Kind: domain.SessionKind(row.Kind), Harness: domain.AgentHarness(row.Harness),
		Model: row.Model, Mode: row.Mode, Effort: row.Effort, TemplateID: row.TemplateID, UseCase: row.UseCase,
		RRuleText: row.RruleText, Timezone: row.Timezone, Enabled: row.Enabled, SavedAt: row.SavedAt,
	}
}

// ListAutomationVersions returns immutable snapshots before the exclusive revision.
func (s *Store) ListAutomationVersions(ctx context.Context, id domain.AutomationID, before, limit int64) (domain.AutomationVersionPage, error) {
	if limit < 1 {
		return domain.AutomationVersionPage{}, fmt.Errorf("version page limit must be positive")
	}
	rows, err := s.qr.ListAutomationVersions(ctx, gen.ListAutomationVersionsParams{AutomationID: string(id), BeforeRevision: before, PageLimit: limit + 1})
	if err != nil {
		return domain.AutomationVersionPage{}, err
	}
	page := domain.AutomationVersionPage{Items: make([]domain.AutomationVersion, 0, len(rows))}
	if int64(len(rows)) > limit {
		rows = rows[:limit]
		page.NextBefore = rows[limit-1].Revision
	}
	for _, row := range rows {
		page.Items = append(page.Items, automationVersionFromGen(row))
	}
	return page, nil
}

// GetAutomationDispatch keeps the pinned task, omitting a draft offer that
// expired or was revoked while the occurrence waited for a worker.
func (s *Store) GetAutomationDispatch(ctx context.Context, id domain.AutomationRunID) (domain.AutomationVersion, bool, error) {
	row, err := s.qr.GetAutomationDispatch(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AutomationVersion{}, false, nil
	}
	if err != nil {
		return domain.AutomationVersion{}, false, err
	}
	v := automationVersionFromGen(row)
	if v.DraftGrant != nil && !s.draftOffered(ctx, v.DraftGrant.HostID, v) {
		v.DraftGrant = nil
	}
	return v, true, nil
}

// DeleteAutomation removes a definition. Database foreign keys cascade its
// run history and clear origin links on surviving sessions.
func (s *Store) DeleteAutomation(ctx context.Context, id domain.AutomationID) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	rows, err := s.qw.DeleteAutomation(ctx, id)
	if err != nil {
		return false, fmt.Errorf("delete automation %s: %w", id, err)
	}
	return rows > 0, nil
}

// ListDueAutomations returns enabled definitions whose durable cursor is due.
func (s *Store) ListDueAutomations(ctx context.Context, now time.Time, limit int64) ([]domain.Automation, error) {
	rows, err := s.qr.ListDueAutomations(ctx, gen.ListDueAutomationsParams{NextRunAt: now, Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("list due automations: %w", err)
	}
	items := make([]domain.Automation, 0, len(rows))
	for _, row := range rows {
		items = append(items, automationFromGen(row))
	}
	return items, nil
}

// MaterializeAutomationRuns atomically inserts a bounded occurrence batch and
// advances the definition cursor. Both revision and next time fence
// against stale or concurrent scheduler passes.
func (s *Store) MaterializeAutomationRuns(
	ctx context.Context,
	definition domain.Automation,
	runs []domain.AutomationRun,
	lastRunAt time.Time,
	nextRunAt time.Time,
) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	applied := false
	err := s.inTx(ctx, "materialize automation runs", func(q *gen.Queries) error {
		rows, err := q.AdvanceAutomationSchedule(ctx, gen.AdvanceAutomationScheduleParams{
			LastRunAt: timePtrToNullTime(&lastRunAt), NextRunAt: nextRunAt,
			Revision: definition.Revision, ID: definition.ID, ExpectedNext: definition.NextRunAt,
		})
		if err != nil {
			return err
		}
		if rows == 0 {
			return nil
		}
		for _, run := range runs {
			if run.AutomationID != definition.ID {
				return fmt.Errorf("automation run belongs to a different definition")
			}
			if _, err := q.InsertAutomationRun(ctx, automationRunToInsert(run)); err != nil {
				return err
			}
		}
		applied = true
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("materialize automation %s: %w", definition.ID, err)
	}
	return applied, nil
}

// ClaimNextAutomationRun leases the globally oldest eligible pending run.
// The transaction and active-sibling predicate are the durable non-overlap
// boundary for one automation definition.
func (s *Store) ClaimNextAutomationRun(ctx context.Context, now, leaseExpiresAt time.Time) (domain.AutomationRun, bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var claimed domain.AutomationRun
	found := false
	err := s.inTx(ctx, "claim automation run", func(q *gen.Queries) error {
		candidate, err := q.GetNextClaimableAutomationRun(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		rows, err := q.ClaimAutomationRun(ctx, gen.ClaimAutomationRunParams{
			ClaimedAt: timePtrToNullTime(&now), LeaseExpiresAt: timePtrToNullTime(&leaseExpiresAt),
			UpdatedAt: now, ID: candidate.ID,
		})
		if err != nil || rows == 0 {
			return err
		}
		row, err := q.GetAutomationRun(ctx, candidate.ID)
		if err != nil {
			return err
		}
		if row.Standalone || row.WorktreeProjectID != "" {
			if err := bindCheckpoint(ctx, q, &row); err != nil {
				return err
			}
		}
		claimed, found = automationRunFromGen(row), true
		return nil
	})
	if err != nil {
		return domain.AutomationRun{}, false, fmt.Errorf("claim automation run: %w", err)
	}
	return claimed, found, nil
}

func automationToInsert(rec domain.Automation) gen.InsertAutomationParams {
	return gen.InsertAutomationParams{
		EventTrigger: encodeTrigger(rec.Trigger),
		DraftGrant:   encodeDraftGrant(rec.DraftGrant), ContinueConversation: rec.ContinueConversation, CompactAfterSuccess: rec.CompactAfterSuccess, CheckpointName: rec.CheckpointName,
		Target: rec.Target, AccountID: rec.AccountID, ApprovalMode: string(rec.ApprovalMode), UseMemories: rec.UseMemories, MemoryScope: rec.MemoryScope,

		TemplateID:  rec.TemplateID,
		ID:          rec.ID,
		ProjectID:   optionalProjectID(rec.ProjectID),
		DisplayName: rec.DisplayName,
		Prompt:      rec.Prompt,
		UseCase:     rec.UseCase,
		Kind:        rec.Kind,
		Harness:     rec.Harness,
		Model:       rec.Model,
		Mode:        rec.Mode,
		Effort:      rec.Effort,
		RruleText:   rec.RRuleText,
		Timezone:    rec.Timezone,
		Enabled:     rec.Enabled,
		NextRunAt:   rec.NextRunAt,
		LastRunAt:   timePtrToNullTime(rec.LastRunAt),
		CreatedAt:   rec.CreatedAt,
		UpdatedAt:   rec.UpdatedAt,
	}
}

func automationFromGen(row gen.Automation) domain.Automation {
	return domain.Automation{
		Trigger:    decodeTrigger(row.EventTrigger),
		DraftGrant: decodeDraftGrant(row.DraftGrant), ContinueConversation: row.ContinueConversation, CompactAfterSuccess: row.CompactAfterSuccess, CheckpointName: row.CheckpointName, CheckpointGeneration: row.CheckpointGeneration, CheckpointHead: checkpointHead(row),
		ArchivedAt: nullTimeToTimePtr(row.ArchivedAt), ApprovalMode: domain.PermissionMode(row.ApprovalMode), UseMemories: row.UseMemories, MemoryScope: row.MemoryScope, Target: row.Target, AccountID: row.AccountID,

		Revision:    row.Revision,
		ID:          row.ID,
		ProjectID:   projectIDValue(row.ProjectID),
		DisplayName: row.DisplayName,
		Prompt:      row.Prompt,
		TemplateID:  row.TemplateID,
		UseCase:     row.UseCase,
		Kind:        row.Kind,
		Harness:     row.Harness,
		Model:       row.Model,
		Mode:        row.Mode,
		Effort:      row.Effort,
		RRuleText:   row.RruleText,
		Timezone:    row.Timezone,
		Enabled:     row.Enabled,
		NextRunAt:   row.NextRunAt,
		LastRunAt:   nullTimeToTimePtr(row.LastRunAt),
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
}

// CreateAutomationRun inserts one logical occurrence. When the occurrence was
// already materialized it returns the existing row with created=false.
func (s *Store) CreateAutomationRun(ctx context.Context, rec domain.AutomationRun) (domain.AutomationRun, bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	rows, err := s.qw.InsertAutomationRun(ctx, automationRunToInsert(rec))
	if err != nil {
		return domain.AutomationRun{}, false, fmt.Errorf("insert automation run %s: %w", rec.ID, err)
	}
	row, err := s.qw.GetAutomationRunByOccurrence(ctx, gen.GetAutomationRunByOccurrenceParams{
		AutomationID: rec.AutomationID,
		ScheduledFor: rec.ScheduledFor,
	})
	if err != nil {
		return domain.AutomationRun{}, false, fmt.Errorf("read existing automation run occurrence: %w", err)
	}
	return automationRunFromGen(row), rows > 0, nil
}

// GetAutomationRun returns one durable occurrence by id.
func (s *Store) GetAutomationRun(ctx context.Context, id domain.AutomationRunID) (domain.AutomationRun, bool, error) {
	row, err := s.qr.GetAutomationRun(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AutomationRun{}, false, nil
	}
	if err != nil {
		return domain.AutomationRun{}, false, fmt.Errorf("get automation run %s: %w", id, err)
	}
	return automationRunFromGen(row), true, nil
}

// ListActiveAutomationRuns returns spawning and running rows in occurrence order.
func (s *Store) ListActiveAutomationRuns(ctx context.Context) ([]domain.AutomationRun, error) {
	rows, err := s.qr.ListActiveAutomationRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list active automation runs: %w", err)
	}
	return automationRunsFromGen(rows), nil
}

func automationRunsFromGen(rows []gen.AutomationRun) []domain.AutomationRun {
	items := make([]domain.AutomationRun, 0, len(rows))
	for _, row := range rows {
		items = append(items, automationRunFromGen(row))
	}
	return items
}

// MarkAutomationRunRunning links the unique spawned session.
func (s *Store) MarkAutomationRunRunning(ctx context.Context, id domain.AutomationRunID, sessionID domain.SessionID, now time.Time) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	rows, err := s.qw.MarkAutomationRunRunning(ctx, gen.MarkAutomationRunRunningParams{
		SessionID: &sessionID, StartedAt: timePtrToNullTime(&now), UpdatedAt: now, ID: id,
	})
	if err != nil {
		return false, fmt.Errorf("mark automation run %s running: %w", id, err)
	}
	return rows > 0, nil
}

// CompleteAutomationRun projects durable session termination into run history.
func (s *Store) CompleteAutomationRun(ctx context.Context, id domain.AutomationRunID, now time.Time) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	rows, err := s.qw.CompleteAutomationRun(ctx, gen.CompleteAutomationRunParams{FinishedAt: timePtrToNullTime(&now), UpdatedAt: now, ID: id})
	if err != nil {
		return false, fmt.Errorf("complete automation run %s: %w", id, err)
	}
	return rows > 0, nil
}

// FailAutomationRun terminally records a bounded permanent dispatch error.
func (s *Store) FailAutomationRun(ctx context.Context, id domain.AutomationRunID, message string, now time.Time) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	rows, err := s.qw.FailAutomationRun(ctx, gen.FailAutomationRunParams{
		FinishedAt: timePtrToNullTime(&now), ErrorMessage: nullableString(message), UpdatedAt: now, ID: id,
	})
	if err != nil {
		return false, fmt.Errorf("fail automation run %s: %w", id, err)
	}
	return rows > 0, nil
}

// ReleaseAutomationRun returns a transiently failed claim to pending.
func (s *Store) ReleaseAutomationRun(ctx context.Context, id domain.AutomationRunID, message string, now time.Time) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	rows, err := s.qw.ReleaseAutomationRun(ctx, gen.ReleaseAutomationRunParams{ErrorMessage: nullableString(message), UpdatedAt: now, ID: id})
	if err != nil {
		return false, fmt.Errorf("release automation run %s: %w", id, err)
	}
	return rows > 0, nil
}

func automationRunToInsert(rec domain.AutomationRun) gen.InsertAutomationRunParams {
	return gen.InsertAutomationRunParams{
		ID:             rec.ID,
		AutomationID:   rec.AutomationID,
		ScheduledFor:   rec.ScheduledFor,
		SessionID:      rec.SessionID,
		Status:         rec.Status,
		AttemptCount:   rec.AttemptCount,
		ClaimedAt:      timePtrToNullTime(rec.ClaimedAt),
		LeaseExpiresAt: timePtrToNullTime(rec.LeaseExpiresAt),
		StartedAt:      timePtrToNullTime(rec.StartedAt),
		FinishedAt:     timePtrToNullTime(rec.FinishedAt),
		ErrorMessage:   nullableString(rec.ErrorMessage),
		CreatedAt:      rec.CreatedAt,
		UpdatedAt:      rec.UpdatedAt,
	}
}

func automationRunFromGen(row gen.AutomationRun) domain.AutomationRun {
	run := domain.AutomationRun{
		Sequence: row.Sequence, Source: row.Source, RequestID: row.RequestID.String, RetryOf: domain.AutomationRunID(row.RetryOf.String), ReleasedFrom: nullInt64Ptr(row.ReleasedFrom), StopRequested: row.StopRequested,
		WorktreeProjectID: domain.ProjectID(row.WorktreeProjectID),
		Revision:          nullInt64Ptr(row.Revision), Standalone: row.Standalone, Held: row.Held, Stage: row.Stage, TurnResult: row.TurnResult, ChatTurnID: row.ChatTurnID,
		ID:             row.ID,
		AutomationID:   row.AutomationID,
		ScheduledFor:   row.ScheduledFor,
		SessionID:      row.SessionID,
		Status:         row.Status,
		AttemptCount:   row.AttemptCount,
		ClaimedAt:      nullTimeToTimePtr(row.ClaimedAt),
		LeaseExpiresAt: nullTimeToTimePtr(row.LeaseExpiresAt),
		StartedAt:      nullTimeToTimePtr(row.StartedAt),
		FinishedAt:     nullTimeToTimePtr(row.FinishedAt),
		ErrorMessage:   row.ErrorMessage.String,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
	}
	if row.MarkPendingOverride.Valid {
		run.MarkPendingOverride = &row.MarkPendingOverride.Bool
	}
	if row.EventInput != "" {
		if row.Source == "scheduled" {
			run.Source = "event"
		}
		if err := json.Unmarshal([]byte(row.EventInput), &run.Event); err != nil {
			run.Stage, run.ErrorMessage = "ownership", "Invalid event input"
		}
	}
	if row.Checkpoint != "" {
		if json.Unmarshal([]byte(row.Checkpoint), &run.Checkpoint) != nil || run.Checkpoint == nil {
			run.Checkpoint = &domain.CheckpointManifest{Status: "missing"}
		}
	}
	if row.RetryContext != "" {
		if err := json.Unmarshal([]byte(row.RetryContext), &run.RetryContext); err != nil {
			run.Stage, run.ErrorMessage = "ownership", "Invalid retry context"
		}
	}
	if row.RepositoryPins != "" {
		if err := json.Unmarshal([]byte(row.RepositoryPins), &run.Repositories); err != nil {
			run.Repositories = nil
			run.Stage, run.ErrorMessage = "ownership", "Invalid repository evidence"
		}
	}
	return run
}

// ListAutomationRuns returns newest-first history and its filtered total.
func (s *Store) ListAutomationRuns(ctx context.Context, filter domain.AutomationRunFilter) (domain.AutomationRunPage, error) {
	status := domain.AutomationRunStatus("")
	if filter.Status != nil {
		status = *filter.Status
	}
	rows, err := s.qr.ListAutomationRuns(ctx, gen.ListAutomationRunsParams{
		AutomationID: filter.AutomationID,
		StatusFilter: status,
		PageLimit:    filter.Limit,
		PageOffset:   filter.Offset,
	})
	if err != nil {
		return domain.AutomationRunPage{}, fmt.Errorf("list automation runs: %w", err)
	}
	total, err := s.qr.CountAutomationRuns(ctx, gen.CountAutomationRunsParams{
		AutomationID: filter.AutomationID,
		StatusFilter: status,
	})
	if err != nil {
		return domain.AutomationRunPage{}, fmt.Errorf("count automation runs: %w", err)
	}
	items := make([]domain.AutomationRun, 0, len(rows))
	for _, row := range rows {
		items = append(items, automationRunFromGen(row))
	}
	return domain.AutomationRunPage{Items: items, Total: total}, nil
}

// PinAutomationRepositories publishes all bases together, once, before checkout.
func (s *Store) PinAutomationRepositories(ctx context.Context, run domain.AutomationRunID, session domain.SessionID, pins []domain.AutomationRepository, now time.Time) error {
	if len(pins) == 0 {
		return domain.ErrSessionChanged
	}
	data, err := json.Marshal(pins)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.PinAutomationRepositories(ctx, gen.PinAutomationRepositoriesParams{
		ID: run, SessionID: session, RepositoryPins: string(data), UpdatedAt: now,
	})
	if err == nil && n != 1 {
		return domain.ErrSessionChanged
	}
	return err
}
