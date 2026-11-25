package domain

import (
	"strings"
	"testing"
)

func TestWorkQueueSettingsValidation(t *testing.T) {
	valid := WorkQueueSettings{Lead: RoleOverride{Harness: HarnessOpenCodeV2, AgentConfig: AgentConfig{Model: "local/model", Effort: "max", Permissions: PermissionModeBypassPermissions}}, Mode: SessionModeChat, TaskAgents: []AgentPreset{}}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		change func(*WorkQueueSettings)
	}{
		{"lead harness", func(s *WorkQueueSettings) { s.Lead.Harness = "missing" }},
		{"lead model", func(s *WorkQueueSettings) { s.Lead.AgentConfig.Model = "" }},
		{"approval", func(s *WorkQueueSettings) { s.Lead.AgentConfig.Permissions = "unsafe" }},
		{"interface", func(s *WorkQueueSettings) { s.Mode = "missing" }},
		{"reviewer", func(s *WorkQueueSettings) { s.AutoReview = true; s.Reviewer.Harness = "missing" }},
		{"duplicate presets", func(s *WorkQueueSettings) {
			s.TaskAgents = []AgentPreset{{Name: "Review", Harness: HarnessCodex, AgentConfig: AgentConfig{Model: "fixture", Permissions: PermissionModeAuto}}, {Name: "review", Harness: HarnessCodex, AgentConfig: AgentConfig{Model: "fixture", Permissions: PermissionModeAuto}}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := valid
			tc.change(&s)
			if err := s.Validate(); err == nil {
				t.Fatal("invalid settings accepted")
			}
		})
	}
	for _, prompt := range []string{"", "  ", "invalid\x00prompt", strings.Repeat("x", 102401)} {
		if ValidateWorkQueuePrompt(prompt) == nil {
			t.Fatal("invalid prompt accepted")
		}
	}
	for _, name := range []string{"", " space ", "line\nbreak", strings.Repeat("x", 61)} {
		if ValidateWorkQueueLaneName(name) == nil {
			t.Fatal("invalid lane name accepted")
		}
	}
}
