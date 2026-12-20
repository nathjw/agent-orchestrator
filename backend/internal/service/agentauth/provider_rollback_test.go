package agentauth

import (
	"context"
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
