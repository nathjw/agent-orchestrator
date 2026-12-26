package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/runfile"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	svc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

// Only the harness is controlled. Coordination must commit the binding
// before Submit returns, including on a resumed child.
type workflowChat struct {
	coordination.Messenger
	db                                  *sqlite.Store
	child                               domain.SessionID
	request, turn, conversation, prompt string
}

func (a *workflowChat) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	now := time.Now().UTC()
	parent, _, err := a.db.GetSession(ctx, cfg.TaskParentID)
	if err != nil {
		return domain.Session{}, 0, 0, err
	}
	meta := parent.Metadata
	meta.ProviderConversationID = "thread-" + cfg.ClientRequestID
	meta.Model, meta.Effort = cfg.AgentConfig.Model, cfg.AgentConfig.Effort
	child, _, err := a.db.CreateClientRequestSession(ctx, domain.SessionRecord{ProjectID: parent.ProjectID, TaskParentID: parent.ID, Metadata: meta, Kind: domain.KindTaskAgent, Mode: cfg.RequestedMode, Harness: cfg.Harness, ClientRequestID: cfg.ClientRequestID, ClientRequestHash: cfg.ClientRequestHash, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		return domain.Session{}, 0, 0, err
	}
	return domain.Session{SessionRecord: child}, 0, 0, a.db.CommitClientRequestSession(ctx, child.ID)
}
func (a *workflowChat) Submit(ctx context.Context, id domain.SessionID, prompt, key string, parent domain.SessionID, meta *domain.MessageMetadata) error {
	now := time.Now().UTC()
	conv, err := a.db.CreateConversation(ctx, key, domain.ConversationScopeSession, "", id, now)
	if err != nil {
		return err
	}
	if conv.ID == key {
		rec, _, err := a.db.GetSession(ctx, id)
		if err != nil {
			return err
		}
		if err = a.db.SetConversationSettings(ctx, conv.ID, domain.ConversationSettings{Model: rec.Metadata.Model, ReasoningEffort: rec.Metadata.Effort}, now); err != nil {
			return err
		}
	}
	if err = a.db.ClaimChatControllerGeneration(ctx, id, key); err != nil {
		return err
	}
	a.child, a.request, a.turn, a.conversation, a.prompt = id, meta.RequestID, key+"-turn", conv.ID, prompt
	_, err = a.db.AppendUserMessage(ctx, conv.ID, id, key, domain.ConversationMessage{ID: key + "-msg", Origin: domain.MessageOriginAutomation, Text: prompt, ClientMessageID: key, SenderSessionID: string(parent), MessageMetadata: meta}, a.turn, now)
	if err != nil {
		return err
	}
	return a.db.BindTurnToProvider(ctx, a.turn, a.turn, now)
}

func wireWorkflowChat(db *sqlite.Store, coordinator *svc.Coordinator) *workflowChat {
	a := &workflowChat{db: db}
	coordinator.Agents = coordination.New(coordination.Deps{Store: db, Messenger: a, Spawner: a, AdmitWorkflowAgent: coordinator.AdmitAgent})
	db.SetWorkflowAgentResolver(func(_ context.Context, _ domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		return flow.TaskAgentSettings{Model: r.Model, Effort: r.Effort}, nil
	})
	return a
}

func pinnedTurn(t *testing.T, dir string, brief string, files []domain.WorkflowInput) (workflowChat, []string, svc.Run, flow.Plan) {
	t.Helper()
	ctx, now := t.Context(), time.Now().UTC()
	db, err := sqlitetest.Open(dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	require.NoError(t, db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: dir, RegisteredAt: now}))
	db.SetWorkflowAgentResolver(func(_ context.Context, _ domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		return flow.TaskAgentSettings{Model: r.Model, Effort: r.Effort}, nil
	})
	const ref = "team.specification@1"
	for _, d := range []flow.Definition{
		{Ref: "team.evidence@2", Source: `apiVersion: ao/v1
id: team.evidence@2
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {appendix: Artifact, briefing: Artifact}
deliverable: briefing
agents: {writer: {template: ao.impact-reader@1}}
steps:
  - {id: a, agent: writer, session: fresh, prompt: Collect, with: {brief: $in.prompt, files: $in.files}, returns: Artifact}
  - {id: b, agent: writer, session: fresh, prompt: Write, with: {brief: $in.prompt, files: $in.files}, returns: Artifact}
  - end: {briefing: $b, appendix: $a}`},
		{Ref: ref, Source: `apiVersion: ao/v1
id: team.specification@1
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {spec: Artifact}
agents:
  writer:
    harness: codex
    model: default
    effort: default
    instructions: Draft a specification.
    inputs: {brief: Text, files: "Artifact[]", evidence: Artifact}
    returns: Artifact
steps:
  - {id: research, call: team.evidence@2, with: {prompt: $in.prompt, files: $in.files}}
  - repeat: 2
    initial: {evidence: $research.appendix}
    steps:
      - {id: draft, agent: writer, session: reuse, prompt: Write, with: {brief: $in.prompt, files: $in.files, evidence: $state.evidence}, returns: Artifact}
      - human: Approve?
        id: decision
        with: {candidate: $draft}
        choices: [approve, revise]
        requireNotes: [revise]
      - if: {eq: [$decision.choice, approve]}
        then:
          - end: {spec: $draft}
    next: {evidence: $research.briefing}
  - end: exhausted`},
	} {
		_, err = db.EditWorkflow(ctx, "demo", "publish", "", d)
		require.NoError(t, err)
	}
	launch, err := db.ResolveWorkflow(ctx, "demo", flow.Selection{Ref: ref, Task: domain.TaskPlanning, Harness: "codex"})
	require.NoError(t, err)
	launch.Files = files
	root, err := db.CreateSession(ctx, domain.SessionRecord{ProjectID: "demo", Metadata: domain.SessionMetadata{WorkspacePath: dir}, Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, TaskType: domain.TaskPlanning, WorkflowRef: ref, WorkflowLaunch: launch, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	require.NoError(t, db.ProvisionWorkflow(ctx, root.ID, brief, true))
	task, _, err := db.GetTaskWorkflow(ctx, root.ID)
	require.NoError(t, err)
	plan, err := flow.Recompile(launch.Graph, launch.Snapshot)
	require.NoError(t, err)
	refs, _, err := db.WorkflowInputs(ctx, root.ID)
	require.NoError(t, err)
	coordinator := svc.Coordinator{Store: db}
	run := svc.Run{Root: root.ID, ID: "run"}
	require.NoError(t, coordinator.Start(ctx, svc.Launch{Run: run, Live: true, Timeout: time.Hour, Epoch: task.Epoch, Plan: plan, Policy: 1, Inputs: flow.Record{"prompt": brief, "files": refs}, Context: flow.Record{"assign": true}}))
	chat := wireWorkflowChat(db, &coordinator)
	impl := &svc.Implementation{Coordinator: &coordinator, Run: run, Plan: plan, Authorize: func(context.Context, svc.Claim) error { return nil }}
	for _, content := range []string{"pinned appendix", "separate briefing", ""} {
		ok, err := coordinator.DispatchOne(ctx, run, impl)
		require.NoError(t, err)
		require.True(t, ok)
		view, err := coordinator.View(ctx, run)
		require.NoError(t, err)
		require.Len(t, view.Commands, 1)
		cmd := view.Commands[0]
		require.NotEmpty(t, cmd.AgentRequest)
		require.Equal(t, cmd.AgentRequest, chat.request)
		if content == "" {
			break
		}
		raw := fmt.Sprintf(`{"content":%q}`, content)
		session, found, err := db.GetSession(ctx, chat.child)
		require.NoError(t, err)
		require.True(t, found)
		_, err = coordinator.AgentIO(caller.WithAgentIdentity(ctx, string(chat.child), "demo", session.CreatedAt.UTC().Format(time.RFC3339Nano)), chat.child, chat.request, &raw)
		require.NoError(t, err)
		require.NoError(t, db.SettleTurn(ctx, chat.conversation, chat.turn, domain.TurnStateCompleted, "", now))
		require.NoError(t, coordinator.Agents.(*coordination.Service).Process(ctx, chat.request))
		require.NoError(t, coordinator.Reconcile(ctx, run, cmd.EffectKey, impl))
	}
	ids := make([]string, len(refs))
	for i, value := range refs {
		r, ok := value.(flow.Ref)
		require.True(t, ok)
		ids[i] = r.ID
	}
	return *chat, ids, run, plan
}

func TestWorkflowSaveScoped(t *testing.T) {
	cfg := setConfigEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir, err := os.MkdirTemp("", "ao-pin-")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(dir) }()
	files := []domain.WorkflowInput{
		{Path: "notes with spaces.md", Content: []byte("original\r\ntext\n")},
		{Path: "image.bin", Content: []byte{0, 0xff, 0xfe, 0, 1}},
		{Path: "large.bin", Content: bytes.Repeat([]byte{0xff, 0x80, 0x42}, (6<<20)+1)},
	}
	original := filepath.Join(dir, files[0].Path)
	require.NoError(t, os.WriteFile(original, files[0].Content, 0600))
	brief := strings.Repeat("q", 110<<10)
	first, refs, run, plan := pinnedTurn(t, dir, brief, files)
	child, key := first.child, first.request
	require.NoError(t, os.WriteFile(original, []byte("replacement"), 0600))

	db, err := sqlite.Open(dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	broker, err := agentcli.New(dir, db)
	require.NoError(t, err)
	env, err := broker.Env(ctx, agentcli.Principal{SessionID: string(child), ProjectID: "demo"})
	require.NoError(t, err)
	for k, v := range env {
		t.Setenv(k, v)
	}
	t.Setenv("AO_SESSION_ID", string(child))
	t.Setenv("AO_PROJECT_ID", "demo")
	require.NoError(t, runfile.Write(cfg.runFile, runfile.Info{PID: os.Getpid(), Port: 1, StartedAt: time.Now()}))
	router := chi.NewRouter()
	var expireAfterChunk, expired atomic.Bool
	controller := controllers.SessionsController{Workflows: &svc.Coordinator{Store: db, Clock: func() time.Time {
		if expired.Load() {
			return time.Now().Add(2 * time.Hour)
		}
		return time.Now()
	}}}
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r)
			if expireAfterChunk.Load() && strings.HasSuffix(r.URL.Path, "/artifact") {
				expired.Store(true)
			}
		})
	})
	router.Route("/api/v1", controller.Register)
	done := make(chan error, 1)
	go func() { done <- broker.Serve(ctx, router) }()
	defer func() { cancel(); require.NoError(t, <-done) }()
	output := t.TempDir()
	save := func(ref, path string) error {
		t.Helper()
		stdout, stderr, err := executeCLI(t, Deps{}, "workflows", "save", "--assignment", key, "--ref", ref, "--output", path)
		require.Empty(t, stdout)
		require.Empty(t, stderr)
		return err
	}
	for i, f := range files {
		if i == 1 {
			t.Setenv(agentcli.EnvSocket, filepath.Join(dir, "unavailable.sock"))
		}
		dest := filepath.Join(output, f.Path)
		require.NoError(t, save(refs[i], dest))
		got, err := os.ReadFile(dest)
		require.NoError(t, err)
		require.True(t, bytes.Equal(got, f.Content), "changed bytes for %s", f.Path)
	}
	replies, err := filepath.Glob(filepath.Join(dir, "agent-cli", "journal", "*.reply"))
	require.NoError(t, err)
	require.Empty(t, replies)
	inputs, stderr, err := executeCLI(t, Deps{}, "workflows", "inputs", "--assignment", key)
	require.NoError(t, err)
	require.Empty(t, stderr)
	require.Less(t, len(inputs), len(brief)+2048)
	require.NotContains(t, inputs, "original")
	require.NotContains(t, inputs, "replacement")
	require.NotContains(t, inputs, base64.StdEncoding.EncodeToString(files[1].Content))
	var data struct {
		Inputs struct {
			Brief    string
			Files    []flow.Ref
			Evidence flow.Ref
		}
		Files map[string]struct {
			Name          string
			Version, Size int
		}
	}
	require.NoError(t, json.Unmarshal([]byte(inputs), &data))
	require.Equal(t, brief, data.Inputs.Brief)
	require.Len(t, data.Inputs.Files, len(files))
	require.Len(t, data.Files, len(files)+1)
	evidence := data.Inputs.Evidence.ID
	require.NotEmpty(t, evidence)
	require.Equal(t, 1, data.Files[evidence].Version)
	dest := filepath.Join(output, "evidence.md")
	require.NoError(t, save(evidence, dest))
	evidenceBody, err := os.ReadFile(dest)
	require.NoError(t, err)
	require.Equal(t, "pinned appendix", string(evidenceBody))
	require.Error(t, save("appendix", filepath.Join(output, "by-label")))
	for i, ref := range refs {
		require.Equal(t, ref, data.Inputs.Files[i].ID)
		require.Equal(t, files[i].Path, data.Files[ref].Name)
		require.Equal(t, 1, data.Files[ref].Version)
		require.Equal(t, len(files[i].Content), data.Files[ref].Size)
	}
	require.Error(t, save(refs[1], original))
	body, err := os.ReadFile(original)
	require.NoError(t, err)
	require.Equal(t, "replacement", string(body))
	require.ErrorContains(t, save("invented", filepath.Join(output, "missing")), "not assigned")
	stdout, _, err := executeCLI(t, Deps{In: strings.NewReader(`{"content":"new draft"}`)}, "workflows", "submit", "--assignment", key, "--file", "-")
	require.NoError(t, err)
	require.Contains(t, stdout, `"accepted": true`)

	// Settle the exact receipt, approve a revision and simulate recovery
	// from the boundary between binding the predecessor and reservation.
	c := controller.Workflows
	chat := wireWorkflowChat(db, c)
	impl := &svc.Implementation{Coordinator: c, Plan: plan, Run: run, Authorize: func(context.Context, svc.Claim) error { return nil }}
	require.NoError(t, db.SettleTurn(ctx, first.conversation, first.turn, domain.TurnStateCompleted, "", time.Now()))
	require.NoError(t, c.Agents.(*coordination.Service).Process(ctx, key))
	current := func() gen.WorkflowCommand {
		v, err := c.View(ctx, run)
		require.NoError(t, err)
		require.Len(t, v.Commands, 1)
		return v.Commands[0]
	}
	require.NoError(t, c.Reconcile(ctx, run, current().EffectKey, impl))
	c.Human = func(context.Context, svc.Run) (string, error) { return "operator", nil }
	gate := current()
	v, err := c.View(ctx, run)
	require.NoError(t, err)
	require.NoError(t, c.Decide(ctx, run, svc.Decision{Key: gate.EffectKey, Revision: gate.Revision, Evidence: v.State.Pending[gate.Path].Evidence, Choice: "revise", Notes: "update", RequestID: "decision"}))
	next := current()
	require.NoError(t, db.WorkflowWrite(ctx, run.Root, func(q *gen.Queries) error {
		claimed, err := q.ClaimWorkflowCommand(ctx, gen.ClaimWorkflowCommandParams{EffectKey: next.EffectKey, Status: "pending", NextStatus: "claimed"})
		if err != nil {
			return err
		}
		_, err = q.BindWorkflowAgent(ctx, gen.BindWorkflowAgentParams{EffectKey: next.EffectKey, Generation: claimed.Generation, AgentRequest: "wf-agent-" + flow.Identity(run, next.EffectKey)})
		return err
	}))
	require.NoError(t, c.Reconcile(ctx, run, next.EffectKey, impl))
	ok, err := c.DispatchOne(ctx, run, impl)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, first.child, chat.child)
	require.Equal(t, first.conversation, chat.conversation)
	require.NotEqual(t, first.turn, chat.turn)
	require.NotEqual(t, key, chat.request)
	require.Contains(t, chat.prompt, "ao workflows inputs --assignment "+chat.request)
	require.Contains(t, chat.prompt, "ao workflows submit --file - --assignment "+chat.request)
	submit := func(selector, content string) error {
		_, _, err := executeCLI(t, Deps{In: strings.NewReader(content)}, "workflows", "submit", "--assignment", selector, "--file", "-")
		return err
	}
	const result = `{"content":"new draft"}`
	_, _, err = executeCLI(t, Deps{}, "workflows", "inputs")
	require.Error(t, err)
	_, _, err = executeCLI(t, Deps{}, "workflows", "inputs", "--assignment", key)
	require.Error(t, err)
	require.Error(t, save(refs[1], filepath.Join(output, "late")))
	require.Error(t, submit(key, result))
	require.Empty(t, current().ResultTurn)
	key = chat.request
	inputs, _, err = executeCLI(t, Deps{}, "workflows", "inputs", "--assignment", key)
	require.NoError(t, err)
	require.NotContains(t, inputs, evidence)
	require.Error(t, save(evidence, filepath.Join(output, "old")))
	for range 2 {
		require.NoError(t, submit(key, result))
	}
	require.ErrorContains(t, submit(key, `{"content":"different"}`), "different result")
	require.Equal(t, chat.turn, current().ResultTurn)
	require.Error(t, submit(first.request, result))
	// A later chunk has to pass the deadline check again. No partial file
	// or staging path may survive a failure.
	expireAfterChunk.Store(true)
	require.ErrorContains(t, save(refs[2], filepath.Join(output, "expired")), "expired")
	entries, err := os.ReadDir(output)
	require.NoError(t, err)
	require.Len(t, entries, len(files)+1)
}

func TestWorkflowSaveDamagedReply(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "child")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("damaged body"))
	}))
	defer server.Close()
	writeRunFileFor(t, cfg, server)
	dir := t.TempDir()
	ref := fmt.Sprintf("input/../../outside/%x", sha256.Sum256([]byte("expected bytes")))
	stdout, stderr, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "workflows", "save", "--assignment", "wf-agent-fixture", "--ref", ref, "--output", filepath.Join(dir, "new"))
	require.ErrorContains(t, err, "digest mismatch")
	require.Empty(t, stdout+stderr)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}
