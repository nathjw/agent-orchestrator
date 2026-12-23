package workflow

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestWorkflowAgentArtifact(t *testing.T) {
	for _, scenario := range []string{"authority", "wrong turn", "cancelled", "locked", "archived", "stop", "missing", "damaged"} {
		t.Run(scenario, func(t *testing.T) {
			h, a, claim := claimedReader(t)
			h.Agents.(*controlledAgents).pauseAfterDelivery = true
			require.True(t, a.Execute(h.ctx, claim).Unknown)
			w, found, err := h.Store.GetCoordinationWork(h.ctx, h.view().Commands[0].AgentRequest)
			must(t, err)
			require.True(t, found)
			id := w.TargetSessionID
			ctx := caller.WithAgentScope(h.ctx, string(id), "project")
			// Use the actual assignment, without inventing a second file format.
			raw, err := h.AgentIO(ctx, id, nil)
			must(t, err)
			ref := "input/notes/" + hash([]byte("source"))
			require.Contains(t, raw, ref)
			got, err := h.AgentArtifact(ctx, id, ref, 0)
			must(t, err)
			require.Equal(t, "source", string(got))
			deny := func(ctx context.Context, ref string, offset int) {
				t.Helper()
				data, err := h.AgentArtifact(ctx, id, ref, offset)
				require.Error(t, err)
				require.Nil(t, data)
			}
			switch scenario {
			case "authority":
				deny(h.ctx, ref, 0)
				deny(caller.With(h.ctx, string(id)), ref, 0)
				deny(caller.WithAgentScope(h.ctx, string(h.id.Root), "project"), ref, 0)
				deny(caller.WithAgentScope(h.ctx, string(id), "other"), ref, 0)
				deny(ctx, "notes", 0)
				deny(ctx, h.id.ID, 0)
				deny(ctx, ref, -1)
				deny(ctx, ref, len(got)+1)

				// Use the other task created by fixture in this same database.
				other := *h
				other.id = other.launch.Run
				pin := other.pin("unrelated")
				other.launch.Pins = []Pin{pin}
				other.start()
				_, err := other.Artifact(ctx, other.id, pin.Ref().ID)
				must(t, err)
				deny(ctx, pin.Ref().ID, 0)
				return
			case "wrong turn":
				key := domain.CoordinationWorkDeliveryID(w.ID)
				must(t, h.Store.SettleTurn(h.ctx, key, w.TargetTurnID, domain.TurnStateCompleted, "", h.now))
				_, err := h.Store.AppendUserMessage(h.ctx, key, id, key, domain.ConversationMessage{ID: "later", Origin: domain.MessageOriginAutomation, Text: "new", ClientMessageID: "next"}, "next", h.now)
				must(t, err)
				must(t, h.Store.BindTurnToProvider(h.ctx, "next", "next", h.now))
			case "cancelled":
				h.observe(Observation{Source: "cancel", Stop: "cancelled"})
			case "locked", "archived":
				must(t, h.Store.SetTaskAgentState(h.ctx, id, scenario == "locked", scenario == "archived", h.now))
			case "stop":
				must(t, h.Store.SetTaskAgentStopPending(h.ctx, id, true))
			case "missing", "damaged":
				db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
				must(t, err)
				defer func() { must(t, db.Close()) }()
				query := "DELETE FROM workflow_pins WHERE run_id=? AND ref=?"
				if scenario == "damaged" {
					query = "UPDATE workflow_pins SET content=x'00' WHERE run_id=? AND ref=?"
				}
				_, err = db.ExecContext(h.ctx, query, h.id.ID, ref)
				must(t, err)
			}
			deny(ctx, ref, 1)
		})
	}
}
