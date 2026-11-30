package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkQueueWorkflowInstructionsLimitReports(t *testing.T) {
	for _, autoMerge := range []bool{false, true} {
		prompt := WorkQueueWorkflowInstructions(WorkQueueItem{
			ID: "wq-test", ProjectID: "project",
			Settings: WorkQueueSettings{AutoMerge: autoMerge},
		})
		for _, want := range []string{
			"Do not send free-form or checkpoint progress reports",
			"ao report <text> or ao report --checkpoint",
			"milestones, PR/CI progress, review waits and retries",
			"do not replace reports with progress messages to the Orchestrator",
			"Register artifacts as soon as they exist",
			"attach them to the next genuine blocker or final completion report",
			"ao report --needs-input for decisions or missing input",
			"ao report --stuck for genuine blockers",
			"ao report --done only when the saved workflow is complete",
			"saved joins still report their synthesis automatically",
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
