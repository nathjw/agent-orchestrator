package workflow

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

// Inspect the same immutable attempt through both authorised readers.
func mergeInspections(t *testing.T, h *harness) (Inspection, AgentRun) {
	t.Helper()
	v, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	actor, ok, err := h.Store.GetSession(h.ctx, "project-1")
	must(t, err)
	require.True(t, ok)
	id := string(actor.ID)
	ctx := caller.WithAgentIdentity(caller.With(h.ctx, id), id, string(actor.ProjectID), actor.CreatedAt.UTC().Format(time.RFC3339Nano))
	scoped, err := h.InspectAgentRun(ctx, h.id.Root)
	must(t, err)
	return v, scoped
}

func mergeStep(t *testing.T, h *harness) StepView {
	t.Helper()
	v, scoped := mergeInspections(t, h)
	for _, step := range v.Steps {
		if step.Name != "ao.merge" {
			continue
		}
		require.NotNil(t, step.Merge)
		for _, safe := range scoped.Steps {
			if safe.Merge == nil || safe.Attempt != step.Attempt {
				continue
			}
			if step.Merge.Attribution == "workflow" && step.Superseded && v.Item != "" {
				recordInspection(t, "merge", v)
				recordInspection(t, "merge-scoped", scoped)
			}
			require.Equal(t, step.Merge, safe.Merge)
			// The scoped reader projects a settled failure as failed.
			if step.Status == "settled" && step.Failed {
				require.Equal(t, "failed", safe.Status)
			} else {
				require.Equal(t, step.Status, safe.Status)
			}
			data, err := json.Marshal(safe)
			must(t, err)
			for _, s := range []string{"github.com", step.EffectKey, h.dir, "private provider", h.id.ID} {
				require.NotContains(t, string(data), s)
			}
			return step
		}
		t.Fatal("missing scoped merge")
	}
	t.Fatal("missing command")
	return StepView{}
}

func TestImplementationMergeEvidence(t *testing.T) {
	for _, queued := range []bool{false, true} {
		for _, early := range []bool{false, true} {
			t.Run(fmt.Sprintf("queued=%t/observationFirst=%t", queued, early), func(t *testing.T) {
				var h *harness
				var sessions *observedSessions
				var host *Host
				var item domain.WorkQueueItem
				provider := &mergeProvider{}
				if queued {
					q := newLiveQueue(t, true, uninterrupted)
					h, sessions, host, item = q.h, q.sessions, q.host, q.item
					must(t, h.Store.FinishCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(item.ID), "completed", "", "", h.now))
				} else {
					h, sessions = previewRoot(t, false)
					_, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, 0)
					must(t, err)
					host = liveHost(h, sessions, &reactionSink{}, &nativeLauncher{})
					advanceLive(h, host)
				}
				host.Merge.Runtime.Merger = provider
				pr := readyPR(h, sessions, 1, "A")
				if queued {
					svc := workqueue.New(workqueue.Deps{Store: h.Store, Runtime: host.Merge.Runtime, Now: func() time.Time { return h.now }})
					_, err := svc.Reconcile(h.ctx, item.ProjectID)
					must(t, err)
				} else {
					_, err := h.Store.TaskAutoMerge(h.ctx, h.id.Root)
					must(t, err)
				}
				require.Empty(t, provider.calls)
				owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
				must(t, err)
				a, err := host.receiver(h.ctx, owner)
				must(t, err)
				if queued {
					o, err := a.Candidates(h.ctx, h.view(), "eligible")
					must(t, err)
					queue, _, err := h.Store.GetWorkQueue(h.ctx, item.ProjectID)
					must(t, err)
					latest, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
					must(t, err)
					o.RefreshQueue = &QueueBinding{Generation: queue.Generation, ItemRevision: latest.Revision}
					h.observe(o)
					must(t, h.Sweep(h.ctx, nil))
				} else {
					h.candidates(a, "eligible")
				}
				claim := h.claim("ao.merge")
				if queued && !early {
					recordInspection(t, "merge-claimed", inspectStable(h))
				}
				live := mergeStep(t, h)
				require.Equal(t, "claimed", live.Status)
				require.Equal(t, "in_progress", string(live.Merge.Response))
				require.Empty(t, live.MergeOutcome)
				require.Empty(t, live.Control)
				require.Equal(t, "Merge request in progress.", live.Detail)
				must(t, h.Store.WorkflowRead(h.ctx, func(q *gen.Queries) error {
					possible, err := possibleMergeWrites(h.ctx, q, string(h.id.Root), "")
					if err == nil {
						require.True(t, possible[mergeTarget{pr.URL, pr.HeadSHA}])
					}
					return err
				}))
				result := a.Execute(h.ctx, claim)
				require.Equal(t, []string{"A"}, provider.calls)
				if early {
					confirmMerge(h, host, sessions, pr)
					step := mergeStep(t, h)
					require.Equal(t, "unknown", step.Merge.Attribution)
				}
				must(t, h.finish(h.ctx, claim, result))
				if !early {
					step := mergeStep(t, h)
					require.Equal(t, flow.MergeAccepted, step.Merge.Response)
					require.False(t, step.Merge.Confirmed)
					require.Empty(t, step.Merge.Attribution)
					require.Empty(t, h.view().State.Outcome)
					if queued {
						i, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
						must(t, err)
						require.Equal(t, "in_progress", i.State)
					}
					confirmMerge(h, host, sessions, pr)
				}
				// A late open poll for another head cannot erase this proof.
				stale := pr
				stale.HeadSHA = "prior"
				saveMergePR(h, stale)
				h.restart()
				host = liveHost(h, sessions, &reactionSink{}, &nativeLauncher{})
				host.Merge.Runtime.Merger = provider
				host.Merge.Runtime.Coordination = coordination.New(coordination.Deps{Store: h.Store})
				var completed int
				host.Sessions = completionReceiver{calls: &completed, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
				for range 5 {
					advanceLive(h, host)
				}
				require.Equal(t, []string{"A"}, provider.calls)
				require.Equal(t, 1, completed)
				require.Equal(t, "success", h.view().State.Outcome)
				if queued {
					i, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
					must(t, err)
					require.Equal(t, "completed", i.Outcome)
					var receipts int
					for _, sig := range h.view().Signals {
						if sig.Receipt != "" {
							receipts++
						}
					}
					require.Equal(t, 1, receipts)
				}
				step := mergeStep(t, h)
				if early {
					require.Equal(t, "superseded", step.Status)
				} else {
					require.Equal(t, "settled", step.Status)
				}
				require.Equal(t, flow.MergeAccepted, step.Merge.Response)
				require.True(t, step.Merge.Confirmed)
				require.Equal(t, "workflow", step.Merge.Attribution)
				require.Equal(t, "Merged automatically by this workflow.", step.Detail)
			})
		}
	}
}

func TestImplementationMergeRetirement(t *testing.T) {
	for _, scenario := range []string{"revoked", "external", "replaced", "reapproved"} {
		t.Run(scenario, func(t *testing.T) {
			h, s := previewRoot(t, false)
			policy, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, 0)
			must(t, err)
			host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
			provider := &mergeProvider{}
			host.Merge.Runtime.Merger = provider
			advanceLive(h, host)
			pr := readyPR(h, s, 1, "A")
			owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
			must(t, err)
			a, err := host.receiver(h.ctx, owner)
			must(t, err)
			h.candidates(a, "eligible")
			switch scenario {
			case "external":
				confirmMerge(h, host, s, pr)
			case "replaced":
				stale := pr
				pr.HeadSHA, pr.Merged = "B", true
				s.current.PRs[0].HeadSHA = "B"
				confirmMerge(h, host, s, pr)
				saveMergePR(h, stale)
				require.False(t, mergeStep(t, h).Merge.Confirmed)
				saved, _, err := h.Store.GetPR(h.ctx, pr.URL)
				must(t, err)
				require.True(t, saved.Merged)
				require.Equal(t, "B", saved.HeadSHA)
			case "revoked":
				_, err = h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, false, policy.Revision)
				must(t, err)
				advanceLive(h, host)
			case "reapproved":
				h.dispatch(a)
				p, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, false, policy.Revision)
				must(t, err)
				advanceLive(h, host)
				_, err = h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, p.Revision)
				must(t, err)
				for range 3 {
					advanceLive(h, host)
				}
				require.Equal(t, []string{"A"}, provider.calls)
				return
			}
			step := mergeStep(t, h)
			require.Empty(t, provider.calls)
			require.Equal(t, flow.MergeUnsent, step.Merge.Response)
			if scenario == "external" {
				require.Equal(t, "external", step.Merge.Attribution)
			} else {
				require.False(t, step.Merge.Confirmed)
				require.Equal(t, "Merge request no longer needed.", step.Detail)
			}
		})
	}
}
