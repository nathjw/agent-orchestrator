package agentauth

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/providerkeys"
)

func TestEverySupportedHarnessHasAccountSetupMethod(t *testing.T) {
	for _, harness := range domain.AllHarnesses {
		methods := loginMethods(string(harness))
		if len(methods) == 0 {
			t.Errorf("%s has no Account setup method", harness)
		}
		var hasKey bool
		for _, method := range methods {
			hasKey = hasKey || method.Secret
		}
		if !hasKey {
			t.Errorf("%s has no provider-key method", harness)
		}
	}
}

func TestEnvironmentMethodIsHarnessSpecific(t *testing.T) {
	if _, ok := environmentMethod("opencode-v2", "env_GROQ_API_KEY"); !ok {
		t.Fatal("OpenCode lost its Groq provider method")
	}
	if _, ok := environmentMethod("codex", "env_GROQ_API_KEY"); ok {
		t.Fatal("offered Codex an unrelated provider key")
	}
	if _, ok := environmentMethod("unknown", "env_GROQ_API_KEY"); ok {
		t.Fatal("unknown harness accepted a provider key")
	}
}

func TestEnvironmentLoginPersistsWithoutStartingCLI(t *testing.T) {
	previous := publishProviderKey
	publishProviderKey = func(_ context.Context, name, _, _ string) error {
		t.Fatalf("published %s to the device environment without the user choosing it", name)
		return nil
	}
	t.Cleanup(func() { publishProviderKey = previous })
	dir := t.TempDir()
	t.Setenv("GROQ_API_KEY", "")
	svc := NewWithAgentResolver(foundExecutable("opencode"), nil, nil, dir)
	login, err := svc.StartLogin(t.Context(), "opencode-v2", "env_GROQ_API_KEY", "test-secret")
	if err != nil || login.Status != "succeeded" {
		t.Fatalf("StartLogin = %+v, %v", login, err)
	}
	keys, err := providerkeys.Load(dir)
	if err != nil || keys["GROQ_API_KEY"] != "test-secret" || os.Getenv("GROQ_API_KEY") != "test-secret" {
		t.Fatalf("saved key missing: %v, %v", keys, err)
	}
	if _, err := svc.StartLogin(t.Context(), "opencode-v2", "env_FAKE_API_KEY", "test-secret"); err == nil {
		t.Fatal("accepted unreviewed environment variable")
	}
	if _, err := svc.StartLogin(t.Context(), "opencode-v2", "env_GROQ_API_KEY", "line\nbreak"); err == nil {
		t.Fatal("accepted multiline credential")
	}
}

func TestEnvironmentLoginReportsDevicePublicationFailure(t *testing.T) {
	previous := publishProviderKey
	publishProviderKey = func(context.Context, string, string, string) error { return errors.New("device unavailable") }
	t.Cleanup(func() { publishProviderKey = previous })
	dir := t.TempDir()
	svc := NewWithAgentResolver(foundExecutable("opencode"), nil, nil, dir)
	if _, err := svc.StartLoginWithOptions(t.Context(), "opencode-v2", "env_GROQ_API_KEY", "test-secret", LoginOptions{Device: new(true)}); err == nil {
		t.Fatal("reported success without publishing to the device environment")
	}
	keys, err := providerkeys.Load(dir)
	if err != nil || len(keys) != 0 {
		t.Fatalf("AO stored a key after device publication failed: %v, %v", keys, err)
	}
}
