package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func (c *scheduledConversation) PreservesProviderOnClose() bool { return c.driver.recovery != nil }

func (c *scheduledConversation) Compact(context.Context) (ports.ChatCompactionResult, error) {
	return ports.ChatCompactionResult{}, c.driver.compact(c)
}
func (d scheduledDriver) RecoverCompaction(_ context.Context, id domain.SessionID, _, _ string, src domain.ConversationSource) (string, error) {
	if d.recovery == nil {
		return "", ports.ErrChatRecoveryInconclusive
	}
	return d.recovery(id, src)
}

func TestAutomationCompactionPolicy(t *testing.T) {
	ctx := t.Context()
	root, mem := t.TempDir(), t.TempDir()
	now := time.Now().UTC()
	st, err := sqlitetest.Open(root)
	require.NoError(t, err)
	calls := 0
	host := startCheckpointFixture(t, ctx, root, mem, st, &now, func(d *scheduledDriver) {
		d.checkpoint = true
		d.compact = func(*scheduledConversation) error { calls++; return nil }
	})
	const settings = `"target":"standalone","harness":"codex","approvalMode":"default","model":"model","effort":"low","rrule":"FREQ=MINUTELY","timezone":"UTC"`
	const create = `"displayName":"Daily","kind":"worker","prompt":"summarize",`
	require.Contains(t, scheduleRequest(t, host.router, "GET", "automations/capabilities", "", 200, nil), `"compactAfterSuccess":true`)
	require.Contains(t, scheduleRequest(t, host.router, "POST", "automations/preview", `{"compactAfterSuccess":true,`+settings+`}`, 400, nil), "COMPACTION_REQUIRES_CONTINUATION")
	require.Contains(t, scheduleRequest(t, host.router, "POST", "automations", `{"requestId":"fresh","compactAfterSuccess":true,`+create+settings+`}`, 400, nil), "COMPACTION_REQUIRES_CONTINUATION")
	input := standaloneInput()
	input.ContinueConversation = true
	a, err := host.svc.Create(ctx, input)
	require.NoError(t, err)
	base := "automations/" + string(a.ID)
	now = a.NextRunAt
	require.NoError(t, host.svc.Tick(ctx, now))
	l := <-host.calls
	host.answers <- "full history"
	waitTurn(t, st, l.cfg.SessionID)
	require.NoError(t, host.svc.Reconcile(ctx))
	require.Zero(t, calls)
	scheduleRequest(t, host.router, "PATCH", base, `{"expectedRevision":1,"requestId":"on","compactAfterSuccess":true}`, 200, nil)
	host.close()

	st, err = sqlite.OpenPreMigrated(root)
	require.NoError(t, err)
	host = startCheckpointFixture(t, ctx, root, mem, st, &now, func(d *scheduledDriver) { d.checkpoint = true })
	defer host.close()
	input.RequestID = "another"
	input.CompactAfterSuccess = true
	_, err = host.svc.Create(ctx, input)
	require.Error(t, err)
	require.Contains(t, scheduleRequest(t, host.router, "POST", "automations/preview", fmt.Sprintf(`{"automationId":%q}`, a.ID), 400, nil), "COMPACTION_UNAVAILABLE")
	now = now.Add(time.Minute)
	require.Error(t, host.svc.Tick(ctx, now))
	require.Empty(t, host.calls)
	scheduleRequest(t, host.router, "PATCH", base, `{"expectedRevision":2,"requestId":"off","compactAfterSuccess":false}`, 200, nil)
	now = now.Add(time.Minute)
	require.NoError(t, host.svc.Tick(ctx, now))
	next := <-host.calls
	require.NotNil(t, next.cfg.Source)
	require.Equal(t, "opening", next.cfg.Source.ProviderTurnID)
	host.answers <- "second"
	waitTurn(t, st, next.cfg.SessionID)
	require.NoError(t, host.svc.Reconcile(ctx))
	a, err = host.svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.EqualValues(t, 2, a.CheckpointGeneration)
	require.False(t, a.CompactAfterSuccess)
	require.Contains(t, scheduleRequest(t, host.router, "PATCH", base, `{"expectedRevision":3,"requestId":"invalid","continueConversation":false,"compactAfterSuccess":true,"confirmCheckpointGeneration":2}`, 400, nil), "COMPACTION_REQUIRES_CONTINUATION")
}

func TestAutomationCompaction(t *testing.T) {
	for _, scenario := range []string{
		"stop", "worker failed", "late", "restart", "unknown restart", "running restart", "cancel running restart",
		"mismatched running restart", "incomplete restart", "invalid restart", "wrong id restart", "rerouted restart",
		"persistence", "rejected", "failed turn", "child reroute", "selected model", "rerouted back", "wrong thread", "timeout", "unregistered", "approval",
	} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			root, mem := t.TempDir(), t.TempDir()
			memory := filepath.Join(mem, "MEMORY.md")
			require.NoError(t, os.WriteFile(memory, []byte("unchanged"), 0600))
			now := time.Now().UTC().Truncate(time.Minute)
			st, err := sqlitetest.Open(root)
			require.NoError(t, err)
			var provider *scheduledConversation
			calls, probes := 0, 0
			start := func() checkpointRuntime {
				return startCheckpointFixture(t, ctx, root, mem, st, &now, func(d *scheduledDriver) {
					d.checkpoint = true
					d.compact = func(c *scheduledConversation) error {
						calls++
						provider = c
						switch scenario {
						case "late", "unknown restart":
							return context.DeadlineExceeded
						case "rejected":
							return ports.ErrChatCapabilityUnavailable
						}
						return nil
					}
					d.recovery = func(id domain.SessionID, src domain.ConversationSource) (string, error) {
						probes++
						require.Contains(t, scenario, "restart")
						require.Equal(t, provider.cfg.SessionID, id)
						require.Equal(t, provider.ProviderConversationID(), src.ProviderConversationID)
						require.Equal(t, "opening", src.ProviderTurnID)
						switch scenario {
						case "invalid restart":
							return "", domain.ErrCheckpointMissing
						case "incomplete restart":
							return "", ports.ErrChatHistoryUnsettled
						case "wrong id restart", "mismatched running restart":
							return "different", nil
						case "rerouted restart":
							return "", domain.ErrCheckpointRerouted
						}
						return "compact", nil
					}
				})
			}
			host := start()
			defer func() { host.close() }()
			input := standaloneInput()
			input.ContinueConversation = true
			input.CheckpointName = "cursor.txt"
			input.UseMemories = true
			input.MemoryScope = "host"
			a, err := host.svc.Create(ctx, input)
			require.NoError(t, err)
			now = a.NextRunAt
			base := "automations/" + string(a.ID)
			run := func(value string) checkpointLaunch {
				t.Helper()
				require.NoError(t, host.svc.Tick(ctx, now))
				var launch checkpointLaunch
				select {
				case launch = <-host.calls:
				case <-time.After(4 * time.Second):
					t.Fatal("missing worker")
				}
				rec, err := host.sessions.GetRecord(ctx, launch.cfg.SessionID)
				require.NoError(t, err)
				require.True(t, rec.UseMemories)
				require.Equal(t, input.ApprovalMode, launch.cfg.Permissions)
				if value == "next" {
					data, err := os.ReadFile(filepath.Join(launch.cfg.WorkspacePath, ".ao-checkpoint", "cursor.txt"))
					require.NoError(t, err)
					require.Equal(t, "new", string(data))
				}
				if value == "new" && scenario == "unregistered" {
					require.NoError(t, os.WriteFile(filepath.Join(rec.Metadata.ArtifactDir, "cursor.txt"), []byte(value), 0600))
				} else if value != "" {
					registerCheckpointArtifact(t, ctx, launch.cfg, rec.Metadata.ArtifactDir, "cursor.txt", value, 200)
				}
				host.answers <- value
				waitTurn(t, st, launch.cfg.SessionID)
				require.NoError(t, host.svc.Reconcile(ctx))
				return launch
			}
			get := func() domain.Automation {
				t.Helper()
				current, err := host.svc.Get(ctx, a.ID)
				require.NoError(t, err)
				return current
			}
			run("previous")
			require.Zero(t, calls)
			prior := get()
			require.EqualValues(t, 1, prior.CheckpointGeneration)
			scheduleRequest(t, host.router, "PATCH", base, `{"expectedRevision":1,"requestId":"on","compactAfterSuccess":true}`, 200, nil)
			now = now.Add(time.Minute)
			if scenario == "worker failed" {
				run("")
				require.Zero(t, calls)
				require.Equal(t, prior.CheckpointHead, get().CheckpointHead)
				require.Equal(t, domain.AutomationRunFailed, get().LatestRun.Status)
				return
			}
			launch := run("new")
			require.Equal(t, 1, calls)
			require.Equal(t, launch.cfg.SessionID, provider.cfg.SessionID)
			require.Equal(t, prior.CheckpointHead, get().CheckpointHead)
			candidate := get().LatestRun
			op := candidate.Checkpoint.Compaction
			require.NotNil(t, op)
			require.NotEmpty(t, op.OperationID)
			route := base + "/runs/" + string(candidate.ID)
			restart := func() {
				t.Helper()
				host.sessions.runtime.StopAll(ctx)
				host.close()
				st, err = sqlite.OpenPreMigrated(root)
				require.NoError(t, err)
				host = start()
			}
			const scopedTurn = "codex:3:xyzcompact"
			if scenario != "rejected" {
				require.Equal(t, "compacting", op.Status)
				require.Equal(t, "compacting", candidate.Stage)
				require.NoError(t, host.svc.Reconcile(ctx))
				require.Equal(t, 1, calls)
				require.Equal(t, domain.AutomationRunRunning, get().LatestRun.Status)
				switch scenario {
				case "stop":
					scheduleRequest(t, host.router, "POST", route+"/stop", `{"requestId":"stop","expectedRevision":2,"expectedAttempt":1}`, 200, nil)
					require.Equal(t, domain.AutomationRunCancelled, get().LatestRun.Status)
					require.Equal(t, prior.CheckpointHead, get().CheckpointHead)
					return
				case "timeout":
					now = now.Add(6 * time.Minute)
				case "unknown restart":
					restart()
				case "approval":
					denied := make(chan string, 1)
					provider.driver.deny = denied
					provider.events <- ports.ChatEvent{Kind: ports.ChatEventApprovalRequested, ProviderTurnID: "compact", RequestID: "request", Decisions: []ports.ChatDecisionOption{{ID: "deny", Kind: ports.ChatDecisionRejectOnce}}}
					select {
					case decision := <-denied:
						require.Equal(t, "deny", decision)
					case <-time.After(3 * time.Second):
						t.Fatal("approval was not rejected")
					}
				default:
					c, err := st.ConversationForSession(ctx, launch.cfg.SessionID)
					require.NoError(t, err)
					thread := provider.ProviderConversationID()
					if strings.HasSuffix(scenario, "running restart") {
						provider.events <- ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderConversationID: thread, ProviderTurnID: scopedTurn}
						require.Eventually(t, func() bool {
							turn, err := st.TurnByProviderID(ctx, c.ID, scopedTurn)
							return err == nil && turn.State == domain.TurnStateRunning
						}, 3*time.Second, time.Millisecond)
						restart()
						turn, err := st.TurnByProviderID(ctx, c.ID, scopedTurn)
						require.NoError(t, err)
						require.Equal(t, domain.TurnStateRunning, turn.State)
						if scenario == "cancel running restart" {
							scheduleRequest(t, host.router, "POST", route+"/stop", `{"requestId":"stop","expectedRevision":2,"expectedAttempt":1}`, 200, nil)
						}
						break
					}
					provider.events <- ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderConversationID: thread, ProviderTurnID: "compact"}
					marker := thread
					if scenario == "wrong thread" {
						marker = "unrelated"
					}
					provider.events <- ports.ChatEvent{Kind: ports.ChatEventCompacted, ProviderConversationID: marker, ProviderTurnID: "compact", ProviderItemID: "item"}
					require.Eventually(t, func() bool {
						v, err := st.ConversationForSession(ctx, launch.cfg.SessionID)
						return err == nil && v.CompactedAt != nil
					}, 3*time.Second, time.Millisecond)
					require.NoError(t, host.svc.Reconcile(ctx))
					require.Equal(t, prior.CheckpointHead, get().CheckpointHead)
					reroute := func(id, from, to string) {
						provider.events <- ports.ChatEvent{Kind: ports.ChatEventModelRerouted, ProviderConversationID: id, ProviderTurnID: "compact", Reroute: &ports.ChatModelReroute{FromModel: from, ToModel: to}}
					}
					switch scenario {
					case "rerouted back":
						reroute(thread, launch.cfg.Model, "other")
						reroute(thread, "other", launch.cfg.Model)
					case "selected model":
						reroute(thread, "other", launch.cfg.Model)
					case "child reroute":
						reroute("child", launch.cfg.Model, "other")
					}
					state := domain.TurnStateCompleted
					if scenario == "failed turn" {
						state = domain.TurnStateFailed
					}
					provider.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderConversationID: thread, ProviderTurnID: "compact", TurnState: state}
					require.Eventually(t, func() bool {
						turn, err := st.TurnByProviderID(ctx, c.ID, "compact")
						return err == nil && turn.State == state
					}, 3*time.Second, time.Millisecond)
					if scenario == "rerouted back" {
						projected, err := st.ConversationForSession(ctx, launch.cfg.SessionID)
						require.NoError(t, err)
						require.NotNil(t, projected.ModelReroute)
						require.Equal(t, launch.cfg.Model, projected.ModelReroute.ToModel)
					}
					if strings.HasSuffix(scenario, "restart") {
						restart()
					}
					if scenario == "wrong thread" {
						now = now.Add(6 * time.Minute)
					}
				}
				if scenario == "persistence" {
					failCheckpointCommit(t, ctx, root, host.svc)
					require.Equal(t, prior.CheckpointHead, get().CheckpointHead)
					require.Equal(t, "checkpoint-finalize", get().LatestRun.Stage)
					body := `{"requestId":"finish","expectedRevision":2,"expectedAttempt":1,"expectedGeneration":1}`
					for range 2 {
						scheduleRequest(t, host.router, "POST", route+"/retry-finalization", body, 200, nil)
					}
				} else {
					require.NoError(t, host.svc.Reconcile(ctx))
				}
			}
			if scenario == "incomplete restart" {
				require.Equal(t, prior.CheckpointHead, get().CheckpointHead)
				require.Equal(t, "compacting", get().LatestRun.Checkpoint.Compaction.Status)
				now = now.Add(6 * time.Minute)
				require.NoError(t, host.svc.Reconcile(ctx))
				require.Equal(t, 2, probes)
			} else if scenario == "cancel running restart" {
				require.Zero(t, probes)
			} else if strings.HasSuffix(scenario, "restart") {
				require.NoError(t, host.svc.Reconcile(ctx))
				require.Equal(t, 1, probes)
			}
			if strings.HasSuffix(scenario, "running restart") {
				c, err := st.ConversationForSession(ctx, launch.cfg.SessionID)
				require.NoError(t, err)
				turn, err := st.TurnByProviderID(ctx, c.ID, scopedTurn)
				require.NoError(t, err)
				want := domain.TurnStateInterrupted
				if scenario == "running restart" {
					want = domain.TurnStateCompleted
				}
				require.Equal(t, want, turn.State)
				work, err := st.TurnByProviderID(ctx, c.ID, "opening")
				require.NoError(t, err)
				require.Equal(t, domain.TurnStateCompleted, work.State)
				blockers, err := st.DaemonUpdateBlockers(ctx)
				require.NoError(t, err)
				for _, b := range blockers {
					require.False(t, b.Kind == "turn" && b.SessionID == string(launch.cfg.SessionID), "unfinished turn %s", b.TurnID)
				}
			}
			var detail controllers.AutomationRunDetailResponse
			scheduleRequest(t, host.router, "GET", route, "", 200, &detail)
			require.True(t, detail.Settings.CompactAfterSuccess)
			require.Equal(t, op.OperationID, detail.Run.Checkpoint.Compaction.OperationID)
			require.Equal(t, 1, calls)
			require.Empty(t, host.calls)
			current := get()
			data, err := os.ReadFile(memory)
			require.NoError(t, err)
			require.Equal(t, "unchanged", string(data))
			switch scenario {
			case "cancel running restart":
				require.Equal(t, domain.AutomationRunCancelled, current.LatestRun.Status)
				require.Equal(t, prior.CheckpointHead, current.CheckpointHead)
				return
			case "mismatched running restart", "incomplete restart", "invalid restart", "wrong id restart", "rerouted restart",
				"rejected", "failed turn", "rerouted back", "wrong thread", "timeout", "unregistered", "approval":
				require.Equal(t, "failed", detail.Run.Status)
				require.Equal(t, prior.CheckpointGeneration, current.CheckpointGeneration)
				require.Equal(t, prior.CheckpointHead, current.CheckpointHead)
				if scenario == "unregistered" {
					require.Equal(t, "checkpoint-output", detail.Run.Stage)
				} else {
					require.Equal(t, "failed", detail.Run.Checkpoint.Compaction.Status)
				}
				return
			}
			require.Equal(t, "compacted", detail.Run.Checkpoint.Compaction.Status)
			require.EqualValues(t, 2, current.CheckpointGeneration)
			require.Equal(t, candidate.ID, current.CheckpointHead.ConversationInput.RunID)
			require.Equal(t, candidate.ID, current.CheckpointHead.Inputs[0].RunID)
			scheduleRequest(t, host.router, "PATCH", base, `{"expectedRevision":2,"requestId":"off","compactAfterSuccess":false}`, 200, nil)
			now = now.Add(time.Minute)
			next := run("next")
			require.Equal(t, "compact", next.cfg.Source.ProviderTurnID)
			require.Equal(t, provider.ProviderConversationID(), next.cfg.Source.ProviderConversationID)
			require.Equal(t, 3, next.cfg.Source.TurnCount)
			digest := domain.ExtendCheckpointHistory(launch.cfg.Source.HistoryDigest, launch.brief, domain.CheckpointDigest("new"))
			require.Equal(t, domain.ExtendCheckpointCompaction(digest, "compact"), next.cfg.Source.HistoryDigest)
			require.Equal(t, 1, calls)
			require.EqualValues(t, 3, get().CheckpointGeneration)
		})
	}
}
