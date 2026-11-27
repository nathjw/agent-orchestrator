package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func (s *Store) conversationGoal(ctx context.Context, conversationID string) (*domain.ConversationGoal, error) {
	row, err := s.qr.SelectConversationGoalActivity(ctx, conversationID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("select conversation goal: %w", err)
	}
	var detail struct {
		Event string                   `json:"event"`
		Goal  *domain.ConversationGoal `json:"goal"`
	}
	if err := json.Unmarshal([]byte(row.DetailJson), &detail); err != nil {
		return nil, fmt.Errorf("decode conversation goal: %w", err)
	}
	if detail.Event != "goal.updated" {
		return nil, nil
	}
	return detail.Goal, nil
}
