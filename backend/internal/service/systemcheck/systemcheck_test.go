package systemcheck

import (
	"context"
	"errors"
	"runtime"
	"testing"

	agentsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/agent"
)

type fakeHarnessCatalog struct {
	binary      agentsvc.Info
	binaryOK    bool
	binaryCalls int
}

func (f *fakeHarnessCatalog) FindInstalledBinary(context.Context) (agentsvc.Info, bool) {
	f.binaryCalls++
	return f.binary, f.binaryOK
}

func lookPathFound(paths map[string]string) func(string) (string, error) {
	return func(name string) (string, error) {
		if p, ok := paths[name]; ok {
			return p, nil
		}
		return "", errors.New("exec: " + name + ": executable file not found in $PATH")
	}
}

func TestCheckStartup_AllSatisfied(t *testing.T) {
	catalog := &fakeHarnessCatalog{binary: agentsvc.Info{ID: "claude-code", Label: "Claude Code"}, binaryOK: true}
	svc := NewWithLookPath(catalog, lookPathFound(map[string]string{
		"git":  "/usr/bin/git",
		"tmux": "/usr/bin/tmux",
		"gh":   "/usr/bin/gh",
	}))

	report, err := svc.CheckStartup(context.Background())
	if err != nil {
		t.Fatalf("CheckStartup() error = %v", err)
	}
	if catalog.binaryCalls != 1 {
		t.Fatalf("binary lookups = %d, want 1", catalog.binaryCalls)
	}
	if !report.Ready {
		t.Fatalf("Ready = false, want true; requirements=%+v", report.Requirements)
	}
	if len(report.Requirements) != 4 {
		t.Fatalf("len(Requirements) = %d, want 4", len(report.Requirements))
	}
	wantOrder := []string{"git", "tmux", "harness", "gh"}
	wantRequired := map[string]bool{"git": true, "tmux": true, "harness": true, "gh": false}
	for i, id := range wantOrder {
		if report.Requirements[i].ID != id {
			t.Fatalf("Requirements[%d].ID = %q, want %q", i, report.Requirements[i].ID, id)
		}
		if !report.Requirements[i].Satisfied {
			t.Fatalf("Requirements[%d] (%s) not satisfied", i, id)
		}
		if report.Requirements[i].Required != wantRequired[id] {
			t.Fatalf("Requirements[%d] (%s).Required = %v, want %v", i, id, report.Requirements[i].Required, wantRequired[id])
		}
	}
}

func TestCheckStartup_NoAgentBinaryBlocksReady(t *testing.T) {
	svc := NewWithLookPath(&fakeHarnessCatalog{}, lookPathFound(map[string]string{
		"git":  "/usr/bin/git",
		"tmux": "/usr/bin/tmux",
	}))

	report, err := svc.CheckStartup(context.Background())
	if err != nil {
		t.Fatalf("CheckStartup() error = %v", err)
	}
	if report.Ready {
		t.Fatalf("Ready = true, want false")
	}
	if harness := requirementByID(t, report, "harness"); harness.Satisfied || !harness.Required {
		t.Fatalf("harness = %+v, want required unsatisfied requirement", harness)
	}
}

func TestCheckStartup_GitMissing(t *testing.T) {
	catalog := &fakeHarnessCatalog{binary: agentsvc.Info{ID: "claude-code", Label: "Claude Code"}, binaryOK: true}
	svc := NewWithLookPath(catalog, lookPathFound(map[string]string{
		"tmux": "/usr/bin/tmux",
	}))

	report, err := svc.CheckStartup(context.Background())
	if err != nil {
		t.Fatalf("CheckStartup() error = %v", err)
	}
	if report.Ready {
		t.Fatalf("Ready = true, want false")
	}
	git := requirementByID(t, report, "git")
	if git.Satisfied {
		t.Fatalf("git.Satisfied = true, want false")
	}
	if git.Detail == "" {
		t.Fatalf("git.Detail is empty, want a not-found message")
	}
	if tmux := requirementByID(t, report, "tmux"); !tmux.Satisfied {
		t.Fatalf("tmux.Satisfied = false, want true")
	}
}

func TestCheckStartup_TmuxMissing(t *testing.T) {
	catalog := &fakeHarnessCatalog{binary: agentsvc.Info{ID: "claude-code", Label: "Claude Code"}, binaryOK: true}
	svc := NewWithLookPath(catalog, lookPathFound(map[string]string{
		"git": "/usr/bin/git",
	}))

	report, err := svc.CheckStartup(context.Background())
	if err != nil {
		t.Fatalf("CheckStartup() error = %v", err)
	}
	if report.Ready {
		t.Fatalf("Ready = true, want false")
	}
	tmux := requirementByID(t, report, "tmux")
	if tmux.Satisfied {
		t.Fatalf("tmux.Satisfied = true, want false")
	}
	if tmux.Detail == "" {
		t.Fatalf("tmux.Detail is empty, want a not-found message")
	}
}

func TestCheckStartup_UsesBundledTmuxOverride(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tmux is not required on Windows")
	}
	const bundled = "/opt/ao/resources/tmux/bin/tmux"
	t.Setenv("AO_TMUX_BINARY", bundled)
	catalog := &fakeHarnessCatalog{binary: agentsvc.Info{ID: "claude-code", Label: "Claude Code"}, binaryOK: true}
	var requested string
	svc := NewWithLookPath(catalog, func(name string) (string, error) {
		if name == "git" {
			return "/usr/bin/git", nil
		}
		if name == bundled {
			requested = name
			return bundled, nil
		}
		return "", errors.New("not found")
	})

	report, err := svc.CheckStartup(context.Background())
	if err != nil {
		t.Fatalf("CheckStartup() error = %v", err)
	}
	if requested != bundled {
		t.Fatalf("tmux lookup = %q, want bundled path %q", requested, bundled)
	}
	if tmux := requirementByID(t, report, "tmux"); !tmux.Satisfied || tmux.Detail != bundled {
		t.Fatalf("tmux requirement = %+v, want satisfied bundled path", tmux)
	}
}

func TestCheckStartup_GHPresent(t *testing.T) {
	catalog := &fakeHarnessCatalog{binary: agentsvc.Info{ID: "claude-code", Label: "Claude Code"}, binaryOK: true}
	svc := NewWithLookPath(catalog, lookPathFound(map[string]string{
		"git":  "/usr/bin/git",
		"tmux": "/usr/bin/tmux",
		"gh":   "/usr/bin/gh",
	}))

	report, err := svc.CheckStartup(context.Background())
	if err != nil {
		t.Fatalf("CheckStartup() error = %v", err)
	}
	if !report.Ready {
		t.Fatalf("Ready = false, want true")
	}
	gh := requirementByID(t, report, "gh")
	if !gh.Satisfied {
		t.Fatalf("gh.Satisfied = false, want true")
	}
	if gh.Required {
		t.Fatalf("gh.Required = true, want false (gh is advisory)")
	}
	if gh.Detail == "" {
		t.Fatalf("gh.Detail is empty, want the resolved path")
	}
}

func TestCheckStartup_GHMissing(t *testing.T) {
	catalog := &fakeHarnessCatalog{binary: agentsvc.Info{ID: "claude-code", Label: "Claude Code"}, binaryOK: true}
	svc := NewWithLookPath(catalog, lookPathFound(map[string]string{
		"git":  "/usr/bin/git",
		"tmux": "/usr/bin/tmux",
	}))

	report, err := svc.CheckStartup(context.Background())
	if err != nil {
		t.Fatalf("CheckStartup() error = %v", err)
	}
	if !report.Ready {
		t.Fatalf("Ready = false, want true (gh is advisory and must not block readiness); requirements=%+v", report.Requirements)
	}
	gh := requirementByID(t, report, "gh")
	if gh.Satisfied {
		t.Fatalf("gh.Satisfied = true, want false")
	}
	if gh.Required {
		t.Fatalf("gh.Required = true, want false")
	}
	if gh.Detail == "" {
		t.Fatalf("gh.Detail is empty, want a not-found message")
	}
}

func TestCheckStartup_ContextAlreadyDone(t *testing.T) {
	catalog := &fakeHarnessCatalog{}
	svc := NewWithLookPath(catalog, lookPathFound(nil))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := svc.CheckStartup(ctx)
	if err == nil {
		t.Fatalf("CheckStartup() error = nil, want context.Canceled")
	}
}

func requirementByID(t *testing.T, report Report, id string) Requirement {
	t.Helper()
	for _, req := range report.Requirements {
		if req.ID == id {
			return req
		}
	}
	t.Fatalf("no requirement with id %q in %+v", id, report.Requirements)
	return Requirement{}
}
