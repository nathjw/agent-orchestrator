package modelcatalog

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func providerTestEnv(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		"HOME":              t.TempDir(),
		"OPENCODE_DATA_DIR": t.TempDir(), "XDG_DATA_HOME": t.TempDir(),
		"OPENCODE_API_KEY": "", "COHERE_API_KEY": "",
		"ANTHROPIC_API_KEY": "", "OPENAI_API_KEY": "", "GEMINI_API_KEY": "", "GOOGLE_API_KEY": "",
		"GROQ_API_KEY": "", "XAI_API_KEY": "", "OPENROUTER_API_KEY": "", "MISTRAL_API_KEY": "", "DEEPSEEK_API_KEY": "",
	}
}

func TestConfiguredProvidersOpenCodeScopeAndMalformedStore(t *testing.T) {
	env := providerTestEnv(t)
	path := filepath.Join(env["OPENCODE_DATA_DIR"], "auth.json")
	if err := os.WriteFile(path, []byte(`{"custom":{"type":"api","key":"present"},"empty":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := configuredProviders(context.Background(), "opencode", env); !reflect.DeepEqual(got, []string{"custom"}) {
		t.Fatalf("providers = %v", got)
	}
	// OpenCode 2 must not reuse potentially stale OpenCode 1 credentials.
	if got := configuredProviders(context.Background(), "opencode-v2", env); len(got) != 0 {
		t.Fatalf("v2 providers = %v", got)
	}
	if err := os.WriteFile(path, []byte(`invalid JSON`), 0o600); err != nil {
		t.Fatal(err)
	}
	env["ANTHROPIC_API_KEY"] = "present"
	if got := configuredProviders(context.Background(), "opencode", env); !reflect.DeepEqual(got, []string{"anthropic"}) {
		t.Fatalf("providers = %v", got)
	}
	if got := configuredProviders(context.Background(), "unsupported", env); len(got) != 0 {
		t.Fatalf("unsupported providers = %v", got)
	}
}

func TestProviderSelectorsPreserveNativeIDs(t *testing.T) {
	for _, agentID := range []string{"opencode", "opencode-v2"} {
		models, err := commandSpecs[agentID].parser([]byte("openrouter/meta-llama/llama-4\nanthropic/claude-sonnet\n"))
		if err != nil {
			t.Fatal(err)
		}
		if len(models) != 2 {
			t.Fatalf("models = %#v", models)
		}
		for _, model := range models {
			if model.ID == "openrouter/meta-llama/llama-4" && (model.Provider != "openrouter" || model.Label != "meta-llama/llama-4") {
				t.Fatalf("model = %#v", model)
			}
			if model.Provider == "" {
				t.Fatalf("missing provider: %#v", model)
			}
		}
	}
}

func TestJSONModelsInheritProviderWithoutOverwritingExplicitProvider(t *testing.T) {
	models, err := parseJSONModels([]byte(`{"providers":[{"id":"outer","models":[{"id":"native-model"},{"id":"custom-model","provider":"custom"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 {
		t.Fatalf("models = %#v", models)
	}
	for _, model := range models {
		want := "outer"
		if model.ID == "custom-model" {
			want = "custom"
		}
		if model.Provider != want {
			t.Fatalf("model = %#v, want provider %s", model, want)
		}
	}
}

func TestProviderFingerprintChangesWithCredentialPresence(t *testing.T) {
	env := providerTestEnv(t)
	before := CatalogFingerprint(context.Background(), "opencode", "", t.TempDir(), env)
	env["OPENAI_API_KEY"] = "present"
	after := CatalogFingerprint(context.Background(), "opencode", "", t.TempDir(), env)
	if before == after {
		t.Fatal("credential presence did not invalidate catalog")
	}
}
