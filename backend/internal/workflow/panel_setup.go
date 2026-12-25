package workflow

import (
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Stable remediation for failed lookups. Provider errors can contain private data.
var (
	ErrReviewerModel       = errors.New("Check the model and effort available on this host or choose another workflow revision.")
	ErrReviewerAccount     = errors.New("Restore the reviewer account in Host settings and retry.")
	ErrReviewerUnavailable = errors.New("Install and sign in to the reviewer agent in Host settings, then retry.")
)

// AgentUnavailable identifies the definition that needs attention while
// preserving the resolver error for retry and conflict handling.
type AgentUnavailable struct {
	Workflow, Agent string
	Cause           error
}

func (e AgentUnavailable) Unwrap() error { return e.Cause }

func (e AgentUnavailable) Reason() string {
	switch {
	case errors.Is(e.Cause, ErrReviewerModel):
		return "model"
	case errors.Is(e.Cause, ErrReviewerAccount):
		return "account"
	default:
		return "availability"
	}
}

func (e AgentUnavailable) Error() string {
	switch e.Reason() {
	case "model":
		return e.Agent + " needs a model and effort available on this host. Check the agent in " + e.Workflow + "."
	case "account":
		return e.Agent + " needs its account restored in Host settings."
	default:
		return e.Agent + " is unavailable. Check Host settings and the agent in " + e.Workflow + "."
	}
}

// PanelSetup is an operator preview. Key is a freshness check, never authority
// to launch a reviewer or post a comment.
type PanelSetup struct {
	Active       bool                    `json:"active"`
	Source       string                  `json:"source"`
	Rows         []PanelRow              `json:"rows,omitempty"`
	Reviewers    []domain.ReviewerConfig `json:"reviewers,omitempty"`
	Matches      bool                    `json:"matches"`
	Key          string                  `json:"key,omitempty"`
	Blocker      string                  `json:"blocker,omitempty"`
	CurrentIssue string                  `json:"currentIssue,omitempty"`
}

type PanelRow struct {
	Role     string      `json:"role,omitempty"`
	Action   string      `json:"action" enum:"Keep,Change,Move,Add,Remove"`
	From     int         `json:"from,omitempty"` // one-based source position for a move
	Current  *PanelAgent `json:"current,omitempty"`
	Required *PanelAgent `json:"required,omitempty"`
	Blocker  string      `json:"blocker,omitempty"`
}

type PanelAgent struct {
	Harness string `json:"harness"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
	Account string `json:"account,omitempty"`
}

// Include the expanded immutable definitions and effective accounts. Lead and
// lane bindings differ between inspection and launch and are checked separately.
func (p Plan) PanelKey(project domain.ProjectID, worker string, current, proposed []domain.ReviewerConfig, agents map[string]TaskAgentSettings) string {
	return Identity(project, worker, p.snapshot.Root, p.snapshot.Sources, p.snapshot.Registry.Templates, p.Readers(), p.panelOwner, p.panel, current, proposed, agents)
}
