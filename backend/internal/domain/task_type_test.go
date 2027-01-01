package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestTaskTypeEligibility(t *testing.T) {
	for _, typ := range []TaskType{"", TaskImplementation, TaskPlanning, TaskPRReview} {
		t.Run(string(typ), func(t *testing.T) {
			if err := typ.Validate(); err != nil {
				t.Fatal(err)
			}
			e := typ.Eligibility()
			implementation := typ.WithDefault() == TaskImplementation
			if e.AutoMerge != implementation || e.ImplementationReview != implementation || e.AutoFixCI != implementation || e.AutoFixConflicts != implementation || e.AutoFixReviewComments != implementation || e.RequestedPRReview != (typ == TaskPRReview) {
				t.Fatalf("unexpected eligibility: %+v", e)
			}
			for _, switches := range [][4]bool{{true, false, false, false}, {false, true, false, false}, {false, false, true, false}, {false, false, false, true}} {
				err := typ.ValidateAutomation(switches[0], switches[1], switches[2], switches[3])
				if implementation && err != nil || !implementation && !errors.Is(err, ErrTaskTypeIneligible) {
					t.Fatalf("switches %v: %v", switches, err)
				}
			}
		})
	}
	for _, typ := range []TaskType{"plan", "review", "Implementation", " planning "} {
		if typ.Validate() == nil || typ.Eligibility().AutoMerge {
			t.Fatalf("invalid type accepted: %q", typ)
		}
	}
}

func TestTaskTypeRejectsForbiddenQueueAndProjectDefaults(t *testing.T) {
	previous := PRReviewWorkflowEnabled
	PRReviewWorkflowEnabled = true
	t.Cleanup(func() { PRReviewWorkflowEnabled = previous })
	for _, typ := range []TaskType{TaskPlanning, TaskPRReview} {
		settings := WorkQueueSettings{TaskType: typ, Lead: RoleOverride{Harness: HarnessCodex, AgentConfig: AgentConfig{Model: "test", Permissions: PermissionModeAuto}}, Mode: SessionModeChat}
		if err := settings.Validate(); err != nil {
			t.Fatal(err)
		}
		for _, autoReview := range []bool{false, true} {
			settings.AutoReview, settings.AutoMerge = autoReview, !autoReview
			if err := settings.Validate(); !errors.Is(err, ErrTaskTypeIneligible) {
				t.Fatalf("queue default bypass: %v", err)
			}
			if err := (ProjectConfig{WorkQueueDefaults: &settings}).Validate(); !errors.Is(err, ErrTaskTypeIneligible) {
				t.Fatalf("project default bypass: %v", err)
			}
		}
	}
}

func TestPlanningQueueInstructionsDoNotAuthorizeImplementation(t *testing.T) {
	text := WorkQueueWorkflowInstructions(WorkQueueItem{Settings: WorkQueueSettings{TaskType: TaskPlanning}})
	if len(text) > 2048 {
		t.Fatalf("queue correction budget exceeded: %d", len(text))
	}
	for _, unwanted := range []string{"commit, push", "open/update the PR", "Address delivered CI and review feedback"} {
		if strings.Contains(text, unwanted) {
			t.Fatal(unwanted)
		}
	}
	for _, want := range []string{"ao guide planning", "Draft proposals require human approval before execution", "without a PR"} {
		if !strings.Contains(text, want) {
			t.Fatal(want)
		}
	}
}

func TestPRReviewWorkflowAvailability(t *testing.T) {
	previous := PRReviewWorkflowEnabled
	t.Cleanup(func() { PRReviewWorkflowEnabled = previous })
	for _, enabled := range []bool{false, true} {
		PRReviewWorkflowEnabled = enabled
		options := TaskTypeOptions()
		want := []TaskType{TaskImplementation, TaskPlanning}
		if enabled {
			want = append(want, TaskPRReview)
		}
		if len(options) != len(want) {
			t.Fatalf("enabled=%t: unexpected catalogue %+v", enabled, options)
		}
		for i, typ := range want {
			if options[i].Type != typ || typ.ValidateCreation() != nil {
				t.Fatalf("enabled=%t: missing or unavailable %s", enabled, typ)
			}
		}
		if err := TaskPRReview.Require(TaskPRReview.Eligibility().RequestedPRReview); err != nil {
			t.Fatalf("saved type lost eligibility: %v", err)
		}
		launch := ReviewLaunch{PR: "7"}
		for _, err := range []error{TaskPRReview.ValidateCreation(), launch.Validate(TaskPRReview)} {
			if enabled && err != nil || !enabled && (!errors.Is(err, ErrTaskTypeIneligible) || !strings.Contains(err.Error(), "PR Review is temporarily disabled")) {
				t.Fatalf("enabled=%t: %v", enabled, err)
			}
		}
	}
}
