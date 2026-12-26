package workflow

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

const evidenceSource = `apiVersion: ao/v1
id: team.evidence@2
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {appendix: Artifact, briefing: Artifact, status: Status}
types: {Status: {valid: Bool, count: Int}}
agents:
  writer: {template: ao.impact-reader@1}
deliverable: briefing
steps:
  - {id: sources, agent: writer, session: fresh, prompt: Collect sources, with: {brief: $in.prompt, files: $in.files}, returns: Artifact}
  - {id: report, agent: writer, session: fresh, prompt: Write report, with: {brief: $in.prompt, files: $in.files}, returns: Artifact}
  - {id: summary, transform: {valid: true, count: 2}}
  - end: {briefing: $report, appendix: $sources, status: $summary}`

const checkSource = `apiVersion: ao/v1
id: team.check@1
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {briefing: Artifact, appendix: Artifact, checked: Assessment}
types: {Assessment: {safe: Bool}, Stats: {valid: Bool, count: Int}}
agents:
  analyst:
    harness: codex
    model: default
    effort: default
    instructions: Review evidence.
    inputs: {evidence: Artifact, stats: Stats, count: Int}
    returns: Assessment
deliverable: briefing
steps:
  - {id: research, call: team.evidence@2, with: {prompt: $in.prompt, files: $in.files}}
  - {id: summary, transform: {stats: $research.status}}
  - {id: check, agent: analyst, session: fresh, prompt: Assess risk, with: {evidence: $research.appendix, stats: $summary.stats, count: $research.status.count}, returns: Assessment}
  - end: {briefing: $research.briefing, appendix: $research.appendix, checked: $check}`

func TestWorkflowNamedOutputs(t *testing.T) {
	for _, tc := range []struct{ name, report, sources, port, want string }{
		{"unchanged", "briefing", "appendix", "briefing", "report bytes"},
		{"renamed", "decisionFile", "citations", "decisionFile", "report bytes"},
		{"other", "briefing", "appendix", "appendix", "source bytes"},
		{"lower", "report", "Report", "report", "report bytes"},
		{"upper", "report", "Report", "Report", "source bytes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rename := strings.NewReplacer("briefing", tc.report, "appendix", tc.sources)
			child := flow.Definition{Ref: "team.evidence@2", Source: rename.Replace(evidenceSource)}
			parent := flow.Definition{Ref: "team.check@1", Source: rename.Replace(checkSource)}
			if tc.name == "renamed" {
				child.Source = strings.Replace(child.Source, "citations: Artifact, decisionFile: Artifact", "decisionFile: Artifact, citations: Artifact", 1)
			}
			parent.Source = strings.Replace(parent.Source, "deliverable: "+tc.report, "deliverable: "+tc.port, 1)
			l := launchQueueWithReviewer(t, false, beforeTick, parent.Ref, domain.TaskPlanning, "", child, parent)
			h := l.h
			l.host.Versions = artifactversions.New(h.Store, h.dir, nil)
			var work []func() error
			l.host.scheduleReader = func(run func() error) { work = append(work, run) }
			var analystPin string
			h.Agents.(*controlledAgents).onAssignment = func(ctx context.Context, id domain.SessionID, request string, data assignment) {
				if _, ok := data.Inputs["evidence"]; !ok {
					return
				}
				raw, err := h.AgentIO(ctx, id, request, nil)
				must(t, err)
				var input struct {
					Inputs struct {
						Evidence flow.Ref
						Count    int
						Stats    struct {
							Valid bool
							Count int
						}
					}
				}
				must(t, json.Unmarshal([]byte(raw), &input))
				require.True(t, input.Inputs.Stats.Valid)
				require.Equal(t, 2, input.Inputs.Stats.Count)
				require.Equal(t, 2, input.Inputs.Count)
				analystPin = input.Inputs.Evidence.ID
				require.Len(t, data.Files, 1)
				require.EqualValues(t, 1, data.Files[analystPin].Version)
				got, err := h.AgentArtifact(ctx, id, request, analystPin, 0)
				must(t, err)
				require.Equal(t, "source bytes", string(got))
				_, err = h.AgentArtifact(ctx, id, request, "briefing", 0)
				require.Error(t, err)
			}
			testReaders(t, func(prompt string, data assignment) string {
				if strings.Contains(prompt, "Collect sources") {
					return `{"content":"source bytes"}`
				}
				if strings.Contains(prompt, "Write report") {
					return `{"content":"report bytes"}`
				}
				return `{"safe":true}`
			})
			for i := range 3 {
				advanceLive(h, l.host)
				require.Len(t, work, i+1)
				must(t, work[i]())
			}
			require.NotEmpty(t, analystPin)
			// Lose the acknowledgement after delivery, then recover from disk.
			owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
			must(t, err)
			a, err := l.host.receiver(h.ctx, owner)
			must(t, err)
			claim := h.claim("ao.present")
			result := a.Execute(h.ctx, claim)
			require.Empty(t, result.Failure)
			require.False(t, result.Unknown)
			task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			require.Len(t, task.PlanningResults, 1)
			require.Nil(t, task.CompletedAt)
			file := task.PlanningResults[0].References[0]
			rec, _, err := h.Store.GetSession(h.ctx, h.id.Root)
			must(t, err)
			versions, err := l.host.Versions.List(h.ctx, h.id.Root, file.Reference)
			must(t, err)
			require.Len(t, versions, 1)
			body, err := l.host.Versions.ReadVersion(rec, versions[0])
			must(t, err)
			require.Equal(t, tc.want, string(body))
			must(t, os.WriteFile(filepath.Join(rec.Metadata.ArtifactDir, file.Reference), []byte("replacement"), 0600))
			_, err = l.host.Versions.Snapshot(h.ctx, rec, file.Reference)
			must(t, err)
			restart := func() {
				h.restart()
				l.host = liveHost(h, l.sessions, &reactionSink{}, &nativeLauncher{})
				l.host.Versions = artifactversions.New(h.Store, h.dir, nil)
			}
			restart()
			h.now = h.now.Add(lease + time.Second)
			for range 3 {
				advanceLive(h, l.host)
			}
			require.ErrorIs(t, h.finish(h.ctx, claim, result), ErrStale)
			view := inspectStable(h)
			require.Empty(t, view.Signals)
			var presentations, checks int
			for _, step := range view.Steps {
				switch step.Name {
				case "ao.present":
					presentations++
					require.Equal(t, tc.port, step.Deliverable)
					require.True(t, step.Received)
					require.Equal(t, &file, step.Presented)
					require.Equal(t, tc.want, step.Detail)
					require.Len(t, step.InputVersions, 1)
					require.Equal(t, tc.port == tc.sources, analystPin == step.InputVersions[0].ID)
				case "analyst":
					checks++
					require.Equal(t, "$research."+tc.sources, step.Origins["evidence"])
					require.Equal(t, []InputVersion{{Input: "evidence", ID: analystPin, Version: 1}}, step.InputVersions)
				}
			}
			require.Equal(t, 1, presentations)
			require.Equal(t, 1, checks)
			if tc.name == "unchanged" {
				recordInspection(t, "named-outputs", view)
			}
			task, _, err = h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			op, created, err := h.Store.BeginTaskOperation(h.ctx, h.id.Root, "accept-file", domain.TaskComplete, "accepted", task.Revision, h.now)
			must(t, err)
			require.True(t, created)
			restart()
			advanceLive(h, l.host)
			require.Empty(t, h.view().Signals)
			after, err := taskworkflow.New(h.Store, stopEffects{h: h}).Resume(h.ctx, op.ID)
			must(t, err)
			require.Equal(t, task.PlanningResults, after.PlanningResults)
			for range 3 {
				advanceLive(h, l.host)
			}
			item, _, err := h.Store.GetWorkQueueItem(h.ctx, l.item.ID)
			must(t, err)
			require.Equal(t, "completed", item.Outcome)
			require.Len(t, h.view().Signals, 1)
			require.NotEmpty(t, h.view().Signals[0].Receipt)
			require.Zero(t, l.lead.sends)
			t.Logf("analyst ← research.%s v1, Planning ← %s (%s), session v%d accepted, queue settled once", tc.sources, tc.port, body, file.Version)
		})
	}
}

func TestWorkflowNamedOutputsPreflight(t *testing.T) {
	h := fixture(t, implementation, false)
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "second", Path: t.TempDir(), RegisteredAt: h.now}))
	d := flow.Definition{Ref: "team.evidence@2", Source: strings.Replace(evidenceSource, "deliverable: briefing", "", 1)}
	p, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
	must(t, err)
	require.True(t, p.Definition.NeedsDeliverable)
	must(t, h.Store.EnsureWorkQueue(h.ctx, "project", "lane", h.now))
	_, err = h.Store.CreateWorkQueueItem(h.ctx, domain.WorkQueueItem{
		ProjectID: "project", ID: "invalid", LaneID: "lane", CreationHash: "hash", Prompt: "test", CreatedAt: h.now,
		Settings: domain.WorkQueueSettings{TaskType: domain.TaskPlanning, WorkflowRef: d.Ref, WorkflowSnapshot: "forged",
			Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat},
	})
	require.ErrorContains(t, err, "Choose the file to present")
	_, ok, err := h.Store.GetWorkQueueItem(h.ctx, "invalid")
	must(t, err)
	require.False(t, ok)
	// The same exact ID in another project must resolve independently.
	d.Source = strings.Replace(evidenceSource, "deliverable: briefing", "deliverable: appendix", 1)
	_, err = h.Store.EditWorkflow(h.ctx, "second", "publish", "", d)
	must(t, err)
	s := flow.Selection{Ref: d.Ref, Task: domain.TaskPlanning, Harness: "codex"}
	launch, err := h.Store.ResolveWorkflow(h.ctx, "second", s)
	must(t, err)
	plan, err := flow.Recompile(launch.Graph, launch.Snapshot)
	must(t, err)
	require.Equal(t, "appendix", plan.PresentationPort())
	_, err = h.Store.ResolveWorkflow(h.ctx, "project", s)
	require.ErrorContains(t, err, "Choose the file to present")
}
