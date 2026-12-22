package acp

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	acpsdk "github.com/coder/acp-go-sdk"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestDiscoverModelsKeepsPerModelProviderEffortsWithoutPrompt(t *testing.T) {
	for _, tc := range []struct {
		harness domain.AgentHarness
		effort  string
	}{
		{domain.HarnessOpenCodeV2, "effort"},
		{domain.HarnessDeepSeek, "reasoning_effort"},
	} {
		t.Run(string(tc.harness), func(t *testing.T) {
			model := selectConfigOption("model", "Model", "model", "local/a", "local/a", "local/b", "local/c")
			agent := &fakeAgent{
				newConfig: []acpsdk.SessionConfigOption{model, selectConfigOption(tc.effort, "Effort", "thought_level", "deep", "tiny", "deep", "default")},
				modelConfigs: map[string][]acpsdk.SessionConfigOption{
					"local/b": {model, selectConfigOption(tc.effort, "Effort", "thought_level", "80", "25", "80", "default")},
					"local/c": {model},
				},
			}
			driver := New(Config{Harness: tc.harness, Launch: func(context.Context, LaunchConfig) (Launch, error) { return Launch{Command: "opencode-v2"}, nil }}, slog.New(slog.DiscardHandler))
			driver.useTestProcess(fakeSpawn(agent))
			models, err := driver.discoverModels(context.Background(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if len(models) != 3 || !models[0].Default || models[0].DefaultEffort != "deep" || !reflect.DeepEqual(models[0].Efforts, []string{"tiny", "deep"}) || !reflect.DeepEqual(models[1].Efforts, []string{"25", "80"}) || models[1].DefaultEffort != "80" || len(models[2].Efforts) != 0 {
				t.Fatalf("model-specific catalog = %#v", models)
			}
			if agent.promptParams.Prompt != nil {
				t.Fatal("model discovery sent an inference prompt")
			}
		})
	}
}

func TestDiscoverModelsDoesNotInventEffortsWhenSelectionFails(t *testing.T) {
	agent := &fakeAgent{newConfig: []acpsdk.SessionConfigOption{selectConfigOption("model", "Model", "model", "a", "a", "b")}, configErr: errors.New("catalog unavailable")}
	driver := New(Config{Launch: func(context.Context, LaunchConfig) (Launch, error) { return Launch{Command: "opencode-v2"}, nil }}, slog.New(slog.DiscardHandler))
	driver.useTestProcess(fakeSpawn(agent))
	models, err := driver.discoverModels(context.Background(), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "discover options for model") || models != nil {
		t.Fatalf("models=%#v error=%v", models, err)
	}
}
