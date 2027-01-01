package lifecycle

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// The existing per-PR CI signature records the latest delivered diagnostic
// for each job on this head. An empty digest records a job sent without logs.
type ciFailureReceipt struct {
	Head string            `json:"head"`
	Jobs map[string]string `json:"jobs"`
}

func ciJobStatus(ch ports.PRCheckObservation) string {
	if ch.Conclusion == "cancelled" {
		return ch.Conclusion
	}
	return string(ch.Status)
}

// Old CI signatures recorded name, head, status, URL and log, but no provider ID.
func legacyCIJobs(key, previous string) map[string]string {
	if !strings.Contains(previous, "\x00") {
		return nil
	}
	jobs := map[string]string{}
	for _, entry := range strings.Split(previous, "\x01") {
		parts := strings.SplitN(entry, "\x00", 5)
		if len(parts) == 5 {
			job := key + ":job:" + workflow.Identity(parts[0], parts[1], parts[2], parts[3])
			jobs[job] = ciDiagnostic(parts[2], parts[4])
		}
	}
	return jobs
}

func legacyCIJobKey(key string, ch ports.PRCheckObservation) string {
	return key + ":job:" + workflow.Identity(ch.Name, ch.CommitHash, ciJobStatus(ch), ch.URL)
}

// Learn the first provider ID for each already delivered legacy job. Keep it
// separate from the original signature so outstanding commands can still prove
// delivery. Only sendOnce may acknowledge a new diagnostic or rerun.
func (m *Manager) bindLegacyCIJobs(ctx context.Context, pr ports.PRObservation, state reactionPayload) error {
	key := "ci:" + pr.URL
	legacy := legacyCIJobs(key, state.Seen[key])
	if len(legacy) == 0 {
		return nil
	}

	bindings := map[string]string{}
	for _, ch := range failedPRChecks(pr.Checks) {
		binding := legacyCIJobKey(key, ch)
		if _, ok := legacy[binding]; ok && ch.ProviderID != "" && state.Seen[binding] == "" && bindings[binding] == "" {
			bindings[binding] = ch.ProviderID
		}
	}
	if len(bindings) == 0 {
		return nil
	}

	m.react.mu.Lock()
	defer m.react.mu.Unlock()
	if !m.react.loaded[pr.URL] {
		if err := m.loadPRSignaturesLocked(ctx, pr.URL); err != nil {
			return err
		}
		m.react.loaded[pr.URL] = true
	}
	if m.react.seen[key] != state.Seen[key] {
		return domain.ErrTaskChanged
	}
	for k := range bindings {
		if m.react.seen[k] != "" {
			return domain.ErrTaskChanged
		}
	}
	maps.Copy(m.react.seen, bindings)
	if err := m.persistPRSignaturesLocked(ctx, pr.URL); err != nil {
		for k := range bindings {
			delete(m.react.seen, k)
		}
		return err
	}
	maps.Copy(state.Seen, bindings)
	return nil
}

// Plan against a private copy. Only successful delivery commits the new
// signature, so a guard deferral cannot consume a new diagnostic.
func ciFailureUpdates(checks []ports.PRCheckObservation, key string, seen map[string]string) ([]ports.PRCheckObservation, string) {
	if len(checks) == 0 {
		return nil, ""
	}
	previous := seen[key]
	head := checks[0].CommitHash
	var receipt ciFailureReceipt
	if json.Unmarshal([]byte(previous), &receipt) != nil || receipt.Head != head || receipt.Jobs == nil {
		receipt = ciFailureReceipt{Head: head, Jobs: map[string]string{}}
	}

	legacy := legacyCIJobs(key, previous)
	var updates []ports.PRCheckObservation
	for _, ch := range checks {
		status := ciJobStatus(ch)
		providerID := ch.ProviderID
		if legacy != nil {
			binding := legacyCIJobKey(key, ch)
			if last, ok := legacy[binding]; ok {
				// Carry the previously delivered job into the new receipt even
				// if a rerun is the first delivery after the upgrade.
				bound := cmp.Or(seen[binding], providerID)
				providerID = cmp.Or(providerID, bound)
				original := workflow.Identity(ch.Name, status, ch.URL, bound)
				if _, added := receipt.Jobs[original]; !added {
					receipt.Jobs[original] = last
				}
			}
		}
		job := workflow.Identity(ch.Name, status, ch.URL, providerID)
		last, sent := receipt.Jobs[job]
		diagnostic := ciDiagnostic(status, ch.LogTail)
		if sent && (diagnostic == "" || diagnostic == last) {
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
