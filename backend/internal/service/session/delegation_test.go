package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestDelegateTaskSpawnsWorkerAndRefinesTitleThroughBackgroundHarness(t *testing.T) {
	tests := []struct {
		name      string
		agent     domain.AgentHarness
		model     string
		effort    string
		mode      domain.SessionMode
		wantAgent domain.AgentHarness
	}{
		{name: "project default"},
		{name: "requested agent model and mode", agent: domain.HarnessClaudeCode, model: "  sonnet-custom  ", effort: " high ", mode: domain.SessionModeChat, wantAgent: domain.HarnessClaudeCode},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var effort *string
			if tt.effort != "" {
				effort = &tt.effort
			}
			st := newFakeStore()
			st.projects["ao"] = domain.ProjectRecord{ID: "ao", Kind: domain.ProjectKindScratch}
			cmd := &fakeCommander{backgroundResult: "Fix renderer"}
			cmd.spawnFunc = func(cfg ports.SpawnConfig) domain.SessionRecord {
				rec := domain.SessionRecord{
					ID: "mer-9", ProjectID: cfg.ProjectID, Kind: cfg.Kind, Harness: cfg.Harness,
					DisplayName: cfg.DisplayName,
				}
				st.sessions[rec.ID] = rec
				return rec
			}
			svc := &Service{store: st, manager: cmd, runBackground: runInline}
			brief := "  Fix the renderer\nwithout changing the API.  "

			limit := int64(25)
			out, err := svc.DelegateTask(context.Background(), DelegateTaskInput{
				AutoMergeEnabled: true,
				UseMemories:      true,
				MaxCostUSD:       &limit,
				ProjectID:        "ao", Brief: brief, RequestedAgent: tt.agent, Model: tt.model,
				Effort: effort, RequestedMode: tt.mode, TaskPreparation: "prep-token",
			})
			if err != nil {
				t.Fatalf("DelegateTask: %v", err)
			}
			if out.WorkerID != "mer-9" || out.OrchestratorID != "" {
				t.Fatalf("out = %#v, want worker mer-9 only", out)
			}
			if !cmd.spawned || cmd.spawnedCfg.ProjectID != "ao" || cmd.spawnedCfg.Kind != domain.KindWorker || cmd.spawnedCfg.Harness != tt.wantAgent || cmd.spawnedCfg.Prompt != brief || cmd.spawnedCfg.DisplayName != "Fix the renderer without changing the API." {
				t.Fatalf("spawn cfg = %#v", cmd.spawnedCfg)
			}
			if cmd.spawnedCfg.AgentConfig.Model != strings.TrimSpace(tt.model) || cmd.spawnedCfg.AgentConfig.Effort != strings.TrimSpace(tt.effort) {
				t.Fatalf("spawn tuning = %#v", cmd.spawnedCfg.AgentConfig)
			}
			if cmd.spawnedCfg.EffortOverride != (effort != nil) || cmd.spawnedCfg.RequestedMode != tt.mode {
				t.Fatalf("spawn tuning presence/mode = %#v/%q", cmd.spawnedCfg, cmd.spawnedCfg.RequestedMode)
			}
			if len(cmd.backgroundCalls) != 1 {
				t.Fatalf("background calls = %#v, want one", cmd.backgroundCalls)
			}
			if !cmd.spawnedCfg.AutoMergeEnabled || !cmd.spawnedCfg.UseMemories {
				t.Fatal("lost explicit Auto Merge opt-in")
			}
			if cmd.spawnedCfg.MaxCostUSD == nil || *cmd.spawnedCfg.MaxCostUSD != limit {
				t.Fatalf("task cost limit = %v", cmd.spawnedCfg.MaxCostUSD)
			}
			if cmd.spawnedCfg.TaskPreparation != "prep-token" {
				t.Fatalf("task preparation = %q", cmd.spawnedCfg.TaskPreparation)
			}
			call := cmd.backgroundCalls[0]
			if call.id != "mer-9" || call.prompt != brief || call.systemPrompt != delegatedTaskTitleSystemPrompt {
				t.Fatalf("background call = %#v", call)
			}
			if len(cmd.sent) != 0 || len(cmd.resumed) != 0 || cmd.spawnCalls != 1 {
				t.Fatalf("title refinement touched a session: sent=%#v resumed=%#v spawns=%d", cmd.sent, cmd.resumed, cmd.spawnCalls)
			}
			if got := st.sessions["mer-9"].DisplayName; got != "Fix renderer" {
				t.Fatalf("display name = %q, want generated title", got)
			}
		})
	}
}

func TestDelegateTaskClientRequestReplaysAndConflictsBeforeSpawn(t *testing.T) {
	st := newFakeStore()
	st.sessions["ao-1"] = domain.SessionRecord{ID: "ao-1", ProjectID: "ao", Kind: domain.KindWorker, ClientRequestID: "draft-1", ClientRequestHash: "v1:original", ClientRequestCommitted: true}
	cmd := &fakeCommander{}
	svc := &Service{store: st, manager: cmd}
	input := DelegateTaskInput{ProjectID: "ao", Brief: "Fix it", ClientRequestID: "draft-1", ClientRequestHash: "v1:original"}
	out, err := svc.DelegateTask(context.Background(), input)
	if err != nil || out.WorkerID != "ao-1" || cmd.spawnCalls != 0 {
		t.Fatalf("replay = %+v, spawnCalls=%d, err=%v", out, cmd.spawnCalls, err)
	}
	input.ClientRequestHash = "v1:changed"
	_, err = svc.DelegateTask(context.Background(), input)
	var apiError *apierr.Error
	if !errors.As(err, &apiError) || apiError.Kind != apierr.KindConflict || apiError.Code != "CLIENT_REQUEST_CONFLICT" || cmd.spawnCalls != 0 {
		t.Fatalf("changed payload: spawnCalls=%d, err=%v", cmd.spawnCalls, err)
	}
	rec := st.sessions["ao-1"]
	rec.ClientRequestCommitted = false
	st.sessions["ao-1"] = rec
	input.ClientRequestHash = "v1:original"
	_, err = svc.DelegateTask(context.Background(), input)
	if !errors.As(err, &apiError) || apiError.Code != "CLIENT_REQUEST_INCOMPLETE" || cmd.spawnCalls != 0 {
		t.Fatalf("incomplete retry: spawnCalls=%d, err=%v", cmd.spawnCalls, err)
	}
}

func TestDelegateTaskNamesGitWorkspaceDuringSpawn(t *testing.T) {
	st := newFakeStore()
	st.projects["ao"] = domain.ProjectRecord{ID: "ao"}
	cmd := &fakeCommander{}
	_, err := (&Service{store: st, manager: cmd}).DelegateTask(context.Background(), DelegateTaskInput{ProjectID: "ao", Brief: "Fix login redirect"})
	if err != nil {
		t.Fatal(err)
	}
	if !cmd.spawnedCfg.NameFromPrompt || len(cmd.backgroundCalls) != 0 {
		t.Fatal("Git task must use one provisioning-time naming call")
	}
}

func TestDelegateTaskUsesConfirmedBranchWithoutRenaming(t *testing.T) {
	st := newFakeStore()
	st.projects["ao"] = domain.ProjectRecord{ID: "ao", Path: newWorkspaceRepo(t)}
	cmd := &fakeCommander{}
	_, err := (&Service{store: st, manager: cmd}).DelegateTask(context.Background(), DelegateTaskInput{ProjectID: "ao", Brief: "Fix login redirect", Branch: "ao/new-login-fix"})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.spawnedCfg.Branch != "ao/new-login-fix" || cmd.spawnedCfg.NameFromPrompt || !cmd.spawnedCfg.RequireNewBranch {
		t.Fatalf("spawn config branch = %q, name from prompt = %v, require new = %v", cmd.spawnedCfg.Branch, cmd.spawnedCfg.NameFromPrompt, cmd.spawnedCfg.RequireNewBranch)
	}
}

func TestDelegateTaskRejectsExistingExplicitBranchBeforeSpawn(t *testing.T) {
	repo := newWorkspaceRepo(t)
	runGit(t, repo, "branch", "fix/login")
	st := newFakeStore()
	st.projects["ao"] = domain.ProjectRecord{ID: "ao", Path: repo}
	cmd := &fakeCommander{}
	for _, preparation := range []domain.TaskPreparationToken{"", "prepared"} {
		_, err := (&Service{store: st, manager: cmd}).DelegateTask(context.Background(), DelegateTaskInput{ProjectID: "ao", Branch: "fix/login", TaskPreparation: preparation})
		var apiError *apierr.Error
		if !errors.As(err, &apiError) || apiError.Code != "BRANCH_ALREADY_EXISTS" || cmd.spawnCalls != 0 {
			t.Fatalf("preparation %q: spawnCalls=%d, err=%v", preparation, cmd.spawnCalls, err)
		}
	}
}

func TestDelegatedTaskTitles(t *testing.T) {
	for _, tt := range []struct {
		name string
		in   string
		want string
	}{
		{name: "empty provisional", in: " \n\t ", want: "Untitled task"},
		{name: "short provisional", in: "  tell me a joke  ", want: "tell me a joke"},
		{name: "provisional whitespace", in: "Fix the renderer\nwithout changing the API", want: "Fix the renderer without changing the API"},
		{name: "provisional unicode limit", in: strings.Repeat("一", 101), want: strings.Repeat("一", 100)},
		{name: "provisional byte truncation", in: strings.Repeat(" long", 21), want: strings.TrimSpace(strings.Repeat(" long", 21)[:100])},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := delegatedTaskDisplayName(tt.in); got != tt.want {
				t.Fatalf("delegatedTaskDisplayName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}

	for _, tt := range []struct {
		in   string
		want string
	}{
		{in: "## `Fix renderer.`\nExtra prose", want: "Fix renderer"},
		{in: "Upgrade to C++", want: "Upgrade to C++"},
		{in: "Move to F#", want: "Move to F#"},
		{in: "Fix\x00 renderer", want: "Fix renderer"},
		{in: strings.Repeat("界", 101), want: strings.Repeat("界", 100)},
		{in: " -- ... ", want: ""},
	} {
		if got := generatedTaskTitle(tt.in); got != tt.want {
			t.Errorf("generatedTaskTitle(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDelegateTaskStartsPromptlessWorkerWithoutGeneratingTitle(t *testing.T) {
	st := newFakeStore()
	st.projects["ao"] = domain.ProjectRecord{ID: "ao", Kind: domain.ProjectKindScratch}
	cmd := &fakeCommander{}

	out, err := (&Service{store: st, manager: cmd, runBackground: runInline}).DelegateTask(
		context.Background(), DelegateTaskInput{ProjectID: "ao", Brief: " \n\t "},
	)
	if err != nil {
		t.Fatalf("DelegateTask: %v", err)
	}
	if out.WorkerID != "mer-9" || out.OrchestratorID != "" {
		t.Fatalf("out = %#v, want promptless worker mer-9", out)
	}
	if !cmd.spawned || cmd.spawnedCfg.Prompt != "" || cmd.spawnedCfg.DisplayName != "Untitled task" {
		t.Fatalf("spawn cfg = %#v", cmd.spawnedCfg)
	}
	if len(cmd.backgroundCalls) != 0 || len(cmd.sent) != 0 || len(cmd.resumed) != 0 {
		t.Fatalf("promptless spawn ran title work: background=%#v sent=%#v resumed=%#v", cmd.backgroundCalls, cmd.sent, cmd.resumed)
	}
}

func TestGeneratedTaskTitleDoesNotOverwriteManualRename(t *testing.T) {
	st := newFakeStore()
	st.projects["ao"] = domain.ProjectRecord{ID: "ao", Kind: domain.ProjectKindScratch}
	cmd := &fakeCommander{backgroundResult: "Generated title"}
	cmd.spawnFunc = func(cfg ports.SpawnConfig) domain.SessionRecord {
		rec := domain.SessionRecord{ID: "mer-9", ProjectID: cfg.ProjectID, Kind: cfg.Kind, DisplayName: "Mine now"}
		st.sessions[rec.ID] = rec
		return rec
	}

	if _, err := (&Service{store: st, manager: cmd, runBackground: runInline}).DelegateTask(
		context.Background(), DelegateTaskInput{ProjectID: "ao", Brief: "Fix it"},
	); err != nil {
		t.Fatalf("DelegateTask: %v", err)
	}
	if got := st.sessions["mer-9"].DisplayName; got != "Mine now" {
		t.Fatalf("display name = %q, want manual rename preserved", got)
	}
}

func TestDelegateTaskKeepsSpawnSuccessWhenBackgroundTitleFails(t *testing.T) {
	st := newFakeStore()
	st.projects["ao"] = domain.ProjectRecord{ID: "ao", Kind: domain.ProjectKindScratch}
	cmd := &fakeCommander{backgroundErr: errors.New("provider unavailable")}

	out, err := (&Service{store: st, manager: cmd, runBackground: runInline}).DelegateTask(
		context.Background(), DelegateTaskInput{ProjectID: "ao", Brief: "Fix it"},
	)
	if err != nil || out.WorkerID != "mer-9" || !cmd.spawned {
		t.Fatalf("DelegateTask = %#v, %v; want successful worker", out, err)
	}
}

func TestDelegateTaskReturnsBeforeBackgroundTitleCompletes(t *testing.T) {
	st := newFakeStore()
	st.projects["ao"] = domain.ProjectRecord{ID: "ao", Kind: domain.ProjectKindScratch}
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	cmd := &fakeCommander{backgroundFunc: func(backgroundTaskCall) (string, error) {
		close(started)
		<-release
		close(finished)
		return "Fix it", nil
	}}
	svc := &Service{store: st, manager: cmd}

	out, err := svc.DelegateTask(context.Background(), DelegateTaskInput{ProjectID: "ao", Brief: "Fix it"})
	if err != nil || out.WorkerID != "mer-9" {
		t.Fatalf("DelegateTask = %#v, %v", out, err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background title request did not start")
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("background title request did not finish")
	}
}

func TestDelegateTaskSkipsTitleWhenCapacityIsFull(t *testing.T) {
	st := newFakeStore()
	st.projects["ao"] = domain.ProjectRecord{ID: "ao", Kind: domain.ProjectKindScratch}
	cmd := &fakeCommander{}
	slots := make(chan struct{}, 1)
	slots <- struct{}{}

	out, err := (&Service{store: st, manager: cmd, titleRefinementSlots: slots}).DelegateTask(
		context.Background(), DelegateTaskInput{ProjectID: "ao", Brief: "Fix it"},
	)
	if err != nil || out.WorkerID != "mer-9" || len(cmd.backgroundCalls) != 0 {
		t.Fatalf("DelegateTask = %#v, %v; background=%#v", out, err, cmd.backgroundCalls)
	}
}

func TestKillCancelsBackgroundTitle(t *testing.T) {
	st := newFakeStore()
	st.projects["ao"] = domain.ProjectRecord{ID: "ao", Kind: domain.ProjectKindScratch}
	started := make(chan struct{})
	finished := make(chan struct{})
	cmd := &fakeCommander{backgroundFunc: func(call backgroundTaskCall) (string, error) {
		close(started)
		<-call.ctx.Done()
		close(finished)
		return "", call.ctx.Err()
	}}
	svc := NewWithDeps(Deps{Manager: cmd, Store: st})

	if _, err := svc.DelegateTask(context.Background(), DelegateTaskInput{ProjectID: "ao", Brief: "Fix it"}); err != nil {
		t.Fatalf("DelegateTask: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background title request did not start")
	}
	if _, err := svc.Kill(context.Background(), "mer-9"); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("background title request was not cancelled")
	}
}

func runInline(work func()) { work() }

// ao spawn, including orchestrator-owned workers, uses generic Spawn rather than
// the desktop's DelegateTask route. Both must enable the same naming pipeline.
func TestSpawnNamesImplicitWorkerBranchesFromEveryEntryPoint(t *testing.T) {
	for _, tt := range []struct {
		name                    string
		kind                    domain.ProjectKind
		cfg                     ports.SpawnConfig
		wantName, wantKeepTitle bool
	}{
		{name: "CLI worker", cfg: ports.SpawnConfig{ProjectID: "ao", Kind: domain.KindWorker, Prompt: "Fix login redirect"}, wantName: true},
		{name: "orchestrator Chat worker", cfg: ports.SpawnConfig{ProjectID: "ao", Kind: domain.KindWorker, ParentSessionID: "ao-orch", RequestedMode: domain.SessionModeChat, DisplayName: "Review: login", Prompt: "Review login redirect"}, wantName: true, wantKeepTitle: true},
		{name: "orchestrator TUI worker", cfg: ports.SpawnConfig{ProjectID: "ao", Kind: domain.KindWorker, ParentSessionID: "ao-orch", RequestedMode: domain.SessionModeTUI, Prompt: "Review login redirect"}, wantName: true},
		{name: "workspace project", kind: domain.ProjectKindWorkspace, cfg: ports.SpawnConfig{ProjectID: "ao", Kind: domain.KindWorker, Prompt: "Fix login redirect"}, wantName: true},
		{name: "explicit branch", cfg: ports.SpawnConfig{ProjectID: "ao", Kind: domain.KindWorker, Branch: "review/login", Prompt: "Review login"}},
		{name: "no prompt", cfg: ports.SpawnConfig{ProjectID: "ao", Kind: domain.KindWorker, Prompt: " \n "}},
		{name: "orchestrator", cfg: ports.SpawnConfig{ProjectID: "ao", Kind: domain.KindOrchestrator, Prompt: "Coordinate reviews"}},
		{name: "scratch", kind: domain.ProjectKindScratch, cfg: ports.SpawnConfig{ProjectID: "ao", Kind: domain.KindWorker, Prompt: "Review login"}},
		{name: "standalone", cfg: ports.SpawnConfig{Kind: domain.KindWorker, Harness: domain.HarnessCodex, Prompt: "Review login"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st := newFakeStore()
			st.projects["ao"] = domain.ProjectRecord{ID: "ao", Kind: tt.kind}
			cmd := &fakeCommander{spawnRecord: domain.SessionRecord{ID: "ao-1", ProjectID: tt.cfg.ProjectID, Kind: tt.cfg.Kind, Harness: domain.HarnessCodex}}
			_, _, _, err := (&Service{store: st, manager: cmd}).Spawn(t.Context(), tt.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if cmd.spawnedCfg.NameFromPrompt != tt.wantName || cmd.spawnedCfg.KeepDisplayName != tt.wantKeepTitle {
				t.Fatalf("naming=%v keepTitle=%v; want %v/%v", cmd.spawnedCfg.NameFromPrompt, cmd.spawnedCfg.KeepDisplayName, tt.wantName, tt.wantKeepTitle)
			}
			if cmd.spawnedCfg.ParentSessionID != tt.cfg.ParentSessionID || cmd.spawnedCfg.Branch != tt.cfg.Branch || cmd.spawnedCfg.DisplayName != tt.cfg.DisplayName {
				t.Fatal("spawn ownership or explicit names changed")
			}
		})
	}
}

func TestWorkflowPanelLaunchRequiresAutomaticDirectWorker(t *testing.T) {
	st := newFakeStore()
	project := domain.ProjectRecord{ID: "ao", Config: domain.ProjectConfig{AutoReview: true}}
	st.projects["ao"] = project
	cmd := &fakeCommander{}
	svc := &Service{store: st, manager: cmd}
	pick := DelegateTaskInput{ProjectID: "ao", WorkflowRef: "team.caller@1", WorkflowReaderKey: "reviewed", WorkflowPanelKey: "checked", WorkflowPublisher: &domain.WorkflowPublisher{ID: 7, Login: "operator"}, AutoMergeEnabled: true}
	if _, err := svc.DelegateTask(t.Context(), pick); err != nil {
		t.Fatal(err)
	}
	cfg := cmd.spawnedCfg
	if cfg.WorkflowReaderKey != "reviewed" || cfg.WorkflowPanelKey != "checked" || !cfg.AutoMergeEnabled || cfg.Review != nil || cfg.ReviewerOverride != nil || cfg.AutoReviewOverride != nil {
		t.Fatalf("changed launch settings: %+v", cfg)
	}
	for _, change := range []func(*ports.SpawnConfig){
		func(c *ports.SpawnConfig) { c.TaskType = domain.TaskPlanning },
		func(c *ports.SpawnConfig) { c.WorkflowRef = domain.PlanningWorkflow },
		func(c *ports.SpawnConfig) { c.WorkflowPublisher = nil },
		func(c *ports.SpawnConfig) { c.ReviewerOverride = &domain.ReviewerConfig{} },
		func(c *ports.SpawnConfig) { c.TaskParentID = "lead" },
		func(c *ports.SpawnConfig) { c.AutoReviewOverride = new(bool) },
	} {
		bad := cfg
		change(&bad)
		if _, _, _, err := svc.spawnWithPolicy(t.Context(), bad, project); err == nil {
			t.Fatal("accepted conflicting settings")
		}
	}
	project.Config.AutoReview = false
	st.projects["ao"] = project
	if _, err := svc.DelegateTask(t.Context(), pick); err == nil || cmd.spawnCalls != 1 {
		t.Fatal("started an inactive panel")
	}
}

func TestAndroidTaskReceipt(t *testing.T) {
	store := newFakeStore()
	store.projects["lab"] = domain.ProjectRecord{ID: "lab", Config: domain.ProjectConfig{
		Worker: domain.RoleOverride{Harness: domain.HarnessCodex}, AutoReview: true,
		AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}},
	}}
	cmd := &fakeCommander{spawnFunc: func(cfg ports.SpawnConfig) domain.SessionRecord {
		row := domain.SessionRecord{ID: "lab-1", ProjectID: cfg.ProjectID, Kind: cfg.Kind, Mode: cfg.RequestedMode,
			ClientRequestID: cfg.ClientRequestID, ClientRequestHash: cfg.ClientRequestHash, ClientRequestCommitted: true}
		store.sessions[row.ID] = row
		return row
	}}
	svc := &Service{store: store, manager: cmd}
	ctx := t.Context()
	defaults, err := svc.TaskLaunchDefaults(ctx, "lab", domain.HarnessClaudeCode)
	if err != nil || !defaults.AutoReview || len(defaults.Reviewers) != 2 || defaults.Reviewers[0].Harness != domain.ReviewerCodex ||
		defaults.Reviewers[1].Harness != domain.ReviewerClaudeCode {
		t.Fatal("wrong review defaults", err)
	}
	cfg := ports.SpawnConfig{Kind: domain.KindWorker, ProjectID: "lab", Harness: defaults.Worker, RequestedMode: domain.SessionModeChat,
		ClientRequestID: "phone", ClientRequestHash: "original", ExpectedLaunchKey: defaults.Key, Prompt: "Compare crossings"}
	if id, err := svc.TaskReceipt(ctx, "lab", "phone"); id != "" || err != nil {
		t.Fatal("unexpected receipt", err)
	}
	// Drop the first response and reconnect. Neither lookup nor an identical
	// explicit retry can reach the manager again.
	if _, _, _, err := svc.Spawn(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if id, err := svc.TaskReceipt(ctx, "other", "phone"); id != "" || err != nil {
		t.Fatal("cross-project receipt", err)
	}
	if id, err := svc.TaskReceipt(ctx, "lab", "phone"); id != "lab-1" || err != nil {
		t.Fatal("missing receipt", err)
	}
	if task, _, _, err := svc.Spawn(ctx, cfg); task.ID != "lab-1" || err != nil || cmd.spawnCalls != 1 {
		t.Fatal("duplicate task", err)
	}
	cfg.ClientRequestHash = "changed"
	if _, _, _, err := svc.Spawn(ctx, cfg); err == nil || cmd.spawnCalls != 1 {
		t.Fatal("changed launch replayed")
	}
	row := store.sessions["lab-1"]
	row.ClientRequestCommitted = false
	store.sessions[row.ID] = row
	if id, err := svc.TaskReceipt(ctx, "lab", "phone"); err == nil || id != "" {
		t.Fatal("uncommitted task acknowledged")
	}
}
