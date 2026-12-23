// Package workflowprofile binds host-only inference settings outside the reducer.
package workflowprofile

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Only a stateless inference endpoint is supported. No native chat process,
// tool loop, working directory, transcript or daemon credentials are attached.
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

func Bind(plan flow.Plan) (flow.Plan, error) {
	profiles := map[string]string{}
	for _, preset := range plan.Readers() {
		r := plan.Role(preset.Role)
		port, err := ReaderPort(r)
		if err != nil {
			return flow.Plan{}, err
		}
		profiles[preset.Role] = flow.Identity(r.Harness, port)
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
