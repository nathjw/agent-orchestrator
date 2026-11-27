package domain

// ConversationGoal is provider-reported state spanning multiple turns. A turn
// completing does not complete a goal. Nil means the provider cleared it or has
// not reported one; plans and user prompts never establish a goal.
type ConversationGoal struct {
	Objective       string `json:"objective"`
	Status          string `json:"status"`
	Reason          string `json:"reason,omitempty"`
	TokensUsed      *int64 `json:"tokensUsed,omitempty"`
	TokenBudget     *int64 `json:"tokenBudget,omitempty"`
	TimeUsedSeconds *int64 `json:"timeUsedSeconds,omitempty"`
	Rounds          *int64 `json:"rounds,omitempty"`
	MaxRounds       *int64 `json:"maxRounds,omitempty"`
	// Disarmed goals remain active in DSH's durable state but will not continue
	// automatically until explicitly resumed in the provider.
	Activation string `json:"activation,omitempty"`
}
