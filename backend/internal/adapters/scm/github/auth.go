package github

import (
	"context"
	"errors"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/scmtoken"
	aoprocess "github.com/aoagents/agent-orchestrator/backend/internal/process"
)

type TokenSource = scmtoken.Source

// ErrNoToken is returned when no token source could yield a non-empty token.
var ErrNoToken = errors.New("github scm: no token configured")

// StaticTokenSource is a literal token, typically used in tests.
type StaticTokenSource string

// Token returns the literal token, or ErrNoToken if it is blank.
func (s StaticTokenSource) Token(context.Context) (string, error) {
	t := strings.TrimSpace(string(s))
	if t == "" {
		return "", ErrNoToken
	}
	return t, nil
}

// DefaultTokenSource prefers the project variable, then the global one,
// before consulting the gh CLI.
func DefaultTokenSource() *scmtoken.EnvCLI {
	return &scmtoken.EnvCLI{
		EnvVars:    []string{"AO_GITHUB_TOKEN", "GITHUB_TOKEN"},
		Run:        ghAuthToken,
		ErrNoToken: ErrNoToken,
	}
}

func ghAuthToken(ctx context.Context) (string, error) {
	out, err := aoprocess.CommandContext(ctx, "gh", "auth", "token").Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}
