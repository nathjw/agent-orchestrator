package agentauth

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/providerkeys"
)

// The startup republication must not publish a key removed after startup
// recorded it.
func TestStartupRepublicationSkipsKeysRemovedMeanwhile(t *testing.T) {
	previousSupported := deviceSupported
	deviceSupported = true
	t.Cleanup(func() { deviceSupported = previousSupported })
	var published []string
	previous := publishProviderKey
	publishProviderKey = func(_ context.Context, name, _, _ string) error {
		published = append(published, name)
		return nil
	}
	previousUnpublish := unpublishProviderKey
	unpublishProviderKey = func(context.Context, string, string) error { return nil }
	t.Cleanup(func() { publishProviderKey, unpublishProviderKey = previous, previousUnpublish })
	t.Setenv("OPENAI_API_KEY", "")
	t.Cleanup(func() { _ = providerkeys.RestoreInherited("OPENAI_API_KEY") })
	dir := t.TempDir()
	if err := providerkeys.Save(t.Context(), dir, "OPENAI_API_KEY", "shared-secret"); err != nil {
		t.Fatal(err)
	}
	if err := providerkeys.SetDevice(t.Context(), dir, "OPENAI_API_KEY", true); err != nil {
		t.Fatal(err)
	}
	svc := &Service{dataDir: dir}
	if _, err := svc.removeProviderKey(t.Context(), "OPENAI_API_KEY"); err != nil {
		t.Fatal(err)
	}
	published = nil
	svc.republishProviderKeys(map[string]string{"OPENAI_API_KEY": "shared-secret"})
	if len(published) != 0 {
		t.Fatalf("republished removed keys: %v", published)
	}
}

// A Qwen save whose key step fails must leave Qwen's earlier settings.json.
func TestQwenSettingsRollBackWhenTheKeySaveFails(t *testing.T) {
	stubDeviceEnvironment(t)
	publishProviderKey = func(context.Context, string, string, string) error { return providerkeys.ErrUserValue }
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Cleanup(func() { _ = providerkeys.RestoreInherited("OPENROUTER_API_KEY") })
	home := filepath.Join(t.TempDir(), "qwen")
	t.Setenv("QWEN_HOME", home)
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(home, "settings.json")
	before := []byte("{\n  // mine\n  \"model\": {\"name\": \"qwen-old\"}\n}\n")
	if err := os.WriteFile(settings, before, 0o600); err != nil {
		t.Fatal(err)
	}
	svc := NewWithAgentResolver(foundExecutable("qwen"), nil, nil, t.TempDir())
	if _, err := svc.StartLoginWithOptions(t.Context(), "qwen", "env_OPENROUTER_API_KEY", "sk-or-new", LoginOptions{Model: "or-new", Device: new(true)}); err == nil {
		t.Fatal("reported success although sharing the key failed")
	}
	if got, _ := os.ReadFile(settings); string(got) != string(before) {
		t.Fatalf("settings.json = %q, want the earlier settings", got)
	}
}
