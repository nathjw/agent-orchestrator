package modelcatalog

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestProviderSnapshotIncludesUnconfiguredAndEmptyProviders(t *testing.T) {
	catalog := parseProviderSnapshot([]byte(`{
  "configured":{"models":{"native/model":{"id":"native/model","name":"Model","limit":{"context":200000}}}},
  "unconfigured":{"models":[{"id":"same","input":["text","image"]}]},
  "local":{"models":{}},
  "custom":{"apiKey":"never-export","models":[{"id":"same"}]}
 }`))
	if !reflect.DeepEqual(catalog.Providers, []string{"configured", "custom", "local", "unconfigured"}) {
		t.Fatalf("providers = %v", catalog.Providers)
	}
	models := normalize(catalog.Models)
	if len(models) != 3 {
		t.Fatalf("models = %#v", models)
	}
	for _, m := range models {
		if m.Provider == "configured" && (m.ID != "configured/native/model" || m.ContextWindow != 200000) {
			t.Fatalf("native selector/metadata changed: %#v", m)
		}
	}
	if len(catalog.ConfiguredProviders) != 0 {
		t.Fatal("catalog presence must not imply credentials")
	}
}

func TestLocalProviderCatalogReadsEachHarnessOwnCache(t *testing.T) {
	for _, agentID := range []string{"opencode"} {
		t.Run(agentID, func(t *testing.T) {
			env := providerTestEnv(t)
			env["XDG_CACHE_HOME"] = t.TempDir()
			path := providerCachePath(agentID, env)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			before := providerCatalogFingerprint(agentID, env)
			raw := `{"unc":{"env":["TEST_PROVIDER_KEY"],"models":{"org/model":{"name":"Model"}}},"empty":{"models":{}}}`
			if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			env["TEST_PROVIDER_KEY"] = ""
			catalog := localProviderCatalog(context.Background(), agentID, "", "", env)
			if len(catalog.Models) != 1 || catalog.Models[0].ID != "unc/org/model" || len(catalog.Providers) != 2 {
				t.Fatalf("catalog = %#v", catalog)
			}
			if len(configuredProviders(context.Background(), agentID, env)) != 0 {
				t.Fatal("unconfigured provider marked configured")
			}
			env["TEST_PROVIDER_KEY"] = "present"
			if got := configuredProviders(context.Background(), agentID, env); !reflect.DeepEqual(got, []string{"unc"}) {
				t.Fatalf("configured = %v", got)
			}
			if before == providerCatalogFingerprint(agentID, env) {
				t.Fatal("cache change did not invalidate catalog")
			}
		})
	}
}

func TestProviderCatalogMissingOrInvalidCacheKeepsDiscoveryUsable(t *testing.T) {
	env := providerTestEnv(t)
	env["XDG_CACHE_HOME"] = t.TempDir()
	for _, agentID := range []string{"opencode", "opencode-v2"} {
		got := localProviderCatalog(context.Background(), agentID, "", "", env)
		if len(got.Models) != 0 || len(got.Providers) != 0 {
			t.Fatalf("%s: %#v", agentID, got)
		}
	}
	if got := parseProviderSnapshot([]byte(`not json`)); len(got.Models) != 0 || len(got.Providers) != 0 {
		t.Fatalf("invalid cache: %#v", got)
	}
}

func TestCatalogPlaceholderNeverMarksProviderConfigured(t *testing.T) {
	env := providerTestEnv(t)
	env["XDG_CACHE_HOME"] = t.TempDir()
	env["ANTHROPIC_API_KEY"] = modelDiscoveryPresenceValue
	if got := configuredProviders(context.Background(), "opencode", env); len(got) != 0 {
		t.Fatalf("placeholder configured: %v", got)
	}
}

func TestReportedJSONProvidersKeepsEmptyContainers(t *testing.T) {
	got := reportedJSONProviders([]byte(`{"providers":[{"id":"empty","models":[]},{"id":"reported","models":[{"id":"native-model"}]}]}`))
	if !reflect.DeepEqual(got, []string{"empty", "reported"}) {
		t.Fatalf("providers = %v", got)
	}
}

func TestSharedCatalogIncludesNativeCacheButCredentialScopeDoesNot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI is a shell script")
	}
	env := providerTestEnv(t)
	env["ANTHROPIC_API_KEY"] = "test-key"
	env["XDG_CACHE_HOME"] = t.TempDir()
	path := providerCachePath("opencode", env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"unc":{"models":{"org/model":{"name":"Model"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf 'anthropic/claude-sonnet\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	request := ports.AgentModelDiscoveryRequest{AgentID: "opencode", Binary: binary, WorkingDir: t.TempDir(), Env: env}
	task, err := (Discoverer{}).Discover(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(task.Models) != 2 {
		t.Fatalf("shared catalog = %#v, want native output and the cached provider", task.Models)
	}
	if !reflect.DeepEqual(task.ConfiguredProviders, []string{"anthropic"}) {
		t.Fatalf("shared catalog configured providers = %v", task.ConfiguredProviders)
	}
	// OpenCode lists what it can run; the cached provider is there to browse.
	if !reflect.DeepEqual(task.RunnableModels, []string{"anthropic/claude-sonnet"}) {
		t.Fatalf("shared catalog runnable models = %v, want only what OpenCode listed", task.RunnableModels)
	}
	sharedFingerprint := (Discoverer{}).CatalogFingerprint(context.Background(), request)
	request.CredentialType = "anthropic_api_key"
	scoped, err := (Discoverer{}).Discover(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(scoped.Models) != 1 || scoped.Models[0].ID != "anthropic/claude-sonnet" {
		t.Fatalf("credential catalog = %#v, want no local-cache expansion", scoped.Models)
	}
	if sharedFingerprint == (Discoverer{}).CatalogFingerprint(context.Background(), request) {
		t.Fatal("credential and shared catalogs have the same fingerprint")
	}
}
