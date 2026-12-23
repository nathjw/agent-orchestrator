// Package workflowprofile binds host-only inference settings outside the reducer.
package workflowprofile

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/claudecode"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// ReaderPort preserves the original loopback binding for saved snapshots.
func ReaderPort(role flow.Role) (string, error) {
	port := os.Getenv("AO_WORKFLOW_" + strings.ToUpper(strings.ReplaceAll(role.Harness, "-", "_")) + "_PORT")
	n, err := strconv.Atoi(port)
	if !domain.AgentHarness(role.Harness).IsKnown() || role.Session != "fresh" || role.Context != "selected" || !role.Isolated || role.Tools != "read-only" || err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return "", fmt.Errorf("no isolated workflow inference profile for %s", role.Harness)
	}
	if role.Profile != "" && role.Profile != flow.Identity(role.Harness, port) {
		return "", fmt.Errorf("workflow inference profile changed for %s", role.Harness)
	}
	return strconv.Itoa(n), nil
}

type Reader struct {
	ID, Port string
	Claude   *claudecode.Fresh
}

func Resolve(ctx context.Context, r flow.Role) (Reader, error) {
	if r.Session != "fresh" || r.Context != "selected" || !r.Isolated || r.Tools != "read-only" {
		return Reader{}, fmt.Errorf("unsupported fresh reader permission ceiling for %s", r.Harness)
	}
	if r.Harness == string(domain.HarnessClaudeCode) && os.Getenv("AO_WORKFLOW_CLAUDE_CODE_NATIVE") != "" {
		if os.Getenv("AO_WORKFLOW_CLAUDE_CODE_NATIVE") != "1" || os.Getenv("AO_WORKFLOW_CLAUDE_CODE_PORT") != "" {
			return Reader{}, fmt.Errorf("choose exactly one Claude reader profile, native=1 or loopback port")
		}
		native, identity, err := claudecode.ResolveFresh(ctx, r.Model, r.Effort)
		if err != nil {
			return Reader{}, err
		}
		id := flow.Identity("claude-bare-v1", identity, r.Harness, r.Model, r.Effort, "selected/no-tools")
		if r.Profile != "" && r.Profile != id {
			return Reader{}, fmt.Errorf("Claude reader profile changed, restore the pinned binary, account and model")
		}
		return Reader{ID: id, Claude: native}, nil
	}
	port, err := ReaderPort(r)
	if err != nil {
		return Reader{}, err
	}
	return Reader{ID: flow.Identity(r.Harness, port), Port: port}, nil
}

// Preview is advisory. Launch, restore and dispatch resolve independently.
func Preview(ctx context.Context, v *flow.Preview) {
	if len(v.PanelRoles) > 0 && os.Getenv("AO_WORKFLOW_GITHUB_PRIMARY") == "" {
		v.Issues = append(v.Issues, "reviewers: configure AO_WORKFLOW_GITHUB_PRIMARY on this host for publication")
	}
	for _, p := range v.Readers {
		r, err := Resolve(ctx, flow.Role{Harness: p.Harness, Model: p.Model, Effort: p.Effort, Session: "fresh", Context: "selected", Isolated: true, Tools: "read-only"})
		status := "Loopback · operator isolation and billing"
		if err != nil {
			status = "Unavailable · " + err.Error()
			v.Issues = append(v.Issues, p.Role+".harness: "+err.Error())
		} else if r.Claude != nil {
			status = "Claude Code · API key · tools off · reported usage"
		}
		v.Bindings = append(v.Bindings, p.Role+" · "+status)
	}
}

func Bind(ctx context.Context, plan flow.Plan) (flow.Plan, error) {
	profiles := map[string]string{}
	for _, preset := range plan.Readers() {
		r := plan.Role(preset.Role)
		reader, err := Resolve(ctx, r)
		if err != nil {
			return flow.Plan{}, fmt.Errorf("%s.harness: %w", preset.Role, err)
		}
		profiles[preset.Role] = reader.ID
	}
	principal := ""
	if route, _ := plan.ImplementationRoute(); route == "ao.reviewTarget" {
		principal = os.Getenv("AO_WORKFLOW_GITHUB_PRIMARY")
		if principal == "" {
			return flow.Plan{}, fmt.Errorf("no workflow primary authorised")
		}
	}
	return plan.WithProfiles(profiles, principal)
}

func Recheck(ctx context.Context, p flow.Plan) error {
	if len(p.PanelRoles()) > 0 && (p.Primary() == "" || os.Getenv("AO_WORKFLOW_GITHUB_PRIMARY") != p.Primary()) {
		return fmt.Errorf("reviewers: restore the approved GitHub primary")
	}
	for _, preset := range p.Readers() {
		if _, err := Resolve(ctx, p.Role(preset.Role)); err != nil {
			return fmt.Errorf("%s.harness: %w", preset.Role, err)
		}
	}
	return nil
}
