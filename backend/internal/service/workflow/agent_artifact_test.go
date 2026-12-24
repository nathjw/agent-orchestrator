package workflow

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestWorkflowAgentArtifact(t *testing.T) {
	for _, scenario := range []string{"authority", "wrong turn", "cancelled", "locked", "archived", "stop", "missing", "damaged", "invalid version"} {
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
			case "missing", "damaged", "invalid version":
				db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
				must(t, err)
				defer func() { must(t, db.Close()) }()
				query := "DELETE FROM workflow_pins WHERE run_id=? AND ref=?"
				if scenario == "damaged" {
					query = "UPDATE workflow_pins SET content=x'00' WHERE run_id=? AND ref=?"
				}
				if scenario == "invalid version" {
					query = "UPDATE workflow_pins SET version=0 WHERE run_id=? AND ref=?"
				}
				_, err = db.ExecContext(h.ctx, query, h.id.ID, ref)
				must(t, err)
				if scenario != "damaged" {
					data, err := h.AgentIO(ctx, id, nil)
					require.Empty(t, data)
					require.ErrorContains(t, err, "pinned artifact")
					require.ErrorContains(t, err, ref)
				}
				payload := `{"content":"draft"}`
				_, err = h.AgentIO(ctx, id, &payload)
				require.ErrorContains(t, err, "artifact")
			}
			deny(ctx, ref, 1)
		})
	}
}

func TestWorkflowFileAssignment(t *testing.T) {
	var img bytes.Buffer
	must(t, png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	files := []domain.WorkflowInput{
		{Path: "notes.md", Content: []byte("# original-markdown")},
		{Path: "chart.png", Content: img.Bytes()},
		{Path: "notes.md", Content: bytes.Repeat([]byte("long-private-document\n"), 200000)},
	}
	require.Greater(t, len(files[2].Content), maxContext)
	files = append(files, files[0])
	for _, mode := range []string{"inline", "lookup"} {
		t.Run(mode, func(t *testing.T) {
			h := fixture(t, implementation, false)
			brief := "Read the files"
			if mode == "lookup" {
				brief = strings.Repeat("q", coordination.MaxSpawnPromptBytes)
			}
			dir := filepath.Join(h.dir, ".ao", "attachments")
			must(t, os.MkdirAll(dir, 0700))
			opening := brief + "\n\nAttached files (read these files in the workspace for context):"
			for _, f := range files {
				opening += "\n- .ao/attachments/" + f.Path
				must(t, os.WriteFile(filepath.Join(dir, f.Path), f.Content, 0600))
			}
			host := provisionPlanning(h, "team.specification@1", opening, true, files...)
			h.Agents.(*controlledAgents).pauseAfterDelivery = true
			advanceLive(h, host)
			cmds := h.view().Commands
			require.Len(t, cmds, 1)
			w, found, err := h.Store.GetCoordinationWork(h.ctx, cmds[0].AgentRequest)
			must(t, err)
			require.True(t, found)
			key := domain.CoordinationWorkDeliveryID(w.ID)
			msg, found, err := h.Store.ConversationMessageByClientID(h.ctx, key, key)
			must(t, err)
			require.True(t, found)
			require.Contains(t, msg.Text, "ao workflows save --ref")
			require.LessOrEqual(t, len(msg.Text), coordination.MaxSpawnPromptBytes)
			ctx := caller.WithAgentScope(h.ctx, string(w.TargetSessionID), "project")
			raw, err := h.AgentIO(ctx, w.TargetSessionID, nil)
			must(t, err)
			require.Less(t, len(raw), len(brief)+2048)
			if mode == "inline" {
				require.True(t, strings.HasSuffix(msg.Text, "\nAssignment data (JSON):\n"+raw))
			} else {
				require.Contains(t, msg.Text, "ao workflows inputs")
				require.NotContains(t, msg.Text, "Assignment data (JSON)")
			}
			view, err := h.InspectRun(h.ctx, h.id.Root, nil)
			must(t, err)
			diagnostics, err := json.Marshal(view)
			must(t, err)
			for _, s := range []string{msg.Text, raw, w.PayloadJSON, string(diagnostics)} {
				for _, marker := range []string{".ao/attachments", h.dir, "original-markdown", "long-private-document", "PNG", base64.StdEncoding.EncodeToString(img.Bytes()[:12])} {
					require.False(t, strings.Contains(s, marker), "leaked %q", marker)
				}
			}
			var data assignment
			must(t, json.Unmarshal([]byte(raw), &data))
			require.Equal(t, brief, data.Inputs["brief"])
			require.Len(t, data.Files, 3)
			bound := data.Inputs["files"].([]any)
			require.Len(t, bound, len(files))
			for i, f := range files {
				ref := "input/" + f.Path + "/" + hash(f.Content)
				require.Equal(t, ref, bound[i].(flow.Record)["ID"])
				require.Equal(t, fileMetadata{Name: f.Path, Version: 1, Size: int64(len(f.Content))}, data.Files[ref])
				must(t, os.WriteFile(filepath.Join(dir, f.Path), []byte("replacement"), 0600))
			}
			for attempt := range 2 {
				if attempt == 1 {
					h.restart()
				}
				again, err := h.AgentIO(ctx, w.TargetSessionID, nil)
				must(t, err)
				require.Equal(t, raw, again)
				for i := range 3 {
					got, err := h.AgentArtifact(ctx, w.TargetSessionID, bound[i].(flow.Record)["ID"].(string), 0)
					must(t, err)
					require.True(t, bytes.Equal(files[i].Content, got))
				}
			}

			must(t, h.Store.FinishCoordinationWork(h.ctx, w.ID, "delivery_unknown", "", "lost confirmation", h.now))
			h.now = h.now.Add(lease + time.Second)
			owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
			must(t, err)
			host.Coordinator = h.Coordinator
			a, err := host.receiver(h.ctx, owner)
			must(t, err)
			must(t, h.Reconcile(h.ctx, h.id, cmds[0].EffectKey, a))
			view, err = h.InspectRun(h.ctx, h.id.Root, nil)
			must(t, err)
			require.NotEmpty(t, view.Steps[0].Request)
			require.NotContains(t, view.Steps[0].Request, "Attached files")
			require.NotContains(t, view.Steps[0].Request, "original-markdown")
			require.NotContains(t, view.Steps[0].Request, "long-private-document")
		})
	}
}

func TestWorkflowFileAssignmentLimit(t *testing.T) {
	h, a, c := claimedReader(t)
	c.Effect.Inputs["brief"] = strings.Repeat("a", maxContext)
	out := a.launchAgent(h.ctx, c, "")
	require.Contains(t, out.Failure, "4 MiB")
	require.Empty(t, h.view().Commands[0].AgentRequest)
}

// Before reference-only assignments the checkpoint held the entire lead
// opening, and input IDs included the workspace-relative attachment path.
func TestWorkflowFileAssignmentUpgradeAtDecision(t *testing.T) {
	h := fixture(t, implementation, false)
	const path = ".ao/attachments/attachment-1.md"
	const footer = "Attached files (read these files in the workspace for context):\n- " + path
	const brief = "Draft a specification."
	const opening = brief + "\n\n" + footer
	host := provisionPlanning(h, "team.specification@1", opening, true, []domain.WorkflowInput{}...)
	content := []byte("original notes")
	must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
		return q.SaveWorkflowInput(h.ctx, gen.SaveWorkflowInputParams{Root: string(h.id.Root), Path: path, Sha: hash(content), Content: content})
	}))
	owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	a, err := host.receiver(h.ctx, owner)
	must(t, err)
	ref := "input/" + path + "/" + hash(content)
	h.id.ID = "before-upgrade"
	must(t, h.Start(h.ctx, Launch{Run: h.id, Live: true, Epoch: 1, Policy: 1, Plan: a.Plan,
		Inputs: flow.Record{"prompt": opening, "files": []any{flow.Ref{Kind: "Artifact", ID: ref}}}, Context: flow.Record{"assign": true}}))
	testReaders(t, func(string, assignment) string { return `{"content":"first draft"}` })
	advanceLive(h, host)
	revise := h.gate("revise")
	// A separate text binding can quote the same footer and must survive.
	revise.Notes = "Keep this literal example: " + footer
	require.Equal(t, opening, h.view().State.Inputs["prompt"])
	h.restart()
	must(t, os.MkdirAll(filepath.Dir(filepath.Join(h.dir, path)), 0700))
	must(t, os.WriteFile(filepath.Join(h.dir, path), []byte("replacement"), 0600))
	must(t, h.Decide(h.ctx, h.id, revise))
	h.Agents.(*controlledAgents).pauseAfterDelivery = true
	host = liveHost(h, &observedSessions{}, &feedbackSink{}, &nativeLauncher{})
	advanceLive(h, host)
	cmd := h.view().Commands[0]
	w, found, err := h.Store.GetCoordinationWork(h.ctx, cmd.AgentRequest)
	must(t, err)
	require.True(t, found)
	key := domain.CoordinationWorkDeliveryID(w.ID)
	msg, found, err := h.Store.ConversationMessageByClientID(h.ctx, key, key)
	must(t, err)
	require.True(t, found)
	ctx := caller.WithAgentScope(h.ctx, string(w.TargetSessionID), "project")
	raw, err := h.AgentIO(ctx, w.TargetSessionID, nil)
	must(t, err)
	require.True(t, strings.HasSuffix(msg.Text, "\nAssignment data (JSON):\n"+raw))
	var data assignment
	must(t, json.Unmarshal([]byte(raw), &data))
	require.Equal(t, brief, data.Inputs["brief"])
	require.Equal(t, revise.Notes, data.Inputs["changes"])
	require.Contains(t, data.Files, ref)
	got, err := h.AgentArtifact(ctx, w.TargetSessionID, ref, 0)
	must(t, err)
	require.Equal(t, content, got)
	owner, err = h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	require.Equal(t, opening, owner.Brief)
	require.Equal(t, opening, h.view().State.Inputs["prompt"])
	require.Equal(t, opening, h.view().State.Pending[cmd.Path].Inputs["brief"])
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}
