package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// SessionRecordedFileChange reads the last completed edit of this exact path by
// this session. Its payload is the recorded file, never current host contents.
func (s *Store) SessionRecordedFileChange(ctx context.Context, id domain.SessionID, path string) (domain.ConversationActivity, bool, error) {
	encoded, _ := json.Marshal(path)
	row, err := s.conversationReader(ctx).SelectSessionRecordedFileChange(ctx, gen.SelectSessionRecordedFileChangeParams{SessionID: id, PathKey: `"path":` + string(encoded)})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ConversationActivity{}, false, nil
	}
	if err != nil {
		return domain.ConversationActivity{}, false, fmt.Errorf("read recorded session change: %w", err)
	}
	return domain.ConversationActivity{ID: row.ID, UpdatedAt: row.UpdatedAt, Detail: []byte(row.DetailJson)}, true, nil
}
