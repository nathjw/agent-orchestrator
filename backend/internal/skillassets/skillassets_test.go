package skillassets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	yaml "gopkg.in/yaml.v3"
)

func TestEmbeddedSkillFrontmatterIsValidYAML(t *testing.T) {
	body, err := files.ReadFile("using-ao/SKILL.md")
	if err != nil {
		t.Fatalf("read embedded SKILL.md: %v", err)
	}

	parts := strings.SplitN(string(body), "---", 3)
	if len(parts) != 3 {
		t.Fatal("embedded SKILL.md is missing YAML frontmatter delimiters")
	}

	var frontmatter struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Trigger     string `yaml:"trigger"`
	}
	if err := yaml.Unmarshal([]byte(parts[1]), &frontmatter); err != nil {
		t.Fatalf("parse embedded SKILL.md frontmatter: %v", err)
	}
	if frontmatter.Name != SkillName {
		t.Fatalf("frontmatter name = %q, want %q", frontmatter.Name, SkillName)
	}
	if strings.TrimSpace(frontmatter.Description) == "" {
		t.Fatal("frontmatter description is empty")
	}
	if strings.TrimSpace(frontmatter.Trigger) == "" {
		t.Fatal("frontmatter trigger is empty")
	}
}

func TestEmbeddedSessionGuidanceDocumentsCanonicalInAppLinks(t *testing.T) {
	body, err := files.ReadFile("using-ao/commands/session.md")
	if err != nil {
		t.Fatalf("read embedded session guidance: %v", err)
	}
	text := strings.Join(strings.Fields(string(body)), " ")
	for _, required := range []string{
		"ao://sessions/{project-id}/{session-id}",
		"Never use display names as identity",
		"Encode either ID with URL percent encoding",
		"Do not append query strings, fragments, action names, credentials, authorities, or extra path segments",
		"only inside a currently running Orchestrator desktop app",
		"never sends a message, executes a command, or performs another action",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("session-link guidance missing %q:\n%s", required, body)
		}
	}
}

func TestEmbeddedSpawnGuidanceListsOpenCodeV2(t *testing.T) {
	body, err := files.ReadFile("using-ao/commands/spawn.md")
	if err != nil {
		t.Fatalf("read embedded spawn guidance: %v", err)
	}
	text := string(body)
	if !strings.Contains(text, "`opencode`, `opencode-v2`") {
		t.Fatalf("spawn guidance does not distinguish OpenCode 1 and 2:\n%s", text)
	}
}

func TestEmbeddedReviewGuidanceUsesReviewClaims(t *testing.T) {
	for _, tc := range []struct {
		path string
		want string
	}{
		{"using-ao/commands/review.md", "ao spawn --claim-pr <pr-ref> --no-takeover --review"},
		{"using-ao/commands/review.md", "ao session claim-pr <pr-ref> --review=false"},
		{"using-ao/commands/spawn.md", `--name "review-pr-88" --claim-pr 88 --no-takeover --review`},
		{"using-ao/commands/session.md", "ao session claim-pr 88 --no-takeover --review"},
		{"using-ao/commands/session.md", "ao session claim-pr 88 --review=false"},
		{"using-ao/commands/session.md", "do not commit, push, rebase, or otherwise change it unless the user explicitly asks"},
	} {
		body, err := files.ReadFile(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(strings.Fields(string(body)), " "), tc.want) {
			t.Fatalf("%s missing %q", tc.path, tc.want)
		}
	}
	spawn, _ := files.ReadFile("using-ao/commands/spawn.md")
	if strings.Contains(string(spawn), "Do not claim or attach the PR") {
		t.Fatal("spawn guidance still tells reviewers not to claim the PR")
	}
}

// TestInstall_WritesSkillAndIsIdempotent: Install must lay down the embedded
// skill (SKILL.md plus a commands file) under <dataDir>/skills/using-ao, and a
// second run must clobber cleanly, leaving no stale files. This is the whole
// contract the daemon boot hook relies on.
func TestInstall_WritesSkillAndIsIdempotent(t *testing.T) {
	dataDir := t.TempDir()

	if err := Install(dataDir); err != nil {
		t.Fatalf("Install: %v", err)
	}

	skillFile := filepath.Join(Dir(dataDir), "SKILL.md")
	if b, err := os.ReadFile(skillFile); err != nil {
		t.Fatalf("read %s: %v", skillFile, err)
	} else if len(b) == 0 {
		t.Fatalf("SKILL.md is empty")
	}
	if _, err := os.Stat(filepath.Join(Dir(dataDir), "commands", "spawn.md")); err != nil {
		t.Fatalf("commands/spawn.md missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(Dir(dataDir), "commands", "cue.md")); err != nil {
		t.Fatalf("commands/cue.md missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(Dir(dataDir), "commands", "pane.md")); err != nil {
		t.Fatalf("commands/pane.md missing: %v", err)
	}

	// A stale file inside the skill dir must not survive a reinstall (clobber).
	stale := filepath.Join(Dir(dataDir), "stale.md")
	if err := os.WriteFile(stale, []byte("old"), 0o644); err != nil {
		t.Fatalf("seed stale file: %v", err)
	}
	if err := Install(dataDir); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale file survived reinstall (err=%v)", err)
	}
}

// TestMaterialize_WritesIntoArbitraryDest covers the opencode adapter path:
// materialize the skill into .opencode/skills/using-ao (not the data-dir layout).
func TestMaterialize_WritesIntoArbitraryDest(t *testing.T) {
	dest := filepath.Join(t.TempDir(), ".opencode", "skills", SkillName)
	if err := Materialize(dest); err != nil {
		t.Fatalf("Materialize: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "SKILL.md")); err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	} else if len(b) == 0 {
		t.Fatal("SKILL.md is empty")
	}
	if _, err := os.Stat(filepath.Join(dest, "commands", "spawn.md")); err != nil {
		t.Fatalf("commands/spawn.md missing: %v", err)
	}
}

func TestEmbeddedReportGuidanceDistinguishesDeliverablesFromDiagnostics(t *testing.T) {
	body, err := files.ReadFile("using-ao/commands/report.md")
	if err != nil {
		t.Fatal(err)
	}
	guidance := strings.Join(strings.Fields(string(body)), " ")
	for _, want := range []string{
		"working material, not deliverables",
		"Do not attach them unless requested or needed to explain an actionable failure",
		"Summarize validation in the report note",
		"not external publishing authorization",
		"In a chat session, an HTML file from the artifact directory that you attach with `--artifact` also shows in the thread.",
	} {
		if !strings.Contains(guidance, want) {
			t.Fatalf("report guidance missing %q", want)
		}
	}
}

func TestEmbeddedRenderGuidanceSeparatesRendersFromArtifacts(t *testing.T) {
	body, err := files.ReadFile("using-ao/commands/render.md")
	if err != nil {
		t.Fatal(err)
	}
	guidance := strings.Join(strings.Fields(string(body)), " ")
	for _, want := range []string{
		"## ao render or a session artifact",
		"when the page answers a question in the thread",
		"attach it with `ao report --artifact <path>`",
		"In a chat session, an HTML file from the artifact directory that you attach with `--artifact` also shows in the thread.",
		"add `--artifact` to `ao render` (or set `artifact: true` in `html_render`). Do this only when the user asks to keep the page.",
	} {
		if !strings.Contains(guidance, want) {
			t.Fatalf("render guidance missing %q", want)
		}
	}
}

// AO_SESSION_ARTIFACTS_DIR is set only in cloud sandboxes, and these docs run on
// local sessions too, where it would expand to nothing.
func TestArtifactGuidanceUsesPathsThatWorkInLocalSessions(t *testing.T) {
	body, err := files.ReadFile("using-ao/commands/artifact.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "AO_SESSION_ARTIFACTS_DIR") {
		t.Fatal("artifact guidance names a variable local sessions do not set")
	}
	guidance := strings.Join(strings.Fields(string(body)), " ")
	for _, want := range []string{"ao artifact add report.html", "`artifact: true` in `html_render`"} {
		if !strings.Contains(guidance, want) {
			t.Fatalf("artifact guidance missing %q", want)
		}
	}
}
