package workflow

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type DocumentVersion struct {
	Version string `json:"version"`
	Content string `json:"content"`
}

type DecisionView struct {
	Actor  string `json:"actor"`
	Choice string `json:"choice"`
	Notes  string `json:"notes,omitempty"`
}

func decisionReceipt(cmd gen.WorkflowCommand, gate flow.Effect, s flow.RunState) *DecisionView {
	if cmd.RunID != s.Run || cmd.Superseded || cmd.Status != "settled" || cmd.DecisionID.String == "" || gate.Kind != "human" || !gate.MatchesEvidence() {
		return nil
	}
	var receipt flow.Response
	if decode(cmd.Receipt, &receipt) != nil || receipt.Key != gate.Key || receipt.Failure != "" || !reflect.DeepEqual(receipt.Result, s.Replies[gate.Key].Result) {
		return nil
	}
	ref, ok := receipt.Result.(flow.Ref)
	if !ok || ref.Kind != "Decision" || ref.ID != gate.Key || ref.Fields["evidence"] != gate.Evidence {
		return nil
	}
	actor, _ := ref.Fields["actor"].(string)
	choice, _ := ref.Fields["choice"].(string)
	notes, _ := ref.Fields["notes"].(string)
	if actor == "" || !slices.Contains(gate.Choices, choice) {
		return nil
	}
	return &DecisionView{actor, choice, notes}
}

func approvedPlan(ctx context.Context, q *gen.Queries, s flow.RunState, plan flow.Ref) (bool, error) {
	cmds, err := q.WorkflowTimeline(ctx, s.Run)
	if err != nil {
		return false, err
	}
	return matchingApproval(cmds, s, plan)
}

func matchingApproval(cmds []gen.WorkflowCommand, s flow.RunState, plan flow.Ref) (bool, error) {
	for _, cmd := range cmds {
		if !cmd.DecisionID.Valid {
			continue
		}
		gate, err := request(cmd)
		if err != nil {
			return false, err
		}
		candidate, ok := gate.Inputs["candidate"].(flow.Ref)
		if !ok || candidate.Kind != "Artifact" || candidate.ID != plan.ID {
			continue
		}
		d := decisionReceipt(cmd, gate, s)
		if d != nil && d.Choice == "approve" {
			return true, nil
		}
	}
	return false, nil
}

// A provider update may reach SQLite before the host has retired the command.
func checkPRHeads(ctx context.Context, q *gen.Queries, root domain.SessionID, subjects []flow.Subject) error {
	for _, subject := range subjects {
		if strings.HasPrefix(subject.Scope, "pr/") || strings.HasPrefix(subject.Scope, "pr-base/") {
			prs, err := q.ListPRsBySession(ctx, root)
			if err != nil {
				return err
			}
			return checkHeads(prHeads(prs), subjects)
		}
	}
	return nil
}

func prHeads(prs []gen.PR) map[string]string {
	heads := make(map[string]string, len(prs))
	for _, pr := range prs {
		if pr.HeadSha != "" {
			target := flow.Target{URL: pr.URL, HeadSHA: pr.HeadSha, Terminal: pr.IsMerged != 0 || pr.IsClosed != 0}
			heads["pr/"+pr.URL] = target.Subject(nil).Identity
			heads["pr-base/"+pr.URL] = pr.BaseSha
		}
	}
	return heads
}

func checkHeads(heads map[string]string, subjects []flow.Subject) error {
	for _, subject := range subjects {
		if !strings.HasPrefix(subject.Scope, "pr/") && !strings.HasPrefix(subject.Scope, "pr-base/") {
			continue
		}
		if heads[subject.Scope] != subject.Identity {
			return ErrStale
		}
	}
	return nil
}
