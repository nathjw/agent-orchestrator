package skillassets

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGuidesMatchInstalledAssets(t *testing.T) {
	dir := t.TempDir()
	if err := Install(dir); err != nil {
		t.Fatal(err)
	}
	catalog, err := Guides(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog) != 14 {
		t.Fatalf("topics=%d", len(catalog))
	}
	seen := map[string]bool{}
	for _, summary := range catalog {
		if seen[summary.Topic] || summary.Content != "" || summary.Title == "" || summary.When == "" {
			t.Fatalf("invalid summary: %+v", summary)
		}
		seen[summary.Topic] = true
		guide, err := ReadGuide(t.Context(), summary.Topic)
		if err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(filepath.Join(Dir(dir), "guides", summary.Topic+".md"))
		if err != nil {
			t.Fatal(err)
		}
		if guide.Content != string(body) || guide.Revision != fmt.Sprintf("%x", sha256.Sum256(body)) || guide.Revision != summary.Revision {
			t.Fatalf("guide %s differs from installed asset/revision", guide.Topic)
		}
		limit := 6000
		switch summary.Topic {
		case "pr-workflow", "review":
			limit = 2500
		case "memories":
			limit = 1500
		}
		if len(body) == 0 || len(body) > limit {
			t.Fatalf("guide %s has %d bytes; keep each topic focused", guide.Topic, len(body))
		}
	}
	for _, topic := range []string{"", "unknown", "../SKILL", "/etc/passwd", "review.md"} {
		if _, err := ReadGuide(t.Context(), topic); !errors.Is(err, ErrGuideNotFound) {
			t.Errorf("%q: %v", topic, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Guides(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// Operational details moved out of prompts must remain discoverable in focused guides.
func TestGuidesPreserveWorkflowContracts(t *testing.T) {
	required := map[string][]string{
		"pr-workflow":  {"Reuse the existing claim", "FETCH_HEAD", "full head SHA", "after every checkout", "--no-takeover", "collision suffix", "git config --worktree", "end the turn", "gh pr checks --watch", "CI failures and review comments"},
		"coordination": {"--notify", "--steer", "ao work join", "--request-id", "callback", "artifact"},
		"review":       {"--review", "new ID", "does not satisfy", "branch protection", "bounded retries", "verdict", "worker is idle"},
		"workflows":    {"ao workflows get", "ao workflows copy", "--revision", "ao workflows validate", "ao workflows preview", "Drafts", "ao workflows run SESSION", "operator"},
		"queue":        {"ao work-queue mark-pending ITEM --revision REV", "ao work-queue return-to-draft ITEM --revision REV", "explicit user authorization"},
		"memories":     {"MEMORY.md", "short-kebab-case-slug", "user | feedback | project | reference", "How to apply", "existing file"},
		"planning":     {"outputReady", "deliver", "accept"},
		"artifacts":    {"ao artifact add", "ao artifact read", "another agent", "sandbox_permissions=workspace-write"},
		"reporting":    {"explicit", "1000", "ao report list"},
		"checkpoints":  {"ao work pause ack", "ao work pause resume"},
		"containers":   {"ao.session=$AO_SESSION_ID", "ao.spare=true"},
	}
	for topic, fragments := range required {
		guide, err := ReadGuide(t.Context(), topic)
		if err != nil {
			t.Fatal(err)
		}
		normalized := strings.Join(strings.Fields(guide.Content), " ")
		for _, fragment := range fragments {
			if !strings.Contains(normalized, fragment) {
				t.Errorf("%s missing %q", topic, fragment)
			}
		}
	}
}
