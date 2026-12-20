package gitlab

import (
	"context"
	"errors"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/scmtoken"
	aoprocess "github.com/aoagents/agent-orchestrator/backend/internal/process"
)

type TokenSource = scmtoken.Source

// ErrNoToken is returned when no token source could yield a non-empty token.
var ErrNoToken = errors.New("gitlab scm: no token configured")

// ErrAuthFailed is returned when GitLab rejects the supplied token (401/403).
var ErrAuthFailed = errors.New("gitlab scm: authentication failed")

// StaticTokenSource is a literal token, typically used in tests.
type StaticTokenSource string

// Token returns the literal token value, trimmed of whitespace.
func (s StaticTokenSource) Token(context.Context) (string, error) {
	t := strings.TrimSpace(string(s))
	if t == "" {
		return "", ErrNoToken
	}
	return t, nil
}

// DefaultTokenSource prefers the project variable, then the global one,
// before consulting the glab CLI.
func DefaultTokenSource() *scmtoken.EnvCLI {
	return &scmtoken.EnvCLI{
		EnvVars:    []string{"AO_GITLAB_TOKEN", "GITLAB_TOKEN"},
		Run:        glabAuthToken,
		ErrNoToken: ErrNoToken,
	}
}

// glabAuthToken runs `glab auth status --show-token` and parses the token from
// the output. Unlike `gh auth token` (which prints just the token), glab does not
// have a token-only subcommand — `glab auth status --show-token` prints a
// multi-line status block that includes a line like:
//
//	✓ Token found: glpat-xxxxxxxxxxxxxxxx
//
// If glab is not installed, not authenticated, or exits non-zero for any other
// reason, ErrNoToken is returned so the GitLab provider is silently disabled
// rather than erroring on every poll.
func glabAuthToken(ctx context.Context) (string, error) {
	// glab writes auth status output to stderr, not stdout — use CombinedOutput
	// to capture both streams so the token is not lost.
	out, err := aoprocess.CommandContext(ctx, "glab", "auth", "status", "--show-token").CombinedOutput()
	if err != nil {
		return "", ErrNoToken
	}
	token := parseGLabTokenLine(string(out))
	if token == "" {
		return "", ErrNoToken
	}
	return token, nil
}

// parseGLabTokenLine extracts the token value from `glab auth status --show-token`
// output. The token appears on a line containing "Token" followed by a colon
// and the token value (e.g. "✓ Token found: glpat-xxx"). The function scans
// all lines so it is robust against reordering of fields or checkmark prefixes
// in future glab versions.
func parseGLabTokenLine(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		// Match any line containing "Token" — handles both "Token: xxx"
		// and "✓ Token found: xxx" formats across glab versions.
		tokenIdx := strings.Index(line, "Token")
		if tokenIdx < 0 {
			continue
		}
		// Find the colon after "Token" and take everything after it.
		colonIdx := strings.Index(line[tokenIdx:], ":")
		if colonIdx < 0 {
			continue
		}
		val := strings.TrimSpace(line[tokenIdx+colonIdx+1:])
		if val != "" {
			return val
		}
	}
	return ""
}
