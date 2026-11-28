package modelcatalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestModelCommandUsesProjectWorkingDirectory(t *testing.T) {
	cmd := modelCommand(context.Background(), "agent", []string{"models"}, "/work/project", map[string]string{"OPENCODE_CONFIG": "/project/opencode.json"})
	if cmd.Dir != "/work/project" {
		t.Fatalf("Dir = %q, want /work/project", cmd.Dir)
	}
	if cmd.WaitDelay != commandTerminationWait {
		t.Fatalf("WaitDelay = %s, want %s", cmd.WaitDelay, commandTerminationWait)
	}
	if !environmentContains(cmd.Env, "OPENCODE_CONFIG=/project/opencode.json") {
		t.Fatalf("Env does not contain project override: %#v", cmd.Env)
	}
}

// OpenCode 2.0.14 exits 0 with no output the first time `models` runs in a
// folder, so every new project started with a failed, empty catalog.
func TestOpenCodeV2RetriesEmptyFirstRunInNewFolder(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "opencode2")
	script := "#!/bin/sh\nif [ ! -f seen ]; then : > seen; exit 0; fi\nprintf 'anthropic/claude-opus-5-5\\n'\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"HOME": t.TempDir(), "XDG_CACHE_HOME": t.TempDir(), "XDG_CONFIG_HOME": t.TempDir()}
	catalog, err := discoverCommandCatalog(context.Background(), "opencode-v2", binary, t.TempDir(), env, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Models) != 1 || catalog.Models[0].ID != "anthropic/claude-opus-5-5" {
		t.Fatalf("models = %#v, want the second run's list", catalog.Models)
	}
}

func TestNormalizeShowsConcreteNameForDefaultCatalogModel(t *testing.T) {
	got := normalize([]ports.AgentModelInfo{
		{ID: "opus", Label: "Opus (default)"},
		{ID: "sonnet", Label: "Default (recommended)"},
	})
	if len(got) != 2 || got[0].ID != "opus" || got[0].Label != "Opus" || !got[0].IsDefault ||
		got[1].ID != "sonnet" || got[1].Label != "sonnet" || !got[1].IsDefault {
		t.Fatalf("normalized models = %#v", got)
	}
}

// Verbatim shape of `cmd --list-models` from Command Code v1.74.0, including the
// banner, section headings, and the `(default)` marker.

func environmentContains(env []string, wanted string) bool {
	for _, item := range env {
		if item == wanted {
			return true
		}
	}
	return false
}

func TestCommandDiscoveryTimeoutAllowsSlowModelRegistries(t *testing.T) {
	if commandTimeout < 20*time.Second {
		t.Fatalf("commandTimeout = %s, want at least 20s", commandTimeout)
	}
}

func TestModelDiscoveryErrorExplainsTimeout(t *testing.T) {
	deadlineCtx, deadlineCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer deadlineCancel()
	err := modelDiscoveryError(deadlineCtx, "opencode", errors.New("signal: killed"), nil)
	if !strings.Contains(err.Error(), "opencode model discovery timed out after 20s") {
		t.Fatalf("error = %q, want clear timeout", err)
	}
}

func TestModelDiscoveryErrorSurfacesCommandOutput(t *testing.T) {
	// A live-exit failure must carry the CLI's own stderr so an "exit status 1"
	// is diagnosable; ANSI is stripped and whitespace collapsed to one line.
	err := modelDiscoveryError(context.Background(), "opencode", errors.New("exit status 1"),
		[]byte("\x1b[31mError:\x1b[0m Configuration is invalid at\n  /x/opencode.json: bad file reference\n"))
	msg := err.Error()
	if !strings.Contains(msg, "opencode model discovery: exit status 1") {
		t.Fatalf("error = %q, want wrapped exit status", err)
	}
	if !strings.Contains(msg, "Configuration is invalid at /x/opencode.json: bad file reference") {
		t.Fatalf("error = %q, want single-line command output", err)
	}
	if strings.Contains(msg, "\x1b[") {
		t.Fatalf("error = %q, want ANSI stripped", err)
	}
}

func TestOpenCodeCredentialPresenceUnlocksProvider(t *testing.T) {
	base := map[string]string{"EXISTING": "1"}
	got := withOpenCodeCredentialPresence(base, "anthropic_api_key")
	if got["ANTHROPIC_API_KEY"] != modelDiscoveryPresenceValue {
		t.Fatalf("ANTHROPIC_API_KEY = %q, want presence placeholder", got["ANTHROPIC_API_KEY"])
	}
	if got["EXISTING"] != "1" {
		t.Fatalf("existing env not preserved: %v", got)
	}
	// The caller's map must not be mutated (it may be reused/cached).
	if _, leaked := base["ANTHROPIC_API_KEY"]; leaked {
		t.Fatalf("input env was mutated: %v", base)
	}
}

func TestOpenCodeCredentialPresenceUnknownTypeIsNoop(t *testing.T) {
	base := map[string]string{"EXISTING": "1"}
	got := withOpenCodeCredentialPresence(base, "not_a_provider")
	if len(got) != 1 || got["EXISTING"] != "1" {
		t.Fatalf("unknown credential type must be a no-op, got %v", got)
	}
}

func TestModelDiscoveryErrorTailBounded(t *testing.T) {
	err := modelDiscoveryError(context.Background(), "opencode", errors.New("exit status 1"),
		[]byte(strings.Repeat("x", discoveryErrorDetailMax*3)))
	// The detail is the wrapped error plus a bounded, ellipsis-prefixed tail.
	if detail := discoveryErrorDetail([]byte(strings.Repeat("x", discoveryErrorDetailMax*3))); len([]rune(detail)) != discoveryErrorDetailMax+1 {
		t.Fatalf("detail rune length = %d, want %d", len([]rune(detail)), discoveryErrorDetailMax+1)
	}
	if !strings.Contains(err.Error(), "…") {
		t.Fatalf("error = %q, want truncation ellipsis", err)
	}
}

func TestOpenCodeDiscoveryUsesStableModelsCommandForEachMajor(t *testing.T) {
	// Must be the bare `models` subcommand. `--pure` is a global flag some
	// opencode builds reject ("Unrecognized flag: --pure"), which would empty the
	// picker; the stable contract for both verified majors is `opencode models`
	// with no rejectable flag.
	for _, agentID := range []string{"opencode", "opencode-v2"} {
		spec, ok := commandSpecs[agentID]
		if !ok {
			t.Errorf("%s has no discovery command", agentID)
			continue
		}
		if len(spec.args) != 1 || spec.args[0] != "models" {
			t.Errorf("%s discovery args = %q, want [models]", agentID, spec.args)
		}
		models, err := spec.parser([]byte("anthropic/claude-sonnet-4-6\nopenai/gpt-5.4\n"))
		if err != nil || len(models) != 2 || models[0].ID != "anthropic/claude-sonnet-4-6" || models[1].ID != "openai/gpt-5.4" {
			t.Errorf("%s parsed models = %#v, %v", agentID, models, err)
		}
		base := Base(agentID)
		if !base.AllowCustom || base.CustomModelEntry != ports.CustomModelEntryDirect {
			t.Errorf("%s custom model policy = (%v, %q), want direct", agentID, base.AllowCustom, base.CustomModelEntry)
		}
	}
}

func TestBaseClassifiesStaticTextAndModeAgents(t *testing.T) {
	tests := []struct {
		agent string
		mode  ports.ModelSelectionMode
		count int
	}{
		{agent: "claude-code", mode: ports.ModelSelectionCatalog},
		{agent: "codex", mode: ports.ModelSelectionCatalog},
		{agent: "qwen", mode: ports.ModelSelectionCatalog},
		{agent: "copilot", mode: ports.ModelSelectionCatalog},
	}
	for _, tc := range tests {
		t.Run(tc.agent, func(t *testing.T) {
			got := Base(tc.agent)
			if got.SelectionMode != tc.mode || len(got.Models) != tc.count {
				t.Fatalf("Base(%q) = %#v", tc.agent, got)
			}
		})
	}
}

func TestClaudeWithoutDiscoveryDoesNotInventModels(t *testing.T) {
	request := claudeRequest(t)
	request.Binary = "/missing/claude"
	request.Env["ANTHROPIC_MODEL"] = "claude-opus-4-5-20251101"
	got, err := (Discoverer{}).Discover(context.Background(), request)
	if err == nil {
		t.Fatal("missing provider discovery was reported as success")
	}
	if len(got.Models) != 0 || !got.AllowCustom {
		t.Fatalf("catalog = %#v, want no invented choices with manual entry allowed", got)
	}
}

func TestCustomModelEntryPolicy(t *testing.T) {
	tests := []struct {
		agent         string
		wantEntryMode string
		wantSelection ports.ModelSelectionMode
	}{
		{agent: "claude-code", wantEntryMode: "direct", wantSelection: ports.ModelSelectionCatalog},
		{agent: "codex", wantEntryMode: "direct", wantSelection: ports.ModelSelectionCatalog},
		{agent: "opencode", wantEntryMode: "direct", wantSelection: ports.ModelSelectionCatalog},
		{agent: "grok", wantEntryMode: "direct", wantSelection: ports.ModelSelectionCatalog},
		{agent: "qwen", wantEntryMode: "direct", wantSelection: ports.ModelSelectionCatalog},
		{agent: "copilot", wantEntryMode: "none", wantSelection: ports.ModelSelectionCatalog},
		{agent: "kimi", wantEntryMode: "direct", wantSelection: ports.ModelSelectionCatalog},
	}

	for _, tc := range tests {
		t.Run(tc.agent, func(t *testing.T) {
			got := Base(tc.agent)
			encoded, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err := json.Unmarshal(encoded, &wire); err != nil {
				t.Fatal(err)
			}
			if wire["customModelEntry"] != tc.wantEntryMode {
				t.Fatalf("Base(%q) customModelEntry = %#v, want %q", tc.agent, wire["customModelEntry"], tc.wantEntryMode)
			}
			if got.AllowCustom != (tc.wantEntryMode == "direct") {
				t.Fatalf("Base(%q) allowCustom = %v, want %v", tc.agent, got.AllowCustom, tc.wantEntryMode == "direct")
			}
			if got.SelectionMode != tc.wantSelection {
				t.Fatalf("Base(%q) selectionMode = %q, want %q", tc.agent, got.SelectionMode, tc.wantSelection)
			}
		})
	}
}

func TestBaseDynamicCatalogsContainNoAOOwnedModelIDs(t *testing.T) {
	for _, agentID := range []string{"claude-code", "codex"} {
		t.Run(agentID, func(t *testing.T) {
			got := Base(agentID)
			if got.SelectionMode != ports.ModelSelectionCatalog || !got.AllowCustom || got.Source != "cli" {
				t.Fatalf("Base(%q) = %#v", agentID, got)
			}
			if len(got.Models) != 0 {
				t.Fatalf("Base(%q) models = %#v, want no AO-owned model IDs", agentID, got.Models)
			}
		})
	}
}

func TestCodexDiscoveryUsesStructuredProviderCatalog(t *testing.T) {
	discoverer := Discoverer{CodexModels: func(context.Context, ports.AgentModelDiscoveryRequest) ([]ports.ChatModel, error) {
		return []ports.ChatModel{
			{ID: "gpt-current", DisplayName: "GPT Current", Default: true},
			{ID: "gpt-other", DisplayName: "GPT Other"},
		}, nil
	}}
	got, err := discoverer.Discover(context.Background(), ports.AgentModelDiscoveryRequest{AgentID: "codex", Binary: "/bin/codex"})
	if err != nil {
		t.Fatal(err)
	}
	want := []ports.AgentModelInfo{
		{ID: "gpt-current", Label: "GPT Current", IsDefault: true},
		{ID: "gpt-other", Label: "GPT Other"},
	}
	if !reflect.DeepEqual(got.Models, want) || got.Source != "cli" {
		t.Fatalf("catalog = %#v, want models %#v", got, want)
	}
}

func TestCodexDiscoveryListsNewestModelsFirst(t *testing.T) {
	discoverer := Discoverer{CodexModels: func(context.Context, ports.AgentModelDiscoveryRequest) ([]ports.ChatModel, error) {
		return []ports.ChatModel{
			{ID: "gpt-5.2", DisplayName: "GPT-5.2", Default: true},
			{ID: "legacy", DisplayName: "Legacy"},
			{ID: "sol-5", DisplayName: "Sol 5"},
			{ID: "sol-6-astra", DisplayName: "Sol 6 Astra"},
			{ID: "gpt-5.10", DisplayName: "GPT-5.10"},
			{ID: "sol-6", DisplayName: "Sol 6"},
		}, nil
	}}
	got, err := discoverer.Discover(context.Background(), ports.AgentModelDiscoveryRequest{AgentID: "codex", Binary: "/bin/codex"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, item := range got.Models {
		ids = append(ids, item.ID)
	}
	want := []string{"sol-6", "sol-6-astra", "gpt-5.10", "gpt-5.2", "sol-5", "legacy"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("model order = %v, want %v", ids, want)
	}
}

func TestParseIDLinesAcceptsOnlyWholeModelIDs(t *testing.T) {
	got := parseIDLines([]byte("\x1b[32mModels\x1b[0m\nanthropic/claude-sonnet\nopenai/gpt-5.4\nTip: use --model <id>\nopenai/gpt-5.4 duplicate\n"))
	if len(got) != 2 || got[0].ID != "anthropic/claude-sonnet" || got[1].ID != "openai/gpt-5.4" {
		t.Fatalf("models = %#v", got)
	}
}

func TestParseGrokModelsIgnoresAuthAndDefaultStatus(t *testing.T) {
	got, err := parseGrokModels([]byte(`You are not authenticated.

Default model: grok-4.5

Available models:
  * grok-4.5 (default)
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "grok-4.5" || !got[0].IsDefault {
		t.Fatalf("models = %#v", got)
	}
}

func TestParseJSONModelsFindsNestedModels(t *testing.T) {
	got, err := parseJSONModels([]byte(`{"providers":[{"id":"anthropic","models":[{"modelId":"claude-sonnet","displayName":"Claude Sonnet","isDefault":true}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("models = %#v", got)
	}
	var found bool
	for _, model := range got {
		if model.ID == "claude-sonnet" && model.Label == "Claude Sonnet" && model.IsDefault {
			found = true
		}
	}
	if !found {
		t.Fatalf("models = %#v, want nested claude-sonnet", got)
	}
}

func TestParseCopilotConfigModels(t *testing.T) {
	got, err := parseCopilotConfigModels([]byte("`model`: AI model to use.\n  - \"claude-fable-5\"\n  - \"gpt-5.6-sol\"\n`contextTier`: context tier.\n  - ignored\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []ports.AgentModelInfo{{ID: "claude-fable-5", Label: "claude-fable-5"}, {ID: "gpt-5.6-sol", Label: "gpt-5.6-sol"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("models = %#v, want %#v", got, want)
	}
}

func TestParseJSONModelsUsesModelMapKeysAsSelectableIDs(t *testing.T) {
	got, err := parseJSONModels([]byte(`{
		"models": {
			"kimi-code/kimi-for-coding": {
				"provider": "managed:kimi-code",
				"model": "kimi-for-coding",
				"displayName": "K2.7 Coding"
			}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "kimi-code/kimi-for-coding" || got[0].Label != "K2.7 Coding" || got[0].Provider != "managed:kimi-code" {
		t.Fatalf("models = %#v, want provider-qualified Kimi config alias", got)
	}
}

func TestParseJSONModelsWalksGroupedModelsMaps(t *testing.T) {
	got, err := parseJSONModels([]byte(`{
		"models": {
			"available": [{"modelId": "claude-sonnet", "displayName": "Claude Sonnet"}]
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "claude-sonnet" || got[0].Label != "Claude Sonnet" {
		t.Fatalf("models = %#v, want recursively discovered claude-sonnet", got)
	}
}

func TestParseJSONModelsWalksProviderGroupsWithNestedModels(t *testing.T) {
	got, err := parseJSONModels([]byte(`{
		"models": {
			"anthropic": {
				"provider": "anthropic",
				"models": [{"modelId": "claude-sonnet", "displayName": "Claude Sonnet"}]
			}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "claude-sonnet" || got[0].Label != "Claude Sonnet" {
		t.Fatalf("models = %#v, want nested claude-sonnet without provider-group alias", got)
	}
}

func writeClaudeSettings(t *testing.T, dir, model string) {
	t.Helper()
	settingsDir := filepath.Join(dir, ".claude")
	if err := os.MkdirAll(settingsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "{}"
	if model != "" {
		body = `{"model": "` + model + `"}`
	}
	if err := os.WriteFile(filepath.Join(settingsDir, "settings.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogFingerprintTracksTheConfiguredClaudeCodeModel(t *testing.T) {
	claudeRequest(t)
	t.Setenv("ANTHROPIC_MODEL", "")
	dir := t.TempDir()
	writeClaudeSettings(t, dir, "opus")

	first := CatalogFingerprint(context.Background(), "claude-code", "", dir, nil)
	if first == "" {
		t.Fatal("fingerprint is empty for a configured model")
	}
	writeClaudeSettings(t, dir, "haiku")
	second := CatalogFingerprint(context.Background(), "claude-code", "", dir, nil)
	if second == first {
		t.Fatalf("fingerprint unchanged (%q) after the configured model changed", second)
	}
}

func TestCatalogFingerprintTracksClaudeProviderInputs(t *testing.T) {
	claudeRequest(t)
	dir := t.TempDir()
	writeClaudeSettings(t, dir, "opus")
	base := map[string]string{
		"CLAUDE_CODE_USE_BEDROCK":     "1",
		"ANTHROPIC_BASE_URL":          "https://gateway.example",
		"AWS_REGION":                  "us-east-1",
		"ANTHROPIC_VERTEX_PROJECT_ID": "project-a",
		"ANTHROPIC_FOUNDRY_RESOURCE":  "resource-a",
		"ANTHROPIC_API_KEY":           "secret-a",
	}
	first := CatalogFingerprint(context.Background(), "claude-code", "", dir, base)
	if strings.Contains(first, "secret-a") {
		t.Fatal("catalog fingerprint exposed a raw credential")
	}
	changes := map[string]string{
		"CLAUDE_CODE_USE_BEDROCK":     "",
		"CLAUDE_CODE_USE_FOUNDRY":     "1",
		"ANTHROPIC_BASE_URL":          "https://other.example",
		"AWS_REGION":                  "eu-west-1",
		"ANTHROPIC_VERTEX_PROJECT_ID": "project-b",
		"ANTHROPIC_FOUNDRY_RESOURCE":  "resource-b",
		"ANTHROPIC_API_KEY":           "secret-b",
	}
	for key, value := range changes {
		t.Run(key, func(t *testing.T) {
			changed := make(map[string]string, len(base))
			for name, current := range base {
				changed[name] = current
			}
			changed[key] = value
			if got := CatalogFingerprint(context.Background(), "claude-code", "", dir, changed); got == first {
				t.Fatalf("fingerprint unchanged after %s changed", key)
			}
		})
	}
}

func TestClaudeCatalogFingerprintIncludesProviderIdentity(t *testing.T) {
	request := claudeRequest(t)
	identity := "firstParty\x00account-a"
	discoverer := Discoverer{ClaudeFingerprint: func(context.Context, ports.AgentModelDiscoveryRequest) string {
		return identity
	}}
	first := discoverer.CatalogFingerprint(context.Background(), request)
	identity = "firstParty\x00account-b"
	if got := discoverer.CatalogFingerprint(context.Background(), request); got == first {
		t.Fatal("fingerprint unchanged after provider account identity changed")
	}
	identity = "gateway\x00account-b"
	if got := discoverer.CatalogFingerprint(context.Background(), request); got == first {
		t.Fatal("fingerprint unchanged after CLI provider changed")
	}
}

func TestCatalogFingerprintTracksClaudeProviderSettings(t *testing.T) {
	claudeRequest(t)
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, ".claude", "settings.json")
	writeClaudeSettings(t, dir, "opus")
	if err := os.WriteFile(settingsPath, []byte(`{"model":"opus","env":{"ANTHROPIC_BASE_URL":"https://gateway-a.example"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	first := CatalogFingerprint(context.Background(), "claude-code", "", dir, nil)
	if err := os.WriteFile(settingsPath, []byte(`{"model":"opus","env":{"ANTHROPIC_BASE_URL":"https://gateway-b.example"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := CatalogFingerprint(context.Background(), "claude-code", "", dir, nil); got == first {
		t.Fatal("fingerprint unchanged after Claude provider settings changed")
	}
}

func TestClaudeCatalogDefaultUsesResolvedSettingsEnvironment(t *testing.T) {
	request := claudeRequest(t)
	configDir := t.TempDir()
	request.Env["CLAUDE_CONFIG_DIR"] = configDir
	if err := os.WriteFile(filepath.Join(configDir, "settings.json"), []byte(`{"model":"top-level-model","env":{"ANTHROPIC_MODEL":"kimi-k2"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTHROPIC_MODEL", "daemon-model")
	catalog, err := discoverClaudeCatalog(context.Background(), request, func(context.Context, ports.AgentModelDiscoveryRequest) ([]ports.AgentModelInfo, error) {
		return []ports.AgentModelInfo{{ID: "kimi-k2", Label: "Kimi K2"}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range catalog.Models {
		if item.IsDefault {
			if item.ID != "kimi-k2" {
				t.Fatalf("default = %q, want settings env model", item.ID)
			}
			return
		}
	}
	t.Fatal("configured gateway model is not the default")
}

func TestClaudeCatalogFingerprintUsesOnlyResolvedSettings(t *testing.T) {
	request := claudeRequest(t)
	configDir := t.TempDir()
	request.Env["CLAUDE_CONFIG_DIR"] = configDir
	request.Env["ANTHROPIC_API_KEY"] = "explicit-key"
	path := filepath.Join(configDir, "settings.json")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fingerprint := func() string { return (Discoverer{}).CatalogFingerprint(context.Background(), request) }
	write(`{"env":{"ANTHROPIC_API_KEY":"shadowed-key-a","SECRET":"unrelated-a","ANTHROPIC_DEFAULT_OPUS_MODEL":"glm-4"}}`)
	first := fingerprint()
	write(`{"env":{"ANTHROPIC_API_KEY":"shadowed-key-b","SECRET":"unrelated-b","ANTHROPIC_DEFAULT_OPUS_MODEL":"glm-4"}}`)
	if got := fingerprint(); got != first {
		t.Fatal("shadowed or unapproved settings changed the fingerprint")
	}
	write(`{"env":{"ANTHROPIC_API_KEY":"shadowed-key-b","SECRET":"unrelated-b","ANTHROPIC_DEFAULT_OPUS_MODEL":"glm-5"}}`)
	if got := fingerprint(); got == first {
		t.Fatal("effective configured alias did not change the fingerprint")
	}
}

func TestCatalogFingerprintKeepsTheExecutableOnlyValueForConfiglessAgents(t *testing.T) {
	dir := t.TempDir()
	writeClaudeSettings(t, dir, "opus")
	// codex reads no configuration, so its fingerprint must stay byte-identical
	// to the executable fingerprint earlier daemons cached under.
	got := CatalogFingerprint(context.Background(), "codex", "codex", dir, nil)
	if want := BinaryVersion(context.Background(), "codex"); got != want {
		t.Fatalf("fingerprint = %q, want the executable fingerprint %q", got, want)
	}
}

// ACP discovery errors must survive so the caller can retry.
func TestACPOnlyHarnessReportsDiscoveryFailure(t *testing.T) {
	boom := errors.New("workspace path must be absolute")
	for _, agentID := range []string{"deepseek-harness"} {
		t.Run(agentID, func(t *testing.T) {
			discoverer := Discoverer{ACPOptions: map[string]ACPOptionListFunc{
				agentID: func(context.Context, ports.AgentModelDiscoveryRequest) ([]ports.ChatConfigOption, error) {
					return nil, boom
				},
			}}
			_, err := discoverer.Discover(context.Background(), ports.AgentModelDiscoveryRequest{
				AgentID: agentID, Binary: "/bin/agent",
			})
			if err == nil {
				t.Fatal("an ACP-only harness swallowed its discovery failure; the caller will cache an empty catalog as success")
			}
			if !errors.Is(err, boom) {
				t.Fatalf("err = %v, want it to wrap %v", err, boom)
			}
		})
	}
}

// TestCatalogFingerprintTracksTheDeepSeekProfile pins the invalidation the ACP
// catalog depends on: the models come from a live `dsh --profile acp` session,
// so a profile edit — a model route changed in the web setup flow — must not
// leave the day's cached choices in place.
func TestCatalogFingerprintTracksTheDeepSeekProfile(t *testing.T) {
	home := t.TempDir()
	profile := filepath.Join(home, "profiles", "acp")
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(profile, "cordis.patch.yml")
	if err := os.WriteFile(manifest, []byte("llm:\n  route: deepseek-v4-flash\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DSH_HOME": home}

	first := CatalogFingerprint(context.Background(), "deepseek-harness", "", "", env)
	if first == "" {
		t.Fatal("fingerprint is empty for a present profile")
	}
	if err := os.WriteFile(manifest, []byte("llm:\n  route: deepseek-v4-pro\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if second := CatalogFingerprint(context.Background(), "deepseek-harness", "", "", env); second == first {
		t.Fatalf("fingerprint unchanged (%q) after the profile's model route changed", second)
	}
}

func TestCatalogFingerprintTracksDeepSeekSharedHome(t *testing.T) {
	for _, override := range []bool{false, true} {
		t.Run(fmt.Sprintf("override=%t", override), func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			root := filepath.Join(home, ".dsh")
			env := map[string]string{}
			if override {
				root = filepath.Join(home, "persistent")
				env["DSH_HOME"] = root
			}
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			fingerprint := func() string { return CatalogFingerprint(context.Background(), "deepseek-harness", "", "", env) }
			for _, name := range []string{"cordis.patch.yml", ".env"} {
				before := fingerprint()
				if err := os.WriteFile(filepath.Join(root, name), []byte("local route v1"), 0o600); err != nil {
					t.Fatal(err)
				}
				after := fingerprint()
				if after == before {
					t.Fatalf("adding %s did not invalidate catalog", name)
				}
				if err := os.WriteFile(filepath.Join(root, name), []byte("local route v2"), 0o600); err != nil {
					t.Fatal(err)
				}
				if fingerprint() == after {
					t.Fatalf("editing %s did not invalidate catalog", name)
				}
			}
		})
	}
}

func TestModelDiscoveryErrorNamesACrashedCLIsError(t *testing.T) {
	// A Node-based harness reporting a missing module.
	output := "node:internal/modules/cjs/loader:1228\n  throw err;\n  ^\n\nError: Cannot find module 'tree-sitter'\n" +
		"Require stack:\n- /opt/opencode/index.js\n    at Module._resolveFilename (node:internal/modules/cjs/loader:1225:15)\n" +
		"    at Module.require (node:internal/modules/cjs/loader:1311:19)\n"
	if detail := discoveryErrorDetail([]byte(output)); detail != "Error: Cannot find module 'tree-sitter'" {
		t.Fatalf("detail = %q, want the error line", detail)
	}
}

func TestCopilotUsesDocumentedDiscoveryCommand(t *testing.T) {
	tests := []struct {
		agent string
		want  []string
	}{
		{agent: "copilot", want: []string{"help", "config"}},
	}
	for _, tc := range tests {
		t.Run(tc.agent, func(t *testing.T) {
			spec, ok := commandSpecs[tc.agent]
			if !ok {
				t.Fatalf("%s has no discovery command", tc.agent)
			}
			if !reflect.DeepEqual(spec.args, tc.want) {
				t.Fatalf("%s discovery args = %q, want %q", tc.agent, spec.args, tc.want)
			}
			if spec.parser == nil {
				t.Fatalf("%s discovery parser is nil", tc.agent)
			}
		})
	}
}
