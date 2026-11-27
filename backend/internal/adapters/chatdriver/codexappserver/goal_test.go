package codexappserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestNormalizeGoalStatesAndClear(t *testing.T) {
	for _, status := range []string{"active", "paused", "blocked", "usageLimited", "budgetLimited", "complete"} {
		t.Run(status, func(t *testing.T) {
			event := normalizeOne(t, "thread/goal/updated", `{"threadId":"thread-1","turnId":"turn-1","goal":{"threadId":"thread-1","objective":"Ship the fix","status":"`+status+`","tokensUsed":1200,"tokenBudget":10000,"timeUsedSeconds":42}}`)
			var detail struct {
				Goal domain.ConversationGoal `json:"goal"`
			}
			if json.Unmarshal(event.Detail, &detail) != nil || detail.Goal.Objective != "Ship the fix" || detail.Goal.Status != status || detail.Goal.TokensUsed == nil || *detail.Goal.TokensUsed != 1200 || *detail.Goal.TokenBudget != 10000 || *detail.Goal.TimeUsedSeconds != 42 {
				t.Fatalf("goal = %s", event.Detail)
			}
			if event.Kind != ports.ChatEventActivityCompleted || event.ActivityStatus != domain.ActivityStatusCompleted || event.ProviderTurnID != "" || event.ProviderConversationID != "thread-1" {
				t.Fatalf("goal must outlive its turn: %+v", event)
			}
		})
	}
	event := normalizeOne(t, "thread/goal/cleared", `{"threadId":"thread-1"}`)
	if string(event.Detail) != `{"event":"goal.updated","goal":null}` {
		t.Fatal(string(event.Detail))
	}
}

func TestNormalizeRejectsMalformedGoals(t *testing.T) {
	for _, params := range []string{`{}`, `{"threadId":"t","goal":null}`, `{"threadId":"t","goal":{"threadId":"other","objective":"wrong thread","status":"active"}}`, `{"threadId":"t","goal":{"threadId":"t","objective":" ","status":"active"}}`, `{"threadId":"t","goal":{"threadId":"t","objective":"goal"}}`} {
		normalizeNone(t, "thread/goal/updated", params)
	}
	normalizeNone(t, "thread/goal/cleared", `{}`)
}

func TestReadHistoryRecoversCurrentGoal(t *testing.T) {
	c, server := openConversation(t)
	server.reply("thread/read", `{"thread":{"id":"thread-1","turns":[]}}`)
	server.reply("thread/goal/get", `{"goal":{"threadId":"thread-1","objective":"Recover after restart","status":"paused","tokensUsed":42,"timeUsedSeconds":0}}`)
	events, err := c.ReadHistory(context.Background())
	if err != nil || len(events) != 1 {
		t.Fatalf("events=%+v err=%v", events, err)
	}
	var detail struct {
		Goal domain.ConversationGoal `json:"goal"`
	}
	if json.Unmarshal(events[0].Detail, &detail) != nil || detail.Goal.Status != "paused" || detail.Goal.TokenBudget != nil {
		t.Fatal(string(events[0].Detail))
	}
	server.reply("thread/goal/get", `{"goal":null}`)
	if event := c.readGoal(context.Background()); event == nil || string(event.Detail) != `{"event":"goal.updated","goal":null}` {
		t.Fatal(event)
	}
	server.reply("thread/goal/get", `{}`)
	if event := c.readGoal(context.Background()); event != nil {
		t.Fatal("missing field cleared goal")
	}
	server.replyError("thread/goal/get", -32601, "Method not found")
	if event := c.readGoal(context.Background()); event != nil {
		t.Fatal("unsupported read cleared goal")
	}
}

func TestNestedGoalsCannotReplaceRootGoal(t *testing.T) {
	c, server := openConversation(t)
	server.push(`{"method":"thread/goal/updated","params":{"threadId":"child","goal":{"threadId":"child","objective":"Child work","status":"active"}}}`)
	server.push(`{"method":"thread/goal/cleared","params":{"threadId":"child"}}`)
	server.push(`{"method":"thread/goal/updated","params":{"threadId":"thread-1","goal":{"threadId":"thread-1","objective":"Root work","status":"active"}}}`)
	event := nextEvent(t, c.Events(), ports.ChatEventActivityCompleted)
	if event.ProviderConversationID != "thread-1" || !strings.Contains(string(event.Detail), "Root work") {
		t.Fatalf("child goal escaped root filter: %+v", event)
	}
}
