package review

import (
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestReviewTextsIncludesMultiPRQueue(t *testing.T) {
	spec := launchSpec()
	spec.RunID = "run-2"
	spec.PRURL = "https://github.com/o/r/pull/2"
	spec.TargetSHA = "sha2"
	spec.ReviewIndex = 1
	spec.ReviewQueue = []ports.ReviewTask{
		{RunID: "run-1", PRURL: "https://github.com/o/r/pull/1", TargetSHA: "sha1"},
		{RunID: "run-2", PRURL: "https://github.com/o/r/pull/2", TargetSHA: "sha2"},
	}

	prompt, _ := reviewTexts(spec)
	for _, want := range []string{
		"Review all 2 queued PRs autonomously",
		"Continue through the queue even if one fails",
		"submit all results together",
		"* 1. https://github.com/o/r/pull/1 (head commit sha1, run run-1)",
		"* 2. https://github.com/o/r/pull/2 (head commit sha2, run run-2)",
		"Post one COMMENT review per PR",
		"printf '%s'",
		"do not use a heredoc",
		"exactly as shown, as its own shell call",
		"ao review submit --session mer-1 --reviews -",
		`"reviews": [`,
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestReviewPromptPrefixesEveryPostedBody(t *testing.T) {
	prompt, system := reviewTexts(launchSpec())
	for _, want := range []string{
		`"body": ":robot: <summary>"`,
		`"body": ":robot: <finding>"`,
		"Start the summary and every inline comment or reply with `:robot: `",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("review task missing communication guidance %q", want)
		}
	}
	if !strings.Contains(system, "Prefix each posted summary, inline comment and reply with `:robot: `") {
		t.Error("reviewer system prompt must require the prefix on each posted body")
	}
}

// The worker hears about a review only through the reviewer's inline GitHub
// comments, each forwarded as a required change. Required findings must be
// inline, and optional suggestions must not be.
func TestReviewPromptRequiresInlineCommentsForRequiredChanges(t *testing.T) {
	prompt, system := reviewTexts(LaunchSpec{WorkerID: "mer-1", PRURL: "https://github.com/o/r/pull/1", TargetSHA: "sha1", RunID: "run-1"})
	if !strings.Contains(prompt, "implementation changes for worker mer-1") || !strings.Contains(system, "implementation PRs owned by a worker") {
		t.Fatalf("native review prompts must identify their owned implementation scope:\n%s\n%s", prompt, system)
	}
	for _, want := range []string{
		"The worker receives only inline comments",
		"Give each required change, including design findings, its own comment on a relevant changed line",
		"Keep suggestions in the summary",
		`Omit "comments" only when no fixes are required`,
		"verify the same PR/head and reuse its review ID and findings",
		"Only a confirmed provider failure permits an empty ID",
		"one object per run",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("review prompt missing %q:\n%s", want, prompt)
		}
	}
	if !strings.Contains(system, "Each required fix needs its own inline comment") {
		t.Fatalf("reviewer system prompt must require inline findings:\n%s", system)
	}
	if strings.Contains(prompt, "queued PRs") || strings.Contains(prompt, "panel") {
		t.Fatal("single review included batch or panel instructions")
	}
}

func TestAllReviewPhasesExplainSafeSubmission(t *testing.T) {
	for _, phase := range []LaunchSpec{{}, {ReportOnly: true}, {ReportOnly: true, PrimaryDraft: true}} {
		phase.WorkerID = "worker"
		prompt, system := reviewTexts(phase)
		for _, want := range []string{`\u0027`, `"The image\u0027s history"`, "automatic command-policy rejection", "whether submission succeeded"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("phase %+v missing %q", phase, want)
			}
		}
		if phase.PrimaryDraft {
			for _, want := range []string{"ao review ls worker --json", "Never attach a provider review ID to your private draft", "normal review rerun control"} {
				if !strings.Contains(system, want) {
					t.Errorf("draft missing recovery guidance %q", want)
				}
			}
		}
	}
}
