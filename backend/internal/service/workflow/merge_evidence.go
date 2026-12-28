package workflow

import (
	"context"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// MergeEvidence is safe for both readers. The command disposition and
// attempt number stay on the step. Neither implies submission or delivery.
type MergeEvidence struct {
	Response    flow.MergeOutcome `json:"response" enum:"accepted,denied,refused,unknown,unsent,pending,in_progress"`
	Confirmed   bool              `json:"confirmed"`
	Recovered   bool              `json:"recovered"`
	Attribution string            `json:"attribution,omitempty" enum:"workflow,external,unknown"`
	Summary     string            `json:"summary"`
}

type mergeTarget struct{ url, head string }

func originalTarget(e flow.Effect) mergeTarget {
	var t mergeTarget
	for _, sub := range e.Subjects {
		if url, ok := strings.CutPrefix(sub.Scope, "pr/"); ok {
			if t.url != "" || url == "" || sub.Identity == "" {
				return mergeTarget{}
			}
			t = mergeTarget{url, sub.Identity}
		}
	}
	return t
}

func mergeResponse(cmd gen.WorkflowCommand, e flow.Effect, receipt flow.Response) flow.MergeOutcome {
	if cmd.Generation == 0 && len(cmd.Receipt) == 0 {
		if cmd.Status == "retired" {
			return flow.MergeUnsent
		}
		if cmd.Status == "pending" {
			return "pending"
		}
	}
	if receipt.Key == e.Key && receipt.Merge != nil && receipt.Merge.Occurrence == e.Occurrence {
		switch receipt.Merge.Outcome {
		case flow.MergeAccepted, flow.MergeUnsent, flow.MergeRefused, flow.MergeDenied:
			return receipt.Merge.Outcome
		}
	}
	return flow.MergeUnknown
}

// Include late receipts and earlier epochs, even when the UI command window
// is truncated. A new policy revision cannot turn an ambiguous write into a
// safe retry. A refusal only rules out its own attempt.
func possibleMergeWrites(ctx context.Context, q *gen.Queries, root string, except string) (map[mergeTarget]bool, error) {
	cmds, err := q.WorkflowProviderAttempts(ctx, root)
	if err != nil {
		return nil, err
	}
	possible := map[mergeTarget]bool{}
	for _, cmd := range cmds {
		if cmd.EffectKey == except {
			continue
		}
		e, err := request(cmd)
		if err != nil {
			return nil, err
		}
		if e.Name != "ao.merge" {
			continue
		}
		target := originalTarget(e)
		if target.url == "" {
			return nil, ErrStale
		}
		var step StepView
		switch mergeResponse(cmd, e, step.recordedReceipt(cmd)) {
		case flow.MergeAccepted, flow.MergeUnknown:
			possible[target] = true
		}
	}
	return possible, nil
}

// A reconciled receipt proves only that the exact original target merged.
// Do not infer acceptance from the reducer result or from today's PR state.
func inspectMerge(cmd gen.WorkflowCommand, e flow.Effect, receipt flow.Response, prs []gen.PR, possible map[mergeTarget]bool, now int64) *MergeEvidence {
	target := originalTarget(e)
	m := &MergeEvidence{Response: mergeResponse(cmd, e, receipt)}
	// Only the reader distinguishes a live lease from an uncertain write.
	// Both must fence a second submission in possibleMergeWrites.
	if cmd.Status == "claimed" && cmd.Expires > now && len(cmd.Receipt) == 0 {
		m.Response = "in_progress"
	}
	if target.url != "" {
		for _, pr := range prs {
			if pr.URL == target.url && pr.HeadSha == target.head && (pr.IsMerged != 0 || pr.PRState == domain.PRStateMerged) {
				m.Confirmed = true
			}
		}
		proof, ok := receipt.Result.(flow.Ref)
		m.Recovered = ok && proof.Kind == "Receipt" && proof.ID == e.Key && receipt.Key == e.Key && receipt.Merge != nil && receipt.Merge.Occurrence == e.Occurrence && receipt.Merge.Outcome == flow.MergeUnknown && receipt.Failure == "" && cmd.Status == "settled"
		m.Confirmed = m.Confirmed || m.Recovered
	}
	switch {
	case m.Confirmed && m.Response == flow.MergeAccepted:
		m.Attribution, m.Summary = "workflow", "Merged automatically by this workflow."
	case m.Confirmed && !possible[target] && (m.Response == flow.MergeUnsent || m.Response == flow.MergeRefused || m.Response == flow.MergeDenied):
		m.Attribution, m.Summary = "external", "Merged outside this workflow."
	case m.Confirmed:
		m.Attribution, m.Summary = "unknown", "PR merged. Who requested the merge is unknown."
	case m.Response == flow.MergeAccepted:
		m.Summary = "Merge requested. Waiting for confirmation."
	case m.Response == flow.MergeUnsent && cmd.Superseded:
		m.Summary = "Merge request no longer needed."
	case m.Response == flow.MergeUnsent:
		m.Summary = "Merge not sent. Waiting for fresh eligibility."
	case m.Response == flow.MergeDenied:
		m.Summary = "Merge refused. Check repository access, limits and merge policy."
	case m.Response == flow.MergeRefused:
		m.Summary = "Merge refused. Check the PR head and branch rules before retrying."
	case m.Response == "in_progress":
		m.Summary = "Merge request in progress."
	case m.Response == "pending":
		m.Summary = "Merge request queued."
	default:
		m.Summary = "Checking whether the PR merged."
	}
	return m
}

// Never echo even a stored reason unless it is a known host diagnostic.
func mergeDetail(m *MergeEvidence, r flow.Response) string {
	text := m.Summary
	if m.Response == flow.MergeUnknown {
		reason := "Original merge response unavailable"
		if r.Merge != nil {
			switch r.Merge.Reason {
			case "Merge response timed out", "Merge interrupted during submission", "Merge response unconfirmed":
				reason = r.Merge.Reason
			}
		}
		if r.Merge != nil && r.Merge.At > 0 {
			reason += " (" + time.UnixMilli(r.Merge.At).UTC().Format(time.RFC3339) + ")"
		}
		text += " " + reason + "."
		if m.Recovered {
			text += " Merge confirmed on the original head."
		}
	}
	return text
}
