package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/sessionartifacts"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func checkpointHead(a gen.Automation) *domain.CheckpointManifest {
	if a.CheckpointName == "" && !a.ContinueConversation {
		return nil
	}
	m := &domain.CheckpointManifest{Name: a.CheckpointName, Generation: a.CheckpointGeneration, Status: "empty"}
	if m.Name != "" && !sessionartifacts.ValidCheckpointName(m.Name) || json.Unmarshal([]byte(a.CheckpointFiles), &m.Inputs) != nil || m.Inputs == nil || len(m.Inputs) > 1 {
		m.Status = "missing"
	} else if len(m.Inputs) == 1 {
		m.Status = "ready"
		if m.Name == "" || m.Inputs[0].Name != m.Name {
			m.Status = "missing"
		}
	}
	if a.CheckpointConversation != "" && m.Status != "missing" {
		if !a.ContinueConversation || json.Unmarshal([]byte(a.CheckpointConversation), &m.ConversationInput) != nil || m.ConversationInput == nil {
			m.Status = "missing"
		} else {
			m.Status = "ready"
		}
	}
	return m
}

func saveManifest(ctx context.Context, q *gen.Queries, id domain.AutomationRunID, m *domain.CheckpointManifest) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return q.SetAutomationCheckpoint(ctx, gen.SetAutomationCheckpointParams{ID: id, Checkpoint: string(data)})
}

// Resolve after the non-overlap claim, in the same write transaction.
// A queued revision cannot inherit a subsequently authorized policy.
func bindCheckpoint(ctx context.Context, q *gen.Queries, r *gen.AutomationRun) error {
	if !r.Revision.Valid {
		// Historical occurrences predate opt-in and have no saved policy.
		return nil
	}
	v, err := q.GetRunVersion(ctx, r.ID)
	if err != nil || v.CheckpointName == "" && !v.ContinueConversation {
		return err
	}
	a, err := q.GetAutomation(ctx, r.AutomationID)
	if err != nil {
		return err
	}
	m := checkpointHead(a)
	if m == nil || m.Name != v.CheckpointName || v.ContinueConversation != a.ContinueConversation || v.CompactAfterSuccess && !a.CompactAfterSuccess || v.Revision < a.CheckpointSince {
		m = &domain.CheckpointManifest{Name: v.CheckpointName, Generation: a.CheckpointGeneration, Status: "superseded"}
	}
	if m.Status == "ready" && m.ConversationInput != nil {
		if _, err := conversationSource(ctx, q, a.ID, *m.ConversationInput); errors.Is(err, domain.ErrCheckpointMissing) {
			m.Status = "missing"
		} else if err != nil {
			return err
		}
	}
	if m.Status == "ready" && len(m.Inputs) > 0 {
		if _, err := readCheckpoint(ctx, q, a.ID, m.Inputs[0]); errors.Is(err, domain.ErrCheckpointMissing) {
			m.Status = "missing"
		} else if err != nil {
			return err
		}
	}
	if v.CompactAfterSuccess {
		m.Compaction = &domain.CheckpointCompaction{Status: "requested"}
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	r.Checkpoint = string(data)
	return q.SetAutomationCheckpoint(ctx, gen.SetAutomationCheckpointParams{ID: r.ID, Checkpoint: r.Checkpoint})
}

// Runs own the immutable copy independently of mutable artifact paths, the
// version pruning window and the lifetime of the source session.
func readCheckpoint(ctx context.Context, q *gen.Queries, id domain.AutomationID, ref domain.CheckpointRef) ([]byte, error) {
	row, err := q.GetAutomationCheckpointFile(ctx, gen.GetAutomationCheckpointFileParams{AutomationID: id, RunID: string(ref.RunID), Name: ref.Name})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrCheckpointMissing
	}
	if err != nil {
		return nil, err
	}
	var stored domain.CheckpointRef
	if json.Unmarshal([]byte(row.Ref), &stored) != nil || stored != ref || !ref.Matches(row.Content) {
		return nil, domain.ErrCheckpointMissing
	}
	return row.Content, nil
}

func (s *Store) ReadCheckpoint(ctx context.Context, id domain.AutomationID, ref domain.CheckpointRef) ([]byte, error) {
	return readCheckpoint(ctx, s.qr, id, ref)
}

// Called inside AddSessionArtifacts. No registration can become state without
// the bound live worker, the exact registered path and its matching version.
func pinCheckpoint(ctx context.Context, q *gen.Queries, id domain.SessionID, path string, pin domain.CheckpointPin) error {
	ref := pin.Ref
	if ref.SessionID != id || ref.Name != path || !sessionartifacts.ValidCheckpointName(path) || !ref.Matches(pin.Content) {
		return domain.ErrSessionChanged
	}
	r, err := q.GetAutomationRun(ctx, ref.RunID)
	if err != nil {
		return err
	}
	m := automationRunFromGen(r).Checkpoint
	if m == nil || m.Name != path || (m.Status != "empty" && m.Status != "ready") {
		return domain.ErrSessionChanged
	}
	ref.ArtifactID, err = q.RegisteredCheckpointArtifact(ctx, gen.RegisteredCheckpointArtifactParams{ID: r.ID, SessionID: id, Path: path, Version: ref.Version, Sha256: ref.SHA256, Size: ref.Size})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrSessionChanged
	}
	if err != nil {
		return err
	}
	if len(m.Outputs) > 0 {
		if m.Outputs[0] == ref {
			return nil
		}
		return domain.ErrSessionChanged
	}
	data, err := json.Marshal(ref)
	if err != nil {
		return err
	}
	if err = q.InsertAutomationCheckpointFile(ctx, gen.InsertAutomationCheckpointFileParams{RunID: string(r.ID), Name: path, Ref: string(data), Content: pin.Content}); err != nil {
		return err
	}
	m.Outputs = []domain.CheckpointRef{ref}
	return saveManifest(ctx, q, r.ID, m)
}

// Commit the run outcome and head together. An unchanged success keeps the
// prior version but fences delayed finalization of an older failure.
func publishCheckpoint(ctx context.Context, q *gen.Queries, r gen.AutomationRun, m *domain.CheckpointManifest, retry bool) error {
	var turn domain.AutomationTurn
	if r.StopRequested || json.Unmarshal([]byte(r.TurnResult), &turn) != nil ||
		turn.ID != r.ID || turn.TurnID == "" || turn.TurnID != r.ChatTurnID ||
		turn.Outcome != "completed" || turn.Answer == "" || turn.SessionID == "" ||
		(r.SessionID != nil && turn.SessionID != *r.SessionID) ||
		len(m.Outputs) > 1 || len(m.Inputs) > 1 ||
		m.Name != "" && !sessionartifacts.ValidCheckpointName(m.Name) ||
		m.Name == "" && (len(m.Inputs) > 0 || len(m.Outputs) > 0) {
		return domain.ErrAutomationChanged
	}
	files := m.Inputs
	m.Status = "unchanged"
	if len(m.Outputs) == 1 {
		out := m.Outputs[0]
		if out.RunID != r.ID || out.Name != m.Name || out.SessionID != turn.SessionID {
			return domain.ErrAutomationChanged
		}
		if _, err := readCheckpoint(ctx, q, r.AutomationID, out); err != nil {
			return err
		}
		if len(files) == 0 || files[0].SHA256 != out.SHA256 {
			files = m.Outputs
			m.Status = "saved"
		}
	}
	if files == nil {
		files = []domain.CheckpointRef{}
	}
	data, err := json.Marshal(files)
	if err != nil {
		return err
	}
	v, err := q.GetRunVersion(ctx, r.ID)
	if err != nil {
		return err
	}
	var conversation string
	if v.ContinueConversation {
		if string(turn.EffectiveApprovalMode) != v.ApprovalMode {
			return domain.ErrAutomationChanged
		}
		ref, _, err := settledConversation(ctx, q, r)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(ref)
		if err != nil {
			return err
		}
		conversation = string(encoded)
		m.ConversationOutput = &ref
		m.Status = "saved"
	}
	_, err = q.AdvanceAutomationCheckpoint(ctx, gen.AdvanceAutomationCheckpointParams{CheckpointConversation: conversation, ID: r.AutomationID, CheckpointGeneration: m.Generation, CheckpointName: m.Name, CheckpointFiles: string(data)})
	if errors.Is(err, sql.ErrNoRows) && !retry {
		m.Status = "superseded"
		return nil
	}
	return err
}

func retryCheckpoint(ctx context.Context, q *gen.Queries, r gen.AutomationRun, cmd domain.AutomationControl, now time.Time) (gen.AutomationRun, error) {
	m := automationRunFromGen(r).Checkpoint
	if m == nil || cmd.ExpectedGeneration == nil || m.Generation != *cmd.ExpectedGeneration || r.Stage != "checkpoint-finalize" || r.Status != domain.AutomationRunFailed || m.Status != "failed" {
		return r, domain.ErrAutomationChanged
	}
	pending, err := q.HasPendingAutomationRetry(ctx, r.ID)
	if err != nil {
		return r, err
	}
	if pending {
		return r, domain.ErrAutomationChanged
	}
	if err := publishCheckpoint(ctx, q, r, m, true); err != nil {
		return r, err
	}
	data, err := json.Marshal(m)
	if err != nil {
		return r, err
	}
	return q.RetryCheckpointFinalization(ctx, gen.RetryCheckpointFinalizationParams{ID: r.ID, UpdatedAt: now, Checkpoint: string(data)})
}
