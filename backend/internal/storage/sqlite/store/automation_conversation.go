package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func checkpointAccount(ctx context.Context, q *gen.Queries, id domain.SessionID, h domain.AgentHarness) (string, error) {
	provider, ok := domain.AgentAccountProviderFor(h)
	if !ok {
		return "", nil
	}
	account, err := q.GetSessionAgentAccount(ctx, gen.GetSessionAgentAccountParams{SessionID: string(id), Provider: string(provider)})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return account, err
}

// Resolve only the exact assigned turn, never the most recent thread for a
// workspace or account. Check the durable owner again on every consumption.
func settledConversation(ctx context.Context, q *gen.Queries, r gen.AutomationRun) (domain.ConversationCheckpointRef, domain.ConversationSource, error) {
	var ref domain.ConversationCheckpointRef
	var src domain.ConversationSource
	if r.SessionID == nil || json.Unmarshal([]byte(r.ConversationBinding), &src.ConversationBinding) != nil || src.Identity == "" || src.Model == "" || src.ProviderConversationID == "" {
		return ref, src, domain.ErrCheckpointMissing
	}
	row, err := q.GetSession(ctx, *r.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return ref, src, domain.ErrCheckpointMissing
	}
	if err != nil {
		return ref, src, err
	}
	s := rowToRecord(row)
	v, err := q.GetRunVersion(ctx, r.ID)
	if err != nil {
		return ref, src, err
	}
	account, err := checkpointAccount(ctx, q, s.ID, s.Harness)
	if err != nil {
		return ref, src, err
	}
	if !v.ContinueConversation || string(s.Harness) != v.Harness || s.Metadata.ProviderConversationID != src.ProviderConversationID ||
		account != src.AccountID || v.AccountID != "" && v.AccountID != account || s.Metadata.Model != "" && s.Metadata.Model != src.Model ||
		string(s.Metadata.Permissions) != v.ApprovalMode {
		return ref, src, domain.ErrCheckpointMissing
	}
	evidence, err := q.AutomationCheckpointTurn(ctx, r.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return ref, src, domain.ErrCheckpointMissing
	}
	if err != nil {
		return ref, src, err
	}
	if evidence.CompactedAt.Valid {
		return ref, src, domain.ErrCheckpointCompacted
	}
	src.ProviderTurnID = evidence.ProviderTurnID
	if evidence.ModelRerouteJson.Valid {
		var reroute domain.ConversationModelReroute
		if json.Unmarshal([]byte(evidence.ModelRerouteJson.String), &reroute) != nil {
			return ref, src, domain.ErrCheckpointMissing
		}
		if (reroute.ProviderTurnID == "" || reroute.ProviderTurnID == src.ProviderTurnID) && reroute.ToModel != src.Model {
			return ref, src, domain.ErrCheckpointRerouted
		}
	}
	var turn domain.AutomationTurn
	if json.Unmarshal([]byte(r.TurnResult), &turn) != nil || turn.ID != r.ID || turn.SessionID != s.ID || turn.TurnID != r.ChatTurnID ||
		turn.Outcome != "completed" || turn.Brief == "" || turn.Answer == "" {
		return ref, src, domain.ErrCheckpointMissing
	}
	answerDigest := turn.AnswerSHA256
	if !turn.Truncated {
		answerDigest = domain.CheckpointDigest(turn.Answer)
	}
	if answerDigest == "" || src.ProviderTurnID == "" {
		return ref, src, domain.ErrCheckpointMissing
	}
	src.TurnCount = 1
	if m := automationRunFromGen(r).Checkpoint; m != nil && m.ConversationInput != nil {
		src.TurnCount += m.ConversationInput.TurnCount
	}
	if (src.TurnCount > 1) != (src.InputHistoryDigest != "") {
		return ref, src, domain.ErrCheckpointMissing
	}
	src.HistoryDigest = domain.ExtendCheckpointHistory(src.InputHistoryDigest, turn.Brief, answerDigest)
	ref = domain.ConversationCheckpointRef{ProviderTurnID: src.ProviderTurnID, TurnCount: src.TurnCount, RunID: r.ID, SessionID: s.ID, TurnID: r.ChatTurnID, Driver: s.Harness, AccountID: account, Model: src.Model}
	return ref, src, nil
}

func conversationSource(ctx context.Context, q *gen.Queries, id domain.AutomationID, ref domain.ConversationCheckpointRef) (domain.ConversationSource, error) {
	r, err := q.GetAutomationRun(ctx, ref.RunID)
	if err == nil {
		m := automationRunFromGen(r).Checkpoint
		if r.AutomationID != id || r.Status != domain.AutomationRunCompleted || m == nil || m.Status != "saved" || m.ConversationOutput == nil || *m.ConversationOutput != ref {
			return domain.ConversationSource{}, domain.ErrCheckpointMissing
		}
		actual, src, verifyErr := settledConversation(ctx, q, r)
		if verifyErr == nil && actual == ref {
			return src, nil
		}
		err = verifyErr
	}
	if err == nil || errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrCheckpointMissing
	}
	return domain.ConversationSource{}, err
}

// CheckConversationCheckpoint is a read-only AO provenance check. Only a
// destination provider can confirm that the native thread still exists.
func (s *Store) CheckConversationCheckpoint(ctx context.Context, id domain.AutomationID, ref domain.ConversationCheckpointRef) (string, error) {
	src, err := conversationSource(ctx, s.qr, id, ref)
	return src.Identity, err
}

// AutomationConversation verifies the destination's actual login, including
// host defaults, after ordinary account binding and before any provider fork.
func (s *Store) AutomationConversation(ctx context.Context, id domain.AutomationRunID, owner domain.SessionID, h domain.AgentHarness, model string) (*domain.ConversationSource, string, error) {
	r, err := s.qr.GetAutomationRun(ctx, id)
	if err != nil {
		return nil, "", err
	}
	v, err := s.qr.GetAutomationDispatch(ctx, id)
	if err != nil {
		return nil, "", err
	}
	a, err := s.qr.GetAutomation(ctx, r.AutomationID)
	if err != nil {
		return nil, "", err
	}
	account, err := checkpointAccount(ctx, s.qr, owner, h)
	if err != nil {
		return nil, "", err
	}
	m := automationRunFromGen(r).Checkpoint
	if !v.ContinueConversation || !a.ContinueConversation || v.Harness != string(h) || v.AccountID != "" && account != v.AccountID || m == nil || a.CheckpointGeneration != m.Generation || r.ConversationBinding != "" {
		return nil, "", domain.ErrAutomationChanged
	}
	ref := m.ConversationInput
	if ref == nil {
		return nil, account, nil
	}
	if ref.AccountID != account || ref.Driver != h || model != "" && ref.Model != model || ref.SessionID == owner {
		return nil, "", domain.ErrCheckpointMissing
	}
	src, err := conversationSource(ctx, s.qr, a.ID, *ref)
	return &src, account, err
}

func (s *Store) BindAutomationConversation(ctx context.Context, id domain.AutomationRunID, owner domain.SessionID, b domain.ConversationBinding) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.BindAutomationConversation(ctx, gen.BindAutomationConversationParams{ID: id, OwnerID: owner, ConversationBinding: string(data)})
	if err == nil && n != 1 {
		return domain.ErrAutomationChanged
	}
	return err
}
