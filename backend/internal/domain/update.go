package domain

// UpdateBlocker is an allowlist of operational facts. Never attach a provider
// response, native conversation, command, login snapshot or work payload.
type UpdateBlocker struct {
	Kind          string
	ID            string
	State         string
	Probe         string
	ProjectID     string
	SessionID     string
	SessionState  string
	Terminated    bool
	Lifecycle     string
	ReviewID      string
	ReviewerState string
	Harness       string
	TurnID        string
	TurnState     string
	ItemID        string
	ItemState     string
	EvaluatedAt   int64
	Omitted       int64
}

// UpdateReason preserves the compact reason understood by older clients.
func UpdateReason(rows []UpdateBlocker) string {
	if len(rows) == 0 {
		return ""
	}
	switch rows[0].Kind {
	case "startup":
		return "Startup reconciliation incomplete"
	case "task-agent":
		return "Task agent active or waiting"
	case "session", "turn":
		return "Agent turn active or pending"
	case "launch":
		return "Session launch in progress"
	case "terminal-missing", "terminal-input", "terminal-unknown":
		return "Terminal activity unknown"
	case "review-run", "reviewer":
		return "Review in progress"
	case "install", "automation", "task-operation", "interface", "account", "coordination", "queue-attention", "queue":
		return "Job in progress"
	case "runtime-install":
		return "Install job in progress"
	case "login":
		return "Sign-in in progress"
	case "terminal-live":
		return "Live terminal or command"
	case "provider", "side-chat":
		return "Provider busy or activity unknown"
	case "dispatch":
		return "Dispatch in progress"
	default:
		return "Activity unknown"
	}
}

type UpdateOwners map[ConversationOwner]UpdateBlocker

// Bound the wire inventory per finding. Keep probing past the display limit
// so large numbers of idle controllers or dead terminals never block a switch.
type UpdateFindings struct {
	Rows   []UpdateBlocker
	counts map[string]sampleSize
}

type sampleSize struct{ count, last int }

func (f *UpdateFindings) Add(b UpdateBlocker) {
	if f.counts == nil {
		f.counts = make(map[string]sampleSize)
	}
	key := b.Kind
	if b.Probe != "" {
		key += "/" + b.Probe
	}
	sample := f.counts[key]
	if sample.count >= 100 {
		f.Rows[sample.last].Omitted++
		return
	}
	f.counts[key] = sampleSize{count: sample.count + 1, last: len(f.Rows)}
	f.Rows = append(f.Rows, b)
}
