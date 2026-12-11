package review

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestPromptGuidanceAllReviewPhases(t *testing.T) {
	for _, spec := range []LaunchSpec{
		{}, {ReportOnly: true}, {ReportOnly: true, PrimaryDraft: true},
		{SupportingReports: []domain.ReviewRun{{Body: "panel evidence"}}},
		{Independent: true, InternalOnly: true}, {Independent: true},
		{Independent: true, ReportOnly: true}, {Independent: true, ReportOnly: true, PrimaryDraft: true},
	} {
		spec.ReviewGuidance = "CUSTOM CRITERIA"
		spec.ReviewBrief = "TASK BRIEF"
		prompt, system := reviewTexts(spec)
		if strings.Count(prompt, "CUSTOM CRITERIA") != 1 || strings.Contains(prompt, domain.DefaultPromptGuidance().Review) {
			t.Fatalf("lost/duplicated custom advice: %s", prompt)
		}
		if !strings.Contains(system, "Do not run project programs") || !strings.Contains(prompt, "ao review submit") {
			t.Fatal("guidance changed execution/submission contract")
		}
		if spec.Independent && !strings.Contains(prompt, "TASK BRIEF") {
			t.Fatal("task brief lost")
		}
	}
	prompt, _ := reviewTexts(LaunchSpec{})
	if !strings.Contains(prompt, domain.DefaultPromptGuidance().Review) {
		t.Fatal("built-in advice missing")
	}
}

func TestPromptGuidanceReviewerRefreshAndReadFailure(t *testing.T) {
	current := "FIRST GUIDANCE"
	var failure error
	l := &agentLauncher{dataDir: t.TempDir(), guidance: func(_ context.Context, id domain.ProjectID) (string, error) {
		if id != "project" {
			t.Fatalf("wrong project: %s", id)
		}
		return current, failure
	}}
	spec := LaunchSpec{WorkerID: "worker", ProjectID: "project", BatchID: "batch", RunID: "first"}
	inv, err := l.prepareInvocation(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(inv.TaskPromptFile)
	if err != nil || !strings.Contains(string(first), current) {
		t.Fatal("first task lost advice")
	}
	current = "UPDATED GUIDANCE"
	spec.RunID = "second"
	inv, err = l.prepareInvocation(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	next, err := os.ReadFile(inv.TaskPromptFile)
	if err != nil || !strings.Contains(string(next), current) || strings.Contains(string(next), "FIRST GUIDANCE") {
		t.Fatal("reused reviewer did not refresh advice")
	}
	failure = errors.New("settings unavailable")
	if _, err := l.prepareInvocation(t.Context(), spec); !errors.Is(err, failure) {
		t.Fatalf("lost error: %v", err)
	}
	if _, err := l.RestoreTerminal(t.Context(), spec); !errors.Is(err, failure) {
		t.Fatalf("restore lost error: %v", err)
	}
}
