package codexappserver

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

// Exercise Service.Start's real native replay validation and durable projection,
// rather than calling ReadHistory directly. A successful null goal read must
// never make an ordinary Codex conversation impossible to resume.
func TestServiceResumeRecoversGoalObservations(t *testing.T) {
	const present = `{"goal":{"threadId":"thread-1","objective":"Ship the fix","status":"paused","tokensUsed":42,"timeUsedSeconds":1}}`
	for _, first := range []string{present, `{"goal":null}`} {
		t.Run(first, func(t *testing.T) {
			ctx := t.Context()
			st := sqlitetest.MustOpenAt(t, t.TempDir())
			now := time.Now()
			if err := st.UpsertProject(ctx, domain.ProjectRecord{ID: "goals", Path: t.TempDir(), RegisteredAt: now}); err != nil {
				t.Fatal(err)
			}
			rec, err := st.CreateSession(ctx, domain.SessionRecord{ID: "goals-1", ProjectID: "goals", Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Kind: domain.KindWorker, Metadata: domain.SessionMetadata{ProviderConversationID: "thread-1"}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			reader := chatsvc.SnapshotReaderFunc(func(ctx context.Context, id string) (chatsvc.ConversationRows, error) {
				rows, err := st.LoadConversationSnapshot(ctx, id)
				return chatsvc.ConversationRows{Conversation: rows.Conversation, Goal: rows.Goal, Turns: rows.Turns, Messages: rows.Messages, Activities: rows.Activities}, err
			})
			var previousSequence int64
			// Identical snapshots can recur after intervening observations. In
			// particular, a prior clear must not deduplicate a later clear away.
			for i, response := range []string{first, present, present, `{"goal":null}`, present, `{"goal":null}`, `{"goal":null}`} {
				driver, server := newTestDriver(t)
				server.reply("thread/resume", `{"thread":{"id":"thread-1"}}`)
				server.reply("thread/read", `{"thread":{"id":"thread-1","turns":[]}}`)
				server.reply("thread/goal/get", response)
				svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: reader, Drivers: handoffDriverRegistry{driver}, NewID: uuid.NewString})
				t.Cleanup(func() { svc.StopAll(context.Background()) })
				if _, err := svc.Start(ctx, chatsvc.StartConfig{SessionID: rec.ID, ProjectID: rec.ProjectID, Harness: rec.Harness, WorkspacePath: "/tmp/ws", ProviderConversationID: "thread-1"}); err != nil {
					t.Fatalf("resume %d (%s): %v", i, response, err)
				}
				snapshot, err := svc.Snapshot(ctx, rec.ID)
				if err != nil {
					t.Fatal(err)
				}
				if response == present {
					if snapshot.Goal == nil || snapshot.Goal.Objective != "Ship the fix" || snapshot.Goal.Status != "paused" {
						t.Fatalf("resume %d goal = %+v", i, snapshot.Goal)
					}
				} else if snapshot.Goal != nil {
					t.Fatalf("resume %d retained cleared goal: %+v", i, snapshot.Goal)
				}
				if snapshot.Conversation.LatestSequence <= previousSequence || len(snapshot.Activities) != i+1 {
					t.Fatalf("observation %d did not advance replay: sequence=%d activities=%d", i, snapshot.Conversation.LatestSequence, len(snapshot.Activities))
				}
				previousSequence = snapshot.Conversation.LatestSequence
				svc.StopAll(ctx)
			}
		})
	}
}
