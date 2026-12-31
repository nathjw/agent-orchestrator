package claudeacp

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/providerkeys"
)

type inferenceTransport func(*http.Request) (*http.Response, error)

func (f inferenceTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestAutomationInferenceCredentialAndPayload(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	t.Setenv("ANTHROPIC_API_KEY", "ambient")
	calls := 0
	reply := `{"role":"assistant","content":[{"type":"text","text":"result"}],"stop_reason":"end_turn"}`
	a := Automation{DataDir: dir, transport: inferenceTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		require.Equal(t, "https://api.anthropic.com/v1/messages", r.URL.String())
		require.Equal(t, "explicit-key", r.Header.Get("x-api-key"))
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.JSONEq(t, `{"model":"claude-sonnet-4-6","system":"policy","output_config":{"effort":"medium"},"max_tokens":8192,"messages":[{"role":"user","content":"task"}]}`, string(body))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}
	require.Empty(t, a.Profiles(ctx))
	require.NoError(t, providerkeys.Save(ctx, dir, "ANTHROPIC_API_KEY", "explicit-key"))
	require.Error(t, a.PreflightAutomation(ctx))
	require.NoError(t, providerkeys.ClaimForHarness(ctx, dir, "ANTHROPIC_API_KEY", "claude-code"))
	profiles := a.Profiles(ctx)
	require.Len(t, profiles, 1)
	require.NotContains(t, profiles[0].AccountID, "explicit-key")
	cfg := ports.ChatStartConfig{AutomationAccountID: profiles[0].AccountID, Model: profiles[0].Model, Effort: "medium", SystemPrompt: "policy", Ephemeral: true, ProviderScopeID: "scope", ProviderIDsScoped: true, DisableTools: true, DisableNetwork: true, ReadOnly: true, Env: map[string]string{"GH_TOKEN": "secret"}}
	answer, err := a.GenerateAutomation(ctx, cfg, "task")
	require.NoError(t, err)
	require.Equal(t, "result", answer)
	reply = strings.Replace(reply, "end_turn", "max_tokens", 1)
	_, err = a.GenerateAutomation(ctx, cfg, "task")
	require.Error(t, err)
	require.NoError(t, providerkeys.Save(ctx, dir, "ANTHROPIC_API_KEY", "different-key"))
	_, err = a.GenerateAutomation(ctx, cfg, "task")
	require.Error(t, err)
	require.Equal(t, 2, calls)
}
