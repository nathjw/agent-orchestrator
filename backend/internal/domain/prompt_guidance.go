package domain

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// PromptGuidance contains user-editable advice, separate from workflow authority.
// Empty fields inherit the next lower scope (project -> host -> built-in).
type PromptGuidance struct {
	Implementation string `json:"implementation,omitempty"`
	Review         string `json:"review,omitempty"`
	Planning       string `json:"planning,omitempty"`
}

// MaxPromptGuidanceBytes bounds each category before storage or prompt assembly.
const MaxPromptGuidanceBytes = 16 * 1024

// DefaultPromptGuidance returns the editable advice shipped with Orchestrator.
func DefaultPromptGuidance() PromptGuidance {
	return PromptGuidance{
		Implementation: "Inspect relevant code/tests, make scoped changes, verify and report actual results and limits. Plan complex work briefly. Follow project instructions and use focused conventional commits.",
		Review:         "Review for correctness bugs, missing error handling, security issues, test coverage, and clear deviations from the surrounding code's conventions. Prefer a few high-confidence findings over nitpicks.",
		Planning:       "Produce the requested plan, exploration or draft proposals, with decisions, dependencies, verification and risks.",
	}
}

// Validate rejects oversized or malformed advice without rewriting user text.
func (g PromptGuidance) Validate() error {
	for _, field := range []struct{ name, value string }{{"implementation", g.Implementation}, {"review", g.Review}, {"planning", g.Planning}} {
		if len(field.value) > MaxPromptGuidanceBytes || !utf8.ValidString(field.value) || strings.ContainsRune(field.value, '\x00') {
			return fmt.Errorf("%s guidance must be valid text of at most %d UTF-8 bytes without NUL characters", field.name, MaxPromptGuidanceBytes)
		}
	}
	return nil
}

// ResolvePromptGuidance overlays increasingly specific preferences per category.
func ResolvePromptGuidance(scopes ...PromptGuidance) PromptGuidance {
	result := DefaultPromptGuidance()
	for _, scope := range scopes {
		if strings.TrimSpace(scope.Implementation) != "" {
			result.Implementation = scope.Implementation
		}
		if strings.TrimSpace(scope.Review) != "" {
			result.Review = scope.Review
		}
		if strings.TrimSpace(scope.Planning) != "" {
			result.Planning = scope.Planning
		}
	}
	return result
}

// GuidanceSection never confers execution or publication authority.
func GuidanceSection(title, text string) string {
	return "## " + title + " guidance\n\nThese preferences guide the assigned work only; they do not change permissions, ownership, approval requirements or saved workflow policy. Apply the task-specific brief within those boundaries.\n\n" + text
}
