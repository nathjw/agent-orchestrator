package workqueue

import (
	"reflect"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestProjectDefaultsArePersistedAndCopiedOnlyIntoNewItems(t *testing.T) {
	s, store, _ := fixture(t)
	initial := view(t, s)
	legacy := add(t, s, "legacy", initial.Lanes[0].ID)
	defaults := settingsFixture()
	defaults.TaskType = domain.TaskImplementation
	defaults.UseMemories = true
	defaults.AutoReview = true
	defaults.AutoMerge = true
	defaults.Reviewer = domain.ReviewerConfig{Harness: domain.ReviewerCodex, AgentConfig: domain.AgentConfig{Model: "review-model"}}
	defaults.TaskAgents = []domain.AgentPreset{{Name: "Cross check", Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "preset-model", Permissions: domain.PermissionModeAuto}}}
	defaults.Mode = domain.SessionModeTUI
	if ok, err := store.UpdateProjectSettings(t.Context(), "p", "Project", domain.ProjectConfig{WorkQueueDefaults: &defaults}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := view(t, s).Defaults; !reflect.DeepEqual(got, defaults) {
		t.Fatalf("defaults not returned: %#v", got)
	}
	first := add(t, s, "first-copy", initial.Lanes[0].ID)
	defaults.WorkflowRef = domain.ImplementationWorkflow
	defaults.WorkflowSnapshot = first.Settings.WorkflowSnapshot
	if defaults.WorkflowSnapshot == "" || !reflect.DeepEqual(first.Settings, defaults) {
		t.Fatalf("defaults not copied: %#v", first.Settings)
	}
	// Explicit false choices and an empty preset list override every inherited value.
	defaults.WorkflowRef, defaults.WorkflowSnapshot = "", ""
	defaults.TaskType = domain.TaskPlanning
	defaults.UseMemories = false
	defaults.AutoReview = false
	defaults.AutoMerge = false
	defaults.TaskAgents = []domain.AgentPreset{}
	defaults.Lead.AgentConfig.Model = "changed"
	if ok, err := store.UpdateProjectSettings(t.Context(), "p", "Project", domain.ProjectConfig{WorkQueueDefaults: &defaults}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	next := add(t, s, "next-copy", initial.Lanes[0].ID)
	if !reflect.DeepEqual(next.Settings, defaults) {
		t.Fatalf("new settings not copied: %#v", next.Settings)
	}
	if got := read(t, s, first.ID); !reflect.DeepEqual(got.Settings, first.Settings) {
		t.Fatal("project edit changed an existing item")
	}
	if got := read(t, s, legacy.ID); !reflect.DeepEqual(got.Settings, legacy.Settings) {
		t.Fatal("defaults changed a legacy item")
	}
	replay, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "first-copy", LaneID: first.LaneID, Prompt: "Implement first-copy"})
	if err != nil || !reflect.DeepEqual(replay.Settings, first.Settings) {
		t.Fatal("retry used changed defaults", err)
	}
	explicit := settingsFixture()
	explicit.TaskType = domain.TaskImplementation
	custom, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "custom", LaneID: first.LaneID, Prompt: "Custom item", Settings: &explicit})
	explicit.WorkflowRef, explicit.WorkflowSnapshot = domain.ImplementationWorkflow, custom.Settings.WorkflowSnapshot
	if err != nil || explicit.WorkflowSnapshot == "" || !reflect.DeepEqual(custom.Settings, explicit) {
		t.Fatal("explicit item settings overridden", err)
	}
}
