package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNativeCoordinationHookRetainsReceiptUntilDaemonAcknowledges(t *testing.T) {
	cfg := setConfigEnv(t)
	if err := os.MkdirAll(cfg.dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	available := false
	var delivered []setActivityAPIRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sessions/worker-one/activity" {
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		if !available {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"code":"UNAVAILABLE","message":"restarting"}`)
			return
		}
		var req setActivityAPIRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		delivered = append(delivered, req)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	c := commandContext{deps: Deps{ProcessAlive: func(int) bool { return true }, Out: io.Discard, Err: io.Discard}.withDefaults()}
	now := time.Now().UTC()
	req := setActivityAPIRequest{ObservedAt: now, Harness: "deepseek-harness", AgentSessionID: "native-one", LaunchID: "launch-one", State: "active", Event: "user-prompt-submit", CoordinationID: "work:review-one", ProviderTurnID: "turn-one"}
	const payload = `{"ao_coordination_protocol":1}`
	if err := c.postNativeActivity(context.Background(), "worker-one", "sessions/worker-one/activity", req, []byte(payload)); err == nil {
		t.Fatal("unavailable daemon acknowledged native receipt")
	}
	available = true
	req.Event = "stop"
	req.State = "idle"
	req.ObservedAt = now.Add(time.Second)
	req.FinalAssistantMessage = "Native result"
	if err := c.postNativeActivity(context.Background(), "worker-one", "sessions/worker-one/activity", req, []byte(payload)); err != nil {
		t.Fatal(err)
	}
	if len(delivered) != 2 || delivered[0].Event != "user-prompt-submit" || delivered[1].Event != "stop" {
		t.Fatal(delivered)
	}
	if !delivered[0].ObservedAt.Equal(now) || delivered[0].CoordinationProtocol != 1 || delivered[1].CoordinationID != "work:review-one" || !strings.Contains(delivered[1].FinalAssistantMessage, "Native result") {
		t.Fatal("recovery changed native correlation", delivered)
	}
}
