package domain

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// AgentPreset is a named launch configuration, independent of project roles.
// It never starts a session or changes an existing session's settings.
type AgentPreset struct {
	// UseMemories defaults on for task agents when their memory folder is configured.
	UseMemories *bool        `json:"useMemories,omitempty"`
	Name        string       `json:"name"`
	Harness     AgentHarness `json:"harness"`
	AgentConfig AgentConfig  `json:"agentConfig"`
}

// ValidateAgentPresets bounds the catalog and rejects ambiguous lookup names.
func ValidateAgentPresets(presets []AgentPreset) error {
	if len(presets) > 100 {
		return fmt.Errorf("generalAgents: at most 100 presets are allowed")
	}
	seen := make([]string, 0, len(presets))
	for i, p := range presets {
		if p.Name == "" || strings.TrimSpace(p.Name) != p.Name || utf8.RuneCountInString(p.Name) > 100 || strings.ContainsFunc(p.Name, unicode.IsControl) {
			return fmt.Errorf("generalAgents[%d].name: use 1–100 characters without surrounding whitespace or control characters", i)
		}
		for _, name := range seen {
			if strings.EqualFold(name, p.Name) {
				return fmt.Errorf("generalAgents[%d].name: duplicate name %q", i, p.Name)
			}
		}
		seen = append(seen, p.Name)
		if !p.Harness.IsKnown() {
			return fmt.Errorf("generalAgents[%d].harness: unknown harness %q", i, p.Harness)
		}
		if p.AgentConfig.Model == "" && p.AgentConfig.Mode == "" {
			return fmt.Errorf("generalAgents[%d]: choose a model or harness mode", i)
		}
		if p.AgentConfig.Permissions == "" {
			return fmt.Errorf("generalAgents[%d]: choose an approval policy", i)
		}
		for label, value := range map[string]string{"model": p.AgentConfig.Model, "effort": p.AgentConfig.Effort} {
			limit := 256
			if label == "effort" {
				limit = 32
			}
			if len(value) > limit || strings.TrimSpace(value) != value || strings.ContainsFunc(value, unicode.IsControl) {
				return fmt.Errorf("generalAgents[%d].%s: invalid value", i, label)
			}
		}
		if err := p.AgentConfig.Validate(); err != nil {
			return fmt.Errorf("generalAgents[%d]: %w", i, err)
		}
	}
	return nil
}
