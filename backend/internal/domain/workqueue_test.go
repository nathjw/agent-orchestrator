package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkQueueWorkflowInstructionsLimitReports(t *testing.T) {
	for _, autoMerge := range []bool{false, true} {
		prompt := WorkQueueWorkflowInstructions(WorkQueueItem{
			ID: "wq-" + strings.Repeat("i", 64), ProjectID: ProjectID(strings.Repeat("p", 8192)),
			Settings: WorkQueueSettings{AutoMerge: autoMerge},
		})
		if prompt != WorkQueueWorkflowInstructions(WorkQueueItem{Settings: WorkQueueSettings{AutoMerge: autoMerge}}) {
			t.Errorf("autoMerge=%v: identifiers changed the rendered instructions", autoMerge)
		}
		if size := len(prompt + "\n\nFollow-up:\n" + strings.Repeat("x", 2048)); size > 4096 {
			t.Errorf("autoMerge=%v: corrective payload is %d bytes, exceeds 4096", autoMerge, size)
		}
		for _, want := range []string{
			"Keep progress, blockers and completion here",
			"Send Orchestrator reports only when explicitly requested",
			"do not send unsolicited updates",
			"Register requested artifacts and return their links here",
		} {
			if !strings.Contains(prompt, want) {
				t.Errorf("autoMerge=%v: missing %q", autoMerge, want)
			}
		}
	}
}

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

// Old clients' immutable create hashes must remain valid after upgrading.
func TestWorkQueueAutoMergeFalseRetainsLegacyJSON(t *testing.T) {
	legacy := `{"lead":{"agent":"codex","agentConfig":{"model":"fixture","permissions":"auto"}},"taskAgents":[],"reviewer":{"harness":"","agentConfig":{}},"autoReview":false,"mode":"chat"}`
	var settings WorkQueueSettings
	if err := json.Unmarshal([]byte(legacy), &settings); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(settings)
	if err != nil || string(encoded) != legacy {
		t.Fatalf("legacy settings changed: %s %v", encoded, err)
	}
	settings.AutoMerge = true
	encoded, err = json.Marshal(settings)
	if err != nil || !strings.Contains(string(encoded), `"autoMerge":true`) {
		t.Fatal(string(encoded), err)
	}
}

func TestWorkQueueTitleValidation(t *testing.T) {
	for _, title := range []string{"", "Cancel safely", strings.Repeat("界", 120)} {
		if err := ValidateWorkQueueTitle(title); err != nil {
			t.Errorf("valid title %q: %v", title, err)
		}
	}
	for _, title := range []string{"line\nbreak", "tab\ttitle", "null\x00title", strings.Repeat("界", 121)} {
		if ValidateWorkQueueTitle(title) == nil {
			t.Errorf("invalid title accepted: %q", title)
		}
	}
}
