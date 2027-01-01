package httpd

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/cdc"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/review"
	agentsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/agent"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/agentaccounts"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/daemonupdate"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/daemonupdate/updatetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/project"
	reviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/taskbudget"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

type androidProjects struct {
	project.Manager
	seq atomic.Int64
}

func (p *androidProjects) List(context.Context) ([]project.Summary, error) {
	return []project.Summary{{ID: "lab", Name: fmt.Sprintf("Lab %d", p.seq.Load()), Kind: "scratch"}}, nil
}

func (p *androidProjects) LatestSeq(context.Context) (int64, error) { return p.seq.Load(), nil }

func (*androidProjects) EventsAfter(context.Context, int64, int) ([]cdc.Event, error) {
	return nil, nil
}

type androidVersions struct {
	controllers.ArtifactVersionService
}

const androidPath = "field notes #100%.md"
const androidReport = "creek #1.HTM"
const androidPage = "<!doctype html><button onclick='this.textContent=2'>First</button>"

const previousPage = "<button onclick='this.textContent++'>1</button>"

const androidText = "# Survey\nNorth track"

func (*androidVersions) List(_ context.Context, id domain.SessionID, path string) ([]domain.SessionArtifactVersion, error) {
	if (id == "lab-1" || id == "general-1") && path == androidReport {
		return []domain.SessionArtifactVersion{{SessionID: id, Path: path, Version: 7, Source: "agent",
			Size: int64(len(androidPage)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(androidPage)))},
			{SessionID: id, Path: path, Version: 5, Source: "agent", Size: int64(len(previousPage)),
				SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(previousPage)))}}, nil
	}
	if id != "lab-1" || path != androidPath {
		return nil, nil
	}
	return []domain.SessionArtifactVersion{{SessionID: id, Path: androidPath, Version: 3, Source: "agent",
		Size: int64(len(androidText)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(androidText)))}}, nil
}

func (*androidVersions) ReadVersion(_ domain.SessionRecord, version domain.SessionArtifactVersion) ([]byte, error) {
	if version.Path == androidReport {
		if version.Version == 5 {
			return []byte(previousPage), nil
		}
		return []byte(androidPage), nil
	}
	return []byte(androidText), nil
}

type androidSessions struct {
	controllers.SessionService
	controllers.TaskGroupStore
	launch     *session.Service
	store      *sqlite.Store
	files      *attachmentstore.Store
	created    atomic.Bool
	standalone atomic.Bool
}

func (s *androidSessions) TaskLaunchDefaults(ctx context.Context, p domain.ProjectID, worker domain.AgentHarness) (sessionmanager.TaskLaunchDefaults, error) {
	if p == "phone" {
		return s.launch.TaskLaunchDefaults(ctx, p, worker)
	}
	defaults := sessionmanager.LaunchDefaults(domain.ProjectRecord{ID: string(p)}, worker)
	defaults.Memories = &sessionmanager.LaunchMemories{Status: "available", Source: "project", Key: strings.Repeat("c", 64)}
	return defaults, nil
}

func (s *androidSessions) TaskReceipt(ctx context.Context, p domain.ProjectID, id string) (domain.SessionID, error) {
	if p == "phone" {
		return s.launch.TaskReceipt(ctx, p, id)
	}
	if p == "lab" && id == "first-launch" && s.created.Load() {
		return "lab-1", nil
	}
	return "", nil
}

func (*androidSessions) StandaloneLaunch(_ context.Context, worker domain.AgentHarness) sessionmanager.LaunchMemories {
	if worker == domain.HarnessCodex {
		return sessionmanager.LaunchMemories{Status: "available", Source: "host", Key: strings.Repeat("d", 64)}
	}
	return sessionmanager.LaunchMemories{Status: "unsupported"}
}

func (s *androidSessions) StandaloneReceipt(_ context.Context, id string) (domain.SessionID, error) {
	if id == "first-chat" && s.standalone.Load() {
		return "general-1", nil
	}
	return "", nil
}

func (*androidChat) PermissionModes(_ context.Context, harness domain.AgentHarness) ([]ports.PermissionMode, error) {
	if harness != domain.HarnessCodex {
		return nil, ports.ErrChatUnsupported
	}
	return ports.PermissionModesStrictestFirst, nil
}

func (s *androidSessions) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	if cfg.ProjectID == "phone" {
		if !cfg.Async || len(cfg.Attachments) != 1 || string(cfg.Attachments[0].Data) != "survey notes" {
			return domain.Session{}, 0, 0, apierr.Invalid("UNEXPECTED_LAUNCH", "Expected the original upload", nil)
		}
		// Skip the unrelated provider call for branch naming in this fixture.
		cfg.Branch = "phone-task"
		return s.launch.Spawn(ctx, cfg)
	}
	if cfg.ClientRequestID == "first-chat" {
		if cfg.AgentConfig.Permissions != "accept-edits" || cfg.ExpectedApprovalMode != "accept-edits" {
			return domain.Session{}, 0, 0, apierr.Invalid("UNEXPECTED_POLICY", "Incorrect chat policy", nil)
		}
		if cfg.ProjectID != "" || cfg.TaskParentID != "" || cfg.Kind != domain.KindWorker || cfg.RequestedMode != domain.SessionModeChat ||
			cfg.Harness != "codex" || cfg.Async || cfg.Prompt != "Compare" || cfg.ExpectedLaunchKey != "" || cfg.WorkflowRef != "" ||
			cfg.TaskGroup != nil || cfg.ClientRequestHash == "" || cfg.UseMemoriesOverride == nil || !*cfg.UseMemoriesOverride ||
			cfg.ExpectedMemoryKey != strings.Repeat("d", 64) || cfg.AgentAccountID != "chosen" || cfg.AgentConfig.Model != "atlas" ||
			cfg.AgentConfig.Effort != "high" || len(cfg.Attachments) != 1 || string(cfg.Attachments[0].Data) != "survey notes" ||
			!s.standalone.CompareAndSwap(false, true) {
			return domain.Session{}, 0, 0, apierr.Invalid("UNEXPECTED_LAUNCH", "Incorrect standalone chat", nil)
		}
		row, err := s.Get(ctx, "general-1")
		return row, len(cfg.Prompt), 0, err
	}
	enabled := cfg.ClientRequestID == "first-launch"
	if (enabled && cfg.AgentConfig.Permissions != "auto") || (!enabled && cfg.AgentConfig.Permissions != "") ||
		cfg.ProjectID != "lab" || (!enabled && cfg.ClientRequestID != "opt-out") ||
		cfg.UseMemoriesOverride == nil || *cfg.UseMemoriesOverride != enabled ||
		(enabled && cfg.ExpectedMemoryKey != strings.Repeat("c", 64)) || (!enabled && cfg.ExpectedMemoryKey != "") || cfg.ClientRequestHash == "" || cfg.Kind != domain.KindWorker ||
		cfg.RequestedMode != domain.SessionModeChat || cfg.Harness != "codex" || !cfg.Async || cfg.DisplayName != "Report" || !cfg.DisplayNameExplicit ||
		!cfg.PinNewSessionAccount || cfg.AgentAccountID != "device" || cfg.WorkflowRef != "team.research@1" || cfg.WorkflowReaderKey != strings.Repeat("b", 64) ||
		cfg.Prompt != "Compare" || cfg.ExpectedLaunchKey == "" || cfg.RequestedOutput != "artifact" || cfg.TaskType != domain.TaskPlanning ||
		cfg.TaskGroup == nil || cfg.TaskGroup.Group.ID != "park" || cfg.TaskGroup.Group.Revision != 1 || cfg.MaxCostUSD == nil || *cfg.MaxCostUSD != 12 ||
		len(cfg.Attachments) != 1 || string(cfg.Attachments[0].Data) != "survey notes" || (enabled && !s.created.CompareAndSwap(false, true)) {
		return domain.Session{}, 0, 0, apierr.Invalid("UNEXPECTED_LAUNCH", "Incorrect task", nil)
	}
	row, err := s.Get(ctx, "lab-1")
	return row, len(cfg.Prompt), 0, err
}

func (s *androidSessions) StageAttachments(ctx context.Context, id domain.SessionID, files []ports.SpawnAttachment) ([]string, error) {
	if id == "lab-1" && len(files) == 1 && files[0].Ext == ".png" {
		const name = "attachment-0123456789.png"
		if err := s.files.PutCanonical(ctx, id, name, files[0].Data); err != nil {
			return nil, err
		}
		return []string{attachmentstore.WorkspaceDir + "/" + name}, nil
	}
	if id != "lab-1" || len(files) != 1 || string(files[0].Data) != "survey notes" || files[0].Ext != ".txt" {
		return nil, apierr.Invalid("UNEXPECTED_FILE", "Unexpected fixture file", nil)
	}
	const name = "attachment-0123456789.txt"
	if err := s.files.PutCanonical(ctx, id, name, files[0].Data); err != nil {
		return nil, err
	}
	return []string{attachmentstore.WorkspaceDir + "/" + name}, nil
}

func (*androidSessions) ListTaskGroups(context.Context, domain.ProjectID) ([]domain.TaskGroup, error) {
	return []domain.TaskGroup{{ProjectID: "lab", ID: "park", Name: "Parks", Revision: 1}}, nil
}

func (s *androidSessions) ListPage(ctx context.Context, filter session.ListFilter) (session.ListPage, error) {
	if filter.ProjectID != "lab" || filter.Active == nil || !*filter.Active || filter.Kind != domain.KindWorker || filter.Limit != 40 {
		return session.ListPage{}, nil
	}
	task, err := s.Get(ctx, "lab-1")
	return session.ListPage{Sessions: []domain.Session{task}}, err
}

func (s *androidSessions) GetRecord(ctx context.Context, id domain.SessionID) (domain.SessionRecord, error) {
	task, err := s.Get(ctx, id)
	return task.SessionRecord, err
}

func (*androidProjects) Get(context.Context, domain.ProjectID) (project.GetResult, error) {
	return project.GetResult{Project: &project.Project{Config: &domain.ProjectConfig{MemoryDirectory: "/lab/memories"}}}, nil
}

func (s *androidSessions) Rename(ctx context.Context, id domain.SessionID, name string) error {
	return s.launch.Rename(ctx, id, name)
}

func (s *androidSessions) SetAutoReview(ctx context.Context, id domain.SessionID, enabled bool) (domain.Session, error) {
	if _, err := s.store.SetSessionAutoReview(ctx, id, enabled, time.Now()); err != nil {
		return domain.Session{}, err
	}
	return s.Get(ctx, id)
}

func (s *androidSessions) Get(ctx context.Context, id domain.SessionID) (domain.Session, error) {
	if strings.HasPrefix(string(id), "phone-") {
		return s.launch.Get(ctx, id)
	}
	if (id == "lab-2" || id == "lab-3" || id == "lab-4") && s.store != nil {
		rec, _, err := s.store.GetSession(ctx, id)
		return domain.Session{SessionRecord: rec, InteractionState: "available"}, err
	}
	if id == "general-1" && s.standalone.Load() {
		row, err := s.Get(ctx, "lab-1")
		row.ID, row.ProjectID, row.TaskGroupID, row.TaskType, row.DisplayName = id, "", "", "", "Compare"
		return row, err
	}
	if id != "lab-1" {
		return domain.Session{}, apierr.NotFound("SESSION_NOT_FOUND", "Missing task")
	}
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	return domain.Session{SessionRecord: domain.SessionRecord{
		ID: id, ProjectID: "lab", Kind: domain.KindWorker, Mode: domain.SessionModeChat,
		DisplayName: "Survey creek crossings", Harness: domain.HarnessCodex, TaskGroupID: "park",
		CreatedAt: at, UpdatedAt: at, TaskType: "planning",
	}, ArtifactFiles: []domain.SessionArtifactFile{
		{Path: androidPath, Name: androidPath, Kind: "markdown", Size: int64(len(androidText))},
		{ID: "creek", Registered: true, Path: androidReport, Name: androidReport, Kind: "html", Size: int64(len(androidPage)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(androidPage)))},
	},
		InteractionState: "available", Status: domain.StatusIdle, StatusReadiness: "ready", DisplayStatus: "Idle", KanbanColumn: "building"}, nil
}

func (s *androidSessions) TaskAgents(ctx context.Context, id domain.SessionID) ([]domain.Session, error) {
	if id == "lab-2" {
		child, err := s.Get(ctx, "lab-3")
		return []domain.Session{child}, err
	}
	row, err := s.Get(ctx, id)
	row.ID, row.TaskParentID, row.Kind, row.DisplayName = "lab-field", id, domain.KindTaskAgent, "Field notes"
	return []domain.Session{row}, err
}

func (*androidSessions) ManageTaskAgent(context.Context, domain.SessionID, string, string) (domain.Session, error) {
	panic("read-only fixture")
}

func (*androidSessions) TaskAgentTerminalHistory(context.Context, domain.SessionID) (string, error) {
	panic("read-only fixture")
}

// Run from AndroidTransportTest with private pipes and a temporary directory.
// Only project, group, session, chat, artifact and CDC sources are substituted. No public bind,
// primary listener, real profiles or executor. The queue uses temporary SQLite.
func TestAndroidSecondaryFixture(t *testing.T) {
	dir := os.Getenv("AO_ANDROID_TEST_DIR")
	if dir == "" {
		t.Skip("requires Android test driver")
	}
	t.Setenv("AO_DATA_DIR", t.TempDir())
	devices, err := mobilebridge.LoadAccessDevices(mobilebridge.AccessDevicesPath(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	codes := mobilebridge.NewPairingCodes(nil)
	bridge := &controllers.BridgeService{HostID: "test-android", Devices: devices, Codes: codes}
	projects := &androidProjects{}
	live := &fakeEventSubscriber{}
	queue, store := androidQueue(t)
	// A disposable local remote exercises the phone's real schedule preview
	// and conditional edits without contacting a provider.
	lab, found, err := store.GetProject(t.Context(), "lab")
	if err != nil || !found {
		t.Fatalf("read lab: %v", err)
	}
	remote := filepath.Join(t.TempDir(), "lab.git")
	for _, args := range [][]string{{"init", "--bare", remote}, {"init", lab.Path}, {"-C", lab.Path, "remote", "add", "origin", remote}} {
		if err := exec.CommandContext(t.Context(), "git", args...).Run(); err != nil {
			t.Fatal(err)
		}
	}
	lab.Config.DefaultBranch = "origin/main"
	if err := store.UpsertProject(t.Context(), lab); err != nil {
		t.Fatal(err)
	}
	projects.Manager = project.New(store)
	schedules := automation.New(automation.Deps{Store: store, Agents: testScheduledAgents{},
		MergeReader: func(scope string) automation.EventReader { return automations.AOMerges{Scope: scope, Store: store} },
		ProjectReaders: map[string]func(string) automation.EventReader{
			domain.TaskCompletionSource: func(scope string) automation.EventReader {
				return automations.TaskCompletions{Scope: scope, Store: store}
			},
		},
	})
	schedule, err := schedules.Create(t.Context(), automation.CreateInput{
		ProjectID: "lab", DisplayName: "Survey", Prompt: "Review routes", Kind: domain.KindWorker,
		RRule: "FREQ=DAILY;BYHOUR=8;BYMINUTE=30", Timezone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	workflows := androidRun(t, store)
	now := time.Now()
	if _, _, err := store.CreateAutomationRun(t.Context(), domain.AutomationRun{
		ID: "survey-run", AutomationID: schedule.ID, ScheduledFor: now, Status: domain.AutomationRunFailed,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	// Convert a stored Planning team before editing its automation. The launch fixture above
	// returns a synthetic Planning session for lab-1.
	lead, err := store.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "lab", Kind: domain.KindWorker,
		Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, Harness: domain.HarnessCodex, TaskType: domain.TaskPlanning,
		CreatedAt: now, UpdatedAt: now, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}})
	if err != nil || lead.ID != "lab-2" {
		t.Fatalf("create planning lead: %v (%s)", err, lead.ID)
	}
	child, err := store.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "lab", Kind: domain.KindTaskAgent,
		TaskParentID: lead.ID, Harness: domain.HarnessCodex, TaskType: domain.TaskPlanning,
		CreatedAt: now, UpdatedAt: now, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}})
	if err != nil || child.ID != "lab-3" {
		t.Fatalf("create task agent: %v (%s)", err, child.ID)
	}
	other, err := store.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "lab", Kind: domain.KindWorker,
		Harness: domain.HarnessCodex, TaskType: domain.TaskPlanning, CreatedAt: now, UpdatedAt: now,
		Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}})
	if err != nil || other.ID != "lab-4" {
		t.Fatalf("create lost-reply task: %v (%s)", err, other.ID)
	}
	// Use the real creation and receipt path for direct Android automation.
	if err := store.UpsertProject(t.Context(), domain.ProjectRecord{ID: "phone", RepoOriginURL: "https://github.com/example/river", RegisteredAt: now, Path: t.TempDir(),
		Config: domain.ProjectConfig{Worker: domain.RoleOverride{Harness: domain.HarnessCodex}, AutoReview: true}}); err != nil {
		t.Fatal(err)
	}
	services := launchServices(t, store, t.TempDir())
	attachmentDir := t.TempDir()
	tasks := &androidSessions{launch: services.sessions, store: store, files: attachmentstore.New(attachmentDir)}
	reviews := reviewsvc.New(review.New(review.Deps{Store: store, Sessions: store, Projects: store}), store)
	deps := APIDeps{
		Automations: schedules, Agents: androidCatalog{}, AgentAccounts: androidAccounts{}, Settings: services.defaults,
		Reviews: &androidPasses{Manager: reviews, active: "run-b"}, Workflows: workflows, TaskAutoMerge: store, WorkQueue: queue, HostID: bridge.HostID, Conversations: &androidReviewer{androidChat: &androidChat{store: store}}, Projects: projects, Sessions: tasks, TaskGroups: tasks, TaskBudgets: &taskbudget.Service{Store: androidBudget{}}, ArtifactVersions: &androidVersions{}, CDC: projects, Events: live,
		Mobile: &controllers.MobileController{Bridge: bridge},
	}
	// The test pipe alone advances the fake installer. Reopen its durable
	// transaction on the same paired listener, without a worker or downloads.
	var current atomic.Value
	reopen := func(tag string) {
		deps.DispatchGate = new(dispatch.Gate)
		deps.DaemonUpdate, err = daemonupdate.New(t.Context(), daemonupdate.Config{
			HostID: bridge.HostID, Mode: daemonupdate.Bare, Installer: updatetest.Installer{},
			Installed: daemonupdate.Offer{Tag: tag}, Store: store, Gate: deps.DispatchGate,
			Blockers: func(_ context.Context, report func(domain.UpdateBlocker)) {
				report(domain.UpdateBlocker{Kind: "task-agent", SessionID: "lab-3"})
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		current.Store(NewRouterWithControl(config.Config{DataDir: attachmentDir}, discardLogger(), nil, deps, ControlDeps{}))
	}
	reopen("v1.0.0")
	var mutations atomic.Int64
	var loseQueueReply, loseMergeReply, loseLaunchReply, losePolicyReply atomic.Bool
	observed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		router := current.Load().(http.Handler)
		if r.Method != http.MethodGet && r.URL.Path != devicePairPath {
			mutations.Add(1)
		}
		// Let the real store commit, then close the HTTP connection before
		// the client can observe the receipt. Never drop a read or registration.
		if r.Method == http.MethodPatch && r.URL.Path == "/api/v1/projects/lab/permissions" && losePolicyReply.Swap(false) ||
			r.Method == http.MethodPost && (r.URL.Path == "/api/v1/sessions/lab-4/workflow/implement" ||
				r.URL.Path == "/api/v1/sessions" && loseLaunchReply.Swap(false)) ||
			r.Method == http.MethodPut && (r.URL.Path == "/api/v1/projects/lab/work-queue" && loseQueueReply.Swap(false) ||
				r.URL.Path == "/api/v1/sessions/lab-2/auto-merge" && loseMergeReply.Swap(false)) {
			router.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		}
		router.ServeHTTP(w, r)
	})
	lan := NewMobileLAN(observed, bridge.HostID, 0, discardLogger())
	bridge.LAN = lan
	lan.UseDeviceCredentials(devices, codes)
	port, err := lan.StartLoopback(0)
	if err != nil {
		t.Fatal(err)
	}
	defer lan.Stop(context.Background())
	code, _, err := codes.Issue()
	if err != nil || os.WriteFile(filepath.Join(dir, "pairing"), []byte(code), 0600) != nil {
		t.Fatal("cannot prepare one-time code")
	}
	fmt.Println(port)
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		switch scanner.Text() {
		case "update-step":
			deps.DaemonUpdate.Step(t.Context())
		case "update-wait":
			if err := deps.DaemonUpdate.Request(t.Context(), bridge.HostID, "waiting", "v2.0.0", nil); err != nil {
				t.Fatal(err)
			}
			deps.DaemonUpdate.Step(t.Context())
		case "update-restart":
			deps.DaemonUpdate.Step(t.Context())
			if st := deps.DaemonUpdate.Status(); st.Phase != "switching" || !st.Forced {
				t.Fatal("expected a forced switch")
			}
			for _, device := range devices.List() {
				lan.DisconnectCredential(device.TokenHash)
			}
			reopen("v2.0.0")
			deps.DaemonUpdate.Step(t.Context())
		case "second":
			other, _, err := codes.Issue()
			if err != nil || os.WriteFile(filepath.Join(dir, "second"), []byte(other), 0600) != nil {
				t.Fatal("cannot prepare second device")
			}
		case "deliver-plan":
			if _, _, err := store.AddSessionArtifacts(t.Context(), lead.ID, []domain.SessionArtifactRegistration{{Path: "plan.md"}}, now); err != nil {
				t.Fatal(err)
			}
			plan, found, err := store.GetTaskWorkflow(t.Context(), lead.ID)
			if err != nil || !found {
				t.Fatalf("read plan: %v", err)
			}
			if _, err := store.DeliverPlanningResult(t.Context(), lead.ID, domain.PlanningDelivery{
				RequestID: "delivery", ExpectedRevision: plan.Revision, Summary: "Plan ready",
				References: []domain.PlanningReference{{Kind: "artifact", Reference: "plan.md"}},
			}); err != nil {
				t.Fatal(err)
			}
		case "lose-policy-reply":
			losePolicyReply.Store(true)
		case "lose-launch-reply":
			loseLaunchReply.Store(true)
		case "lose-merge-reply":
			loseMergeReply.Store(true)
		case "lose-queue-reply":
			loseQueueReply.Store(true)
		case "count":
			fmt.Println(mutations.Load())
			continue
		case "change":
			live.publish(cdc.Event{Seq: projects.seq.Add(1), Type: cdc.EventSessionUpdated, ProjectID: "lab"})
		case "revoked":
			rows := devices.List()
			if len(rows) != 2 {
				t.Fatal("expected two devices")
			}
			for _, device := range rows {
				if ok, err := bridge.RevokeDevice(device.ID); err != nil || !ok {
					t.Fatal("revoke failed")
				}
			}
		case "closed":
			deadline := time.Now().Add(2 * time.Second)
			for live.hasSubscriber() && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if live.hasSubscriber() {
				t.Fatal("leaked subscription")
			}
		default:
			t.Fatal("unexpected fixture command")
		}
		fmt.Println("ok")
	}
}

type androidBudget struct{ taskbudget.Store }

func (androidBudget) TaskCostLimit(_ context.Context, id domain.SessionID) (domain.TaskCostLimit, error) {
	return domain.TaskCostLimit{TaskID: id, ReportedCostUSD: 1.25}, nil
}
func (*androidSessions) TaskGroupCosts(context.Context, domain.ProjectID, string) ([]domain.TaskGroupCost, error) {
	return []domain.TaskGroupCost{{GroupID: "park", TaskCount: 1}}, nil
}
func (s *androidSessions) SwitchWorkflow(ctx context.Context, id domain.SessionID, revision int64, ref string) (domain.TaskWorkflow, error) {
	return session.NewWithDeps(session.Deps{Store: s.store}).SwitchWorkflow(ctx, id, revision, ref)
}
func (s *androidSessions) TaskWorkflow(ctx context.Context, id domain.SessionID) (domain.TaskWorkflow, error) {
	if id == "lab-2" || id == "lab-4" {
		return session.NewWithDeps(session.Deps{Store: s.store}).TaskWorkflow(ctx, id)
	}
	return domain.TaskWorkflow{TaskID: id, Lifecycle: domain.TaskOpen, Revision: 3}, nil
}
func (*androidSessions) ApplyTaskCommand(_ context.Context, r taskworkflow.Request) (domain.TaskWorkflow, error) {
	if r.Command == domain.TaskComplete && r.Reason == "accepted" && r.RequestID == "plan" && r.ExpectedRevision == 3 {
		return domain.TaskWorkflow{TaskID: r.TaskID, Lifecycle: domain.TaskCompleted, Revision: 4, CompletionReason: "accepted"}, nil
	}
	if r.Command != domain.TaskHold || r.ExpectedRevision != 3 {
		return domain.TaskWorkflow{}, apierr.Conflict("TASK_CHANGED", "Changed", nil)
	}
	return domain.TaskWorkflow{TaskID: r.TaskID, Lifecycle: domain.TaskOnHold, Revision: 4}, nil
}
func (*androidSessions) RecoverTaskOperation(context.Context, domain.SessionID, string) (domain.TaskWorkflow, error) {
	panic("unexpected recovery")
}
func (s *androidSessions) ResumeOpenTask(ctx context.Context, id domain.SessionID, revision int64) (session.ResumeAgentOutcome, error) {
	if revision != 3 {
		return session.ResumeAgentOutcome{}, apierr.Conflict("TASK_CHANGED", "Changed", nil)
	}
	return s.ResumeAgent(ctx, id)
}

func (s *androidSessions) ResumeAgent(ctx context.Context, id domain.SessionID) (session.ResumeAgentOutcome, error) {
	row, err := s.Get(ctx, id)
	return session.ResumeAgentOutcome{Session: row, Mode: "native"}, err
}

const androidPR = "https://github.com/example/river/pull/34"

func (*androidSessions) ListPRListing(_ context.Context, id domain.SessionID) (session.PRListing, error) {
	return session.PRListing{Tracked: []session.PRSummary{{URL: androidPR, Number: 34, HeadSHA: strings.Repeat("b", 40), State: "open"}}}, nil
}

func (*androidSessions) GetWorkspaceManifest(_ context.Context, id domain.SessionID) (session.WorkspaceManifest, error) {
	return session.WorkspaceManifest{SessionID: id, WorkspaceVersion: "workspace"}, nil
}

func (*androidSessions) GetWorkspaceCommitSelection(_ context.Context, id domain.SessionID, view session.WorkspaceView, commits []string, version string) (session.WorkspaceCommitSelection, error) {
	if view.PRNumber != 34 || view.SourceURL != androidPR || len(commits) != 0 || version != "" {
		return session.WorkspaceCommitSelection{}, apierr.NotFound("PR_NOT_FOUND", "Wrong source")
	}
	return session.WorkspaceCommitSelection{SessionID: id, Combinable: true, View: session.WorkspaceViewInfo{
		BaseSHA: strings.Repeat("a", 40), TipSHA: strings.Repeat("b", 40)},
		Files: []session.WorkspaceFileSummary{{Path: "src/a & b.ts", Status: "added"}}}, nil
}

func (*androidSessions) GetWorkspaceSnapshotFile(_ context.Context, id domain.SessionID, input session.WorkspaceSelectionRevisionInput) (session.WorkspaceFileDetail, error) {
	if input.Path != "src/a & b.ts" || input.View.PRNumber != 34 || input.View.SourceURL != androidPR ||
		input.View.ExpectedTipSHA != strings.Repeat("b", 40) || input.View.ExpectedBaseSHA != strings.Repeat("a", 40) {
		return session.WorkspaceFileDetail{}, apierr.Conflict("WORKSPACE_REF_MOVED", "Reload", nil)
	}
	return session.WorkspaceFileDetail{SessionID: id, Historical: true, Status: "added", Path: input.Path,
		CompareBaseSHA: input.View.ExpectedBaseSHA, FileFingerprint: "demo", Diff: strings.Repeat("+abc\n", 110000)}, nil
}

func (s *androidSessions) GetWorkspaceSelectionFileRevision(ctx context.Context, id domain.SessionID, input session.WorkspaceSelectionRevisionInput) (session.WorkspaceFileRevision, error) {
	const original = "Café 🏔\r\n"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d:%s", len(original), original))))
	if _, err := s.GetWorkspaceSnapshotFile(ctx, id, input); err != nil || !input.Snapshot || input.Side != session.WorkspaceBlobAfter ||
		input.ExpectedEntryFingerprint != strings.Repeat("c", 64) || input.ExpectedFileFingerprint != strings.Repeat("d", 64) ||
		input.ExpectedRevision != "" && input.ExpectedRevision != digest {
		return session.WorkspaceFileRevision{}, apierr.Conflict("WORKSPACE_REVISION_STALE", "Reload", nil)
	}
	return session.WorkspaceFileRevision{SessionID: id, Path: input.Path, Side: input.Side, OriginalPath: input.Path,
		FileFingerprint: input.ExpectedFileFingerprint, WorkspaceVersion: strings.Repeat("f", 64), Exists: true,
		Size: int64(len(original)), Content: original, Encoding: "utf-8", Revision: digest}, nil
}

type androidCatalog struct{ controllers.AgentCatalog }

func (androidCatalog) CachedReadiness(context.Context) (agentsvc.Readiness, error) {
	return agentsvc.Readiness{Agents: []domain.AgentReadinessSnapshot{{ID: "codex", Label: "Codex",
		Installation:       domain.AgentInstallationObservation{State: domain.AgentInstallationInstalled},
		Authentication:     domain.AgentAuthenticationObservation{State: domain.AgentAuthenticationAuthorized},
		EffectiveReadiness: domain.AgentReadinessReady}}}, nil
}

func (a androidCatalog) EnsureReadiness(ctx context.Context, _ []string, _ domain.AgentReadinessPurpose) (agentsvc.Readiness, error) {
	return a.CachedReadiness(ctx)
}

func (androidCatalog) Models(context.Context, string, bool) (ports.AgentModelCatalog, error) {
	return ports.AgentModelCatalog{AgentID: "codex", SelectionMode: "catalog", Models: []ports.AgentModelInfo{
		{ID: "demo", Label: "Demo", IsDefault: true, Efforts: []string{"low", "high"}},
		{ID: "other", Label: "Other", Efforts: []string{"low", "high"}},
	}}, nil
}

func (a androidCatalog) ModelCatalog(ctx context.Context, id string, refresh bool) (ports.AgentModelCatalog, error) {
	return a.Models(ctx, id, refresh)
}

type androidAccounts struct {
	controllers.AgentAccountService
}

func (androidAccounts) List(context.Context, bool) ([]agentaccounts.AccountView, error) {
	return []agentaccounts.AccountView{{Account: domain.AgentAccount{ID: "test", Provider: domain.AgentAccountProviderCodex, Email: "work@example.test"}, Default: true, SignedIn: true, LoggedIn: true}}, nil
}

type testScheduledAgents struct{}

func (testScheduledAgents) AutomationAgent(_ context.Context, _ domain.ProjectID, h domain.AgentHarness) domain.AutomationAgent {
	if h != domain.HarnessCodex {
		return domain.AutomationAgent{Harness: h, Unavailable: "Not installed"}
	}
	return domain.AutomationAgent{Harness: h, ApprovalModes: []domain.PermissionMode{domain.PermissionModeDefault}, MemoryStatus: "available", MemoryScope: "host"}
}

func (testScheduledAgents) ValidateAutomationAgent(_ context.Context, r domain.Automation) error {
	if r.Harness != domain.HarnessCodex || r.ApprovalMode != domain.PermissionModeDefault {
		return fmt.Errorf("choose an unattended Codex policy")
	}
	return nil
}
