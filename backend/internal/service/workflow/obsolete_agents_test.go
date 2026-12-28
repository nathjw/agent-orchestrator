package workflow

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

// Run the actual upgrade on a live-shaped isolated journal. Only the
// sealed document and its checkpoint identity predate local agents.
func upgradeOpening(t *testing.T, h *harness) {
	t.Helper()
	owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	raw, err := h.Store.WorkflowGraph(h.ctx, owner.Snapshot)
	must(t, err)
	var snap flow.Snapshot
	must(t, json.Unmarshal([]byte(raw), &snap))
	doc, err := flow.Import(snap.Sources[snap.Root])
	must(t, err)
	doc.Fields["roles"] = flow.Record{}
	snap.Sources[snap.Root] = doc.Canonical()
	b, err := json.Marshal(snap)
	must(t, err)
	key := hash(b)
	row, err := h.Store.WorkflowRun(h.ctx, h.id.ID)
	must(t, err)
	state, err := checkpoint(row)
	must(t, err)
	state.Plan = key
	data, err := encode(state)
	must(t, err)
	db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
	must(t, err)
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, os.DirFS("../../storage/sqlite/migrations"))
	must(t, err)
	_, err = provider.DownTo(h.ctx, 20261225072507514)
	must(t, err)
	_, err = db.Exec("INSERT INTO workflow_snapshots(digest,graph) VALUES(?,?)", key, string(b))
	must(t, err)
	_, err = db.Exec("UPDATE workflow_runs SET snapshot=?,checkpoint=? WHERE id=?", key, data, h.id.ID)
	must(t, err)
	_, err = db.Exec("UPDATE workflow_owners SET snapshot=? WHERE root=?", key, h.id.Root)
	must(t, err)
	h.restart()
}

func TestWorkflowObsoleteChatReceipt(t *testing.T) {
	for _, delivered := range []bool{false, true} {
		t.Run(map[bool]string{true: "accepted", false: "unconfirmed"}[delivered], func(t *testing.T) {
			h, rec := openingRoot(t, true)
			h.claim("task.lead")
			ok, err := h.Store.BeginCoordinationDispatch(h.ctx, "launch", rec.Mode, "", h.now)
			must(t, err)
			require.True(t, ok)
			var turnID string
			if delivered {
				_, p := openingController(t, h, rec)
				w, _, err := h.Store.GetCoordinationWork(h.ctx, "launch")
				must(t, err)
				// Stop after Submit and before coordination has linked the turn.
				err = (chatDelivery{chat: p.chat}).Submit(h.ctx, rec.ID, "brief", domain.CoordinationWorkDeliveryID(w.ID), w.CallerSessionID, w.MessageMetadata)
				must(t, err)
				require.Eventually(t, func() bool { return len(p.sends) > 0 }, 3*time.Second, time.Millisecond)
				require.Equal(t, "brief", <-p.sends)
				p.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "brief", TurnState: domain.TurnStateCompleted}
				require.Eventually(t, func() bool {
					turn, _, ok, err := h.Store.CoordinationChatTurn(h.ctx, rec.ID, domain.CoordinationWorkDeliveryID(w.ID))
					turnID = turn.ID
					return err == nil && ok && turn.State == domain.TurnStateCompleted
				}, 3*time.Second, time.Millisecond)
				p.chat.StopAll(h.ctx)
			}
			upgradeOpening(t, h)
			for range 2 {
				svc := coordination.New(coordination.Deps{Store: h.Store})
				must(t, svc.RunOnce(h.ctx))
				w, _, err := h.Store.GetCoordinationWork(h.ctx, "launch")
				must(t, err)
				require.Equal(t, "unavailable", w.WakeState)
				require.Nil(t, w.WakeAcceptedAt)
				require.Equal(t, turnID, w.TargetTurnID)
				if delivered {
					require.Equal(t, "completed", w.Outcome)
					require.NotNil(t, w.AcceptedAt)
				} else {
					require.Equal(t, "dispatching", w.Phase)
					require.Nil(t, w.AcceptedAt)
					require.Empty(t, w.Outcome)
				}
				h.restart()
			}
		})
	}
}

func TestWorkflowObsoleteInspection(t *testing.T) {
	h, rec := openingRoot(t, true)
	claim := h.claim("task.lead")
	upgradeOpening(t, h)
	for range 2 {
		host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &reactionSink{}, &nativeLauncher{})
		advanceLive(h, host)
		view, err := h.InspectRun(h.ctx, rec.ID, nil)
		must(t, err)
		require.Contains(t, strings.Join(view.Blockers, " "), "Obsolete workflow agents")
		require.Len(t, view.Steps, 1)
		require.Empty(t, view.Steps[0].Control)
		var cmd gen.WorkflowCommand
		must(t, h.Store.WorkflowRead(h.ctx, func(q *gen.Queries) error {
			var err error
			cmd, err = q.WorkflowCommand(h.ctx, claim.Effect.Key)
			return err
		}))
		require.Equal(t, "inspection", cmd.Status)
		input := GateInput{Operation: "recheck", Run: view.Run, Key: cmd.EffectKey, Revision: cmd.Revision, Evidence: inspectionEvidence(cmd), RequestID: "late"}
		_, err = h.InspectRun(h.ctx, rec.ID, &input)
		require.ErrorIs(t, err, ErrStale)

		h.restart()
	}
}

func TestWorkflowObsoleteDirectOpening(t *testing.T) {
	h, rec := openingFixture(t, false, true)
	require.Equal(t, "gate", h.view().Commands[0].Status)
	_, p := openingController(t, h, rec)
	turn, err := p.chat.Send(h.ctx, rec.ID, ports.ChatUserMessage{Text: "only this message", Origin: domain.MessageOriginHuman, ClientMessageID: "human"})
	must(t, err)
	require.Equal(t, domain.TurnStateQueued, turn.State)
	p.chat.StopAll(h.ctx)
	upgradeOpening(t, h)
	_, held, err := h.Store.WorkflowChatOpening(h.ctx, rec.ID)
	must(t, err)
	require.False(t, held)
	owners, err := h.Store.LiveWorkflows(h.ctx)
	must(t, err)
	owner, err := h.Store.WorkflowOwner(h.ctx, rec.ID)
	must(t, err)
	require.Contains(t, owners, owner)
	require.True(t, owner.ObsoleteAgents)
	run, err := h.Store.WorkflowRun(h.ctx, owner.RunID)
	must(t, err)
	require.False(t, run.Active)
	task := taskSummary(h)
	require.Equal(t, "Workflow agents need attention", task.WaitReason)
	require.Contains(t, task.NextAction, "shared checkout")
	host, p := openingController(t, h, rec)
	advanceLive(h, host)
	require.Eventually(t, func() bool { return len(p.sends) > 0 }, 3*time.Second, time.Millisecond)
	require.Equal(t, "only this message", <-p.sends)
	advanceLive(h, host)
	require.Empty(t, p.sends)
}
