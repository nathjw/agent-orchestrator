package daemon

import (
	"context"

	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/sessioninsights"
	usagesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/usage"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type inspectionStore struct{ *sqlite.Store }

func (s inspectionStore) LoadConversationSnapshotPage(ctx context.Context, id string, before, after, limit int64) (chatsvc.ConversationRows, error) {
	rows, err := s.LoadConversationSnapshotRange(ctx, id, before, after, limit)
	return chatsvc.ConversationRows{Goal: rows.Goal, Conversation: rows.Conversation, ActiveBranch: rows.ActiveBranch, Turns: rows.Turns, Messages: rows.Messages, Activities: rows.Activities, OldestSequence: rows.OldestSequence, HasMoreBefore: rows.HasMoreBefore}, err
}
func wireSessionInsights(store *sqlite.Store, manager sessionLifecycle, chat *chatsvc.Service) *sessioninsights.Service {
	native, _ := manager.(sessioninsights.NativeReader)
	return sessioninsights.New(inspectionStore{store}, native, chat).WithUsage(usagesvc.NewSummaryReader(store))
}
