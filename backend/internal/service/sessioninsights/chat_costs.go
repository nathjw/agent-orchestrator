package sessioninsights

import (
	"context"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ChatCostInterval is an observed increase in Claude's native session estimate.
// Several messages or tools may share it. It is never a tool price.
type ChatCostInterval struct {
	From   time.Time `json:"from"`
	At     time.Time `json:"at"`
	Before float64   `json:"before"`
	After  float64   `json:"after"`
	Amount float64   `json:"amount"`
}

type ChatTurnCost struct {
	TurnID    string             `json:"turnId"`
	Amount    float64            `json:"amount"`
	Intervals []ChatCostInterval `json:"intervals"`
}

type ChatCosts struct {
	Turns     []ChatTurnCost `json:"turns"`
	Truncated bool           `json:"truncated"`
}

// ChatCosts never calls a harness or mixes proxy pricing with provider samples.
func (s *Service) ChatCosts(ctx context.Context, owner domain.ConversationOwner) (ChatCosts, error) {
	rec, err := s.conversation(ctx, owner)
	if err != nil || rec.ID == "" {
		return ChatCosts{Turns: []ChatTurnCost{}}, err
	}
	rows, err := s.store.ChatCostReadings(ctx, rec.ID, owner)
	if err != nil {
		return ChatCosts{}, err
	}
	return chatCosts(rows), nil
}

func chatCosts(rows []domain.ChatCostReading) ChatCosts {
	out := ChatCosts{Turns: make([]ChatTurnCost, 0, len(rows)), Truncated: len(rows) > 2000}
	// An SDK query can resume an existing counter. Keep its high water mark
	// across queries, but never carry it into another branch. The extra oldest
	// row supplies a baseline only when the following turn is contiguous.
	type counter struct {
		last domain.ChatCostReading
		high float64
		turn *ChatTurnCost
	}
	// Preallocated above so a turn pointer stays valid across interleaved branches.
	branches := map[string]*counter{}
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		c := branches[r.BranchID]
		if c == nil {
			c = &counter{}
			branches[r.BranchID] = c
		}
		prev := c.last
		c.last = r
		if r.TurnID == "" || r.StartedAt.IsZero() || r.SampledAt.Before(r.StartedAt) || r.USD < c.high {
			c.turn = nil
			c.high = max(c.high, r.USD)
			continue
		}
		from := prev.SampledAt
		if r.TurnID != prev.TurnID {
			from = r.StartedAt
			c.turn = nil
			first := prev.SampledAt.IsZero() && !out.Truncated && r.RootBranch && r.PreviousID == ""
			contiguous := r.PreviousID != "" && r.PreviousID == prev.TurnID && !prev.SampledAt.After(from) && prev.USD == c.high
			if first || contiguous {
				out.Turns = append(out.Turns, ChatTurnCost{TurnID: r.TurnID, Intervals: []ChatCostInterval{}})
				c.turn = &out.Turns[len(out.Turns)-1]
			}
		}
		if c.turn != nil && (r.USD > c.high || len(c.turn.Intervals) == 0) {
			interval := ChatCostInterval{From: from, At: r.SampledAt, Before: c.high, After: r.USD, Amount: r.USD - c.high}
			c.turn.Intervals = append(c.turn.Intervals, interval)
			c.turn.Amount = r.USD - c.turn.Intervals[0].Before
		}
		c.high = r.USD
	}
	return out
}
