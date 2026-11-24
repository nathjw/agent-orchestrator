package claudecode

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func costFixture(t *testing.T) (ports.SessionCostRequest, string) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("Python 3 is needed for the optional status-line bridge")
	}
	dir := t.TempDir()
	id := "d239660a-e34c-44e8-82af-781778cb9a1e"
	path := filepath.Join(dir, "projects", "workspace", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	native := 9.25
	return ports.SessionCostRequest{NativeSessionID: id, DataDir: t.TempDir(), WorkspacePath: t.TempDir(), NativeCost: &native, Env: map[string]string{"CLAUDE_CONFIG_DIR": dir}}, path
}

func TestSessionCostBridgeAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name, modify string
		want         float64
		partial      bool
		source       string
		apiRoute     bool
		proxy        bool
		quota        bool
	}{
		{name: "proxy", want: 1.25, source: "status-line"},
		{name: "native", modify: "value['deferred'] = True", want: 9.25, source: "claude"},
		{name: "missing rates", modify: "value.update(deferred=True, rates_unavailable=True)", want: 9.25, partial: true, source: "claude"},
		{name: "unknown model", modify: "value['unknown_models'] = ['unknown-model']", want: 1.25, partial: true, source: "status-line"},
		{name: "unpriced model", modify: "value['unpriced_models'] = ['missing-rate']", want: 1.25, partial: true, source: "status-line"},
		{name: "web floor", modify: "value['web_calls'] = 2", want: 1.25, partial: true, source: "status-line"},
		{name: "invalid amount", modify: "value['billed_usd'] = -1", want: 9.25, partial: true, source: "claude"},
		{name: "output bound", modify: "value['unknown_models'] = ['x' * 100000]", want: 9.25, partial: true, source: "claude"},
		{name: "helper error redaction", modify: "raise RuntimeError('credential-must-not-leak')", want: 9.25, partial: true, source: "claude"},
		{name: "API route overrides quota", modify: "value.update(on_subscription=False, subscription_usd=0)", want: 1.25, source: "status-line", apiRoute: true},
		{name: "deferred API route overrides quota", modify: "value.update(deferred=True, on_subscription=False, subscription_usd=0)", want: 9.25, source: "claude", apiRoute: true, proxy: true},
		{name: "direct native subscription", modify: "value.update(deferred=True, on_subscription=False, subscription_usd=0)", want: 9.25, source: "claude", quota: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, _ := costFixture(t)
			module := `import collections, os, tempfile
def litellm_base_url():
    return 'http://fixture-proxy' if os.environ.get('COST_FIXTURE_PROXY') == '1' else None
def estimate_cost(path, session, subscription):
    assert os.path.isfile(path)
    assert tempfile.gettempdir().startswith(os.environ['EXPECTED_CACHE_ROOT'])
    value = dict(deferred=False, billed_usd=1.25, subscription_usd=2.5, unpriced_models=[], unknown_models=[], rates_unavailable=False, web_calls=0, on_subscription=True)
    ` + tc.modify + `
    return collections.namedtuple('CostEstimate', value)(**value)
`
			request.Env["EXPECTED_CACHE_ROOT"] = request.DataDir
			request.SubscriptionMetered = tc.apiRoute || tc.quota
			if tc.proxy {
				request.Env["COST_FIXTURE_PROXY"] = "1"
			}
			dir := request.Env["CLAUDE_CONFIG_DIR"]
			if err := os.WriteFile(filepath.Join(dir, "status_line_pricing.py"), []byte(module), 0o600); err != nil {
				t.Fatal(err)
			}
			// A configured status-line shell command must never execute on GET.
			marker := filepath.Join(dir, "must-not-exist")
			settings, _ := json.Marshal(map[string]any{"statusLine": map[string]string{"command": "touch " + marker}})
			if err := os.WriteFile(filepath.Join(dir, "settings.json"), settings, 0o600); err != nil {
				t.Fatal(err)
			}
			cost, err := (&Plugin{}).ReadSessionCost(context.Background(), request)
			if err != nil || cost.Amount == nil || *cost.Amount != tc.want || cost.Source != tc.source || cost.Incomplete != tc.partial {
				t.Fatalf("cost = %+v, err = %v", cost, err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("status-line command was executed")
			}
			planAmount := 2.5
			if tc.apiRoute {
				planAmount = 0
			}
			if tc.source == "status-line" && (cost.SubscriptionAmount == nil || *cost.SubscriptionAmount != planAmount || cost.SubscriptionMetered == tc.apiRoute) {
				t.Fatalf("subscription value was lost or folded into spend: %+v", cost)
			}
			if tc.apiRoute && cost.SubscriptionMetered || tc.quota && !cost.SubscriptionMetered {
				t.Fatalf("native/proxy funding classification is wrong: %+v", cost)
			}
			encoded, _ := json.Marshal(cost)
			if strings.Contains(string(encoded), "credential-must-not-leak") {
				t.Fatal("pricing helper exception leaked through the API result")
			}
		})
	}
}

func TestSessionCostUnknownAndCancellation(t *testing.T) {
	request, _ := costFixture(t)
	request.NativeCost = nil
	cost, err := (&Plugin{}).ReadSessionCost(context.Background(), request)
	if err != nil || cost.Amount != nil {
		t.Fatalf("missing estimate became zero: %+v, %v", cost, err)
	}
	module := "import time\ndef estimate_cost(*args):\n time.sleep(30)\n"
	if err := os.WriteFile(filepath.Join(request.Env["CLAUDE_CONFIG_DIR"], "status_line_pricing.py"), []byte(module), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := (&Plugin{}).ReadSessionCost(ctx, request); err == nil || time.Since(started) > 2*time.Second {
		t.Fatalf("cost reader ignored cancellation: %v", err)
	}
}

// Opt-in because the pricing module belongs to the owner's ASB configuration,
// not this repository. All HTTP/pricing/transcript inputs are local fixtures.
func TestSessionCostRealStatusLineModule(t *testing.T) {
	module := os.Getenv("AO_CLAUDE_COST_HELPER_TEST")
	if module == "" {
		t.Skip("set AO_CLAUDE_COST_HELPER_TEST to the installed status_line_pricing.py")
	}
	request, path := costFixture(t)
	data, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(request.Env["CLAUDE_CONFIG_DIR"], "status_line_pricing.py"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/model/info" || r.Header.Get("Authorization") != "Bearer fixture-only" {
			t.Error("pricing request did not use the configured endpoint/credential")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"model_name":"proxy-model","model_info":{"litellm_provider":"azure_ai","input_cost_per_token":0.000001,"output_cost_per_token":0.000002}}]}`))
	}))
	defer server.Close()
	settings, _ := json.Marshal(map[string]any{"env": map[string]string{"ANTHROPIC_BASE_URL": server.URL, "ANTHROPIC_AUTH_TOKEN": "fixture-only", "ANTHROPIC_DEFAULT_HAIKU_MODEL": "vllm-local"}})
	if err := os.WriteFile(filepath.Join(request.Env["CLAUDE_CONFIG_DIR"], "settings.json"), settings, 0o600); err != nil {
		t.Fatal(err)
	}
	line := func(id string, input, output int) string {
		record, _ := json.Marshal(map[string]any{"type": "assistant", "requestId": id, "message": map[string]any{"id": id, "model": "proxy-model", "usage": map[string]int{"input_tokens": input, "output_tokens": output}}})
		return string(record) + "\n"
	}
	if err := os.WriteFile(path, []byte(line("main", 100, 10)+line("main", 100, 20)), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := strings.TrimSuffix(path, ".jsonl") + "/subagents"
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "child.jsonl"), []byte(line("child", 50, 10)), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 { // Incremental rescans must not count streaming snapshots twice.
		cost, err := (&Plugin{}).ReadSessionCost(context.Background(), request)
		if err != nil || cost.Source != "status-line" || cost.Amount == nil || math.Abs(*cost.Amount-0.00021) > 1e-10 || cost.Incomplete {
			t.Fatalf("real helper cost = %+v, err = %v", cost, err)
		}
	}
}

func TestSessionCostRealHelperBeforeFirstTurnCompletes(t *testing.T) {
	module := os.Getenv("AO_CLAUDE_COST_HELPER_TEST")
	if module == "" {
		t.Skip("set AO_CLAUDE_COST_HELPER_TEST to the installed status_line_pricing.py")
	}
	helper, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"direct", "proxy-api", "proxy-subscription"} {
		t.Run(route, func(t *testing.T) {
			request, path := costFixture(t)
			request.NativeCost = nil
			request.Running = true
			request.Env["ANTHROPIC_BASE_URL"] = ""
			request.SubscriptionMetered = route == "proxy-api" // Route annotation must override quota hints.
			dir := request.Env["CLAUDE_CONFIG_DIR"]
			if err := os.WriteFile(filepath.Join(dir, "status_line_pricing.py"), helper, 0o600); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{
					"model_name": "claude-fable-5", "model_info": map[string]any{
						"litellm_provider": "anthropic", "subscription_passthrough": route == "proxy-subscription",
					},
				}}})
			}))
			defer server.Close()
			if route != "direct" {
				request.Env["ANTHROPIC_BASE_URL"] = server.URL
			}
			request.Env["ANTHROPIC_AUTH_TOKEN"] = "fixture-only"
			request.Env["ANTHROPIC_DEFAULT_HAIKU_MODEL"] = "claude-fable-5"
			line := func(id string, input, output int) string {
				record, _ := json.Marshal(map[string]any{"type": "assistant", "requestId": id, "message": map[string]any{
					"id": id, "model": "claude-fable-5", "usage": map[string]int{"input_tokens": input, "output_tokens": output},
				}})
				return string(record) + "\n"
			}
			if err := os.WriteFile(path, []byte(line("main", 100, 10)+line("main", 100, 20)), 0o600); err != nil {
				t.Fatal(err)
			}
			sub := strings.TrimSuffix(path, ".jsonl") + "/subagents"
			if err := os.MkdirAll(sub, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(sub, "child.jsonl"), []byte(line("child", 50, 10)), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, output := range []int{20, 30, 30} {
				if output != 20 {
					file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
					if err != nil {
						t.Fatal(err)
					}
					_, err = file.WriteString(line("main", 100, output))
					_ = file.Close()
					if err != nil {
						t.Fatal(err)
					}
				}
				cost, err := (&Plugin{}).ReadSessionCost(t.Context(), request)
				want := 150*0.00001 + float64(output+10)*0.00005
				billed, plan := want, 0.0
				if route == "proxy-subscription" {
					billed, plan = 0, want
				}
				if err != nil || cost.Source != "transcript" || !cost.Incomplete || cost.Amount == nil || math.Abs(*cost.Amount-billed) > 1e-10 || cost.SubscriptionAmount == nil || math.Abs(*cost.SubscriptionAmount-plan) > 1e-10 || cost.SubscriptionMetered != (route == "proxy-subscription") {
					t.Fatalf("live cost = %+v, err=%v; want billed=%g plan=%g", cost, err, billed, plan)
				}
			}
			// A prior result must not freeze the estimate during a later turn.
			native := 7.0
			request.NativeCost = &native
			cost, err := (&Plugin{}).ReadSessionCost(t.Context(), request)
			if err != nil || cost.Source != "transcript" {
				t.Fatalf("later active turn lost live cost: %+v, %v", cost, err)
			}
			request.Running = false
			cost, err = (&Plugin{}).ReadSessionCost(t.Context(), request)
			if err != nil || cost.Source != "claude" || cost.Amount == nil || *cost.Amount != native || cost.Incomplete {
				t.Fatalf("final native total did not take over: %+v, %v", cost, err)
			}
		})
	}
}
