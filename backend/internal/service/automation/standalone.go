package automation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/sessionartifacts"
)

type receiptStore interface {
	AutomationReceipt(context.Context, domain.AutomationRequest) (domain.Automation, bool, error)
	SaveAutomationWithReceipt(context.Context, domain.AutomationRequest, domain.Automation, *time.Time, bool) (domain.Automation, bool, error)
}

type AgentSettings interface {
	AutomationAgent(context.Context, domain.ProjectID, domain.AgentHarness) domain.AutomationAgent
	ValidateAutomationAgent(context.Context, domain.Automation) error
}

func (s *Service) Agents(ctx context.Context, project domain.ProjectID) []domain.AutomationAgent {
	var result []domain.AutomationAgent
	if s.agents != nil {
		for _, h := range domain.AllHarnesses {
			result = append(result, s.agents.AutomationAgent(ctx, project, h))
		}
	}
	return result
}

func (s *Service) validateAgent(ctx context.Context, rec domain.Automation) error {
	if rec.CompactAfterSuccess && !rec.ContinueConversation {
		return apierr.Invalid("COMPACTION_REQUIRES_CONTINUATION", "Turn on conversation continuation before requesting compaction", nil)
	}
	if rec.CheckpointName != "" && !sessionartifacts.ValidCheckpointName(rec.CheckpointName) {
		return apierr.Invalid("INVALID_CHECKPOINT_NAME", "Choose a single portable text filename ending in .txt, .md, .json, .jsonl, .csv, .yaml or .yml", nil)
	}
	validTarget := rec.Target == domain.AutomationStandalone && rec.ProjectID == "" || rec.Target == domain.AutomationWorktree && rec.ProjectID != ""
	if !validTarget || rec.Kind != domain.KindWorker || rec.Mode != "" || !rec.Harness.IsKnown() || s.agents == nil || strings.TrimSpace(rec.AccountID) != rec.AccountID {
		return apierr.Invalid("INVALID_AUTOMATION_AGENT", "Select an available Chat agent for this workspace", nil)
	}
	if !ports.UnattendedPermission(rec.Harness, rec.ApprovalMode) {
		return apierr.Invalid("INVALID_AUTOMATION_APPROVAL", "Explicitly choose a supported approval policy that never asks a person", nil)
	}
	if rec.UseMemories && rec.MemoryScope != "host" && rec.MemoryScope != "project" || !rec.UseMemories && rec.MemoryScope != "" {
		return apierr.Invalid("INVALID_AUTOMATION_MEMORIES", "Review the memory source or turn memories off", nil)
	}
	return s.agents.ValidateAutomationAgent(ctx, rec)
}

func requestError(err error) error {
	if errors.Is(err, domain.ErrAutomationHeld) {
		return apierr.Conflict("AUTOMATION_HELD", "Release or skip all held occurrences before resuming", nil)
	}
	if errors.Is(err, domain.ErrAutomationRequestConflict) {
		return apierr.Conflict("AUTOMATION_REQUEST_CONFLICT", "Request ID already used for a different operation", nil)
	}
	return apierr.Internal("AUTOMATION_SAVE_FAILED", "Failed to save automation")
}

func requestIdentity(key string, id domain.AutomationID, input any) (domain.AutomationRequest, error) {
	var req domain.AutomationRequest
	if key == "" || strings.TrimSpace(key) != key || len(key) > 128 || strings.ContainsAny(key, "\n\r\x00") {
		return req, apierr.Invalid("INVALID_AUTOMATION_REQUEST", "Provide a requestId of 1 to 128 bytes", nil)
	}
	data, _ := json.Marshal([]any{id, input})
	req = domain.AutomationRequest{ID: key, Fingerprint: fmt.Sprintf("%x", sha256.Sum256(data))}
	return req, nil
}

func (s *Service) request(ctx context.Context, key string, id domain.AutomationID, input any) (domain.AutomationRequest, domain.Automation, bool, error) {
	req, err := requestIdentity(key, id, input)
	if err != nil {
		return req, domain.Automation{}, false, err
	}
	store, ok := s.store.(receiptStore)
	if !ok {
		return req, domain.Automation{}, false, requestError(nil)
	}
	saved, found, err := store.AutomationReceipt(ctx, req)
	if err != nil {
		return req, saved, false, requestError(err)
	}
	return req, saved, found, nil
}

func (s *Service) save(ctx context.Context, req domain.AutomationRequest, rec domain.Automation, next *time.Time, unchanged bool) (domain.Automation, error) {
	saved, ok, err := s.store.(receiptStore).SaveAutomationWithReceipt(ctx, req, rec, next, unchanged)
	if err != nil {
		return domain.Automation{}, requestError(err)
	}
	if !ok {
		current, err := s.readDefinition(ctx, rec.ID)
		if err != nil {
			return domain.Automation{}, err
		}
		if current.CheckpointGeneration != rec.CheckpointGeneration {
			return domain.Automation{}, checkpointConflict()
		}
		if current.Revision == rec.Revision {
			return domain.Automation{}, apierr.Conflict("AUTOMATION_SCHEDULE_ADVANCED", "Schedule advanced during edit. Refresh and retry.", nil)
		}
		return domain.Automation{}, revisionConflict(current.Revision)
	}
	return saved, nil
}

type RunDetail struct {
	Drafts  []domain.AutomationDraftReceipt
	Run     domain.AutomationRun
	Version domain.AutomationVersion
	Brief   string
	Turn    *domain.AutomationTurn
}

func (s *Service) Detail(ctx context.Context, id domain.AutomationID, runID domain.AutomationRunID) (RunDetail, error) {
	store, ok := s.store.(interface {
		GetAutomationRun(context.Context, domain.AutomationRunID) (domain.AutomationRun, bool, error)
		GetSessionByAutomationRunID(context.Context, domain.AutomationRunID) (domain.SessionRecord, bool, error)
		RunVersion(context.Context, domain.AutomationRunID) (domain.AutomationVersion, error)
	})
	failure := apierr.Internal("AUTOMATION_RUN_READ_FAILED", "Failed to read automation run")
	if !ok {
		return RunDetail{}, failure
	}
	run, found, err := store.GetAutomationRun(ctx, runID)
	if err != nil {
		return RunDetail{}, failure
	}
	if !found || run.AutomationID != id {
		return RunDetail{}, apierr.NotFound("AUTOMATION_RUN_NOT_FOUND", "Unknown automation run")
	}
	detail := RunDetail{Run: run}
	if reader, ok := s.store.(interface {
		ListAutomationDraftReceipts(context.Context, domain.AutomationRunID) ([]domain.AutomationDraftReceipt, error)
	}); ok && run.Restricted() {
		detail.Drafts, err = reader.ListAutomationDraftReceipts(ctx, run.ID)
		if err != nil {
			return RunDetail{}, failure
		}
	}
	if run.Revision != nil {
		detail.Version, err = store.RunVersion(ctx, runID)
		if err != nil {
			return RunDetail{}, failure
		}
	}
	if run.TurnResult != "" {
		if err = json.Unmarshal([]byte(run.TurnResult), &detail.Turn); err != nil || detail.Turn == nil || detail.Turn.ID != run.ID {
			return RunDetail{}, failure
		}
		if detail.Turn.Brief != "" {
			detail.Brief = detail.Turn.Brief
		}
	}
	if run.Restricted() && detail.Brief == "" && run.Revision != nil {
		preview := detail.Version
		if run.Status != domain.AutomationRunPending {
			session, found, err := store.GetSessionByAutomationRunID(ctx, runID)
			if err != nil {
				return RunDetail{}, failure
			}
			if found && ownsRun(session, run) {
				detail.Brief = session.Metadata.Prompt
			}
			// Dispatch can strip a grant. If the launch prompt isn't
			// recorded yet, preview the pinned inputs without offering it.
			preview.DraftGrant = nil
		}
		if detail.Brief == "" {
			detail.Brief = WorkerConfig(preview, run).Prompt
		}
	}
	return detail, nil
}
