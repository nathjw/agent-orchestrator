package acp

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// DiscoverModelsForHarness reads each model's own options in one temporary ACP
// session. Selecting a model sends no prompt and performs no inference.
func DiscoverModelsForHarness(ctx context.Context, launch Launch, workingDir string, harness domain.AgentHarness, log *slog.Logger) ([]ports.ChatModel, error) {
	driver := New(Config{Harness: harness, Launch: func(context.Context, LaunchConfig) (Launch, error) { return launch, nil }}, log)
	return driver.discoverModels(ctx, workingDir)
}

func (d *Driver) discoverModels(ctx context.Context, workingDir string) ([]ports.ChatModel, error) {
	conv, options, err := d.openConfigDiscovery(ctx, workingDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conv.Close() }()
	var modelOption *ports.ChatConfigOption
	for i := range options {
		if options[i].Type == ports.ChatConfigOptionSelect && (options[i].Category == "model" || options[i].ID == "model") {
			modelOption = &options[i]
			break
		}
	}
	if modelOption == nil || len(modelOption.Choices) == 0 {
		return nil, fmt.Errorf("ACP model discovery returned no model choices")
	}
	if len(modelOption.Choices) > 2048 {
		return nil, fmt.Errorf("ACP model catalog exceeds 2048 choices")
	}
	models := make([]ports.ChatModel, 0, len(modelOption.Choices))
	for _, choice := range modelOption.Choices {
		if strings.TrimSpace(choice.Value) == "" {
			continue
		}
		if choice.Value != conv.configOptionCurrent(modelOption.ID) {
			options, err = conv.SetConfigOption(ctx, modelOption.ID, ports.ChatConfigOptionValue{Select: choice.Value})
			if err != nil {
				return nil, fmt.Errorf("discover options for model %q: %w", choice.Value, err)
			}
		}
		model := ports.ChatModel{ID: choice.Value, DisplayName: choice.Name, Default: choice.Value == modelOption.Current.Select}
		for _, option := range options {
			if option.Type != ports.ChatConfigOptionSelect || (option.Category != "thought_level" && option.ID != "effort" && option.ID != "reasoning_effort") {
				continue
			}
			for _, effort := range option.Choices {
				if effort.Value != "" && effort.Value != "default" {
					model.Efforts = append(model.Efforts, effort.Value)
				}
			}
			if option.Current.Select != "default" {
				model.DefaultEffort = option.Current.Select
			}
			break
		}
		models = append(models, model)
	}
	return models, nil
}
