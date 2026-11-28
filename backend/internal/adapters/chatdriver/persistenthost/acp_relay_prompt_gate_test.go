package persistenthost

import (
	"context"
	"strings"
	"testing"
)

// startRelayPrompt opens a session and starts one prompt, returning its
// provider-side id.
func startRelayPrompt(t *testing.T, relay *acpRelay) string {
	t.Helper()
	session := relayClientFrame(t, relay, []byte(`{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"/tmp","mcpServers":[]}}`+"\n"), 1)
	relayProviderFrame(t, relay, []byte(`{"jsonrpc":"2.0","id":`+frameID(t, session)+`,"result":{"sessionId":"s"}}`+"\n"), 1, true)
	prompt := relayClientFrame(t, relay, []byte(`{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{"sessionId":"s","prompt":[]}}`+"\n"), 1)
	return frameID(t, prompt)
}

func TestACPRelayRejectsOverlappingPrompts(t *testing.T) {
	relay := newTestACPRelay(t)
	startRelayPrompt(t, relay)
	frames, err := relay.clientFrame(context.Background(), []byte(`{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"sessionId":"s","prompt":[]}}`+"\n"), 1)
	if err != nil || len(frames.provider) != 0 || !strings.Contains(string(frames.client), "previous ACP prompt is active") {
		t.Fatalf("overlapping prompt = %+v, %v", frames, err)
	}
}
