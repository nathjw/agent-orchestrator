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
	"github.com/aoagents/agent-orchestrator/backend/internal/runfile"
	svc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

// Bind a running turn directly so the scoped CLI can reconnect after restart.
func pinnedTurn(t *testing.T, dir string, brief string, files []domain.WorkflowInput) (domain.SessionID, []string) {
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
  - {id: draft, agent: writer, session: fresh, prompt: Write, with: {brief: $in.prompt, files: $in.files, evidence: $research.appendix}, returns: Artifact}
  - end: {spec: $draft}`},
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
	bind := func(request string) (domain.SessionID, string, string, string) {
		view, err := coordinator.View(ctx, run)
		require.NoError(t, err)
		var effect string
		for _, cmd := range view.Commands {
			if cmd.Status == "pending" {
				require.Empty(t, effect)
				effect = cmd.EffectKey
			}
		}
		require.NotEmpty(t, effect)
		turn := request + "-turn"
		require.NoError(t, db.WorkflowWrite(ctx, root.ID, func(q *gen.Queries) error {
			cmd, err := q.ClaimWorkflowCommand(ctx, gen.ClaimWorkflowCommandParams{EffectKey: effect, Status: "pending", NextStatus: "claimed", Expires: now.Add(time.Minute).UnixMilli()})
			if err != nil {
				return err
			}
			_, err = q.BindWorkflowAgent(ctx, gen.BindWorkflowAgentParams{EffectKey: cmd.EffectKey, Generation: cmd.Generation, AgentRequest: request})
			return err
		}))
		key := domain.CoordinationWorkDeliveryID(request)
		child, _, err := db.CreateClientRequestSession(ctx, domain.SessionRecord{ProjectID: "demo", TaskParentID: root.ID, Metadata: root.Metadata, Kind: domain.KindTaskAgent, Mode: domain.SessionModeChat, Harness: domain.HarnessCodex, ClientRequestID: key, ClientRequestHash: "hash", CreatedAt: now, UpdatedAt: now})
		require.NoError(t, err)
		require.NoError(t, db.CommitClientRequestSession(ctx, child.ID))
		_, _, err = db.ReserveCoordinationWork(ctx, domain.CoordinationWork{ID: request, CallerSessionID: root.ID, TargetSessionID: child.ID, RequestHash: "hash", PayloadJSON: "{}", Operation: "spawn", WakeState: "unavailable", CreatedAt: now})
		require.NoError(t, err)
		require.NoError(t, db.WorkflowWrite(ctx, root.ID, func(q *gen.Queries) error { return q.SuppressWorkflowWake(ctx, request) }))
		conv, err := db.CreateConversation(ctx, key, domain.ConversationScopeSession, "", child.ID, now)
		require.NoError(t, err)
		require.NoError(t, db.ClaimChatControllerGeneration(ctx, child.ID, key))
		_, err = db.AppendUserMessage(ctx, conv.ID, child.ID, key, domain.ConversationMessage{ID: request + "-msg", Origin: domain.MessageOriginAutomation, Text: "draft", ClientMessageID: key}, turn, now)
		require.NoError(t, err)
		require.NoError(t, db.BindTurnToProvider(ctx, turn, turn, now))
		require.NoError(t, db.AcceptCoordinationChatTurn(ctx, request, turn, now))
		return child.ID, conv.ID, turn, effect
	}
	for i, content := range []string{"pinned appendix", "separate briefing"} {
		id, conv, turn, effect := bind(fmt.Sprintf("wf-agent-%d", i))
		raw := fmt.Sprintf(`{"content":%q}`, content)
		_, err := coordinator.AgentIO(caller.WithAgentScope(ctx, string(id), "demo"), id, &raw)
		require.NoError(t, err)
		require.NoError(t, db.SettleTurn(ctx, conv, turn, domain.TurnStateCompleted, "", now))
		require.NoError(t, db.FinishCoordinationWork(ctx, fmt.Sprintf("wf-agent-%d", i), "completed", "", "", now))
		coordinator.Clock = func() time.Time { return now.Add(2 * time.Minute) }
		require.NoError(t, coordinator.Reconcile(ctx, run, effect, &svc.Implementation{Coordinator: &coordinator, Run: run, Plan: plan}))
		coordinator.Clock = nil
	}
	child, _, _, _ := bind("wf-agent-fixture")
	ids := make([]string, len(refs))
	for i, value := range refs {
		r, ok := value.(flow.Ref)
		require.True(t, ok)
		ids[i] = r.ID
	}
	return child, ids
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
	child, refs := pinnedTurn(t, dir, brief, files)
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
		stdout, stderr, err := executeCLI(t, Deps{}, "workflows", "save", "--ref", ref, "--output", path)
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
	inputs, stderr, err := executeCLI(t, Deps{}, "workflows", "inputs")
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
	stdout, _, err := executeCLI(t, Deps{In: strings.NewReader(`{"content":"new draft"}`)}, "workflows", "submit", "--file", "-")
	require.NoError(t, err)
	require.Contains(t, stdout, `"accepted": true`)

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
	stdout, stderr, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "workflows", "save", "--ref", ref, "--output", filepath.Join(dir, "new"))
	require.ErrorContains(t, err, "digest mismatch")
	require.Empty(t, stdout+stderr)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}
