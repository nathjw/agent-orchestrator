package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGeneralAgentValidationAndProjectInheritance(t *testing.T) {
	valid := AgentPreset{Name: "Deepseek", Harness: HarnessOpenCodeV2, AgentConfig: AgentConfig{Model: "local/deepseek", Effort: "max", Permissions: PermissionModeAuto}}
	for _, tc := range []struct {
		name string
		edit func(*AgentPreset)
	}{
		{"blank name", func(p *AgentPreset) { p.Name = "" }},
		{"padded name", func(p *AgentPreset) { p.Name = " Deepseek" }},
		{"control name", func(p *AgentPreset) { p.Name = "Deep\nseek" }},
		{"long name", func(p *AgentPreset) { p.Name = strings.Repeat("a", 101) }},
		{"unknown harness", func(p *AgentPreset) { p.Harness = "unknown" }},
		{"missing model", func(p *AgentPreset) { p.AgentConfig.Model = "" }},
		{"missing approvals", func(p *AgentPreset) { p.AgentConfig.Permissions = "" }},
		{"bad approvals", func(p *AgentPreset) { p.AgentConfig.Permissions = "maybe" }},
		{"bad effort", func(p *AgentPreset) { p.AgentConfig.Effort = "max\n" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := valid
			tc.edit(&bad)
			if err := ValidateAgentPresets([]AgentPreset{bad}); err == nil {
				t.Fatal("invalid preset accepted")
			}
		})
	}
	if err := ValidateAgentPresets([]AgentPreset{valid}); err != nil {
		t.Fatal(err)
	}
	duplicate := valid
	duplicate.Name = "deepseek"
	if err := ValidateAgentPresets([]AgentPreset{valid, duplicate}); err == nil {
		t.Fatal("case-insensitive duplicate accepted")
	}
	for _, body := range []string{`{}`, `{"generalAgents":[]}`} {
		var config ProjectConfig
		if err := json.Unmarshal([]byte(body), &config); err != nil {
			t.Fatal(err)
		}
		if err := config.Validate(); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(config)
		if err != nil || strings.Contains(string(encoded), "generalAgents") != strings.Contains(body, "generalAgents") {
			t.Fatalf("inheritance lost: %s -> %s (%v)", body, encoded, err)
		}
	}
}
