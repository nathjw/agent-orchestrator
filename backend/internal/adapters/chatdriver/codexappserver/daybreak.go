package codexappserver

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

var _ ports.ChatConfigOptionController = (*conversation)(nil)

// Daybreak is a thread preference, not a model or an approval policy. Codex
// persists it; the app-server client must still select a program on every turn.
type daybreakThread struct {
	ID        string          `json:"id"`
	Model     string          `json:"model"`
	Enabled   json.RawMessage `json:"daybreakEnabled"`
	Ephemeral bool            `json:"ephemeral"`
}

type daybreakState struct {
	enabled, supported bool
	model              string
}

func (c *conversation) readDaybreak(ctx context.Context) (daybreakState, error) {
	if c.ephemeral {
		return daybreakState{}, nil
	}
	var response struct {
		Thread daybreakThread `json:"thread"`
	}
	if err := c.conn.request(ctx, "thread/read", map[string]any{"threadId": c.threadID, "includeTurns": false}, &response); err != nil {
		return daybreakState{}, fmt.Errorf("read Codex Daybreak setting: %w", err)
	}
	if response.Thread.ID != c.threadID {
		return daybreakState{}, fmt.Errorf("read Codex Daybreak setting: returned a different thread")
	}
	if response.Thread.Ephemeral || len(response.Thread.Enabled) == 0 {
		return daybreakState{}, nil
	}
	var choice *bool
	if err := json.Unmarshal(response.Thread.Enabled, &choice); err != nil {
		return daybreakState{}, fmt.Errorf("read Codex Daybreak setting: %w", err)
	}
	if choice != nil {
		return daybreakState{enabled: *choice, supported: true, model: response.Thread.Model}, nil
	}
	var config struct {
		Config struct {
			Daybreak bool `json:"daybreak"`
		} `json:"config"`
	}
	if err := c.conn.request(ctx, "config/read", map[string]any{}, &config); err != nil {
		return daybreakState{}, fmt.Errorf("read Codex Daybreak default: %w", err)
	}
	return daybreakState{enabled: config.Config.Daybreak, supported: true, model: response.Thread.Model}, nil
}

func daybreakOption(enabled bool) []ports.ChatConfigOption {
	return []ports.ChatConfigOption{{ID: "daybreak", Name: "Daybreak", Description: "Use the model's available Daybreak access program for new turns", Category: "daybreak", Type: ports.ChatConfigOptionBoolean, Current: ports.ChatConfigOptionValue{Boolean: &enabled}}}
}

func (c *conversation) ListConfigOptions(ctx context.Context) ([]ports.ChatConfigOption, error) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	state, err := c.readDaybreak(ctx)
	if err != nil || !state.supported {
		return nil, err
	}
	return daybreakOption(state.enabled), nil
}

func (c *conversation) SetConfigOption(ctx context.Context, id string, value ports.ChatConfigOptionValue) ([]ports.ChatConfigOption, error) {
	if id != "daybreak" || value.Boolean == nil || value.Select != "" {
		return nil, fmt.Errorf("%w: Daybreak requires a boolean", ports.ErrChatConfigOptionInvalid)
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	state, err := c.readDaybreak(ctx)
	if err != nil {
		return nil, err
	}
	if !state.supported {
		return nil, fmt.Errorf("%w: this Codex thread does not support Daybreak settings", ports.ErrChatConfigOptionInvalid)
	}
	if *value.Boolean {
		programs, err := c.daybreakPrograms(ctx)
		if err != nil {
			return nil, err
		}
		available := false
		for _, choices := range programs {
			available = available || daybreakProgram(choices) != ""
		}
		if !available {
			return nil, fmt.Errorf("%w: Codex has not advertised Daybreak access for this account and its models", ports.ErrChatConfigOptionInvalid)
		}
	}
	var response struct {
		Thread daybreakThread `json:"thread"`
	}
	if err := c.conn.request(ctx, "thread/metadata/update", map[string]any{"threadId": c.threadID, "daybreakEnabled": *value.Boolean}, &response); err != nil {
		return nil, fmt.Errorf("save Codex Daybreak setting: %w", err)
	}
	var saved *bool
	if response.Thread.ID != c.threadID || json.Unmarshal(response.Thread.Enabled, &saved) != nil || saved == nil || *saved != *value.Boolean {
		return nil, fmt.Errorf("requested Daybreak setting was not confirmed by Codex")
	}
	return daybreakOption(*saved), nil
}

func daybreakProgram(programs []string) string {
	for _, program := range []string{"daybreakBlue", "daybreakRed"} {
		if slices.Contains(programs, program) {
			return program
		}
	}
	return ""
}

// Query this connection's catalog each time; account changes and model choices
// must not reuse another account's entitlement or guess from a model's name.
func (c *conversation) daybreakPrograms(ctx context.Context) (map[string][]string, error) {
	programs := make(map[string][]string)
	cursor := ""
	seen := make(map[string]bool)
	for {
		var response struct {
			Data []struct {
				ID     string `json:"id"`
				Model  string `json:"model"`
				Hidden bool   `json:"hidden"`
				Access struct {
					Cyber []string `json:"cyber"`
				} `json:"availableAccessPrograms"`
			} `json:"data"`
			NextCursor string `json:"nextCursor"`
		}
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		if err := c.conn.request(ctx, "model/list", params, &response); err != nil {
			return nil, fmt.Errorf("read Codex Daybreak access: %w", err)
		}
		for _, model := range response.Data {
			if model.Hidden {
				continue
			}
			if model.ID != "" {
				programs[model.ID] = model.Access.Cyber
			}
			if model.Model != "" {
				programs[model.Model] = model.Access.Cyber
			}
		}
		cursor = response.NextCursor
		if cursor == "" {
			return programs, nil
		}
		if seen[cursor] {
			return nil, fmt.Errorf("model catalog from Codex repeated a page cursor")
		}
		seen[cursor] = true
	}
}

// Called with sendMu held. Omission is not an off switch: always send standard
// when Daybreak is off on a thread that supports the setting.
func (c *conversation) applyDaybreak(ctx context.Context, params map[string]any, model string) error {
	state, err := c.readDaybreak(ctx)
	if err != nil {
		return err
	}
	if !state.supported {
		return nil
	}
	if !state.enabled {
		params["cyberAccessProgram"] = "standard"
		return nil
	}
	programs, err := c.daybreakPrograms(ctx)
	if err != nil {
		return err
	}
	model = cmp.Or(model, state.model, c.threadModel)
	program := daybreakProgram(programs[model])
	if program == "" {
		return fmt.Errorf("requested Daybreak access is not available for model %q; turn Daybreak off or select a supported model", model)
	}
	params["cyberAccessProgram"] = program
	return nil
}
