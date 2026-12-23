package controllers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	svc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/go-chi/chi/v5"
)

func TestWorkflowCatalogueControl(t *testing.T) {
	ctx := t.Context()
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RepoOriginURL: "https://github.com/org/repo.git", RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	controller := controllers.SessionsController{Workflows: &svc.Coordinator{Store: db}}
	router := chi.NewRouter()
	controller.Register(router)
	edit := func(op string, d flow.Definition, status int, agent bool) flow.Definition {
		t.Helper()
		b, _ := json.Marshal(controllers.WorkflowEdit{Operation: op, Base: domain.ImplementationWorkflow, Definition: d})
		req := httptest.NewRequest("POST", "/projects/demo/workflows", bytes.NewReader(b))
		if agent {
			req = req.WithContext(caller.WithAgentScope(ctx, "agent", "demo"))
		}
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		if rr.Code != status {
			t.Fatalf("%s %d %s", op, rr.Code, rr.Body.String())
		}
		var v flow.Preview
		if status == 200 {
			if err = json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
				t.Fatal(err)
			}
		}
		return v.Definition
	}
	req := httptest.NewRequest("POST", "/sessions/demo-1/workflow/run", strings.NewReader(`{"operation":"recheck"}`))
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req.WithContext(caller.WithAgentScope(ctx, "agent", "demo")))
	if rr.Code != 403 {
		t.Fatal(rr.Code)
	}
	parsed := edit("parse", flow.Definition{Source: "id: team.edit@1\nsteps: []"}, 200, false)
	if parsed.Document != `{"id":"team.edit@1","steps":[]}` {
		t.Fatal(parsed)
	}
	original := edit("copy", flow.Definition{Ref: "team.a@1"}, 200, false)
	renamed := original
	renamed.Source = "apiVersion: ao/v1\nid: team.b@1\nsteps: []\n"
	saved := edit("draft", renamed, 200, false)
	if saved.Ref != "team.b@1" || saved.Revision != 1 {
		t.Fatalf("renamed draft saved as %s revision %d", saved.Ref, saved.Revision)
	}
	edit("draft", renamed, 409, false)
	defs, err := db.WorkflowDefinitions(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	intact := false
	for _, d := range defs {
		if d.Ref == original.Ref {
			intact = d.Revision == original.Revision && d.Source == original.Source
		}
	}
	if !intact {
		t.Fatal("saving renamed YAML modified the original draft")
	}
	d := edit("copy", flow.Definition{Ref: "team.example@1"}, 200, false)
	edit("publish", d, 403, true)
	edit("publish", flow.Definition{Ref: d.Ref, Source: d.Source}, 409, false)
	d = edit("publish", d, 200, false)
	edit("draft", d, 409, false)
	if _, err = db.ResolveWorkflow(ctx, "other", flow.Selection{Ref: d.Ref, Harness: "codex"}); err == nil {
		t.Fatal("cross-project launch")
	}
	if launch, err := db.ResolveWorkflow(ctx, "demo", flow.Selection{Ref: d.Ref, Harness: "codex", Queued: true, Merge: true}); err != nil || launch.Graph == "" {
		t.Fatal(err)
	}
	if owners, err := db.LiveWorkflows(ctx); err != nil || len(owners) != 0 {
		t.Fatal("publication started work", err)
	}
}

// The same changes as the row editor's Replace handler and call picker.
// Published callees and reader profiles must survive a later upgrade.
func TestWorkflowCataloguePanelUpgrade(t *testing.T) {
	ctx := t.Context()
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RepoOriginURL: "https://github.com/org/repo.git", RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	publish := func(d flow.Definition) {
		t.Helper()
		preview, err := db.EditWorkflow(ctx, "demo", "preview", "", d)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := db.EditWorkflow(ctx, "demo", "publish", "", preview.Definition)
		if err != nil || saved.Digest != preview.Digest {
			t.Fatalf("%s: %v", d.Ref, err)
		}
	}
	var design flow.Definition
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref == "team.design-first@1" {
			design = d
		}
		publish(d)
	}
	copy, err := flow.Import(flow.Implementation)
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := flow.Import(flow.ReviewReplacement())
	if err != nil {
		t.Fatal(err)
	}
	copy.Fields["watch"].([]any)[0] = replacement.Fields
	copy.Fields["inputs"].(flow.Record)["plan"] = "Artifact"
	copy.Fields["id"] = "team.implementation@1"
	publish(flow.Definition{Ref: "team.implementation@1", Source: copy.Canonical()})
	caller, err := flow.Import(design.Source)
	if err != nil {
		t.Fatal(err)
	}
	caller.Fields["steps"].([]any)[3].(flow.Record)["call"] = "team.implementation@1"
	caller.Fields["id"] = "team.design-first@2"
	design.Ref = "team.design-first@2"
	design.Source = caller.Canonical()
	publish(design)
	selection := flow.Selection{Ref: design.Ref, Harness: "codex", Queued: true, Merge: true}
	if _, err = db.ResolveWorkflow(ctx, "demo", selection); err == nil {
		t.Fatal("unconfigured profile accepted")
	}
	db.SetWorkflowAgentResolver(func(_ context.Context, _ domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		return flow.TaskAgentSettings{Model: r.Model, Effort: r.Effort, AccountID: "host-account"}, nil
	})
	t.Setenv("AO_WORKFLOW_GITHUB_PRIMARY", "operator")
	launch, err := db.ResolveWorkflow(ctx, "demo", selection)
	if err != nil {
		t.Fatal(err)
	}
	p, err := flow.PinnedImplementation(launch.Graph, launch.Snapshot, design.Ref, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if route, err := p.ReviewRoute([]string{"general-reviewer", "context-reviewer", "spec-reviewer", "security-reviewer"}); route != "ao.reviewTarget" || err != nil {
		t.Fatal(route, err)
	}
	if p.Primary() != "operator" || len(p.Readers()) != 7 {
		t.Fatal(p.Readers())
	}
	enabled := true
	selection.Review = &flow.ReviewerSelection{Worker: "codex", AutoReview: &enabled}
	if _, err = db.ResolveWorkflow(ctx, "demo", selection); err == nil || !strings.Contains(err.Error(), "reviewers[0]") {
		t.Fatal("incompatible roster admitted", err)
	}
	v, err := db.EditWorkflowFor(ctx, "demo", "preview", "", design, selection.Review)
	if err != nil || len(v.Issues) == 0 || !strings.Contains(v.Issues[0], "general-reviewer") {
		t.Fatal(v.Issues, err)
	}
	enabled = false
	if _, err = db.ResolveWorkflow(ctx, "demo", selection); err != nil {
		t.Fatal("Auto Merge enabled review", err)
	}
	enabled = true
	for _, role := range p.PanelRoles() {
		selection.Review.Reviewers = append(selection.Review.Reviewers, domain.ReviewerConfig{Harness: domain.ReviewerHarness(p.Role(role).Harness)})
	}
	if _, err = db.ResolveWorkflow(ctx, "demo", selection); err != nil {
		t.Fatal(err)
	}
	selection.Merge = false
	selection.Review.Reviewers[1].AgentConfig = domain.AgentConfig{Model: "support-model", Effort: "high"}
	saved, err := db.ResolveWorkflow(ctx, "demo", selection)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := flow.Recompile(saved.Graph, saved.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if agent := bound.Role(p.PanelRoles()[1]).Agent; agent == nil || agent.Model != "support-model" || agent.Effort != "high" || agent.AccountID != "host-account" {
		t.Fatalf("lost reviewer settings: %+v", agent)
	}
	selection.Review.Reviewers = selection.Review.Reviewers[:1]
	if _, err = db.ResolveWorkflow(ctx, "demo", selection); err == nil || !strings.Contains(err.Error(), "reviewers[1]") {
		t.Fatal("missing support accepted", err)
	}
	loc := p.Location("$/3/call/watch/review/occurrence/1/call/0/security")
	if len(loc.Calls) != 2 || loc.Branch != "security" || strings.Join(loc.Members, ",") != "general,intent,compliance,security" {
		t.Fatal(loc)
	}
	selection.Merge = true
	selection.Ref = "team.design-first@1"
	old, err := db.ResolveWorkflow(ctx, "demo", selection)
	if err != nil {
		t.Fatal(err)
	}
	native, err := flow.PinnedImplementation(old.Graph, old.Snapshot, selection.Ref, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if route, err := native.ImplementationRoute(); err != nil || route != "ao.reviewBatch" {
		t.Fatal(route, err)
	}
}
