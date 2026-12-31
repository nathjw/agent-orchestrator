package sessionmanager

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Preserve an unpublished reservation if both the initial write and
// rollback failed. Only the owning run may reclaim this directory.
type invocationRecovery struct {
	SessionID     domain.SessionID
	RunID         domain.AutomationRunID
	WorkspacePath string
}

func (m *Manager) recoveryPath(run domain.AutomationRunID) string {
	return filepath.Join(m.dataDir, fmt.Sprintf("automation-recovery-%x.json", sha256.Sum256([]byte(run))))
}

func (m *Manager) retainInvocation(pending invocationRecovery) error {
	data, err := json.Marshal(pending)
	if err == nil {
		err = hookutil.AtomicWriteFile(m.recoveryPath(pending.RunID), data, 0600)
	}
	if err != nil {
		// Even if the state directory is unwritable, the live scheduler can
		// still reclaim this exact reservation.
		m.unwrittenInvocations.Store(pending.RunID, pending)
	}
	return err
}

func (m *Manager) invocationRecovery(rec domain.SessionRecord, run domain.AutomationRunID) (invocationRecovery, error) {
	// Before the upgrade a failed capture could leave a turn instead
	// of an unpublished workspace. Only detached cleanup can consume it.
	// Decode just the owner fields. Never replay the answer or artifacts.
	var file struct {
		invocationRecovery
		Turn *struct {
			ID        domain.AutomationRunID
			SessionID domain.SessionID
		}
	}
	if value, ok := m.unwrittenInvocations.Load(run); ok {
		file.invocationRecovery = value.(invocationRecovery)
	} else {
		path := m.recoveryPath(run)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return invocationRecovery{}, nil
		}
		if err != nil {
			return invocationRecovery{}, err
		}
		if !info.Mode().IsRegular() {
			return invocationRecovery{}, domain.ErrSessionChanged
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return invocationRecovery{}, err
		}
		if err = json.Unmarshal(data, &file); err != nil {
			return invocationRecovery{}, err
		}
	}
	pending := file.invocationRecovery
	if pending.SessionID != rec.ID || pending.RunID != run {
		return invocationRecovery{}, domain.ErrSessionChanged
	}
	if file.Turn != nil {
		if rec.AutomationRunID != nil || pending.WorkspacePath != "" || file.Turn.ID != run || file.Turn.SessionID != rec.ID {
			return invocationRecovery{}, domain.ErrSessionChanged
		}
	} else if pending.WorkspacePath == "" || rec.ProjectID != "" ||
		(rec.Metadata.WorkspacePath != "" && rec.Metadata.WorkspacePath != pending.WorkspacePath) {
		return invocationRecovery{}, domain.ErrSessionChanged
	}
	return pending, nil
}

func (m *Manager) retireInvocationRecovery(pending invocationRecovery) error {
	if pending.RunID == "" {
		return nil
	}
	if _, inMemory := m.unwrittenInvocations.LoadAndDelete(pending.RunID); !inMemory {
		if err := os.Remove(m.recoveryPath(pending.RunID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Read only the opening turn acknowledged by this session. A live controller
// with no terminal event keeps ownership even if its activity reports idle.
func (m *Manager) PendingAutomationTurn(ctx context.Context, id domain.SessionID, runID domain.AutomationRunID) (*domain.AutomationTurn, error) {
	st, ok := m.store.(interface {
		automationClaims
		TurnByID(context.Context, string) (domain.ConversationTurn, error)
		ConversationMessages(context.Context, string) ([]domain.ConversationMessage, error)
	})
	if !ok {
		return nil, ErrAutomationUnavailable
	}
	run, found, err := st.GetAutomationRun(ctx, runID)
	if err != nil || !found {
		return nil, errors.Join(domain.ErrSessionChanged, err)
	}
	if run.ChatTurnID == "" {
		return nil, nil
	}
	t, err := st.TurnByID(ctx, run.ChatTurnID)
	if err != nil || t.HandledBySessionID != id || t.HandledByReviewID != "" || t.RolledBackAt != nil {
		return nil, errors.Join(domain.ErrSessionChanged, err)
	}
	if !t.State.Terminal() {
		if m.chat != nil && m.chat.HasLiveChatController(id) {
			return nil, domain.ErrAutomationTurnActive
		}
		return nil, nil
	}
	rec, err := m.getRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	turn := &domain.AutomationTurn{ID: runID, SessionID: id, TurnID: t.ID, Brief: rec.Metadata.Prompt, EffectiveApprovalMode: rec.Metadata.Permissions, StartedAt: t.RequestedAt, FinishedAt: m.clock().UTC(), Outcome: "failed", Error: "Scheduled Chat turn failed or was interrupted"}
	if t.StartedAt != nil {
		turn.StartedAt = *t.StartedAt
	}
	if t.CompletedAt != nil {
		turn.FinishedAt = *t.CompletedAt
	}
	if t.State == domain.TurnStateFailed && t.ErrorMessage == domain.AutomationInteractionFailure {
		turn.Error = domain.AutomationInteractionFailure
		return turn, nil
	}
	if run.StopRequested || t.State == domain.TurnStateInterrupted || t.State == domain.TurnStateCancelled || t.State == domain.TurnStateRecovered {
		if t.State != domain.TurnStateCompleted {
			turn.Outcome, turn.Error = "cancelled", "Scheduled Chat turn interrupted"
			return turn, nil
		}
	}
	if t.State != domain.TurnStateCompleted || t.CompletedAt == nil || t.ProviderTurnID == "" {
		return turn, nil
	}
	messages, err := st.ConversationMessages(ctx, t.ConversationID)
	if err != nil {
		return nil, err
	}
	turn.Error = "Scheduled Chat turn returned no final answer"
	// A provider that labels phases supplies explicit final-answer evidence.
	// Only providers without those labels use the last settled assistant text.
	phased := false
	for _, msg := range messages {
		if msg.TurnID == t.ID && msg.Role == domain.MessageRoleAssistant && msg.AssistantPhase != "" {
			phased = true
			break
		}
	}
	for _, msg := range messages {
		if phased && msg.AssistantPhase != "final_answer" {
			continue
		}
		if msg.TurnID != t.ID || msg.Role != domain.MessageRoleAssistant || msg.Streaming || strings.TrimSpace(msg.Text) == "" {
			continue
		}
		const limit = 16 << 10
		turn.Truncated = len(msg.Text) > limit
		turn.Answer = strings.ToValidUTF8(msg.Text[:min(len(msg.Text), limit)], "")
		turn.Outcome, turn.Error = "completed", ""
	}
	return turn, nil
}
