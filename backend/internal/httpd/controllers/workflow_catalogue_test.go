package controllers_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	svc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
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
	rr = httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest("POST", "/projects/demo/workflows", strings.NewReader(`{"operation":"draft","definition":{"ref":"team.invalid@1","presets":[]}}`)))
	require.Equal(t, 400, rr.Code)
	edit("draft", flow.Definition{Ref: "team.invalid@1", Source: "id: team.invalid@1\nroles: {}"}, 409, false)
	parsed := edit("parse", flow.Definition{Source: "id: team.edit@1\nsteps: []"}, 200, false)
	if parsed.Document != `{"id":"team.edit@1","steps":[]}` {
		t.Fatal(parsed)
	}
	// A client can save broken source and resume without an obsolete
	// projection. Saving the repaired, incomplete document needs no compile.
	parsed.Source = "steps: ["
	broken := edit("draft", parsed, 200, false)
	if broken.Document != "" || broken.Source != parsed.Source {
		t.Fatal(broken)
	}
	broken.Source = "# pending\nid: team.edit@1\nsteps: []"
	repaired := edit("draft", broken, 200, false)
	if repaired.Document != parsed.Document || repaired.Source != broken.Source || repaired.Revision != 2 {
		t.Fatal(repaired)
	}
	edit("draft", broken, 409, false)
	edit("validate", repaired, 409, false)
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

// The same changes as the Canvas review replacement and call picker.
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
	controller := controllers.SessionsController{Workflows: &svc.Coordinator{Store: db}}
	router := chi.NewRouter()
	controller.Register(router)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("GET", "/projects/demo/workflows", nil))
	var catalogue controllers.WorkflowCatalogue
	if err := json.Unmarshal(response.Body.Bytes(), &catalogue); err != nil {
		t.Fatal(err)
	}
	if !catalogue.LaunchChecks || !catalogue.LaunchInputs || !catalogue.DelegateReaderKeys {
		t.Fatal("missing task preview capability")
	}
	if len(catalogue.Calls["team.review-panel@1"].Reviewers) != 4 || !catalogue.Calls["team.design-first@1"].Reactive {
		t.Fatal(catalogue.Calls)
	}
	found := false
	for _, contract := range catalogue.Contracts {
		if contract.Name == "ao.submitReview" && contract.Event == "ao.reviewTarget" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing action context")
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
	mobile := httptest.NewRecorder()
	router.ServeHTTP(mobile, httptest.NewRequest("GET", "/projects/demo/workflows?launchOnly=true", nil))
	var choices controllers.WorkflowCatalogue
	require.NoError(t, json.Unmarshal(mobile.Body.Bytes(), &choices))
	panels := map[string]bool{}
	for _, entry := range choices.Definitions {
		panels[entry.Ref] = entry.ReviewPanel
	}
	require.True(t, panels[design.Ref])
	require.False(t, panels[domain.ImplementationWorkflow])
	require.False(t, panels["team.design-first@1"])
	selection := flow.Selection{Ref: design.Ref, Harness: "codex", Queued: true, Merge: true}
	if _, err = db.ResolveWorkflow(ctx, "demo", selection); err == nil {
		t.Fatal("unconfigured profile accepted")
	}
	db.SetWorkflowAgentResolver(func(_ context.Context, _ domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		return flow.TaskAgentSettings{Model: r.Model, Effort: r.Effort, AccountID: "host-account"}, nil
	})
	account := domain.WorkflowPublisher{ID: 1, Login: "operator"}
	calls := 0
	db.SetWorkflowPublisherResolver(func(context.Context) (domain.WorkflowPublisher, error) { calls++; return account, nil })
	library, err := db.EditWorkflow(ctx, "demo", "validate", "", design)
	if err != nil || len(library.Issues) != 0 || len(library.PanelRoles) != 4 || library.WorkflowPublisher != nil || calls != 0 || len(library.Delivery) != 2 || !library.UsesLead {
		t.Fatalf("library validation should describe the panel without a launch roster or publisher: %+v, %v", library, err)
	}
	launch, err := db.ResolveWorkflow(ctx, "demo", selection)
	if err != nil {
		t.Fatal(err)
	}
	p, err := flow.PinnedImplementation(launch.Graph, launch.Snapshot, design.Ref, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if route, err := p.ReviewRoute([]string{"general", "intent", "compliance", "security"}); route != "ao.reviewTarget" || err != nil {
		t.Fatal(route, err)
	}
	if p.Publisher().Approved() || calls != 0 || len(p.Readers()) != 7 {
		t.Fatal(p.Readers())
	}
	if err = db.CheckWorkflowAgents(ctx, p, true); !errors.Is(err, domain.ErrPublisherMissing) {
		t.Fatal("Auto Review enabled without publisher", err)
	}
	enabled := true
	selection.Review = &flow.ReviewerSelection{Worker: "codex", AutoReview: &enabled}
	if _, err = db.ResolveWorkflow(ctx, "demo", selection); err == nil || !strings.Contains(err.Error(), "reviewers[0]") {
		t.Fatal("incompatible roster admitted", err)
	}
	v, err := db.EditWorkflowFor(ctx, "demo", "preview", "", design, selection.Review)
	if err != nil || len(v.Issues) == 0 || !strings.Contains(v.Issues[0], "general") {
		t.Fatal(v.Issues, err)
	}
	enabled = false
	if _, err = db.ResolveWorkflow(ctx, "demo", selection); err != nil {
		t.Fatal("Auto Merge enabled review", err)
	}
	enabled = true
	for _, role := range p.PanelRoles() {
		selection.Review.Reviewers = append(selection.Review.Reviewers, domain.ReviewerConfig{Harness: domain.ReviewerHarness(p.PanelRole(role).Harness)})
	}
	if _, err = db.ResolveWorkflow(ctx, "demo", selection); !errors.Is(err, domain.ErrPublisherMissing) {
		t.Fatal(err)
	}
	v, err = db.EditWorkflowFor(ctx, "demo", "preview", "", design, selection.Review)
	if err != nil || v.WorkflowPublisher == nil || *v.WorkflowPublisher != account {
		t.Fatal(v, err)
	}
	selection.Publisher = v.WorkflowPublisher
	db.SetWorkflowPublisherResolver(func(context.Context) (domain.WorkflowPublisher, error) {
		return domain.WorkflowPublisher{}, errors.New("private credential error")
	})
	blocked, err := db.EditWorkflowFor(ctx, "demo", "preview", "", design, selection.Review)
	if err != nil || blocked.WorkflowPublisher != nil || strings.Join(blocked.Issues, "") != domain.ErrPublisherUnavailable.Error() {
		t.Fatal(blocked.Issues, err)
	}
	if _, err = db.ResolveWorkflow(ctx, "demo", selection); !errors.Is(err, domain.ErrPublisherUnavailable) {
		t.Fatal(err)
	}
	db.SetWorkflowPublisherResolver(func(context.Context) (domain.WorkflowPublisher, error) { calls++; return account, nil })
	for _, queued := range []bool{false, true} {
		launch := selection
		launch.Queued = queued
		if !queued {
			review := *selection.Review
			review.Launch = &flow.LaunchCheck{Task: domain.TaskImplementation, Merge: launch.Merge, PromptProvided: true}
			preview, err := db.EditWorkflowFor(ctx, "demo", "preview", "", design, &review)
			require.NoError(t, err)
			require.Empty(t, preview.Issues)
			require.NotEmpty(t, preview.ReaderKey)
			require.NotNil(t, preview.Panel)
			require.True(t, preview.Panel.Matches)
			require.NotEmpty(t, preview.Panel.Key)
			launch.ReviewedAutomation = true
			launch.ReaderKey, launch.PanelKey, launch.Publisher = preview.ReaderKey, preview.Panel.Key, preview.WorkflowPublisher
		}
		account.ID = 2
		if _, err = db.ResolveWorkflow(ctx, "demo", launch); !errors.Is(err, domain.ErrPublisherChanged) {
			t.Fatal("accepted changed account", err)
		}
		account.ID = 1
		selected, err := db.ResolveWorkflow(ctx, "demo", launch)
		if err != nil {
			t.Fatal(err)
		}
		approved, err := flow.Recompile(selected.Graph, selected.Snapshot)
		if err != nil || approved.Publisher() != account {
			t.Fatal(approved.Publisher(), err)
		}
	}
	t.Run("queue approval and admission", func(t *testing.T) {
		now := time.Now()
		if err := db.EnsureWorkQueue(ctx, "demo", "lane", now); err != nil {
			t.Fatal(err)
		}
		q, _, err := db.GetWorkQueue(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.SetWorkQueueRunning(ctx, "demo", q.Revision, true, "ready", now); err != nil {
			t.Fatal(err)
		}
		reviewers := selection.Review.Reviewers
		settings := domain.WorkQueueSettings{WorkflowRef: design.Ref, WorkflowPublisher: v.WorkflowPublisher, AutoReview: true, AutoMerge: true, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat, Reviewer: reviewers[0], AdditionalReviewers: reviewers[1:]}
		before := calls
		item, err := db.CreateWorkQueueItem(ctx, domain.WorkQueueItem{ProjectID: "demo", LaneID: "lane", ID: "draft", Draft: true, Prompt: "brief", Settings: settings, CreatedAt: now, CreationHash: "fixture"})
		if err != nil || item.Settings.WorkflowPublisher != nil || calls != before {
			t.Fatal("draft acquired account", err)
		}
		item.Draft = false
		if err = db.EditWorkQueueItem(ctx, item); !errors.Is(err, domain.ErrPublisherMissing) {
			t.Fatal(err)
		}
		item.Settings.WorkflowPublisher = v.WorkflowPublisher
		account.ID = 2
		if err = db.EditWorkQueueItem(ctx, item); !errors.Is(err, domain.ErrPublisherChanged) {
			t.Fatal(err)
		}
		account.ID = 1
		if err = db.EditWorkQueueItem(ctx, item); err != nil {
			t.Fatal(err)
		}
		item, _, err = db.GetWorkQueueItem(ctx, item.ID)
		if err != nil || item.Settings.WorkflowPublisher == nil || *item.Settings.WorkflowPublisher != account {
			t.Fatal("approval lost", err)
		}
		if _, err = db.EditWorkflow(ctx, "demo", "draft", "", flow.Definition{
			Ref: "team.implementation@2", Source: "id: team.implementation@2\nsteps: []",
		}); err != nil {
			t.Fatal(err)
		}
		account.ID = 2
		if _, claimed, err := db.ClaimWorkQueueItem(ctx, "demo", "attempt", "dispatch", now); err != nil || claimed {
			t.Fatal("admitted wrong publisher", err)
		}
		blocked, _, err := db.GetWorkQueueItem(ctx, item.ID)
		if err != nil || !strings.Contains(blocked.Error, "Restore the approved account") || blocked.Settings.WorkflowSnapshot != item.Settings.WorkflowSnapshot {
			t.Fatal(blocked.Error, err)
		}
		account.ID = 1
		if err = db.EditWorkQueueItem(ctx, blocked); err != nil {
			t.Fatal(err)
		}
		admitted, claimed, err := db.ClaimWorkQueueItem(ctx, "demo", "attempt", "dispatch", now)
		if err != nil || !claimed || admitted.Settings.WorkflowSnapshot != item.Settings.WorkflowSnapshot {
			t.Fatal("failed to admit original selection", err)
		}

		t.Run("withdrawal discards publisher consent", func(t *testing.T) {
			actor, err := db.CreateSession(ctx, domain.SessionRecord{ProjectID: "demo", Kind: domain.KindWorker, CreatedAt: now, UpdatedAt: now})
			require.NoError(t, err)
			pending, err := db.CreateWorkQueueItem(ctx, domain.WorkQueueItem{ProjectID: "demo", LaneID: "lane", ID: "withdraw", Prompt: "brief", Settings: settings, CreatedAt: now, CreationHash: "withdraw"})
			require.NoError(t, err)
			require.NotNil(t, pending.Settings.WorkflowPublisher)
			pending.Draft = true
			before := calls
			require.NoError(t, db.TransitionWorkQueueDraft(ctx, &pending, actor.ID))
			require.Equal(t, before, calls)
			draft, _, err := db.GetWorkQueueItem(ctx, pending.ID)
			require.NoError(t, err)
			require.True(t, draft.Draft)
			require.Nil(t, draft.Settings.WorkflowPublisher)
			require.Empty(t, draft.Settings.WorkflowSnapshot)
			draft.Draft = false
			require.ErrorIs(t, db.TransitionWorkQueueDraft(ctx, &draft, actor.ID), domain.ErrPublisherMissing)
		})
	})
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
	if agent := bound.PanelRole(p.PanelRoles()[1]).Agent; agent == nil || agent.Model != "support-model" || agent.Effort != "high" || agent.AccountID != "host-account" {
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
	before := calls
	old, err := db.ResolveWorkflow(ctx, "demo", selection)
	if calls != before {
		t.Fatal("native workflow looked up a publisher")
	}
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

func TestWorkflowPublisherDirectLaunch(t *testing.T) {
	svc := newFakeSessionService()
	router := chi.NewRouter()
	(&controllers.SessionsController{Svc: svc}).Register(router)
	for _, test := range []struct {
		path, fields string
		status       int
	}{
		{"/sessions", `"kind":"worker","harness":"codex","prompt":"fix"`, 201},
		{"/orchestrators/delegate", `"agent":"codex","brief":"fix"`, 202},
	} {
		body := `{"projectId":"ao","workflowRef":"team.build@1","workflowReaderKey":"readers","workflowPanelKey":"checked","workflowPublisher":{"id":42,"login":"operator"},` + test.fields + `}`
		keyOnly := strings.Replace(body, `"workflowPublisher":{"id":42,"login":"operator"},`, "", 1)
		req := httptest.NewRequest("POST", test.path, strings.NewReader(keyOnly))
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req.WithContext(caller.WithAgentScope(t.Context(), "agent", "ao")))
		if rr.Code != 403 {
			t.Fatal("agent could select a panel", rr.Code)
		}
		req = httptest.NewRequest("POST", test.path, strings.NewReader(body))
		rr = httptest.NewRecorder()
		router.ServeHTTP(rr, req.WithContext(caller.WithAgentScope(t.Context(), "agent", "ao")))
		if rr.Code != 403 {
			t.Fatal("agent could confirm publisher", rr.Code)
		}
		rr = httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("POST", test.path, strings.NewReader(body)))
		if rr.Code != test.status {
			t.Fatal(rr.Code, rr.Body.String())
		}
	}
	require.Equal(t, "readers", svc.lastSpawn.WorkflowReaderKey)
	require.Equal(t, "readers", svc.delegationInput.WorkflowReaderKey)
	if svc.lastSpawn.WorkflowPanelKey != "checked" || svc.delegationInput.WorkflowPanelKey != "checked" {
		t.Fatal("lost panel confirmation")
	}
	for _, publisher := range []*domain.WorkflowPublisher{svc.lastSpawn.WorkflowPublisher, svc.delegationInput.WorkflowPublisher} {
		if publisher == nil || publisher.ID != 42 || publisher.Login != "operator" {
			t.Fatal("publisher lost", publisher)
		}
	}
}

func TestWorkflowEditorRoundTrip(t *testing.T) {
	ctx := t.Context()
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	db.SetWorkflowAgentResolver(func(_ context.Context, _ domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		return flow.TaskAgentSettings{Model: r.Model, Effort: r.Effort, AccountID: "fixture"}, nil
	})
	edit := func(op string, d flow.Definition) flow.Definition {
		t.Helper()
		v, err := db.EditWorkflow(ctx, "demo", op, "", d)
		if err != nil || len(v.Issues) != 0 {
			t.Fatalf("%s %s: %v %v", op, d.Ref, err, v.Issues)
		}
		return v.Definition
	}
	fixtures := append(flow.Builtins(), flow.ExampleDefinitions()...)
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref == "team.review-panel@1" {
			d.Source = strings.NewReplacer(
				d.Ref, "team.custom@1",
				"agent: security", "agent: specialist",
				"agents:", `agents:
  specialist:
    harness: codex
    model: custom
    effort: high
    instructions: Assess this change.
    inputs: {pr: PullRequest}
    returns: ReviewResult`).Replace(d.Source)
			fixtures = append(fixtures, d)
		}
	}
	for _, d := range fixtures {
		if d.Published {
			d.Source = strings.Replace(d.Source, d.Ref, strings.Replace(d.Ref, "ao.", "team.", 1), 1)
		}
		initial := edit("parse", d)
		initial.Source = "# draft\n" + initial.Source
		draft := edit("draft", initial)
		if draft.Source != initial.Source || draft.Revision != 1 {
			t.Fatal(draft)
		}
		validated := edit("validate", draft)
		again := edit("parse", validated)
		if again.Document != initial.Document {
			t.Fatalf("changed on import: %s", initial.Ref)
		}
		published := edit("publish", draft)
		if !published.Published || published.Revision != 2 {
			t.Fatal(published)
		}
		if _, err := db.EditWorkflow(ctx, "demo", "publish", "", draft); err == nil {
			t.Fatal("stale publication succeeded")
		}
		// The same display name is legal for independent identities. Compare
		// the stored bytes and compiled call graph, including the
		// caller with its nested specification and the custom reader roles.
		before, err := db.WorkflowDefinitions(ctx, "demo")
		require.NoError(t, err)
		preview, err := flow.InspectDefinition(published, before, "")
		require.NoError(t, err)
		_, err = db.ManageWorkflow(ctx, "demo", flow.LibraryRequest{
			Action: "details", Ref: published.Ref, Generation: published.Family.Generation, Revision: published.Revision,
			Details: &flow.Details{Name: "Implementation", Description: "A project copy"},
		})
		require.NoError(t, err)
		definitions, err := db.WorkflowDefinitions(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for index, stored := range definitions {
			if stored.Ref == initial.Ref {
				require.Equal(t, before[index].Source, stored.Source)

				after, e := flow.InspectDefinition(stored, definitions, "")
				require.NoError(t, e)
				require.Equal(t, preview.Calls, after.Calls)
				require.Equal(t, preview.Digest, after.Digest)
				found = stored.Published && edit("parse", stored).Document == initial.Document
			}
		}
		if !found {
			t.Fatalf("lost published settings for %s", initial.Ref)
		}
	}
}

func TestWorkflowLibraryControl(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := sqlite.Open(dir)
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RegisteredAt: time.Now()}))
	controller := controllers.SessionsController{Workflows: &svc.Coordinator{Store: db}}
	router := chi.NewRouter()
	controller.Register(router)
	const path = "/projects/demo/workflows"
	request := func(ctx context.Context, in flow.LibraryRequest, status int) flow.Usage {
		t.Helper()
		data, e := json.Marshal(in)
		require.NoError(t, e)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, path+"/manage", bytes.NewReader(data)).WithContext(ctx))
		require.Equal(t, status, response.Code, response.Body.String())
		var usage flow.Usage
		if status == 200 {
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &usage))
		}
		return usage
	}
	list := func(query string) controllers.WorkflowCatalogue {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path+query, nil))
		var catalogue controllers.WorkflowCatalogue
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &catalogue))
		return catalogue
	}
	require.NoError(t, db.UpsertProject(ctx, domain.ProjectRecord{ID: "other", Path: t.TempDir(), RegisteredAt: time.Now()}))
	raw, err := sql.Open("sqlite", filepath.Join(dir, "ao.db"))
	require.NoError(t, err)
	defer raw.Close()
	_, err = raw.Exec("INSERT INTO removed_workflow_versions VALUES('demo','team.build@2'),('other','team.private@1')")
	require.NoError(t, err)
	for _, query := range []string{"", "?includeArchived=true"} {
		require.Equal(t, []string{"team.build@2"}, list(query).Reserved)
	}
	req := flow.LibraryRequest{Revision: 1, Generation: 1, Action: "details", Details: &flow.Details{Name: "Implementation"}}
	for _, d := range append(flow.Builtins(), flow.ExampleDefinitions()...) {
		req.Ref = d.Ref
		for _, action := range []string{"archive", "details", "deleteDraft", "deletePermanently", "restore"} {
			req.Action = action
			request(ctx, req, 409)
		}
	}
	const ref = "team.specification@1"
	var specification flow.Definition
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref == ref {
			specification = d
		}
		_, e := db.EditWorkflow(ctx, "demo", "publish", "", d)
		require.NoError(t, e)
	}
	second := strings.ReplaceAll(specification.Source, ref, "team.specification@2")
	_, err = db.EditWorkflow(ctx, "demo", "publish", "", flow.Definition{Ref: "team.specification@2", Source: second})
	require.NoError(t, err)
	req.Ref, req.Generation, req.Action = ref, 2, "details"
	request(caller.WithAgentScope(ctx, "agent", "demo"), req, 403)
	for _, name := range []string{"", " \n ", strings.Repeat("界", 91)} {
		req.Details.Name = name
		request(ctx, req, 409)
	}
	req.Details = &flow.Details{Name: "Implementation", Description: strings.Repeat("x", 301)}
	request(ctx, req, 409)
	req.Details.Description = "Review · 仕様 <plan>"
	request(ctx, req, 200)
	request(ctx, req, 409)
	req.Generation++
	req.Action = "archive"
	request(ctx, req, 200)
	req.Generation++
	req.Action = "assess"
	usage := request(ctx, req, 200)
	require.Equal(t, 2, usage.Versions)
	require.Contains(t, usage.Uses, "Workflow · team.design-first@1")
	require.Empty(t, usage.Uncertain)
	active := list("")
	require.Empty(t, active.Archived)
	require.NotContains(t, active.Calls, ref)
	for _, d := range active.Definitions {
		require.NotEqual(t, "team.specification", flow.FamilyID(d.Ref))
	}
	catalogue := list("?includeArchived=true")
	require.Len(t, catalogue.Archived, 2)
	for _, d := range catalogue.Archived {
		require.Equal(t, req.Details.Name, d.Family.Name)
		require.Equal(t, req.Details.Description, d.Family.Description)
		require.NotContains(t, catalogue.Calls, d.Ref)
		require.Contains(t, catalogue.ArchivedCalls, d.Ref)
	}
	require.Contains(t, catalogue.Calls, "team.design-first@1")
	req.Action = "deletePermanently"
	request(ctx, req, 409)
	req.Action = "restore"
	request(ctx, req, 200)
	require.Empty(t, list("?includeArchived=true").Archived)
	require.Contains(t, list("").Calls, ref)
}

func TestWorkflowAgentBoundary(t *testing.T) {
	ctx, now := t.Context(), time.Now().UTC()
	db := sqlitetest.MustOpen(t)
	require.NoError(t, db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RegisteredAt: now, Config: domain.ProjectConfig{AutoReview: true}}))
	actor, err := db.CreateSession(ctx, domain.SessionRecord{ProjectID: "demo", Kind: domain.KindWorker, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	id := string(actor.ID)
	c := &svc.Coordinator{Store: db}
	router := chi.NewRouter()
	router.Use(caller.Middleware)
	(&controllers.SessionsController{Workflows: c}).Register(router)
	agent := caller.WithAgentIdentity(ctx, id, "demo", actor.CreatedAt.UTC().Format(time.RFC3339Nano))
	call := func(ctx context.Context, method, path, header, body string, status int) string {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		r.Header.Set(caller.Header, header)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	const project = "/projects/demo/workflows"
	const draft = `{"operation":"draft","definition":{"ref":"team.new@1","source":"id: team.new@1"}}`
	call(ctx, "POST", project, id, draft, 403)
	call(agent, "POST", project, "other", draft, 403)
	call(agent, "POST", project+"/activity", id, `{"ref":"ao.implementation@1","runs":true}`, 403)
	call(ctx, "POST", project+"/activity", id, `{"ref":"ao.implementation@1","runs":true}`, 403)
	call(agent, "POST", project+"/manage", id, `{"action":"deleteDraft"}`, 403)
	call(agent, "GET", project+"?includeArchived=true", id, "", 403)
	call(agent, "POST", "/projects/other/workflows", id, draft, 403)
	call(agent, "GET", "/projects/other/workflows", id, "", 403)
	call(agent, "GET", project+"?ref=team.new@1&ref=team.other@1", id, "", 403)
	call(agent, "POST", "/sessions/"+id+"/workflow/run", id, `{"choice":"approve"}`, 403)
	call(agent, "POST", "/sessions/"+id+"/workflow/run", id, `{"operation":"recheck"}`, 403)
	call(agent, "GET", "/sessions/"+id+"/workflow/run", id, `{"choice":"approve"}`, 403)
	for _, op := range []string{"publish", "delete", "archive", "restore", "simulate", "parse", "approve", "future"} {
		call(agent, "POST", project, id, strings.Replace(draft, "draft", op, 1), 403)
	}
	for _, field := range []string{`"family":{}`, `"initialDetails":{}`, `"published":false`, `"document":"{}"`, `"presets":null`, `"taskType":"planning"`, `"presets":[{"account":"other"}]`} {
		call(agent, "POST", project, id, strings.Replace(draft, `"ref"`, field+`,"ref"`, 1), 403)
	}
	for _, field := range []string{`"review":{}`, `"workflowPublisher":{}`, `"actor":"someone"`, `"operation":"preview"`} {
		call(agent, "POST", project, id, strings.Replace(draft, `"definition"`, field+`,"definition"`, 1), 403)
	}
	require.NotContains(t, call(agent, "GET", project, id, "", 200), "team.new")
	// A pinned panel must compile even on a host with no usable launch accounts.
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref == "team.review-panel@1" {
			pub, err := db.EditWorkflow(ctx, "demo", "publish", "", d)
			require.NoError(t, err)
			// Archived dependencies still compile by exact ref. They are
			// neither discoverable publications nor selectable bases.
			_, err = db.ManageWorkflow(ctx, "demo", flow.LibraryRequest{Action: "archive", Ref: d.Ref, Revision: pub.Definition.Revision, Generation: pub.Definition.Family.Generation})
			require.NoError(t, err)
			call(agent, "GET", project+"?ref="+d.Ref, id, "", 409)
			call(agent, "POST", project, id, `{"operation":"copy","base":"team.review-panel@1","definition":{"ref":"team.duplicate@1"}}`, 409)
		}
	}
	doc, err := flow.Import(flow.Implementation)
	require.NoError(t, err)
	replacement, err := flow.Import(flow.ReviewReplacement())
	require.NoError(t, err)
	doc.Fields["watch"].([]any)[0] = replacement.Fields
	doc.Fields["inputs"].(flow.Record)["plan"] = "Artifact"
	doc.Fields["id"] = "team.panel@1"
	db.SetWorkflowPublisherResolver(func(context.Context) (domain.WorkflowPublisher, error) {
		t.Fatal("publisher lookup")
		return domain.WorkflowPublisher{}, nil
	})
	db.SetWorkflowAgentResolver(func(context.Context, domain.ProjectID, flow.Role) (flow.TaskAgentSettings, error) {
		t.Fatal("host account lookup")
		return flow.TaskAgentSettings{}, nil
	})
	source := doc.Canonical()
	b, err := json.Marshal(flow.AgentEdit{Operation: "preview", Definition: flow.AgentDocument{Ref: "team.panel@1", Source: &source}})
	require.NoError(t, err)
	result := call(agent, "POST", project, id, string(b), 200)
	var v svc.StructuralPreview
	require.NoError(t, json.Unmarshal([]byte(result), &v))
	require.Len(t, v.PanelRoles, 4)
	require.Contains(t, v.Calls, "team.review-panel@1")
	require.NotEmpty(t, v.LaunchChecks)
	for _, field := range []string{"workflowPublisher", "accountId", `"panel"`, `"key"`} {
		require.NotContains(t, result, field)
	}
	require.NotContains(t, call(agent, "GET", project, id, "", 200), "team.panel@1")
}

func TestWorkflowTemplateLibraryControl(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db := sqlitetest.MustOpenAt(t, dir)
	require.NoError(t, db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: dir, RegisteredAt: time.Now()}))
	router := chi.NewRouter()
	(&controllers.SessionsController{Workflows: &svc.Coordinator{Store: db}}).Register(router)
	request := func(ctx context.Context, in flow.TemplateRequest, status int) flow.TemplateResponse {
		t.Helper()
		data, e := json.Marshal(in)
		require.NoError(t, e)
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequestWithContext(ctx, http.MethodPost, "/projects/demo/workflows/templates", bytes.NewReader(data)))
		require.Equal(t, status, rr.Code, rr.Body.String())
		var out flow.TemplateResponse
		if status == 200 {
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
		}
		return out
	}
	const ref = "team.report@1"
	const source = `{apiVersion: ao/v1, id: team.report@1, instructions: Summarize, harness: codex, model: default, effort: default, inputs: {}, returns: Text}`
	publish := flow.TemplateRequest{Operation: "publish", Ref: ref, Source: source}
	request(caller.WithAgentScope(ctx, "agent", "demo"), publish, 403)
	request(ctx, flow.TemplateRequest{Operation: "draft", Ref: "ao.report@1", Source: source}, 409)
	published := request(ctx, publish, 200).Template
	_, err := db.EditWorkflow(ctx, "demo", "draft", "", flow.Definition{Ref: ref, Source: "id: " + ref})
	require.Error(t, err)
	duplicate := flow.TemplateRequest{Operation: "duplicate", Base: ref, Ref: "team.copy@1"}
	copy := request(ctx, duplicate, 200).Template
	require.False(t, copy.Published)
	require.Contains(t, copy.Source, duplicate.Ref)
	discard := flow.TemplateRequest{Operation: "discard", Ref: copy.Ref, Revision: copy.Revision, Generation: copy.Generation}
	request(ctx, discard, 200)
	newer := request(ctx, duplicate, 200).Template
	require.Greater(t, newer.Revision, copy.Revision)
	request(ctx, discard, 409)
	archive := flow.TemplateRequest{Operation: "archive", Ref: ref, Revision: published.Revision, Generation: published.Generation}
	archived := request(ctx, archive, 200).Template
	request(ctx, archive, 409)
	request(ctx, flow.TemplateRequest{Operation: "restore", Ref: ref, Revision: archived.Revision, Generation: archived.Generation}, 200)
	const use = `apiVersion: ao/v1
id: team.work@1
agents:
  analyst: {template: team.report@1}
inputs: {}
outputs: {text: Text}
steps:
  - {id: first, agent: analyst, prompt: One, session: fresh, with: {}, returns: Text}
  - {id: second, agent: analyst, prompt: Two, session: fresh, with: {}, returns: Text}
  - end: {text: $second}`
	saved, e := db.EditWorkflow(ctx, "demo", "draft", "", flow.Definition{Ref: "team.work@1", Source: use})
	require.NoError(t, e)
	require.Contains(t, saved.Definition.Document, ref)
	preview, e := db.EditWorkflow(ctx, "demo", "preview", "", saved.Definition)
	require.NoError(t, e)
	require.Len(t, preview.Readers, 1)
	require.Len(t, preview.Assignments, 2)
	require.NotEqual(t, preview.Assignments[0].Path, preview.Assignments[1].Path)
	_, e = db.EditWorkflow(ctx, "demo", "draft", "", flow.Definition{Ref: "team.broken@1", Source: "steps: ["})
	require.NoError(t, e)
	uses := request(ctx, flow.TemplateRequest{Operation: "uses", Ref: ref}, 200)
	require.Len(t, uses.Uses, 2)
	require.Equal(t, []string{"team.broken@1"}, uses.Uncertain)
	require.Equal(t, "second", uses.Uses[1].Step)
	require.False(t, uses.Uses[1].Published)
}

type noSimulationAgent struct{ t *testing.T }

func (a noSimulationAgent) SubmitWorkflowAgent(context.Context, coordination.Input) (domain.CoordinationWork, error) {
	a.t.Fatal("simulation attempted to start an agent")
	return domain.CoordinationWork{}, nil
}

// Live integrations are absent or fail on first use. A second, fixed SQLite
// connection observes commits across every table, including the journal,
// spend, task, queue, conversation and catalogue tables.
func TestWorkflowSimulationIsolation(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db := sqlitetest.MustOpenAt(t, dir)
	require.NoError(t, db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: filepath.Join(dir, "absent"), RegisteredAt: time.Now()}))
	router := chi.NewRouter()
	db.SetWorkflowAgentResolver(func(context.Context, domain.ProjectID, flow.Role) (flow.TaskAgentSettings, error) {
		t.Fatal("simulation attempted credential resolution")
		return flow.TaskAgentSettings{}, nil
	})
	db.SetWorkflowPublisherResolver(func(context.Context) (domain.WorkflowPublisher, error) {
		t.Fatal("simulation attempted publisher resolution")
		return domain.WorkflowPublisher{}, nil
	})
	(&controllers.SessionsController{Workflows: &svc.Coordinator{Store: db, Agents: noSimulationAgent{t}, Human: func(context.Context, svc.Run) (string, error) {
		t.Fatal("simulation attempted a real gate")
		return "", nil
	}, Reviewers: func(context.Context, domain.SessionID) (domain.TaskReviewerSettings, error) {
		t.Fatal("simulation requested a live roster")
		return domain.TaskReviewerSettings{}, nil
	}}}).Register(router)
	raw, err := sql.Open("sqlite", filepath.Join(dir, "ao.db"))
	require.NoError(t, err)
	defer raw.Close()
	conn, err := raw.Conn(ctx)
	require.NoError(t, err)
	defer conn.Close()
	version := func() int64 {
		var v int64
		require.NoError(t, conn.QueryRowContext(ctx, "PRAGMA data_version").Scan(&v))
		return v
	}
	before := version()
	db.SetWriteLockObserver(func(caller string, _ time.Duration) { t.Errorf("unexpected write lock: %s", caller) })
	request := func(ctx context.Context, project string, body []byte, status int) flow.SimulationTrace {
		t.Helper()
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequestWithContext(ctx, http.MethodPost, "/projects/"+project+"/workflows/simulate", bytes.NewReader(body)))
		require.Equal(t, status, rr.Code, rr.Body.String())
		require.Equal(t, before, version())
		var trace flow.SimulationTrace
		if status == 200 {
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &trace))
		}
		return trace
	}
	in := flow.SimulationRequest{Source: flow.Implementation, Published: domain.ImplementationWorkflow, Prompt: "example"}
	encode := func() []byte { b, err := json.Marshal(in); require.NoError(t, err); return b }
	request(caller.WithAgentScope(ctx, "worker", "demo"), "demo", encode(), 403)
	request(ctx, "other", encode(), 409)
	request(ctx, "demo", []byte(`{"receipt":"real"}`), 400)
	request(ctx, "demo", []byte(`{"source":"a","source":"b"}`), 400)
	request(ctx, "demo", bytes.Repeat([]byte(" "), 769<<10), 400)
	for example, status := range map[string]string{
		"Cancel after starting": "cancelled", "Failed check, correction and confirmed merge": "success", "Failed check · merge unconfirmed": "unanswered",
	} {
		in.Scenario = example
		v := request(ctx, "demo", encode(), 200)
		require.Equal(t, status, v.Status)
		if status == "success" {
			var merge, confirmation int
			for i, s := range v.Steps {
				if s.Title == "Would merge" {
					merge = i
				}
				if s.Title == "Sample confirmation" && s.Detail == "ao.merge" {
					confirmation = i
				}
			}
			require.Positive(t, merge)
			require.Greater(t, confirmation, merge)
		}
	}
	in = flow.SimulationRequest{Source: flow.ExampleDefinitions()[0].Source, Prompt: "Check the draft"}
	require.Equal(t, "success", request(ctx, "demo", encode(), 200).Status)
	in.Files = []string{"/etc/passwd"}
	require.Equal(t, "invalid", request(ctx, "demo", encode(), 200).Status)
	in.Source = "steps: ["
	request(ctx, "demo", encode(), 409)
	require.NoDirExists(t, filepath.Join(dir, "absent"))
}

func TestWorkflowSimulationPublishedCatalogue(t *testing.T) {
	ctx := t.Context()
	db := sqlitetest.MustOpen(t)
	require.NoError(t, db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RegisteredAt: time.Now()}))
	project := flow.ExampleDefinitions()[0]
	preview, err := db.EditWorkflow(ctx, "demo", "preview", "", project)
	require.NoError(t, err)
	_, err = db.EditWorkflow(ctx, "demo", "publish", "", preview.Definition)
	require.NoError(t, err)
	router := chi.NewRouter()
	(&controllers.SessionsController{Workflows: &svc.Coordinator{Store: db}}).Register(router)
	const path = "/projects/demo/workflows"
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
	require.Equal(t, 200, response.Code)
	var catalogue controllers.WorkflowCatalogue
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &catalogue))
	sources := map[string]string{}
	for _, d := range catalogue.Definitions {
		if d.Published {
			sources[d.Ref] = d.Source
		}
	}
	for _, ref := range []string{project.Ref, domain.ImplementationWorkflow} {
		t.Run(ref, func(t *testing.T) {
			source := sources[ref]
			require.NotEmpty(t, source)
			post := func(source string, status int) flow.SimulationTrace {
				t.Helper()
				body, err := json.Marshal(flow.SimulationRequest{Source: source, Published: ref, Prompt: "test"})
				require.NoError(t, err)
				rr := httptest.NewRecorder()
				router.ServeHTTP(rr, httptest.NewRequest("POST", path+"/simulate", bytes.NewReader(body)))
				require.Equal(t, status, rr.Code, rr.Body.String())
				var v flow.SimulationTrace
				if status == 200 {
					require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &v))
				}
				return v
			}
			trace := post(source, 200)
			require.Equal(t, ref, trace.Graph.Root)
			doc, err := flow.Import(source)
			require.NoError(t, err)
			require.Equal(t, trace, post(doc.Canonical(), 200))
			doc.Fields["inputs"].(flow.Record)["extra"] = "Text?"
			post(doc.Canonical(), 409)
		})
	}
}

func TestWorkflowInputPreviewPinnedAssignment(t *testing.T) {
	ctx := t.Context()
	db := sqlitetest.MustOpen(t)
	require.NoError(t, db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RegisteredAt: time.Now()}))
	router := chi.NewRouter()
	(&controllers.SessionsController{Workflows: &svc.Coordinator{Store: db, Agents: noSimulationAgent{t}}}).Register(router)
	const path = "/projects/demo/workflows"
	edit := func(body controllers.WorkflowEdit, status int) flow.Preview {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("POST", path, bytes.NewReader(data)))
		require.Equal(t, status, w.Code, w.Body.String())
		var result flow.Preview
		if status == 200 {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		}
		return result
	}
	const id = "lab.research-brief@3"
	source, err := os.ReadFile("../../workflow/testdata/workflows-ui30-launch.yaml")
	require.NoError(t, err)
	d := flow.Definition{Ref: id, Source: string(source)}
	validate := edit(controllers.WorkflowEdit{Operation: "validate", Definition: d}, 200)
	require.Equal(t, "briefing", validate.Definition.Deliverable)
	require.Empty(t, validate.InputIssues)
	require.Equal(t, 2, *validate.Definition.Requirements["documents"].MinItems)
	published := edit(controllers.WorkflowEdit{Operation: "publish", Definition: d}, 200)
	require.Equal(t, validate.Definition.Requirements, published.Definition.Requirements)
	// A phone needs only pinned launch metadata, never the editor sources.
	compact := httptest.NewRecorder()
	router.ServeHTTP(compact, httptest.NewRequest("GET", path+"?launchOnly=true", nil))
	require.Equal(t, 200, compact.Code)
	var choices controllers.WorkflowCatalogue
	require.NoError(t, json.Unmarshal(compact.Body.Bytes(), &choices))
	require.Empty(t, choices.Examples)
	require.Empty(t, choices.Templates)
	found := false
	for _, entry := range choices.Definitions {
		require.True(t, entry.Published)
		require.NotEmpty(t, entry.TaskType)
		require.Empty(t, entry.Source)
		require.Empty(t, entry.Document)
		if entry.Ref == id {
			found = true
			require.Equal(t, 2, *entry.Requirements["documents"].MinItems)
		}
	}
	require.True(t, found)
	require.True(t, choices.LaunchChecks && choices.LaunchInputs)
	require.False(t, choices.DelegateReaderKeys)
	const settings = `{"taskType":"planning","queued":false,"autoMerge":false,"draft":false,`
	for _, launch := range []string{
		`null`, `{}`, `[]`, settings + `"hasFiles":true}`, settings + `"hasFiles":false}`,
		settings + `"hasFiles":true,"fileCount":1,"promptProvided":true}`,
		settings + `"fileCount":-1,"promptProvided":true}`, settings + `"fileCount":9,"promptProvided":true}`,
		settings + `"fileCount":1.5,"promptProvided":true}`, settings + `"fileCount":1,"fileCount":2,"promptProvided":true}`,
		settings + `"FileCount":1,"promptProvided":true}`, settings + `"fileCount":"2","promptProvided":true}`,
		settings + `"fileCount":2,"promptProvided":"false"}`,
	} {
		data := `{"operation":"preview","definition":{"ref":"` + id + `"},"launch":` + launch + `}`
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(data)))
		require.Equal(t, 400, w.Code, launch)
		require.Contains(t, w.Body.String(), "INVALID_WORKFLOW")
		require.Contains(t, w.Body.String(), "fileCount")
		require.Contains(t, w.Body.String(), "promptProvided")
	}
	structural := edit(controllers.WorkflowEdit{Operation: "preview", Definition: d}, 200)
	require.Empty(t, structural.InputIssues)
	require.Empty(t, structural.ReaderKey)
	edit(controllers.WorkflowEdit{Operation: "validate", Definition: d, Launch: &flow.LaunchCheck{}}, 400)
	// A submitted document or claimed contract cannot change the published pin.
	d.Source = strings.Replace(d.Source, "minItems: 2", "minItems: 0", 1)
	for _, queued := range []bool{false, true} {
		check := &flow.LaunchCheck{Task: domain.TaskPlanning, Queued: queued}
		req := controllers.WorkflowEdit{Operation: "preview", Definition: d, Launch: check}
		v := edit(req, 200)
		require.Equal(t, id, v.Definition.Ref)
		require.Len(t, v.InputIssues, 2)
		require.Equal(t, "$.inputs.documents", v.InputIssues[0].Path)
		require.Equal(t, "non_blank", v.InputIssues[1].Code)
		check.PromptProvided = true
		check.FileCount = 1
		v = edit(req, 200)
		require.Len(t, v.InputIssues, 1)
		require.Equal(t, 2, *v.InputIssues[0].Minimum)
		require.Equal(t, 1, *v.InputIssues[0].Actual)
		check.FileCount = 2
		require.Empty(t, edit(req, 200).InputIssues)
		check.FileCount = 8
		require.Empty(t, edit(req, 200).InputIssues)
		check.FileCount, check.Draft = 1, queued
		require.Len(t, edit(req, 200).InputIssues, 1)
		_, err := db.ResolveWorkflow(ctx, "demo", flow.Selection{Ref: id, Task: domain.TaskPlanning, Harness: "codex", Assign: true, Prompt: "compare", Queued: queued})
		require.ErrorContains(t, err, "Add 2 more files")
	}
	// An older launcher may still submit a stale single-file document
	// and a claimed choice. Resolve the actual published contract.
	const multi = "lab.analysis@3"
	d.Source = strings.NewReplacer(id, multi, "outputs: {briefing:", "outputs: {appendix: Artifact, briefing:", "end: {briefing:", "end: {appendix: $report, briefing:").Replace(d.Source)
	d.Ref = multi
	d.Deliverable = "briefing"
	v := edit(controllers.WorkflowEdit{Operation: "publish", Definition: d}, 200)
	require.True(t, v.Definition.NeedsDeliverable)
	require.Empty(t, v.Definition.Deliverable)
	require.Empty(t, v.Definition.TaskType)
	d.Source = "deliverable: briefing\n" + d.Source
	for _, queued := range []bool{false, true} {
		check := &flow.LaunchCheck{Task: domain.TaskPlanning, Queued: queued}
		edit(controllers.WorkflowEdit{Operation: "preview", Definition: d, Launch: check}, 409)
	}
	owners, err := db.LiveWorkflows(ctx)
	require.NoError(t, err)
	require.Empty(t, owners)
}

func TestWorkflowStandaloneImplementationPreview(t *testing.T) {
	db := sqlitetest.MustOpen(t)
	router := chi.NewRouter()
	(&controllers.SessionsController{Workflows: &svc.Coordinator{Store: db, Agents: noSimulationAgent{t}}}).Register(router)
	const path = "/projects/__standalone__/workflows"
	definition := `{"ref":"ao.implementation@1"}`
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", path+"?launchOnly=true", nil))
	require.Equal(t, 200, w.Code)
	var catalogue controllers.WorkflowCatalogue
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &catalogue))
	require.True(t, catalogue.LaunchChecks && catalogue.LaunchInputs)
	preview := func(launch map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(launch)
		require.NoError(t, err)
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"operation":"preview","definition":`+definition+`,"launch":`+string(data)+`}`)))
		return out
	}
	launch := map[string]any{"taskType": "implementation", "queued": false, "autoMerge": false, "draft": false, "fileCount": 0, "promptProvided": false}
	for _, field := range []string{"taskType", "queued", "autoMerge", "draft", "fileCount", "promptProvided"} {
		t.Run(field, func(t *testing.T) {
			partial := maps.Clone(launch)
			delete(partial, field)
			missing := preview(partial)
			require.Equal(t, 400, missing.Code, missing.Body.String())
			require.Contains(t, missing.Body.String(), "INVALID_WORKFLOW")
			partial[field] = nil
			null := preview(partial)
			require.Equal(t, 400, null.Code, null.Body.String())
			require.Contains(t, null.Body.String(), "INVALID_WORKFLOW")
		})
	}
	w = preview(launch)
	require.Equal(t, 200, w.Code, w.Body.String())
	var result flow.Preview
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Empty(t, result.Issues)
	require.Empty(t, result.InputIssues)
	require.NotEmpty(t, result.ReaderKey)
	definition = `{}`
	w = preview(launch)
	require.Equal(t, 200, w.Code, w.Body.String())
	var implicit flow.Preview
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &implicit))
	require.Equal(t, domain.ImplementationWorkflow, implicit.Definition.Ref)
	require.Equal(t, result.Digest, implicit.Digest)
	require.Equal(t, result.ReaderKey, implicit.ReaderKey)
}
