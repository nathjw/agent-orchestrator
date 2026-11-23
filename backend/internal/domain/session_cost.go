package domain

// SessionCost is a read-only estimate for the current native harness session.
// A missing amount means unknown, not free. Pricing is kept on the daemon host.
type SessionCost struct {
	Supported           bool     `json:"supported"`
	Amount              *float64 `json:"amount,omitempty"`
	Currency            string   `json:"currency,omitempty"`
	Source              string   `json:"source,omitempty"`
	Incomplete          bool     `json:"incomplete"`
	SubscriptionAmount  *float64 `json:"subscriptionAmount,omitempty"`
	SubscriptionMetered bool     `json:"subscriptionMetered"`
	WebCalls            int      `json:"webCalls,omitempty"`
	Warnings            []string `json:"warnings,omitempty"`
}
