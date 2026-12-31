package automation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

type receiptStore interface {
	AutomationReceipt(context.Context, domain.AutomationRequest) (domain.Automation, bool, error)
	SaveAutomationWithReceipt(context.Context, domain.AutomationRequest, domain.Automation, *time.Time, bool) (domain.Automation, bool, error)
}

func (s *Service) Profiles(ctx context.Context) []domain.AutomationProfile {
	if s.profiles == nil {
		return nil
	}
	return s.profiles(ctx)
}

func (s *Service) validateProfile(ctx context.Context, rec domain.Automation) error {
	validTarget := rec.Target == domain.AutomationStandalone && rec.ProjectID == "" || rec.Target == domain.AutomationWorktree && rec.ProjectID != ""
	if validTarget && rec.Kind == domain.KindWorker && rec.Mode == "" && rec.AccountID != "" && rec.Harness.IsKnown() && rec.Model != "" && rec.Effort != "" {
		for _, p := range s.Profiles(ctx) {
			if p.AccountID == rec.AccountID && p.Harness == rec.Harness && p.Model == rec.Model && slices.Contains(p.Efforts, rec.Effort) {
				return nil
			}
		}
	}
	return apierr.Invalid("INVALID_AUTOMATION_PROFILE", "Select an available isolated Chat worker account, harness, model and effort for this target without mode overrides", nil)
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
		if current.Revision == rec.Revision {
			return domain.Automation{}, apierr.Conflict("AUTOMATION_SCHEDULE_ADVANCED", "Schedule advanced during edit. Refresh and retry.", nil)
		}
		return domain.Automation{}, revisionConflict(current.Revision)
	}
	return saved, nil
}

type RunDetail struct {
	Run     domain.AutomationRun
	Version domain.AutomationVersion
	Brief   string
	Turn    *domain.AutomationTurn
}

func (s *Service) Detail(ctx context.Context, id domain.AutomationID, runID domain.AutomationRunID) (RunDetail, error) {
	store, ok := s.store.(interface {
		GetAutomationRun(context.Context, domain.AutomationRunID) (domain.AutomationRun, bool, error)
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
	if run.Revision != nil {
		detail.Version, err = store.RunVersion(ctx, runID)
		if err != nil {
			return RunDetail{}, failure
		}
		if run.Restricted() {
			detail.Brief = WorkerConfig(detail.Version, run).Prompt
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
	return detail, nil
}
