package scmtoken

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestEnvCLIRechecksEnvironmentAndCachesOnlySuccessfulLookups(t *testing.T) {
	const name = "AO_TEST_PROVIDER_TOKEN"
	t.Setenv(name, "")
	missing := errors.New("missing")
	calls := 0
	source := EnvCLI{
		EnvVars:    []string{name},
		ErrNoToken: missing,
		Timeout:    5 * time.Second,
		Run: func(ctx context.Context) (string, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("missing CLI deadline")
			}
			calls++
			if calls == 1 {
				return "  ", nil
			}
			return " cli\n", nil
		},
	}
	if _, err := source.Token(t.Context()); !errors.Is(err, missing) {
		t.Fatalf("empty CLI output returned %v", err)
	}
	for _, step := range []struct{ env, want string }{
		{"", "cli"}, {" override ", "override"}, {"", "cli"},
	} {
		t.Setenv(name, step.env)
		got, err := source.Token(t.Context())
		if err != nil || got != step.want || calls != 2 {
			t.Fatalf("Token() = %q, %v after %d calls, want %q after 2", got, err, calls, step.want)
		}
	}
	source.expiresAt = time.Now().Add(-time.Second)
	if _, err := source.Token(t.Context()); err != nil || calls != 3 {
		t.Fatalf("expired token did not refresh, calls = %d, err = %v", calls, err)
	}
}
