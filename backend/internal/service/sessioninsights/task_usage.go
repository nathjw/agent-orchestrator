package sessioninsights

import (
	"context"
	"fmt"
	"math"
	"sort"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type taskUsageStore interface {
	ListSessions(context.Context, domain.ProjectID) ([]domain.SessionRecord, error)
	ListAllSessions(context.Context) ([]domain.SessionRecord, error)
	ListReviewsBySession(context.Context, domain.SessionID) ([]domain.Review, error)
	ConversationForReview(context.Context, string) (domain.ConversationRecord, error)
	InspectionOwnerCosts(context.Context) ([]domain.InspectionOwnerCost, error)
}

// UsageReader batches normalized native token facts.
type UsageReader interface {
	ListCompact(context.Context, domain.ProjectID) ([]domain.CompactSessionUsage, error)
}

// WithUsage attaches the existing normalized native-token reader.
func (s *Service) WithUsage(reader UsageReader) *Service { s.usage = reader; return s }

// TaskUsage includes a lead, all additional agents (including archived ones)
// and reviewers. Native children are already counted in native token bindings.
type TaskUsage struct {
	SessionID         domain.SessionID `json:"sessionId"`
	Agents            int              `json:"agents"`
	Tokens            *int64           `json:"tokens,omitempty"`
	Cost              *float64         `json:"cost,omitempty"`
	Currency          string           `json:"currency,omitempty"`
	Incomplete        bool             `json:"incomplete"`
	SubscriptionValue *float64         `json:"subscriptionValue,omitempty"`
	CostIncomplete    bool             `json:"costIncomplete"`
}

// TaskUsage aggregates retained owners without starting an agent.
func (s *Service) TaskUsage(ctx context.Context, project domain.ProjectID) ([]TaskUsage, error) {
	st, ok := s.store.(taskUsageStore)
	if !ok || s.usage == nil {
		return []TaskUsage{}, nil
	}
	var records []domain.SessionRecord
	var err error
	if project == "" {
		records, err = st.ListAllSessions(ctx)
	} else {
		records, err = st.ListSessions(ctx, project)
	}
	if err != nil {
		return nil, err
	}
	summaries, err := s.usage.ListCompact(ctx, project)
	if err != nil {
		return nil, err
	}
	normalized := map[domain.SessionID]domain.CompactSessionUsage{}
	for _, row := range summaries {
		normalized[row.SessionID] = row
	}
	costs, err := st.InspectionOwnerCosts(ctx)
	if err != nil {
		return nil, err
	}
	measured := map[domain.ConversationOwner]map[string]float64{}
	for _, row := range costs {
		if measured[row.Owner] == nil {
			measured[row.Owner] = map[string]float64{}
		}
		measured[row.Owner][row.NativeID] = row.Amount
	}
	nativeCosts := s.nativeCosts(ctx, records)
	groups := map[domain.SessionID]*TaskUsage{}
	for _, rec := range records {
		if rec.Kind == domain.KindOrchestrator {
			continue
		}
		parent := rec.TaskParentID
		if parent == "" {
			parent = rec.ID
		}
		group := groups[parent]
		if group == nil {
			group = &TaskUsage{SessionID: parent, CostIncomplete: true}
			groups[parent] = group
		}
		group.Agents++
		usage, found := normalized[rec.ID]
		if !found || usage.ProcessedTokens == nil {
			group.Incomplete = true
			// Some harnesses expose a Chat counter but no normalized native usage
			// source. Retain that reported snapshot as explicitly partial coverage.
			if conversation, readErr := s.store.ConversationForSession(ctx, rec.ID); readErr == nil && conversation.Usage != nil && conversation.Usage.TotalTokens > 0 {
				if group.Tokens == nil {
					value := int64(0)
					group.Tokens = &value
				}
				if conversation.Usage.TotalTokens > math.MaxInt64-*group.Tokens {
					return nil, fmt.Errorf("task token total overflows int64")
				}
				*group.Tokens += conversation.Usage.TotalTokens
			}
		} else {
			if group.Tokens == nil {
				v := int64(0)
				group.Tokens = &v
			}
			if *usage.ProcessedTokens > math.MaxInt64-*group.Tokens {
				return nil, fmt.Errorf("task token total overflows int64")
			}
			*group.Tokens += *usage.ProcessedTokens
			group.Incomplete = group.Incomplete || usage.Incomplete
		}

		// Each recorded native conversation contributes once. Trusted host pricing
		// replaces only its own current native conversation, preserving older ones
		// after a harness switch/fork. Subscription value stays outside API spend.
		recorded := measured[domain.SessionConversationOwner(rec.ID)]
		nativeID := rec.Metadata.ProviderConversationID
		if domain.NormalizeSessionMode(rec.Mode) != domain.SessionModeChat {
			nativeID = rec.Metadata.AgentSessionID
		}
		estimate, hasEstimate := nativeCosts[rec.ID]
		// The generic native fallback may be cached while newer USD is streaming.
		// Keep the current conversation's newest cumulative reading in that case.
		if hasEstimate && estimate.Source == "claude" {
			fresh, known := recorded[nativeID]
			if !known && nativeID != "" {
				fresh, known = recorded[""]
			}
			if known && (estimate.Amount == nil || fresh > *estimate.Amount) {
				value := fresh
				estimate.Amount = &value
			}
		}
		trusted := hasEstimate && estimate.Currency == "USD" && (estimate.Amount != nil || estimate.SubscriptionAmount != nil)
		for native, amount := range recorded {
			if trusted && (native == nativeID || native == "") {
				continue
			}
			addCost(group, amount)
		}
		if trusted {
			if estimate.Source == "claude" && estimate.SubscriptionMetered && estimate.Amount != nil {
				addSubscription(group, *estimate.Amount)
			} else if estimate.Amount != nil {
				addCost(group, *estimate.Amount)
			}
			if estimate.SubscriptionAmount != nil {
				addSubscription(group, *estimate.SubscriptionAmount)
			}
		}

		reviews, readErr := st.ListReviewsBySession(ctx, rec.ID)
		if readErr != nil {
			return nil, readErr
		}
		for _, review := range reviews {
			group.Agents++
			for _, amount := range measured[domain.ReviewConversationOwner(review.ID)] {
				if group.Cost == nil {
					v := 0.0
					group.Cost = &v
				}
				*group.Cost += amount
				group.Currency = "USD"
			}
			// Reviewers have no ordinary AO session usage binding. Their saved Chat
			// counter is an explicitly partial fallback; it is never added for children.
			if conv, readErr := st.ConversationForReview(ctx, review.ID); readErr == nil && conv.Usage != nil && conv.Usage.TotalTokens > 0 {
				if group.Tokens == nil {
					v := int64(0)
					group.Tokens = &v
				}
				if conv.Usage.TotalTokens > math.MaxInt64-*group.Tokens {
					return nil, fmt.Errorf("review token total overflows int64")
				}
				*group.Tokens += conv.Usage.TotalTokens
			}
			group.Incomplete = true
		}
	}
	out := make([]TaskUsage, 0, len(groups))
	for _, group := range groups {
		if group.SubscriptionValue != nil && (math.IsInf(*group.SubscriptionValue, 0) || math.IsNaN(*group.SubscriptionValue) || *group.SubscriptionValue < 0) {
			return nil, fmt.Errorf("invalid subscription value total")
		}
		if group.Cost != nil && (math.IsInf(*group.Cost, 0) || math.IsNaN(*group.Cost) || *group.Cost < 0) {
			return nil, fmt.Errorf("invalid task cost total")
		}
		out = append(out, *group)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SessionID < out[j].SessionID })
	return out, nil
}

func addCost(group *TaskUsage, amount float64) {
	if group.Cost == nil {
		value := 0.0
		group.Cost = &value
	}
	*group.Cost += amount
	group.Currency = "USD"
}
func addSubscription(group *TaskUsage, amount float64) {
	if group.SubscriptionValue == nil {
		value := 0.0
		group.SubscriptionValue = &value
	}
	*group.SubscriptionValue += amount
}
