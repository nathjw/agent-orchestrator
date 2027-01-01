package lifecycle

import (
	"encoding/json"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// The existing per-PR CI signature records the latest delivered diagnostic
// for each job on this head. An empty digest records a job sent without logs.
type ciFailureReceipt struct {
	Head string            `json:"head"`
	Jobs map[string]string `json:"jobs"`
}

// Plan against a private copy. Only successful delivery commits the new
// signature, so a guard deferral cannot consume a new diagnostic.
func ciFailureUpdates(checks []ports.PRCheckObservation, previous string) ([]ports.PRCheckObservation, string) {
	if len(checks) == 0 {
		return nil, ""
	}
	head := checks[0].CommitHash
	var receipt ciFailureReceipt
	if json.Unmarshal([]byte(previous), &receipt) != nil || receipt.Head != head || receipt.Jobs == nil {
		receipt = ciFailureReceipt{Head: head, Jobs: map[string]string{}}
	}

	// Older signatures had no provider ID. Use their exact name/head/status/URL
	// match until the next successful delivery upgrades the receipt.
	var legacy map[string]string
	if strings.Contains(previous, "\x00") {
		legacy = make(map[string]string)
		for _, entry := range strings.Split(previous, "\x01") {
			parts := strings.SplitN(entry, "\x00", 5)
			if len(parts) == 5 && parts[1] == head {
				legacy[workflow.Identity(parts[0], parts[2], parts[3])] = ciDiagnostic(parts[2], parts[4])
			}
		}
	}

	var updates []ports.PRCheckObservation
	for _, ch := range checks {
		status := string(ch.Status)
		if ch.Conclusion == "cancelled" {
			status = ch.Conclusion
		}
		job := workflow.Identity(ch.Name, status, ch.URL, ch.ProviderID)
		last, sent := receipt.Jobs[job]
		if !sent && legacy != nil {
			last, sent = legacy[workflow.Identity(ch.Name, status, ch.URL)]
		}
		diagnostic := ciDiagnostic(status, ch.LogTail)
		if sent && (diagnostic == "" || diagnostic == last) {
			receipt.Jobs[job] = last
			continue
		}
		receipt.Jobs[job] = diagnostic
		updates = append(updates, ch)
	}
	if len(updates) == 0 {
		// Keep the selected occurrence stable for receipt checks and retries.
		// PriorReaction skips the duplicate before delivery.
		return checks, previous
	}
	sig, _ := json.Marshal(receipt) // Only strings, with deterministic key order.
	return updates, string(sig)
}

func ciDiagnostic(status, tail string) string {
	trimmed := strings.TrimSpace(tail)
	if status == "cancelled" || trimmed == "" || strings.HasPrefix(trimmed, "<log fetch failed:") && strings.HasSuffix(trimmed, ">") {
		return ""
	}
	return workflow.Identity(tail)
}
