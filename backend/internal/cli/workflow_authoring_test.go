package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/runfile"
	svc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestWorkflowAuthoringThroughScopedCLI(t *testing.T) {
	cfg := setConfigEnv(t)
	dir, err := os.MkdirTemp("", "ao-flow-")
	require.NoError(t, err)
	defer os.RemoveAll(dir)
	t.Setenv("AO_DATA_DIR", dir)
	now := time.Now().UTC()
	require.NoError(t, runfile.Write(cfg.runFile, runfile.Info{PID: os.Getpid(), Port: 1, StartedAt: now}))
	ctx := t.Context()
	db, err := sqlite.Open(dir)
	require.NoError(t, err)
	require.NoError(t, db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: dir, RegisteredAt: now}))
	actor, err := db.CreateSession(ctx, domain.SessionRecord{ProjectID: "demo", Kind: domain.KindWorker, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	c := &svc.Coordinator{Store: db}
	router := httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Workflows: c}, httpd.ControlDeps{})
	const ref = "team.my-build@1"
	t.Run("lead", func(t *testing.T) {
		broker, err := agentcli.New(dir, db)
		require.NoError(t, err)
		defer broker.Close()
		env, err := broker.Env(ctx, agentcli.Principal{SessionID: string(actor.ID), ProjectID: "demo"})
		require.NoError(t, err)
		for k, v := range env {
			t.Setenv(k, v)
		}
		t.Setenv("AO_SESSION_ID", string(actor.ID))
		t.Setenv("AO_PROJECT_ID", "demo")
		serve, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- broker.Serve(serve, router) }()
		defer func() { cancel(); require.NoError(t, <-done) }()
		run := func(wantOK bool, input string, args ...string) string {
			t.Helper()
			out, stderr, err := executeCLI(t, Deps{In: strings.NewReader(input)}, append([]string{"workflows"}, args...)...)
			if !wantOK {
				require.Error(t, err, args)
				return out + stderr + err.Error()
			}
			require.NoError(t, err, stderr)
			return out
		}
		sourceTemplate, err := os.ReadFile("../workflow/testdata/guide-1.yaml")
		require.NoError(t, err)
		_, err = db.AgentTemplates(ctx, "demo", flow.TemplateRequest{Operation: "publish", Ref: "team.impact@2", Source: string(sourceTemplate)})
		require.NoError(t, err)
		_, err = db.AgentTemplates(ctx, "demo", flow.TemplateRequest{Operation: "draft", Ref: "team.impact@3", Source: "private draft"})
		require.NoError(t, err)
		run(false, "", "template", "--project", "other", "--ref", "team.impact@2")
		run(false, "", "template", "--project", "demo", "--ref", "team.impact@3")
		require.Contains(t, run(true, "", "template", "--project", "demo", "--ref", "team.impact@2"), "Identify affected components")
		linked, err := os.ReadFile("../workflow/testdata/guide-2.yaml")
		require.NoError(t, err)
		require.Contains(t, run(true, string(linked), "validate", "--project", "demo", "--file", "-"), "team.impact@2")
		list := run(true, "", "list", "--project", "demo")
		require.Contains(t, list, "team.impact@2")
		require.NotContains(t, list, "team.impact@3")
		require.Contains(t, list, domain.ImplementationWorkflow)
		require.Contains(t, list, "specification-writer")
		require.NotContains(t, list, "source\":")
		run(false, "", "list", "--project", "other")
		copyArgs := []string{"copy", "--project", "demo", "--base", domain.ImplementationWorkflow, "--ref", ref}
		saved := run(true, "", copyArgs...)
		var draft svc.AuthorDefinition
		require.NoError(t, json.Unmarshal([]byte(saved), &draft))
		require.Equal(t, "draft", draft.Kind)
		require.EqualValues(t, 1, draft.Revision)
		run(false, "", copyArgs...)
		get := func(ref string) svc.AuthorSource {
			t.Helper()
			var d svc.AuthorSource
			require.NoError(t, json.Unmarshal([]byte(run(true, "", "get", "--project", "demo", "--ref", ref)), &d))
			return d
		}
		require.Equal(t, "builtin", get(domain.ImplementationWorkflow).Kind)
		// An operator can delete a draft between get and save. Recreating
		// its ref must return the host's new revision, even on a fresh copy.
		const reused = "team.reused@1"
		old, err := db.EditWorkflow(ctx, "demo", "copy", domain.ImplementationWorkflow, flow.Definition{Ref: reused})
		require.NoError(t, err)
		stale := get(reused)
		_, err = db.ManageWorkflow(ctx, "demo", flow.LibraryRequest{Action: "deleteDraft", Ref: reused, Revision: stale.Revision, Generation: old.Definition.Family.Generation})
		require.NoError(t, err)
		var replacement svc.AuthorDefinition
		require.NoError(t, json.Unmarshal([]byte(run(true, "", "copy", "--project", "demo", "--base", domain.ImplementationWorkflow, "--ref", reused)), &replacement))
		require.Greater(t, replacement.Revision, stale.Revision)
		require.Equal(t, replacement, get(reused).AuthorDefinition)
		run(false, stale.Source+"\n# stale", "draft", "--project", "demo", "--ref", reused, "--revision", "1", "--file", "-")
		require.Equal(t, stale.Source, get(reused).Source)
		d := get(ref)

		require.Equal(t, draft.Revision, d.Revision)
		source := strings.Replace(d.Source, "Carry out the brief", "Build and test", 1)
		require.NotEqual(t, d.Source, source)
		path := filepath.Join(dir, "edit.yaml")
		require.NoError(t, os.WriteFile(path, []byte(source), 0600))
		run(true, "", "draft", "--project", "demo", "--ref", ref, "--revision", "1", "--file", path)
		edited := get(ref)
		require.Equal(t, source, edited.Source)
		require.EqualValues(t, 2, edited.Revision)
		run(true, "", "validate", "--project", "demo", "--ref", ref, "--revision", "2")
		var preview svc.StructuralPreview
		require.NoError(t, json.Unmarshal([]byte(run(true, "", "preview", "--project", "demo", "--ref", ref, "--revision", "2", "--base", domain.ImplementationWorkflow)), &preview))
		require.Contains(t, preview.Changes, "steps")
		require.Equal(t, "implementation", preview.TaskType)
		require.Len(t, preview.Delivery, 2)
		require.Equal(t, "Text", preview.Inputs["prompt"])
		require.Equal(t, "Settlement", preview.Outputs["result"])
		require.Empty(t, preview.Issues)
		require.Equal(t, edited, get(ref))
		t.Logf("%s draft r1 → r%d, %s, changes %v, delivery %v", ref, edited.Revision, preview.TaskType, preview.Changes, preview.Delivery)
		for _, bad := range []string{"id: team.redirect@1", "steps: [", source + "\n---\nid: team.redirect@1"} {
			run(false, bad, "draft", "--project", "demo", "--ref", ref, "--revision", "2", "--file", "-")
		}
		run(false, source, "draft", "--project", "demo", "--ref", ref, "--file", "-")
		run(false, source, "publish", "--project", "demo", "--ref", ref, "--revision", "2", "--file", "-")
		require.Equal(t, edited, get(ref))
		operator, err := db.EditWorkflow(ctx, "demo", "draft", "", flow.Definition{Ref: ref, Revision: 2, Source: source + "\n# human edit"})
		require.NoError(t, err)
		require.Contains(t, run(false, source, "draft", "--project", "demo", "--ref", ref, "--revision", "2", "--file", "-"), "revision changed")
		require.Equal(t, operator.Definition.Source, get(ref).Source)
		const second = "team.independent@7"
		var example svc.AuthorSource
		require.NoError(t, json.Unmarshal([]byte(run(true, "", "get", "--project", "demo", "--example", "--ref", "team.specification@1")), &example))
		independent := strings.Replace(example.Source, example.Ref, second, 1)
		run(false, independent, "draft", "--project", "demo", "--file", "-", "--presets", "unused")
		run(true, independent, "draft", "--project", "demo", "--file", "-")
		run(true, independent+"\n# edit", "draft", "--project", "demo", "--revision", "1", "--ref", second, "--file", "-")
		require.Contains(t, get(second).Source, "ao.specification-writer@1")
		require.Contains(t, run(true, "", "preview", "--project", "demo", "--ref", second), "ao.specification-writer@1")
		require.Contains(t, run(false, "apiVersion: ao/v1\nid: team.test@1\nsteps: []", "validate", "--project", "demo", "--file", "-"), "problem")
		require.Contains(t, run(true, independent, "validate", "--project", "demo", "--file", "-"), "ao.specification-writer@1")
		require.Contains(t, get(second).Source, "ao.specification-writer@1")
		inline, err := os.ReadFile("../workflow/testdata/architecture.yaml")
		require.NoError(t, err)
		run(true, string(inline), "draft", "--project", "demo", "--file", "-")
		require.Contains(t, run(true, "", "preview", "--project", "demo", "--ref", "team.architecture@1", "--revision", "1"), "architect")
		require.Contains(t, run(true, "", "template", "--project", "demo", "--ref", "ao.security-reviewer@1"), "Trace inputs")
		run(false, string(inline)+"\nroles: {}", "validate", "--project", "demo", "--file", "-")
		testScopedRun(t, c, run)
	})
	require.NoError(t, db.Close())
	db, err = sqlite.Open(dir)
	require.NoError(t, err)
	defer db.Close()
	c.Store = db
	const catalogue = "/api/v1/projects/demo/workflows"
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest("GET", catalogue, nil))
	require.Equal(t, 200, rr.Code)
	var library controllers.WorkflowCatalogue
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &library))
	count := 0
	for _, d := range library.Definitions {
		if d.Ref != ref && d.Ref != "team.independent@7" {
			continue
		}
		count++
		require.False(t, d.Published)
		if d.Ref == ref {
			require.Contains(t, d.Source, "human edit")
		} else {
			require.Contains(t, d.Source, "ao.specification-writer@1")
		}
		b, err := json.Marshal(controllers.WorkflowEdit{Operation: "publish", Definition: d})
		require.NoError(t, err)
		rr = httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("POST", catalogue, bytes.NewReader(b)))
		require.Equal(t, 200, rr.Code, rr.Body.String())
		var published flow.Preview
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &published))
		require.True(t, published.Definition.Published)
		t.Logf("operator reopened %s draft r%d and published", d.Ref, d.Revision)
	}
	require.Equal(t, 2, count)
	require.Len(t, library.Templates, len(flow.IncludedTemplates())+1)
	t.Run("operator", func(t *testing.T) {
		srv := httptest.NewServer(router)
		defer srv.Close()
		require.NoError(t, runfile.Write(cfg.runFile, runfile.Info{PID: os.Getpid(), Port: serverPort(t, srv.URL), StartedAt: now}))
		run := func(input string, args ...string) string {
			t.Helper()
			out, stderr, err := executeCLI(t, Deps{In: strings.NewReader(input)}, append([]string{"workflows", "--project", "demo"}, args...)...)
			require.NoError(t, err, stderr)
			return out
		}
		require.Contains(t, run("", "template", "--ref", "ao.security-reviewer@1"), "Trace inputs")
		for _, example := range []struct{ file, token string }{{"architecture", "architect"}, {"research", "ao.evidence-reader@1"}, {"open-research", "ao.source-researcher@1"}} {
			source, err := os.ReadFile("../workflow/testdata/" + example.file + ".yaml")
			require.NoError(t, err)
			edited := strings.Replace(string(source), "id: team.", "id: team.operator-", 1)
			for _, op := range []string{"validate", "preview", "draft"} {
				require.Contains(t, run(edited, op, "--file", "-"), example.token)
			}
		}
		_, _, err := executeCLI(t, Deps{}, "workflows", "list", "--project", "demo", "--presets", "unused")
		require.ErrorContains(t, err, "unknown flag")
	})
}

func testScopedRun(t *testing.T, c *svc.Coordinator, run func(bool, string, ...string) string) {
	ctx, now := t.Context(), time.Now().UTC()
	const ref = "team.gate@1"
	src := strings.Replace(flow.Implementation, domain.ImplementationWorkflow, ref, 1)
	src = strings.Replace(src, "  - if: $ctx.assign", `  - id: check
    human: Secret question
    with: {brief: $in.prompt}
    choices: [approve, reject]
  - if: {eq: [$check.choice, reject]}
    then:
      - end: rejected
  - if: $ctx.assign`, 1)
	_, err := c.Store.EditWorkflow(ctx, "demo", "publish", "", flow.Definition{Ref: ref, Source: src})
	require.NoError(t, err)
	launch, err := c.Store.ResolveWorkflow(ctx, "demo", flow.Selection{Ref: ref, Harness: "codex"})
	require.NoError(t, err)
	plan, err := flow.Recompile(launch.Graph, launch.Snapshot)
	require.NoError(t, err)
	root, err := c.Store.CreateSession(ctx, domain.SessionRecord{WorkflowRef: ref, WorkflowLaunch: launch, ProjectID: "demo", Kind: domain.KindWorker, Harness: domain.HarnessCodex, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	require.NoError(t, c.Store.ProvisionWorkflow(ctx, root.ID, "private brief", true))
	id := svc.Run{Root: root.ID, ID: "private-run"}
	require.NoError(t, c.Start(ctx, svc.Launch{Live: true, Run: id, Epoch: 1, Policy: 1, Plan: plan, Inputs: flow.Record{"prompt": "private brief", "files": []any{}}, Context: flow.Record{"assign": true}}))
	operator, err := c.InspectRun(ctx, root.ID, nil)
	require.NoError(t, err)
	gate := operator.Steps[0]
	require.Equal(t, "decide", gate.Control)
	in := svc.GateInput{Run: id.ID, Revision: gate.Revision, Key: gate.Key, Evidence: gate.Evidence, Choice: "reject", Notes: "secret notes", RequestID: "human"}
	b, err := json.Marshal(in)
	require.NoError(t, err)
	for _, want := range []string{"awaiting human decision", "rejected"} {
		before, err := c.View(ctx, id)
		require.NoError(t, err)
		out := run(true, "", "run", string(root.ID))
		require.Contains(t, out, ref)
		require.Contains(t, out, want)
		var view svc.AgentRun
		require.NoError(t, json.Unmarshal([]byte(out), &view))
		require.Equal(t, want == "awaiting human decision", view.Active)
		require.Equal(t, "check", view.Steps[0].Name)
		t.Logf("%s active=%t step=%s status=%s outcome=%s", view.WorkflowRef, view.Active, view.Steps[0].Name, view.Steps[0].Status, view.Outcome)
		for _, secret := range []string{"Secret question", "private brief", "secret notes", id.ID, gate.Key, gate.Evidence, "choices", "control", "publisher", "account"} {
			require.NotContains(t, out, secret)
		}
		run(false, string(b), "decide", string(root.ID), "--file", "-")
		run(false, string(b), "recheck", string(root.ID), "--file", "-")
		after, err := c.View(ctx, id)
		require.NoError(t, err)
		require.Equal(t, before, after)
		if want == "awaiting human decision" {
			_, err = c.InspectRun(ctx, root.ID, &in)
			require.NoError(t, err)
		}
	}
}

func TestWorkflowPresetHelp(t *testing.T) {
	out, _, err := executeCLI(t, Deps{}, "workflows", "--help")
	require.NoError(t, err)
	help := strings.Join(strings.Fields(out), " ")
	require.NotContains(t, help, "--presets")
}

// Exercise the CLI against the scoped responses captured after host restart.
func TestWorkflowRunEvidence(t *testing.T) {
	dir := os.Getenv("AO_WORKFLOW_TEST_INSPECTIONS")
	if dir == "" {
		t.Skip("workflow-acceptance journeys supplies host responses")
	}
	cfg := setConfigEnv(t)
	for name, reason := range map[string]string{"merge": "Merged automatically by this workflow.", "no-findings": "No briefing was written.", "panel": "lab.general-development@2"} {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(dir, name+"-scoped.json"))
			require.NoError(t, err)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/sessions/demo-1/workflow/run") {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(raw)
			}))
			defer srv.Close()
			require.NoError(t, runfile.Write(cfg.runFile, runfile.Info{PID: os.Getpid(), Port: serverPort(t, srv.URL), StartedAt: time.Now().UTC()}))
			out, stderr, err := executeCLI(t, Deps{}, "workflows", "run", "demo-1")
			require.NoError(t, err, stderr)
			require.Contains(t, out, reason)
			if name == "merge" {
				var run svc.AgentRun
				require.NoError(t, json.Unmarshal([]byte(out), &run))
				var found bool
				for _, step := range run.Steps {
					if step.Merge != nil {
						require.Equal(t, "superseded", step.Status)
						require.Equal(t, flow.MergeAccepted, step.Merge.Response)
						require.True(t, step.Merge.Confirmed)
						found = true
					}
				}
				require.True(t, found)
				require.NotContains(t, out, "github.com")
				require.NotContains(t, out, "effectKey")
			} else if name == "panel" {
				var run svc.AgentRun
				require.NoError(t, json.Unmarshal([]byte(out), &run))
				var states []string
				for _, step := range run.Steps {
					if step.Conversation != "" && step.Round == 2 {
						states = append(states, step.Conversation)
					}
				}
				require.Equal(t, []string{"continued", "continued", "new"}, states)
				require.NotContains(t, out, "agentSession")
				require.NotContains(t, out, "agentRequest")
			} else {
				require.Contains(t, out, "Review the source gaps")
				require.Contains(t, out, "team.comparison@2")
				require.Contains(t, out, "$/0/then/0/call/2/then/0")
				require.NotContains(t, out, "foldable")
				require.NotContains(t, out, "source material")
			}
			require.JSONEq(t, string(raw), out)
		})
	}
}
