package modelcatalog

import (
	"context"
	"testing"
)

func providerTestEnv(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		"HOME":             t.TempDir(),
		"XDG_DATA_HOME":    t.TempDir(),
		"OPENCODE_API_KEY": "", "COHERE_API_KEY": "",
		"ANTHROPIC_API_KEY": "", "OPENAI_API_KEY": "", "GOOGLE_API_KEY": "",
		"GROQ_API_KEY": "", "XAI_API_KEY": "", "OPENROUTER_API_KEY": "", "MISTRAL_API_KEY": "", "DEEPSEEK_API_KEY": "",
	}
}

func TestProviderSelectorsPreserveNativeIDs(t *testing.T) {
	for _, agentID := range []string{"opencode-v2"} {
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

func TestProviderFingerprintChangesWithCredentialPresence(t *testing.T) {
	env := providerTestEnv(t)
	before := CatalogFingerprint(context.Background(), "opencode-v2", "", t.TempDir(), env)
	env["OPENAI_API_KEY"] = "present"
	after := CatalogFingerprint(context.Background(), "opencode-v2", "", t.TempDir(), env)
	if before == after {
		t.Fatal("credential presence did not invalidate catalog")
	}
}
