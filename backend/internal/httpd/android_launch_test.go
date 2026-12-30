package httpd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/codex"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/scratch"
	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/project"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/settings"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// The real session manager, Chat service and SQLite store run behind the paired
// listener with synthetic settings and provider. Record every provider send.
type launchProvider struct {
	ports.ChatDriver
	ports.ChatConversation
	preflight   func() error
	beforeStart func(domain.SessionID) error
	events      chan ports.ChatEvent
	starts      chan ports.ChatStartConfig
	sends       chan string
	only        ports.PermissionMode
	approvals   chan ports.PermissionMode
}

func (*launchProvider) Agent(h domain.AgentHarness) (ports.Agent, bool) {
	return codex.New(), h == domain.HarnessCodex
}
func (*launchProvider) SupportsChat(h domain.AgentHarness) bool { return h == domain.HarnessCodex }
func (p *launchProvider) Driver(h domain.AgentHarness) (ports.ChatDriver, error) {
	if !p.SupportsChat(h) {
		return nil, ports.ErrChatUnsupported
	}
	return p, nil
}
func (p *launchProvider) SupportsPermissionMode(mode ports.PermissionMode) bool {
	return p.only == "" || p.only == mode
}
func (*launchProvider) Harness() domain.AgentHarness { return domain.HarnessCodex }
func (p *launchProvider) Probe(context.Context) (ports.ChatCapabilities, error) {
	return p.Capabilities(), nil
}
func (*launchProvider) Capabilities() ports.ChatCapabilities {
	return ports.ChatCapabilities{ports.ChatCapabilityStreaming: true, ports.ChatCapabilityApprovals: true, ports.ChatCapabilityInterrupt: true, ports.ChatCapabilityResume: true}
}
func (p *launchProvider) ValidateEnvironment(context.Context, map[string]string) error {
	if p.preflight != nil {
		return p.preflight()
	}
	return nil
}
func (p *launchProvider) Start(_ context.Context, cfg ports.ChatStartConfig) (ports.ChatConversation, error) {
	if p.beforeStart != nil {
		if err := p.beforeStart(cfg.SessionID); err != nil {
			return nil, err
		}
	}
	p.starts <- cfg
	conversation := *p
	conversation.events = make(chan ports.ChatEvent)
	return &conversation, nil
}
func (*launchProvider) ProviderConversationID() string   { return "thread" }
func (p *launchProvider) Events() <-chan ports.ChatEvent { return p.events }
func (p *launchProvider) Close() error                   { close(p.events); return nil }
func (p *launchProvider) SendTurn(_ context.Context, msg ports.ChatUserMessage) (ports.ChatTurnRef, error) {
	p.approvals <- msg.Settings.Approval
	p.sends <- msg.Text
	return ports.ChatTurnRef{ProviderTurnID: "first"}, nil
}

type launchChat struct{ *chat.Service }

// Keep automatic branch naming separate from the opening turn recorded by the provider.
func (launchChat) RunBackgroundTask(context.Context, domain.AgentHarness, ports.ChatStartConfig, string) (string, error) {
	return `{"title":"Compare","slug":"compare"}`, nil
}

func (c launchChat) DrainChatQueue(ctx context.Context, id domain.SessionID) error {
	return c.DrainQueued(ctx, id)
}
func (c launchChat) QueueChatPrompt(context.Context, domain.SessionID, string) (string, error) {
	panic("unexpected async launch")
}

type launchSettings struct {
	settings.Store
	directory string
}

func (s *launchSettings) GetAppSettings(context.Context) (settings.Snapshot, error) {
	return settings.Snapshot{MemoryDirectory: s.directory}, nil
}

type launchHost struct {
	id, token string
	lan       http.Handler
	store     *sqlite.Store
	provider  *launchProvider
	settings  *launchSettings
	workflow  *workflow.Host
}

func newLaunchHost(t *testing.T, id string) *launchHost {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AO_DATA_DIR", dir)
	st := sqlitetest.MustOpen(t)
	services := launchServices(t, st, dir)
	router := NewRouterWithControl(config.Config{DataDir: dir}, discardLogger(), nil, APIDeps{HostID: id, Projects: project.New(st), Sessions: services.sessions, Settings: services.defaults, Conversations: services.chat, TaskAutoMerge: st, Workflows: &workflow.Coordinator{Store: st}}, ControlDeps{})
	lan := NewMobileLAN(router, id, 0, discardLogger())
	devices, err := mobilebridge.LoadAccessDevices(mobilebridge.AccessDevicesPath(dir))
	require.NoError(t, err)
	lan.UseDeviceCredentials(devices, nil)
	_, token, err := devices.Issue("android", "phone", time.Now())
	require.NoError(t, err)
	return &launchHost{id, token, lan.handler, st, services.provider, services.prefs, services.live}
}

type androidLaunchServices struct {
	sessions *session.Service
	defaults *settings.Service
	chat     *chat.Service
	provider *launchProvider
	prefs    *launchSettings
	live     *workflow.Host
}

func launchServices(t *testing.T, st *sqlite.Store, dir string) androidLaunchServices {
	t.Helper()
	ws, err := scratch.New(scratch.Options{ManagedRoot: filepath.Join(dir, "worktrees")})
	require.NoError(t, err)
	provider := &launchProvider{events: make(chan ports.ChatEvent), starts: make(chan ports.ChatStartConfig, 8), sends: make(chan string, 8), approvals: make(chan ports.PermissionMode, 8)}
	chatSvc := chat.New(chat.Options{Store: st, Reader: st, PageReader: chat.SnapshotPageReaderFunc(st.LoadConversationSnapshotRange), Sessions: st, Drivers: provider, NewID: uuid.NewString, DataDir: dir, Log: discardLogger()})
	t.Cleanup(func() { chatSvc.StopAll(context.Background()) })
	prefs := &launchSettings{}
	defaults := settings.New(prefs, chatSvc, settings.Offering{}, nil)
	lc := lifecycle.New(st, nil)
	manager := sessionmanager.New(sessionmanager.Deps{Store: st, Workspace: ws, Agents: provider, Defaults: defaults, Chat: launchChat{chatSvc}, Lifecycle: lc, DataDir: dir, Logger: discardLogger()})
	sessions := session.New(manager, st)
	live := &workflow.Host{Coordinator: &workflow.Coordinator{Store: st}, Sessions: manager, Lifecycle: lc, DrainChatQueue: chatSvc.DrainQueued,
		Merge: &workqueue.TaskMergeService{Store: st, Runtime: workqueue.SessionRuntime{Store: st, Sessions: sessions}}}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, manager.WaitBackgroundWorkers(ctx))
	})
	return androidLaunchServices{sessions, defaults, chatSvc, provider, prefs, live}
}

// Start after request replay to prove the HTTP handler did not send a second
// opening and the pinned workflow can still deliver the original one.
func (h *launchHost) deliverOpening(t *testing.T, id domain.SessionID) {
	t.Helper()
	owner, err := h.store.WorkflowOwner(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, "engine", owner.Executor)
	require.Equal(t, domain.ImplementationWorkflow, owner.WorkflowRef)
	require.True(t, owner.Assign)
	require.Empty(t, h.provider.sends)
	conv, err := h.store.ConversationForSession(t.Context(), id)
	require.NoError(t, err)
	// The provider ID is visible before dispatch finishes marking the controller
	// busy. Keep the workflow alive through follow-up sends, which serialize
	// with dispatch, and join it when the test context is cancelled.
	ctx := t.Context()
	done := h.workflow.Start(ctx, discardLogger())
	t.Cleanup(func() { <-done })
	require.Eventually(t, func() bool {
		if len(h.provider.sends) == 0 {
			return false
		}
		snapshot, err := h.store.LoadConversationSnapshot(ctx, conv.ID)
		return err == nil && len(snapshot.Turns) == 1 && snapshot.Turns[0].ProviderTurnID == "first"
	}, 5*time.Second, 10*time.Millisecond, "opening turn acknowledgement was not saved")
}

func (h *launchHost) request(path, body string, change func(*http.Request)) *httptest.ResponseRecorder {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+h.token)
	r.Header.Set("X-AO-Expected-Host-ID", h.id)
	r.Header.Set("Content-Type", "application/json")
	if strings.Contains(body, "attachments") {
		r.Header.Set("X-AO-Attachment-Upload", "1")
	}
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	h.lan.ServeHTTP(w, r)
	return w
}

func (h *launchHost) check(t *testing.T, path, body string, code int) string {
	t.Helper()
	w := h.request(path, body, nil)
	require.Equal(t, code, w.Code, "%s %s", path, w.Body.String())
	return w.Body.String()
}

const standalonePreview = "standalone/launch?worker=codex"
const standaloneReceipt = "standalone/receipts/first"
const standaloneBody = `{"clientRequestId":"first","kind":"worker","mode":"chat","harness":"codex","prompt":"Compare","useMemories":false}`

func TestAndroidStandaloneLaunch(t *testing.T) {
	ctx := t.Context()
	a, b := newLaunchHost(t, "alpha"), newLaunchHost(t, "beta")
	a.settings.directory = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(a.settings.directory, "MEMORY.md"), []byte("PRIVATE INDEX"), 0600))
	var preview controllers.StandaloneLaunchResponse
	result := a.check(t, standalonePreview, "", 200)
	require.NotContains(t, result, "PRIVATE")
	require.NotContains(t, result, a.settings.directory)
	require.NoError(t, json.Unmarshal([]byte(result), &preview))
	require.Equal(t, []domain.AgentHarness{domain.HarnessCodex}, preview.ChatHarnesses)
	require.Equal(t, "host", preview.Memories.Source)
	require.Equal(t, "available", preview.Memories.Status)
	require.NotEmpty(t, preview.Memories.Key)
	require.Contains(t, b.check(t, standalonePreview, "", 200), "unconfigured")
	require.Contains(t, a.check(t, "standalone/launch?worker=claude-code", "", 200), "unsupported")
	require.Contains(t, a.check(t, standaloneReceipt, "", 200), `"sessionId":""`)
	body := fmt.Sprintf(`{"clientRequestId":"first","kind":"worker","mode":"chat","harness":"codex","prompt":"Compare","useMemories":true,"expectedMemoryKey":%q,"attachments":[{"mimeType":"text/plain","data":"bm90ZXM="}]}`, preview.Memories.Key)
	// Concurrent duplicate uploads may observe the pending reservation. Drop
	// the successful response and reconcile solely from the saved request ID.
	var replies [4]*httptest.ResponseRecorder
	var wg sync.WaitGroup
	for i := range replies {
		wg.Go(func() { replies[i] = a.request("sessions", body, nil) })
	}
	wg.Wait()
	created := false
	for _, w := range replies {
		if w.Code == 201 {
			created = true
			continue
		}
		require.Equal(t, 409, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "CLIENT_REQUEST_INCOMPLETE")
	}
	require.True(t, created)
	var receipt controllers.TaskReceiptResponse
	require.NoError(t, json.Unmarshal([]byte(a.check(t, standaloneReceipt, "", 200)), &receipt))
	require.Empty(t, receipt.ProjectID)
	require.Equal(t, "first", receipt.ClientRequestID)
	require.NotEmpty(t, receipt.SessionID)
	require.Contains(t, b.check(t, standaloneReceipt, "", 200), `"sessionId":""`)
	require.Contains(t, a.check(t, "projects/lab/task-receipts/first", "", 200), `"sessionId":""`)
	b.settings.directory = a.settings.directory
	// The same directory on a different host cannot satisfy the reviewed key.
	require.Contains(t, b.check(t, "sessions", body, 409), "MEMORIES_CHANGED")
	a.settings.directory = ""
	require.Contains(t, a.check(t, "sessions", body, 201), string(receipt.SessionID))
	for _, change := range []string{
		strings.Replace(body, "Compare", "Changed", 1),
		strings.Replace(body, "bm90ZXM=", "YQ==", 1),
		strings.Replace(body, `"kind"`, `"accountId":"other","kind"`, 1),
		strings.Replace(body, `"kind"`, `"projectId":"lab","kind"`, 1),
		standaloneBody,
	} {
		require.Contains(t, a.check(t, "sessions", change, 409), "CLIENT_REQUEST_CONFLICT")
	}
	// Explicit opt-out still wins when the directory is configured.
	b.check(t, "sessions", standaloneBody, 201)
	for _, host := range []*launchHost{a, b} {
		rows, err := host.store.ListAllSessions(ctx)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		row := rows[0]
		require.True(t, row.IsStandalone())
		require.Empty(t, row.TaskParentID)
		require.Equal(t, domain.KindWorker, row.Kind)
		require.Equal(t, domain.SessionModeChat, row.Mode)
		require.Equal(t, host == a, row.UseMemories)
		require.Len(t, host.provider.starts, 1)
		start := <-host.provider.starts
		require.Equal(t, row.ID, start.SessionID)
		require.Equal(t, host == a, strings.Contains(start.SystemPrompt, "PRIVATE INDEX"))
		host.deliverOpening(t, row.ID)
		require.Len(t, host.provider.sends, 1)
		message := <-host.provider.sends
		require.Equal(t, 1, strings.Count(message, "Compare"))
		if host == a {
			require.Equal(t, receipt.SessionID, row.ID)
			files, err := filepath.Glob(filepath.Join(start.WorkspacePath, attachmentstore.WorkspaceDir, "*.txt"))
			require.NoError(t, err)
			require.Len(t, files, 1, message)
			require.Contains(t, message, filepath.Base(files[0]))
			content, err := os.ReadFile(files[0])
			require.NoError(t, err)
			require.Equal(t, "notes", string(content))
		}
		conv, err := host.store.ConversationForSession(ctx, row.ID)
		require.NoError(t, err)
		snapshot, err := host.store.LoadConversationSnapshot(ctx, conv.ID)
		require.NoError(t, err)
		require.Len(t, snapshot.Turns, 1)
		path := "sessions/" + string(row.ID) + "/conversation"
		var thread controllers.ConversationSnapshotResponse
		require.NoError(t, json.Unmarshal([]byte(host.check(t, path+"?limit=12", "", 200)), &thread))
		require.Equal(t, string(row.ID), string(thread.SessionID))
		require.Len(t, thread.Messages, 1)
		require.Contains(t, thread.Messages[0].Text, "Compare")
		response := host.check(t, path+"/messages", `{"text":"Next question","clientMessageId":"follow-up"}`, 202)
		var queued controllers.SendConversationMessageResponse
		require.NoError(t, json.Unmarshal([]byte(response), &queued))
		require.Equal(t, domain.TurnStateQueued, queued.State)
		require.Empty(t, host.provider.sends)
		followUp, err := host.store.LoadConversationSnapshot(ctx, conv.ID)
		require.NoError(t, err)
		require.Len(t, followUp.Messages, 2)
		require.Equal(t, "follow-up", followUp.Messages[1].ClientMessageID)
		projects, err := host.store.ListProjects(ctx)
		require.NoError(t, err)
		require.Empty(t, projects)
	}
}

func TestAndroidLaunchControl(t *testing.T) {
	h := newLaunchHost(t, "alpha")
	for path, body := range map[string]string{standalonePreview: "", standaloneReceipt: "", "projects/lab/task-launch": "", "projects/lab/task-receipts/first": "", "sessions": standaloneBody} {
		for code, change := range map[int]func(*http.Request){
			401: func(r *http.Request) { r.Header.Del("Authorization") },
			421: func(r *http.Request) { r.Header.Set("X-AO-Expected-Host-ID", "beta") },
			403: func(r *http.Request) { r.Header.Set(caller.Header, "lab-1") },
		} {
			require.Equal(t, code, h.request(path, body, change).Code, path)
		}
		require.Equal(t, 403, h.request(path, body, func(r *http.Request) { *r = *r.WithContext(caller.WithAgentScope(r.Context(), "lab-1", "lab")) }).Code, path)
	}
	h.check(t, "standalone/launch?projectId=lab", "", 400)
	h.check(t, standaloneReceipt+"?accountId=other", "", 400)
	h.check(t, "standalone/receipts/"+strings.Repeat("x", 129), "", 400)
	require.Contains(t, h.check(t, "standalone/receipts/a%2Fb", "", 200), `"clientRequestId":"a/b"`)
	require.Contains(t, h.check(t, "standalone/receipts/a%252Fb", "", 200), `"clientRequestId":"a%2Fb"`)
	h.check(t, "projects/__standalone__/task-launch", "", 400)
	h.check(t, "projects/%20/task-receipts/first", "", 400)
	h.check(t, "projects/missing/task-launch", "", 404)
	require.Contains(t, h.check(t, "sessions", strings.Replace(standaloneBody, "false", "true", 1), 400), "MEMORY_DIRECTORY_REQUIRED")
	require.Contains(t, h.check(t, "sessions", strings.Replace(standaloneBody, `"kind"`, `"expectedMemoryKey":"stale","kind"`, 1), 400), "INVALID_MEMORY_CHOICE")
	h.check(t, "sessions", strings.Replace(standaloneBody, `"kind"`, `"projectId":"missing","kind"`, 1), 404)
	h.check(t, "sessions", strings.Replace(standaloneBody, `"kind"`, `"attachments":[{"data":"!"}],"kind"`, 1), 400)
	require.Contains(t, h.check(t, "sessions", strings.Replace(standaloneBody, `"kind"`, `"accountId":"unknown","kind"`, 1), 404), "AGENT_ACCOUNT_NOT_FOUND")
	require.Contains(t, h.check(t, "sessions", strings.Replace(standaloneBody, "Compare", strings.Repeat("a", 102401), 1), 400), "PROMPT_TOO_LONG")
	require.Empty(t, h.provider.starts)
	now := time.Now()
	_, fresh, err := h.store.CreateClientRequestSession(t.Context(), domain.SessionRecord{
		ClientRequestID: "first", ClientRequestHash: "pending", Kind: domain.KindWorker,
		Mode: domain.SessionModeChat, Harness: domain.HarnessCodex, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	require.True(t, fresh)
	require.Contains(t, h.check(t, standaloneReceipt, "", 409), "CLIENT_REQUEST_INCOMPLETE")
	require.Contains(t, h.check(t, "projects/lab/task-receipts/first", "", 200), `"sessionId":""`)
}

func TestAndroidLaunchMemories(t *testing.T) {
	ctx := t.Context()
	h := newLaunchHost(t, "lab")
	host, project := t.TempDir(), t.TempDir()
	for dir, index := range map[string]string{host: "PRIVATE HOST INDEX", project: "PRIVATE PROJECT INDEX"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(index), 0600))
	}
	h.settings.directory = host
	p := domain.ProjectRecord{ID: "lab", Kind: domain.ProjectKindScratch, Path: t.TempDir(), RegisteredAt: time.Now(), Config: domain.ProjectConfig{
		Worker: domain.RoleOverride{Harness: domain.HarnessCodex}, Env: map[string]string{"EXAMPLE": "PRIVATE ENV"}, AgentRules: "PRIVATE RULES",
	}}
	preview := func(dir string) sessionmanager.TaskLaunchDefaults {
		t.Helper()
		p.Config.MemoryDirectory = dir
		require.NoError(t, h.store.UpsertProject(ctx, p))
		result := h.check(t, "projects/lab/task-launch", "", 200)
		for _, private := range []string{host, project, "PRIVATE", "memoryDirectory", "agentRules"} {
			require.NotContains(t, result, private)
		}
		var response controllers.TaskLaunchResponse
		require.NoError(t, json.Unmarshal([]byte(result), &response))
		require.NotNil(t, response.Defaults.Memories)
		require.Equal(t, domain.HarnessCodex, response.Defaults.Worker)
		return response.Defaults
	}
	inherited := preview("")
	require.Equal(t, "host", inherited.Memories.Source)
	require.Equal(t, "available", inherited.Memories.Status)
	body := func(choice sessionmanager.TaskLaunchDefaults) string {
		return fmt.Sprintf(`{"projectId":"lab","clientRequestId":"first","mode":"chat","harness":"codex","prompt":"Compare","taskType":"planning","useMemories":true,"expectedLaunchKey":%q,"expectedMemoryKey":%q}`, choice.Key, choice.Memories.Key)
	}
	stale := preview(filepath.Join(project, "missing"))
	require.Equal(t, "unavailable", stale.Memories.Status)
	require.Empty(t, stale.Memories.Key)
	result := h.check(t, "sessions", body(stale), 400)
	require.Contains(t, result, "MEMORY_INDEX_INVALID")
	require.NotContains(t, result, project)
	override := preview(project)
	require.Equal(t, "project", override.Memories.Source)
	require.NotEmpty(t, override.Memories.Key)
	require.Equal(t, inherited.Key, override.Key)
	require.NotEqual(t, inherited.Memories.Key, override.Memories.Key)
	require.Contains(t, h.check(t, "sessions", body(inherited), 409), "MEMORIES_CHANGED")
	require.Contains(t, h.check(t, "projects/lab/task-launch?worker=claude-code", "", 200), "unsupported")
	require.Contains(t, h.check(t, "sessions", strings.NewReplacer("codex", "claude-code", "false", "true").Replace(standaloneBody), 400), "MEMORIES_UNSUPPORTED")
	var standalone controllers.StandaloneLaunchResponse
	require.NoError(t, json.Unmarshal([]byte(h.check(t, standalonePreview, "", 200)), &standalone))
	require.Equal(t, "host", standalone.Memories.Source)
	require.NotEqual(t, inherited.Memories.Key, standalone.Memories.Key)
	require.Contains(t, h.check(t, "sessions", strings.Replace(body(inherited), `"projectId":"lab",`, "", 1), 409), "TASK_CHANGED")
	require.Empty(t, h.provider.starts)
	h.check(t, "sessions", body(override), 201)
	require.Len(t, h.provider.starts, 1)
	start := <-h.provider.starts
	require.Contains(t, start.SystemPrompt, "PRIVATE PROJECT INDEX")
	require.NotContains(t, start.SystemPrompt, "PRIVATE HOST INDEX")
	row, ok, err := h.store.GetSession(ctx, start.SessionID)
	require.NoError(t, err)
	require.True(t, ok && row.UseMemories)
	require.Equal(t, domain.TaskPlanning, row.TaskType)
	require.Contains(t, h.check(t, standaloneReceipt, "", 200), `"sessionId":""`)
	require.Contains(t, h.check(t, "projects/lab/task-receipts/first", "", 200), string(start.SessionID))
	require.Contains(t, h.check(t, "sessions", standaloneBody, 409), "CLIENT_REQUEST_CONFLICT")
	_, err = h.store.ArchiveProject(ctx, p.ID, time.Now())
	require.NoError(t, err)
	require.Contains(t, h.check(t, "projects/lab/task-launch", "", 409), "PROJECT_ARCHIVED")
	h.check(t, "sessions", strings.Replace(body(override), "first", "second", 1), 409)
}

func TestAndroidStandaloneReceiptAfterSwitch(t *testing.T) {
	for _, source := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
		t.Run(string(source), func(t *testing.T) {
			ctx := t.Context()
			host := newLaunchHost(t, "alpha")
			now := time.Now()
			row, fresh, err := host.store.CreateClientRequestSession(ctx, domain.SessionRecord{
				ClientRequestID: "first", ClientRequestHash: "launch", Kind: domain.KindWorker,
				Mode: source, Harness: domain.HarnessCodex, CreatedAt: now, UpdatedAt: now,
			})
			require.NoError(t, err)
			require.True(t, fresh)
			require.NoError(t, host.store.CommitClientRequestSession(ctx, row.ID))
			want := domain.SessionID("")
			if source == domain.SessionModeChat {
				want = row.ID
			}
			current := source
			for _, id := range []string{"switch", "return"} {
				target := domain.SessionModeChat
				if current == target {
					target = domain.SessionModeTUI
				}
				_, created, err := host.store.CreateSessionInterfaceTransition(ctx, domain.SessionInterfaceTransition{
					ID: id, SessionID: row.ID, SourceMode: current, TargetMode: target,
					Policy: domain.SessionInterfaceTransitionDrain, HistoryPolicy: domain.SessionInterfaceTransitionHistoryStrict,
					Phase: domain.SessionInterfaceTransitionRequested, CreatedAt: now, UpdatedAt: now,
				})
				require.NoError(t, err)
				require.True(t, created)
				changed, err := host.store.CommitSessionControllerEpoch(ctx, row.ID, current, target, "native", now)
				require.NoError(t, err)
				require.True(t, changed)
				moved, err := host.store.AdvanceSessionInterfaceTransition(ctx, id, domain.SessionInterfaceTransitionRequested, domain.SessionInterfaceTransitionCompleted, "native", "", "", now)
				require.NoError(t, err)
				require.True(t, moved)
				var receipt controllers.TaskReceiptResponse
				require.NoError(t, json.Unmarshal([]byte(host.check(t, standaloneReceipt, "", 200)), &receipt))
				require.Equal(t, want, receipt.SessionID)
				current = target
			}
		})
	}
}

// Exercise the project worker path through the paired listener, including a
// lost response and an attempted change to the same creation request.
func TestAndroidTaskMemoryChoice(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			h := newLaunchHost(t, "lab")
			h.settings.directory = t.TempDir()
			const marker = "SYNTHETIC HOST MEMORY"
			require.NoError(t, os.WriteFile(filepath.Join(h.settings.directory, "MEMORY.md"), []byte(marker), 0600))
			require.NoError(t, h.store.UpsertProject(t.Context(), domain.ProjectRecord{
				ID: "lab", Kind: domain.ProjectKindScratch, Path: t.TempDir(), RegisteredAt: time.Now(),
				Config: domain.ProjectConfig{Worker: domain.RoleOverride{Harness: domain.HarnessCodex}},
			}))
			var preview controllers.TaskLaunchResponse
			data := h.check(t, "projects/lab/task-launch?worker=codex", "", 200)
			require.NotContains(t, data, marker)
			require.NoError(t, json.Unmarshal([]byte(data), &preview))
			require.Equal(t, "host", preview.Defaults.Memories.Source)
			body := func(on bool) string {
				key := ""
				if on {
					key = fmt.Sprintf(`,"expectedMemoryKey":%q`, preview.Defaults.Memories.Key)
				}
				return fmt.Sprintf(`{"projectId":"lab","clientRequestId":"first","kind":"worker","mode":"chat","harness":"codex","prompt":"Compare","taskType":"implementation","expectedLaunchKey":%q,"useMemories":%t%s}`, preview.Defaults.Key, on, key)
			}
			require.NotContains(t, h.check(t, "sessions", body(enabled), 201), marker)
			require.Len(t, h.provider.starts, 1)
			start := <-h.provider.starts
			require.Equal(t, enabled, strings.Contains(start.SystemPrompt, marker))
			row, ok, err := h.store.GetSession(t.Context(), start.SessionID)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, enabled, row.UseMemories)
			require.Equal(t, domain.TaskImplementation, row.TaskType)
			require.Empty(t, row.TaskParentID)
			require.Contains(t, h.check(t, "projects/lab/task-receipts/first", "", 200), string(row.ID))
			require.Contains(t, h.check(t, "sessions", body(enabled), 201), string(row.ID))
			require.Contains(t, h.check(t, "sessions", body(!enabled), 409), "CLIENT_REQUEST_CONFLICT")
			require.Empty(t, h.provider.starts)
			h.deliverOpening(t, row.ID)
			require.Len(t, h.provider.sends, 1)
		})
	}
}

func TestAndroidLaunchPolicy(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		task                 string
		only, override, want domain.PermissionMode
	}{
		{"inherit", "planning", "", "", "accept-edits"},
		{"explicit", "implementation", "", "auto", "auto"},
		{"back to project", "implementation", "", "", "accept-edits"},
		{"standalone", "", "", "", "auto"},
		{"explicit full access", "", "", "default", "default"},
		{"default only", "", "default", "default", "default"},
		{"bypass only", "planning", "bypass-permissions", "bypass-permissions", "bypass-permissions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newLaunchHost(t, "test")
			ctx := t.Context()
			h.provider.only = tc.only
			offer := h.check(t, "agents/chat/permission-modes?agents=codex", "", 200)
			require.Contains(t, offer, `"launchApprovalCheck":true`)
			if tc.only != "" {
				require.Contains(t, offer, fmt.Sprintf(`"modes":[%q]`, tc.only))
			}
			require.Empty(t, h.provider.starts)
			fields := map[string]any{"mode": "chat", "clientRequestId": "first", "harness": "codex", "prompt": "Compare", "useMemories": false,
				"attachments":          []any{map[string]string{"mimeType": "text/plain", "data": "bm90ZXM="}},
				"expectedApprovalMode": tc.want}
			if tc.override != "" {
				fields["approvalMode"] = tc.override
			}
			receiptPath := standaloneReceipt
			var before domain.ProjectRecord
			if tc.task != "" {
				project := domain.ProjectRecord{ID: "lab", Path: t.TempDir(), RegisteredAt: time.Now(),
					Config: domain.ProjectConfig{Worker: domain.RoleOverride{Harness: domain.HarnessCodex}, AgentConfig: domain.AgentConfig{Permissions: "accept-edits"}}}
				if tc.only == "bypass-permissions" {
					project.Config.AgentConfig.Permissions = tc.only
				}
				require.NoError(t, h.store.UpsertProject(ctx, project))
				var err error
				before, _, err = h.store.GetProject(ctx, "lab")
				require.NoError(t, err)
				fields["projectId"], fields["taskType"], fields["branch"] = "lab", tc.task, "lab-task"
				fields["expectedLaunchKey"] = before.WorkerLaunchDefaults("codex").Key
				receiptPath = "projects/lab/task-receipts/first"
			}
			data, err := json.Marshal(fields)
			require.NoError(t, err)
			body := string(data)
			if tc.only != "" {
				delete(fields, "approvalMode")
				if tc.task == "" {
					fields["expectedApprovalMode"] = "auto"
				}
				stale, err := json.Marshal(fields)
				require.NoError(t, err)
				require.Contains(t, h.check(t, "sessions", string(stale), 400), "CHAT_PERMISSION_MODE_UNSUPPORTED")
				require.Empty(t, h.provider.starts)
			}
			h.check(t, "sessions", body, 201)
			var receipt controllers.TaskReceiptResponse
			require.NoError(t, json.Unmarshal([]byte(h.check(t, receiptPath, "", 200)), &receipt))
			require.NotEmpty(t, receipt.SessionID)
			require.Contains(t, h.check(t, "sessions", body, 201), string(receipt.SessionID))
			if tc.override == "" {
				fields["approvalMode"] = tc.want
			} else {
				delete(fields, "approvalMode")
			}
			fields["expectedApprovalMode"] = tc.want
			changed, err := json.Marshal(fields)
			require.NoError(t, err)
			require.Contains(t, h.check(t, "sessions", string(changed), 409), "CLIENT_REQUEST_CONFLICT")
			rows, err := h.store.ListAllSessions(ctx)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Equal(t, tc.want, rows[0].Metadata.Permissions)
			require.False(t, rows[0].UseMemories)
			require.False(t, rows[0].AutoReviewEnabled)
			require.Len(t, h.provider.starts, 1)
			require.Equal(t, tc.want, (<-h.provider.starts).Permissions)
			if tc.task != "planning" {
				h.deliverOpening(t, receipt.SessionID)
			}
			require.Eventually(t, func() bool { return len(h.provider.sends) > 0 }, 3*time.Second, 10*time.Millisecond)
			require.Len(t, h.provider.sends, 1)
			require.Contains(t, <-h.provider.sends, "Compare")
			require.Equal(t, tc.want, <-h.provider.approvals)
			if tc.task != "" {
				after, _, err := h.store.GetProject(ctx, "lab")
				require.NoError(t, err)
				require.Equal(t, before.Config, after.Config)
			}
		})
	}
}

func TestAndroidProjectPolicy(t *testing.T) {
	ctx := t.Context()
	h, second := newLaunchHost(t, "alpha"), newLaunchHost(t, "beta")
	for _, host := range []*launchHost{h, second} {
		for _, id := range []string{"lab", "other"} {
			require.NoError(t, host.store.UpsertProject(ctx, domain.ProjectRecord{ID: id, DisplayName: "Same project", Path: t.TempDir(), RegisteredAt: time.Now(),
				Config: domain.ProjectConfig{AgentConfig: domain.AgentConfig{Permissions: "auto"}, Worker: domain.RoleOverride{Harness: "codex", AgentConfig: domain.AgentConfig{Permissions: "accept-edits"}},
					Orchestrator: domain.RoleOverride{Harness: "codex", AgentConfig: domain.AgentConfig{Permissions: "default"}}}}))
		}
	}
	get := func(host *launchHost, id string) domain.ProjectRecord {
		p, ok, err := host.store.GetProject(ctx, id)
		require.NoError(t, err)
		require.True(t, ok)
		return p
	}
	launch := func(key, override string, want domain.PermissionMode) domain.SessionID {
		t.Helper()
		var preview controllers.TaskLaunchResponse
		require.NoError(t, json.Unmarshal([]byte(h.check(t, "projects/lab/task-launch?worker=codex", "", 200)), &preview))
		if override == "" {
			require.Equal(t, want, preview.Defaults.Config.Permissions)
		}
		body := fmt.Sprintf(`{"projectId":"lab","mode":"chat","taskType":"planning","branch":"lab-%s","harness":"codex","clientRequestId":%q,"prompt":"Compare","useMemories":false,"expectedLaunchKey":%q,"expectedApprovalMode":%q%s}`, key, key, preview.Defaults.Key, want, override)
		h.check(t, "sessions", body, 201)
		require.Eventually(t, func() bool { return len(h.provider.sends) == 1 }, 3*time.Second, 10*time.Millisecond)
		start := <-h.provider.starts
		require.Equal(t, want, start.Permissions)
		require.Contains(t, <-h.provider.sends, "Compare")
		require.Equal(t, want, <-h.provider.approvals)
		return start.SessionID
	}
	id := launch("first", `,"approvalMode":"default"`, "default")
	read := func() string {
		t.Helper()
		var response struct {
			ApprovalPolicy controllers.ConversationApprovalPolicy `json:"approvalPolicy"`
		}
		data := h.check(t, "sessions/"+string(id)+"/conversation/config-options?approvalPolicy=true", "", 200)
		require.NoError(t, json.Unmarshal([]byte(data), &response))
		p := response.ApprovalPolicy
		require.Equal(t, domain.PermissionModeDefault, p.ApprovalMode)
		require.NotNil(t, p.Project)
		require.Equal(t, get(h, "lab").PermissionDefaults(), *p.Project)
		return string(id) + ":" + p.Revision + ":" + p.Project.Revision
	}
	write := func(project, body, header, agent string, want int) {
		t.Helper()
		w := h.request("projects/"+project+"/permissions", body, func(r *http.Request) {
			r.Method = "PATCH"
			if body == "" {
				r.Method = "DELETE"
			}
			if header != "" {
				r.Header.Set("X-AO-Project-Policy", header)
			}
			if agent != "" {
				r.Header.Set(caller.Header, agent)
			}
		})
		require.Equal(t, want, w.Code, w.Body.String())
	}
	const save = `{"permissions":"default","sourceHarness":"codex"}`
	before := get(h, "lab")
	reviewed := read()
	write("lab", save, reviewed, string(id), 403)
	write("lab", "", reviewed, string(id), 403)
	write("lab", save, "bad", "", 400)
	write("other", save, reviewed, "", 409)
	write("lab", strings.Replace(save, "codex", "claude-code", 1), reviewed, "", 409)
	write("lab", strings.Replace(save, "default", "auto", 1), reviewed, "", 409)
	require.Equal(t, before, get(h, "lab"))
	// Desktop changed only the other role after the warning opened.
	cfg := before.Config
	cfg.Orchestrator.AgentConfig.Permissions = "auto"
	ok, err := h.store.UpdateProjectSettings(ctx, "lab", before.DisplayName, cfg)
	require.NoError(t, err)
	require.True(t, ok)
	write("lab", save, reviewed, "", 409)
	require.Equal(t, cfg, get(h, "lab").Config)
	reviewed = read()
	write("lab", save, reviewed, "", 200)
	write("lab", "", reviewed, "", 409)
	require.Empty(t, h.provider.starts)
	require.Empty(t, h.provider.sends)
	after := get(h, "lab").Config
	require.Empty(t, after.Worker.AgentConfig.Permissions)
	require.Empty(t, after.Orchestrator.AgentConfig.Permissions)
	require.Equal(t, domain.PermissionModeBypassPermissions, after.AgentConfig.Permissions)
	pinned := launch("saved", "", "bypass-permissions")
	write("lab", "", read(), "", 200)
	require.Empty(t, get(h, "lab").Config.AgentConfig.Permissions)
	launch("forgotten", "", "auto")
	for session, mode := range map[domain.SessionID]domain.PermissionMode{id: "default", pinned: "bypass-permissions"} {
		row, ok, err := h.store.GetSession(ctx, session)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, mode, row.Metadata.Permissions)
	}
	require.Equal(t, before.Config, get(h, "other").Config)
	require.Equal(t, before.Config, get(second, "lab").Config)
}

func TestAndroidLaunchPromptImage(t *testing.T) {
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	data, err := base64.StdEncoding.DecodeString(png)
	require.NoError(t, err)
	newHost := func(t *testing.T) *launchHost {
		h := newLaunchHost(t, "lab")
		project := domain.ProjectRecord{ID: "lab", Path: t.TempDir(), RegisteredAt: time.Now(), Config: domain.ProjectConfig{Worker: domain.RoleOverride{Harness: domain.HarnessCodex}, AgentConfig: domain.AgentConfig{Permissions: "accept-edits"}}}
		require.NoError(t, h.store.UpsertProject(t.Context(), project))
		return h
	}
	checkOpening := func(t *testing.T, h *launchHost, id domain.SessionID) {
		t.Helper()
		h.deliverOpening(t, id)
		route := "sessions/" + string(id) + "/conversation"
		var snapshot controllers.ConversationSnapshotResponse
		require.NoError(t, json.Unmarshal([]byte(h.check(t, route+"?mobilePage=true&promptFiles=true", "", 200)), &snapshot))
		require.Len(t, snapshot.Messages, 1)
		row := snapshot.Messages[0]
		require.Equal(t, "Compare", row.Text)
		require.Len(t, row.PromptFiles, 1)
		require.True(t, row.PromptFiles[0].Opening)
		require.Equal(t, string(data), h.check(t, fmt.Sprintf("%s/image?sequence=%d&token=%s", route, row.Sequence, row.PromptFiles[0].Token), "", 200))
	}
	t.Run("explicit branch", func(t *testing.T) {
		h := newHost(t)
		before, _, err := h.store.GetProject(t.Context(), "lab")
		require.NoError(t, err)
		body := fmt.Sprintf(`{"mode":"chat","projectId":"lab","clientRequestId":"first","harness":"codex","branch":"lab-task","taskType":"implementation","prompt":"Compare","useMemories":false,"expectedLaunchKey":%q,"expectedApprovalMode":"accept-edits","attachments":[{"mimeType":"image/png","data":%q}]}`, before.WorkerLaunchDefaults("codex").Key, png)
		h.check(t, "sessions", body, 201)
		var receipt controllers.TaskReceiptResponse
		require.NoError(t, json.Unmarshal([]byte(h.check(t, "projects/lab/task-receipts/first", "", 200)), &receipt))
		checkOpening(t, h, receipt.SessionID)
	})
	t.Run("prepared workspace", func(t *testing.T) {
		h := newHost(t)
		var reservation controllers.PrepareTaskResponse
		require.NoError(t, json.Unmarshal([]byte(h.check(t, "projects/lab/tasks/prepare", "{}", 202)), &reservation))
		require.NotEmpty(t, reservation.TaskPreparation)
		prep, found, err := h.store.GetSession(t.Context(), domain.SessionID(reservation.TaskPreparation))
		require.NoError(t, err)
		require.True(t, found && prep.IsTaskPreparation)
		body := fmt.Sprintf(`{"mode":"chat","projectId":"lab","clientRequestId":"first","agent":"codex","taskPreparation":%q,"taskType":"implementation","brief":"Compare","approvalMode":"accept-edits","attachments":[{"mimeType":"image/png","data":%q}]}`, reservation.TaskPreparation, png)
		var response controllers.DelegateTaskResponse
		require.NoError(t, json.Unmarshal([]byte(h.check(t, "orchestrators/delegate", body, 202)), &response))
		id := response.WorkerID
		require.Equal(t, prep.ID, id)
		promoted, found, err := h.store.GetSession(t.Context(), id)
		require.NoError(t, err)
		require.True(t, found && !promoted.IsTaskPreparation)
		require.True(t, promoted.CreatedAt.After(prep.CreatedAt))
		require.Eventually(t, func() bool {
			row, found, err := h.store.GetSession(t.Context(), id)
			return err == nil && found && row.ProvisionState == domain.SessionProvisionReady
		}, 5*time.Second, 10*time.Millisecond)
		checkOpening(t, h, id)
	})
}
