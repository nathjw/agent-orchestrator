package acp

import (
	"errors"
	"testing"

	acpsdk "github.com/coder/acp-go-sdk"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func selectOption(id, name, current string, values ...string) acpsdk.SessionConfigOption {
	if len(values) == 0 {
		values = []string{current}
	}
	ungrouped := make(acpsdk.SessionConfigSelectOptionsUngrouped, 0, len(values))
	for _, value := range values {
		ungrouped = append(ungrouped, acpsdk.SessionConfigSelectOption{
			Value: acpsdk.SessionConfigValueId(value),
			Name:  value,
		})
	}
	return acpsdk.SessionConfigOption{
		Select: &acpsdk.SessionConfigOptionSelect{
			Id:           acpsdk.SessionConfigId(id),
			Name:         name,
			CurrentValue: acpsdk.SessionConfigValueId(current),
			Options:      acpsdk.SessionConfigSelectOptions{Ungrouped: &ungrouped},
		},
	}
}

func boolOption(id, name string, current bool) acpsdk.SessionConfigOption {
	return acpsdk.SessionConfigOption{
		Boolean: &acpsdk.SessionConfigOptionBoolean{
			Id:           acpsdk.SessionConfigId(id),
			Name:         name,
			CurrentValue: current,
		},
	}
}

// The session/update notification documents itself as a complete replacement
// "including removing an option", so an empty catalog from that channel is a
// real statement about the session and must apply verbatim. Swallowing it would
// leave a picker offering options the agent has withdrawn.
func TestReplaceConfigOptionsAppliesEmptyCatalogVerbatim(t *testing.T) {
	c := &conversation{capabilities: make(ports.ChatCapabilities)}
	c.replaceConfigOptions([]acpsdk.SessionConfigOption{selectOption("model", "Model", "sonnet")})
	if got := len(c.configOptions); got != 1 {
		t.Fatalf("seed catalog: got %d options, want 1", got)
	}

	c.replaceConfigOptions(nil)

	if got := len(c.configOptions); got != 0 {
		t.Fatalf("authoritative empty replacement was ignored: got %d options, want 0", got)
	}
}

// A non-empty replacement is authoritative too: switching models can add,
// change, or remove the other controls, so the new catalog replaces the old one
// wholesale rather than merging into it.
func TestReplaceConfigOptionsReplacesWholesale(t *testing.T) {
	c := &conversation{capabilities: make(ports.ChatCapabilities)}
	c.replaceConfigOptions([]acpsdk.SessionConfigOption{
		selectOption("model", "Model", "sonnet"),
		selectOption("effort", "Effort", "high"),
	})

	c.replaceConfigOptions([]acpsdk.SessionConfigOption{selectOption("model", "Model", "opus")})

	if got := len(c.configOptions); got != 1 {
		t.Fatalf("got %d options, want 1 — a non-empty update is a full replacement", got)
	}
	if got := c.configOptions[0].Current.Select; got != "opus" {
		t.Fatalf("current value not updated: got %q, want %q", got, "opus")
	}
	if !c.capabilities[ports.ChatCapabilityConfigOptions] {
		t.Fatal("config-options capability should be set by a non-empty catalog")
	}
}

// The bug this guards: an agent accepts session/set_config_option but answers
// without the rebuilt catalog. Wiping made the picker vanish; returning the
// pre-change catalog would show the old value for a change the agent already
// applied. Neither is acceptable — record the accepted value and keep the rest.
func TestApplyAcceptedConfigOptionRecordsSelectWithoutLosingCatalog(t *testing.T) {
	c := &conversation{capabilities: make(ports.ChatCapabilities)}
	c.replaceConfigOptions([]acpsdk.SessionConfigOption{
		selectOption("model", "Model", "sonnet", "sonnet", "opus"),
		selectOption("effort", "Effort", "high", "high", "low"),
	})

	c.applyAcceptedConfigOption("model", ports.ChatConfigOptionValue{Select: "opus"})

	if got := len(c.configOptions); got != 2 {
		t.Fatalf("catalog lost entries: got %d options, want 2", got)
	}
	if got := c.configOptions[0].Current.Select; got != "opus" {
		t.Fatalf("accepted value not recorded: got %q, want %q", got, "opus")
	}
	if got := c.configOptions[1].Current.Select; got != "high" {
		t.Fatalf("unrelated option was disturbed: got %q, want %q", got, "high")
	}
	if got := len(c.configOptions[0].Choices); got != 2 {
		t.Fatalf("choices dropped: got %d, want 2", got)
	}
}

func TestApplyAcceptedConfigOptionRecordsBoolean(t *testing.T) {
	c := &conversation{capabilities: make(ports.ChatCapabilities)}
	c.replaceConfigOptions([]acpsdk.SessionConfigOption{boolOption("fast", "Fast mode", false)})

	c.applyAcceptedConfigOption("fast", ports.ChatConfigOptionValue{Boolean: boolPtr(true)})

	current := c.configOptions[0].Current.Boolean
	if current == nil || !*current {
		t.Fatalf("accepted boolean not recorded: got %v, want true", current)
	}
}

// An id with no matching entry must leave the catalog untouched rather than
// inventing a row for an option the session never advertised.
func TestApplyAcceptedConfigOptionIgnoresUnknownID(t *testing.T) {
	c := &conversation{capabilities: make(ports.ChatCapabilities)}
	c.replaceConfigOptions([]acpsdk.SessionConfigOption{selectOption("model", "Model", "sonnet")})

	c.applyAcceptedConfigOption("nope", ports.ChatConfigOptionValue{Select: "whatever"})

	if got := len(c.configOptions); got != 1 {
		t.Fatalf("got %d options, want 1", got)
	}
	if got := c.configOptions[0].Current.Select; got != "sonnet" {
		t.Fatalf("catalog mutated by unknown id: got %q, want %q", got, "sonnet")
	}
}

func boolPtr(v bool) *bool { return &v }

// pi-acp sends its thinking levels as a config option and again as legacy
// session modes; the modes are not offered a second time as a "mode" option.
func TestNormalizeSessionOptionsSkipsModesThatRepeatAnOption(t *testing.T) {
	thinking := selectOption("thought_level", "Thinking", "low", "minimal", "low", "high")
	modes := &acpsdk.SessionModeState{CurrentModeId: "low", AvailableModes: []acpsdk.SessionMode{
		{Id: "minimal", Name: "Thinking: minimal"}, {Id: "low", Name: "Thinking: low"}, {Id: "high", Name: "Thinking: high"},
	}}
	for _, option := range normalizeSessionOptions([]acpsdk.SessionConfigOption{thinking}, nil, modes) {
		if option.ID == "mode" {
			t.Fatalf("mode option %+v repeats the thinking levels", option)
		}
	}
	// Modes of their own are still offered.
	modes.AvailableModes = []acpsdk.SessionMode{{Id: "ask", Name: "Ask"}, {Id: "code", Name: "Code"}}
	if got := normalizeSessionOptions([]acpsdk.SessionConfigOption{thinking}, nil, modes); len(got) != 2 {
		t.Fatalf("options = %+v, want the thinking option and the mode", got)
	}
}

func TestAndroidPendingEffort(t *testing.T) {
	c := &conversation{sessionID: "test", capabilities: make(ports.ChatCapabilities)}
	catalog := []acpsdk.SessionConfigOption{
		selectOption("model", "Model", "atlas", "atlas", "river"),
		selectOption("reasoning_effort", "Effort", "high", "high", "low"),
		boolOption("fast", "Fast", true),
	}
	c.replaceConfigOptions(catalog)
	c.applyAcceptedConfigOption("model", ports.ChatConfigOptionValue{Select: "river"})
	options, err := c.ListConfigOptions(t.Context())
	if err != nil || len(options) != 2 || options[0].Current.Select != "river" || options[1].ID != "fast" {
		t.Fatalf("unconfirmed selectors: %+v, %v", options, err)
	}
	if _, err := c.SetConfigOption(t.Context(), "reasoning_effort", ports.ChatConfigOptionValue{Select: "low"}); !errors.Is(err, ports.ErrChatConfigOptionInvalid) {
		t.Fatalf("unconfirmed effort sent: %v", err)
	}
	catalog[0].Select.CurrentValue = "river"
	c.replaceConfigOptions(catalog)
	options, err = c.ListConfigOptions(t.Context())
	if err != nil || len(options) != 3 || options[1].Current.Select != "high" || options[1].EffortModel != "river" {
		t.Fatalf("authoritative selectors: %+v, %v", options, err)
	}
}

func TestAndroidEarlyEffort(t *testing.T) {
	c := &conversation{sessionID: "test", capabilities: make(ports.ChatCapabilities)}
	catalog := []acpsdk.SessionConfigOption{
		selectOption("model", "Model", "atlas", "atlas", "river"),
		selectOption("effort", "Effort", "high", "high", "low"),
	}
	c.replaceConfigOptions(catalog)
	catalog[0].Select.CurrentValue = "river"
	// The notification arrives before the empty setter acknowledgement.
	c.replaceConfigOptions(catalog)
	c.applyAcceptedConfigOption("model", ports.ChatConfigOptionValue{Select: "river"})
	for range 2 {
		options, err := c.ListConfigOptions(t.Context())
		if err != nil || len(options) != 2 || options[1].EffortModel != "river" || options[1].Current.Select != "high" {
			t.Fatalf("confirmed efforts hidden: %+v, %v", options, err)
		}
		c.replaceConfigOptions(catalog)
	}
}

func TestAndroidModelOptionDispatch(t *testing.T) {
	const pinned = "claude-opus-5-5"
	selector := ports.ChatConfigOption{
		ID: "model", Type: ports.ChatConfigOptionSelect, Current: ports.ChatConfigOptionValue{Select: "opus"},
		Choices: []ports.ChatConfigOptionChoice{{Value: "opus", Name: " Opus 5.5 "}},
	}
	c := &conversation{
		sessionID: "test", configOptions: []ports.ChatConfigOption{selector},
		optionsFor: func(settings ports.ChatTurnSettings) []SessionOption {
			return []SessionOption{{ID: "model", Value: settings.Model, Name: "Opus 5.5"}}
		},
	}
	var resolver ports.ChatModelOptionResolver = c
	if got := resolver.ResolveModelOption(pinned, selector); got != selector.Current.Select {
		t.Fatalf("picker resolved %q", got)
	}
	// Dispatch must recognize the already-selected alias without a setter.
	if err := c.applyTurnSettings(t.Context(), ports.ChatTurnSettings{Model: pinned}); err != nil {
		t.Fatal(err)
	}
	c.legacyModel = true
	if got := resolver.ResolveModelOption(pinned, selector); got != pinned {
		t.Fatalf("legacy selector incorrectly resolved %q", got)
	}
}
