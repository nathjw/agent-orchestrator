package domain

import "errors"

// ErrTaskCostLimitReached requires a human budget change before further execution.
var ErrTaskCostLimitReached = errors.New("task cost limit reached; raise or remove the limit before resuming")

// ValidateMaxCost accepts whole USD, including a zero budget; nil is unlimited.
func ValidateMaxCost(limit *int64) error {
	if limit != nil && (*limit < 0 || *limit > 1_000_000_000) {
		return errors.New("maximum task cost must be a whole USD amount from 0 to 1000000000")
	}
	return nil
}

// TaskCostLimit retains cumulative reported spend and durable shutdown intent.
type TaskCostLimit struct {
	// GroupStopID is a shutdown receipt token, never an individual policy.
	GroupStopID         string    `json:"-"`
	GroupReached        bool      `json:"groupReached,omitempty"`
	GroupResumeRequired bool      `json:"groupResumeRequired,omitempty"`
	TaskID              SessionID `json:"taskId"`
	MaxCostUSD          *int64    `json:"maxCostUsd" minimum:"0" maximum:"1000000000"`
	ReportedCostUSD     float64   `json:"reportedCostUsd"`
	Reached             bool      `json:"reached"`
	StopPending         bool      `json:"stopPending"`
	Revision            int64     `json:"revision"`
}

// HarnessCostSetting belongs to this daemon host, never desktop-local state.
type HarnessCostSetting struct {
	Harness            AgentHarness `json:"harness"`
	CountsTowardsLimit bool         `json:"countsTowardsLimit"`
}

// ReviewUsageBinding retains a terminal review's native identity across rounds.
type ReviewUsageBinding struct {
	ID       int64
	ReviewID string
	Harness  AgentHarness
	NativeID string
	Cursor   int64
}

// ReviewReportedCost is one provider-priced event, never a token estimate.
type ReviewReportedCost struct {
	EventKey  string
	CostNanos int64
}
