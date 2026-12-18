package sessioninsights

import (
	"slices"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestChatCosts(t *testing.T) {
	start := time.Now()
	reading := func(turn, prev string, n int, amount float64) domain.ChatCostReading {
		return domain.ChatCostReading{TurnID: turn, PreviousID: prev, BranchID: "root", RootBranch: true, StartedAt: start.Add(time.Duration(n) * time.Minute), SampledAt: start.Add(time.Duration(n)*time.Minute + time.Second), USD: amount}
	}
	first := reading("a", "", 1, .25)
	second := first
	second.USD = .75
	second.SampledAt = first.SampledAt.Add(time.Second)
	fork := reading("fork", "", 2, 12)
	fork.BranchID = "fork"
	fork.RootBranch = false
	rows := []domain.ChatCostReading{first, first, second, fork, reading("b", "a", 3, 1.25), reading("c", "b", 4, 1.25), reading("gap", "missing", 6, 32), reading("after", "gap", 7, 33), reading("reset", "after", 8, 1), reading("stale", "reset", 9, 33)}
	slices.Reverse(rows)
	out := chatCosts(rows)
	if out.Truncated || len(out.Turns) != 4 {
		t.Fatalf("%+v", out)
	}
	a, b, c, d := out.Turns[0], out.Turns[1], out.Turns[2], out.Turns[3]
	if a.Amount != .75 || len(a.Intervals) != 2 || a.Intervals[1].Amount != .5 || !a.Intervals[1].From.Equal(first.SampledAt) || b.Amount != .5 || b.Intervals[0].Before != .75 || c.Amount != 0 || d.TurnID != "after" || d.Amount != 1 {
		t.Fatalf("%+v", out)
	}
}

func TestChatCostsTruncated(t *testing.T) {
	rows := make([]domain.ChatCostReading, 2001)
	now := time.Now()
	for i := range rows {
		rows[i] = domain.ChatCostReading{RootBranch: true, TurnID: "cut", StartedAt: now, SampledAt: now, USD: 25}
	}
	rows[0].TurnID = "next"
	rows[0].PreviousID = "cut"
	rows[0].USD = 26
	out := chatCosts(rows)
	if !out.Truncated || len(out.Turns) != 1 || out.Turns[0].Amount != 1 {
		t.Fatalf("%+v", out)
	}
}
