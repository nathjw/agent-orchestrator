package sessionmanager

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/klauspost/compress/zstd"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	pipeline "github.com/aoagents/agent-orchestrator/backend/internal/observe/usage"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/usage"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func TestChatTaskStopFinalizesUsage(t *testing.T) {
	for _, tc := range []struct {
		name                string
		first, secondTarget domain.AgentHarness
	}{
		{"direct", domain.HarnessDeepSeek, ""},
		{"handoff", domain.HarnessClaudeCode, ""},
		{"rapid return", domain.HarnessClaudeCode, domain.HarnessClaudeCode},
		{"unmetered target", domain.HarnessClaudeCode, domain.HarnessOpenCodeV2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := tc.first
			ctx := t.Context()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			st := sqlitetest.MustOpen(t)
			check(st.UpsertProject(ctx, domain.ProjectRecord{ID: "usage", Path: t.TempDir(), Config: testRoleAgents()}))
			roots := usage.SourceRoots{DeepSeekSessions: t.TempDir(), ClaudeProjects: t.TempDir()}
			dir := filepath.Join(roots.DeepSeekSessions, "repo", "dsh-thread")
			check(os.MkdirAll(dir, 0700))
			encoder, err := zstd.NewWriter(nil)
			check(err)
			defer encoder.Close()
			check(os.WriteFile(filepath.Join(dir, "session.v4.jsonl.zstd"), encoder.EncodeAll([]byte(`{"type":"session","id":"dsh-thread","cwd":"/repo"}`+"\n"), nil), 0600))
			check(os.MkdirAll(filepath.Join(roots.ClaudeProjects, "repo"), 0700))
			claude := `{"type":"assistant","uuid":"a","message":{"id":"a","model":"claude-x","stop_reason":"end_turn","usage":{"input_tokens":8,"output_tokens":2}}}` + "\n"
			check(os.WriteFile(filepath.Join(roots.ClaudeProjects, "repo", "claude-thread.jsonl"), []byte(claude), 0600))
			collector := usage.NewCollector(st, roots, nil)
			life := lifecycle.New(st, nil)
			life.SetUsageFinalizer(collector)
			check(os.WriteFile(filepath.Join(roots.ClaudeProjects, "repo", "fresh-claude.jsonl"), nil, 0600))
			drivers := integrationChatRegistry{}
			for harness, id := range map[domain.AgentHarness]string{domain.HarnessClaudeCode: "claude-thread", domain.HarnessDeepSeek: "dsh-thread", domain.HarnessOpenCodeV2: "unmetered"} {
				create := func() ports.ChatConversation { return newIntegrationChatConversation(id) }
				drivers[harness] = integrationChatDriver{harness: harness, start: create, resume: create}
			}
			var stopErr error
			chat := chatsvc.New(chatsvc.Options{
				Store: st, Sessions: st, Activity: life, Drivers: drivers,
				NewID: uuid.NewString, Log: slog.New(slog.DiscardHandler),
				StopTaskProviderHosts: func(context.Context, domain.SessionID) error { return stopErr },
				StopProviderHost:      func(context.Context, domain.SessionID) error { return nil },
				Reader: chatsvc.SnapshotReaderFunc(func(ctx context.Context, id string) (chatsvc.ConversationRows, error) {
					rows, err := st.LoadConversationSnapshot(ctx, id)
					return chatsvc.ConversationRows{Conversation: rows.Conversation, Turns: rows.Turns, Messages: rows.Messages, Activities: rows.Activities}, err
				})})
			t.Cleanup(func() { chat.StopAll(context.Background()) })
			m := New(Deps{
				Store: st, Chat: integrationChatLauncher{chat}, Lifecycle: life, Runtime: &fakeRuntime{}, Agents: fakeAgents{},
				Workspace: &fakeWorkspace{path: t.TempDir()}, Messenger: &fakeMessenger{}, DataDir: t.TempDir(),
				LookPath: func(string) (string, error) { return "/bin/true", nil }, Logger: slog.New(slog.DiscardHandler),
			})
			rec, _, _, err := m.Spawn(ctx, ports.SpawnConfig{ProjectID: "usage", Harness: first, Kind: domain.KindWorker, RequestedMode: domain.SessionModeChat})
			check(err)
			if first == domain.HarnessClaudeCode {
				check(chat.SwitchProvider(ctx, rec.ID, domain.ProviderSwitchRequest{TargetHarness: domain.HarnessDeepSeek, IdempotencyKey: "switch"}))
			}
			if tc.secondTarget != "" {
				// Return to a fresh Claude thread (or an unsupported usage target)
				// without giving asynchronous discovery a chance to retire either owner.
				drivers[domain.HarnessClaudeCode] = integrationChatDriver{harness: domain.HarnessClaudeCode, start: func() ports.ChatConversation { return newIntegrationChatConversation("fresh-claude") }}
				check(chat.SwitchProvider(ctx, rec.ID, domain.ProviderSwitchRequest{TargetHarness: tc.secondTarget, IdempotencyKey: "switch-again"}))
				assertBinding := func(h domain.AgentHarness, id string, want domain.UsageBindingState) {
					t.Helper()
					b, ok, err := st.GetUsageBinding(ctx, rec.ID, h, id)
					check(err)
					if !ok || b.State != want {
						t.Errorf("%s binding = %+v, want %s", id, b, want)
					}
				}
				assertBinding(first, "claude-thread", domain.UsageBindingFinalizing)
				assertBinding(domain.HarnessDeepSeek, "dsh-thread", domain.UsageBindingFinalizing)
				if tc.secondTarget == domain.HarnessClaudeCode {
					assertBinding(first, "fresh-claude", domain.UsageBindingActive)
				}
				return
			}
			now := time.Now().UTC()
			ingestor := pipeline.NewIngestor(st, pipeline.IngestorConfig{Clock: func() time.Time { return now }})
			settle := func(b domain.UsageBindingRecord) {
				t.Helper()
				if b.State != domain.UsageBindingFinalizing {
					t.Fatalf("expected final read for %+v", b)
				}
				sources, err := st.ListUsageSourcesForBinding(ctx, b.ID)
				check(err)
				if len(sources) != 1 {
					t.Fatalf("sources: %+v", sources)
				}
				result, err := ingestor.Ingest(ctx, sources[0].ID)
				check(err)
				if result.RetryAt == nil {
					t.Fatal("no final read scheduled")
				}
				now = result.RetryAt.Add(time.Second)
				_, err = ingestor.Ingest(ctx, sources[0].ID)
				check(err)
			}
			// Handoff must register the committed target before the next file watch.
			var historical domain.UsageBindingRecord
			if first == domain.HarnessClaudeCode {
				if _, ok, err := st.GetUsageBinding(ctx, rec.ID, domain.HarnessDeepSeek, "dsh-thread"); err != nil || !ok {
					t.Fatalf("switch did not register target: %v", err)
				}
				check(collector.ReconcileSources(ctx, -1))
				old, _, err := st.GetUsageBinding(ctx, rec.ID, first, "claude-thread")
				check(err)
				settle(old)
				historical, _, err = st.GetUsageBinding(ctx, rec.ID, first, "claude-thread")
				check(err)
				if historical.State != domain.UsageBindingComplete {
					t.Fatalf("old provider: %+v", historical)
				}
			}
			check(collector.ReconcileSources(ctx, -1))
			binding := func() domain.UsageBindingRecord {
				b, found, err := st.GetUsageBinding(ctx, rec.ID, domain.HarnessDeepSeek, "dsh-thread")
				check(err)
				if !found {
					t.Fatal("missing DeepSeek binding")
				}
				return b
			}
			if b := binding(); b.State != domain.UsageBindingActive {
				t.Fatalf("live binding = %+v", b)
			}
			stop := func() error {
				t.Helper()
				task, err := m.taskState(ctx, rec.ID)
				check(err)
				_, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: rec.ID, RequestID: uuid.NewString(), Command: domain.TaskStopAndArchive, ExpectedRevision: task.Revision})
				return err
			}
			check(stop())
			stopped, _, err := st.GetSession(ctx, rec.ID)
			check(err)
			if !stopped.IsTerminated || stopped.Activity.State != domain.ActivityExited {
				t.Fatal("worker not archived and exited")
			}
			if b := binding(); b.State != domain.UsageBindingFinalizing {
				t.Errorf("after stop = %+v", b)
			}
			check(usage.NewCollector(st, roots, nil).ReconcileSources(ctx, -1))
			settle(binding())
			settled := binding()
			if settled.State != domain.UsageBindingComplete {
				t.Fatalf("settled: %+v", settled)
			}
			check(stop())
			restored, err := m.RestoreWithMode(ctx, rec.ID)
			check(err)
			check(collector.BackfillActive(ctx))
			check(collector.ReactivateSession(ctx, rec.ID, restored.Session.Metadata.RuntimeLaunchID))
			if binding() != settled {
				t.Fatalf("repeat stop or restore changed settled binding: %+v", binding())
			}
			check(m.ReopenTaskForResume(ctx, rec.ID))
			_, err = m.ResumeAgentWithMode(ctx, rec.ID)
			check(err)
			life.FinalizeStoppedUsage(ctx, restored.Session)
			check(collector.ReconcileSources(ctx, -1))
			if b := binding(); b.ID != settled.ID || b.State != domain.UsageBindingActive {
				t.Fatalf("resumed binding: %+v", b)
			}
			if first == domain.HarnessClaudeCode {
				old, _, err := st.GetUsageBinding(ctx, rec.ID, first, "claude-thread")
				check(err)
				if old != historical {
					t.Fatalf("changed historical binding: %+v", old)
				}
			}
			// Controller shutdown alone cannot confirm a persistent provider host stopped.
			stopErr = ports.ErrChatRecoveryInconclusive
			if err := stop(); !errors.Is(err, stopErr) {
				t.Fatalf("unconfirmed stop: %v", err)
			}
			check(collector.ReconcileSources(ctx, -1))
			if b := binding(); b.State != domain.UsageBindingActive {
				t.Fatalf("unconfirmed stop closed binding: %+v", b)
			}

		})
	}
}
