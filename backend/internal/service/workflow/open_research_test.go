package workflow

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

const foldableQuestion = "How could Agent Orchestrator support its desktop experience on foldable Android phones? Compare options, risks and next steps."

func publishResearchCopy(t *testing.T, h *harness, title, ref, name string, edit bool) flow.Preview {
	t.Helper()
	examples := flow.ExampleDefinitions()
	i := slices.IndexFunc(examples, func(d flow.Definition) bool { return d.InitialDetails != nil && d.InitialDetails.Name == title })
	require.NotEqual(t, -1, i)
	d := examples[i]
	require.False(t, d.Published)
	d.Source = strings.Replace(d.Source, d.Ref, ref, 1)
	d.Ref, d.Document, d.InitialDetails.Name = ref, "", name
	if edit {
		d.Source = strings.Replace(d.Source, "Test assumptions.", "Check hinge transitions independently.", 1)
	}
	draft, err := h.Store.EditWorkflow(h.ctx, "project", "draft", "", d)
	must(t, err)
	_, err = h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: ref, Task: domain.TaskPlanning, Harness: "codex"})
	require.Error(t, err)
	preview, err := h.Store.EditWorkflow(h.ctx, "project", "preview", "", draft.Definition)
	must(t, err)
	require.Equal(t, "planning", preview.Definition.TaskType)
	published, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", preview.Definition)
	must(t, err)
	require.Equal(t, preview.Digest, published.Digest)
	return published
}

func TestWorkflowOpenResearch(t *testing.T) {
	for _, tc := range []struct {
		name, scenario string
		withFile       bool
	}{
		{"question", "Contradictory sources", false}, {"edited", "One result with gaps", true}, {"empty", "Sources unavailable", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fixture(t, implementation, false)
			const ref = "lab.handsets@9"
			doc := publishResearchCopy(t, h, "Document research", "lab.sources@2", "Research", false)
			require.Equal(t, 1, *doc.Definition.Requirements["files"].MinItems)
			choice := flow.Selection{Ref: doc.Definition.Ref, Task: domain.TaskPlanning, Harness: "codex", Prompt: foldableQuestion, Assign: true}
			_, err := h.Store.ResolveWorkflow(h.ctx, "project", choice)
			require.ErrorContains(t, err, "Add 1 more file")
			choice.FileCount = 1
			before, err := h.Store.ResolveWorkflow(h.ctx, "project", choice)
			must(t, err)
			published := publishResearchCopy(t, h, "Open research", ref, "Device study", tc.withFile)
			require.Equal(t, 0, *published.Definition.Requirements["files"].MinItems)
			require.Len(t, published.Readers, 4)
			require.Equal(t, 3, published.Width)
			if tc.name == "question" {
				previews := map[string]flow.Preview{}
				for _, d := range []flow.Definition{doc.Definition, published.Definition} {
					check, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", d, &flow.ReviewerSelection{
						Worker: "codex", Launch: &flow.LaunchCheck{Task: domain.TaskPlanning, PromptProvided: true, FileCount: *d.Requirements["files"].MinItems},
					})
					must(t, err)
					require.NotEmpty(t, check.ReaderKey)
					previews[d.Ref] = check
				}
				recordInspection(t, "research-catalogue", flow.Record{"launchChecks": true, "launchInputs": true, "examples": flow.ExampleDefinitions(), "definitions": []flow.Definition{doc.Definition, published.Definition}, "previews": previews})
			}
			again, err := h.Store.ResolveWorkflow(h.ctx, "project", choice)
			must(t, err)
			require.Equal(t, before.Snapshot, again.Snapshot)
			choice.Ref, choice.FileCount = ref, 0
			_, err = h.Store.ResolveWorkflow(h.ctx, "project", choice)
			must(t, err)
			docs, err := h.Store.WorkflowDefinitions(h.ctx, "project")
			must(t, err)
			files := []domain.WorkflowInput{}
			sample := flow.SimulationRequest{Published: ref, Source: published.Definition.Source, Prompt: foldableQuestion, Scenario: tc.scenario}
			if tc.withFile {
				files = append(files, domain.WorkflowInput{Path: "context.md", Content: []byte("private context")})
				sample.Files = []string{"context.md"}
			}
			trace, err := flow.Simulate(h.ctx, "project", docs, sample)
			must(t, err)
			replies := map[string]string{}
			var evidence string
			names := map[string]string{}
			for _, step := range trace.Steps {
				if r := step.Request; r != nil {
					if r.Kind == "record" {
						names[r.Key] = r.Name
					} else if r.Kind == "file" {
						evidence = r.Inputs["evidence"]
					}
				}
				if a := step.Answer; a != nil && names[a.Key] != "" {
					replies[names[a.Key]] = a.Value
				}
			}
			require.Len(t, replies, 3)
			host := provisionPlanning(h, ref, foldableQuestion, true, files...)
			const report = "# Foldable desktop\n\nCompare a browser client (Sample client, abc1234, src/client.ts:42) with resizing the desktop. The fictional platform study (https://example.org/platform, section 2) reports reconnection. Check contrary evidence (https://example.org/design-study, section 3). Offline support remains uncertain. Prototype both and measure disconnects."
			writer := 0
			seen := map[string]bool{}
			var contextIDs any
			testReaders(t, func(prompt string, data assignment) string {
				require.Equal(t, foldableQuestion, data.Inputs["question"])
				require.Len(t, data.Files, len(files))
				if contextIDs == nil {
					contextIDs = data.Inputs["context"]
				}
				require.Equal(t, contextIDs, data.Inputs["context"])
				if supplied, ok := data.Inputs["evidence"]; ok {
					writer++
					require.Len(t, seen, 3)
					b, err := json.Marshal(supplied)
					must(t, err)
					require.JSONEq(t, evidence, string(b))
					b, err = json.Marshal(flow.Record{"content": report})
					must(t, err)
					return string(b)
				}
				for _, a := range published.Assignments {
					name, reply := a.Agent, replies[a.Agent]
					if reply == "" || !strings.Contains(prompt, a.Prompt) {
						continue
					}
					require.False(t, seen[name])
					seen[name] = true
					if name == "critical-researcher" {
						require.Equal(t, tc.withFile, strings.Contains(prompt, "Check hinge transitions independently."))
					}
					require.Contains(t, prompt, "shared checkout unchanged")
					return reply
				}
				t.Fatalf("unrecognised assignment %s", prompt)
				return ""
			})
			checkFile := func(ctx context.Context, id domain.SessionID, request string, data assignment) {
				for key := range data.Files {
					got, err := h.AgentArtifact(ctx, id, request, key, 0)
					must(t, err)
					require.Equal(t, "private context", string(got))
				}
			}
			restart := func() {
				h.restart()
				rec, ok, err := h.Store.GetSession(h.ctx, h.id.Root)
				must(t, err)
				require.True(t, ok)
				host = liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
				host.scheduleReader = func(run func() error) { must(t, run()) }
				host.Versions = artifactversions.New(h.Store, h.dir, nil)
				h.Agents.(*controlledAgents).onAssignment = checkFile
			}
			h.Agents.(*controlledAgents).onAssignment = checkFile
			var work []func() error
			host.scheduleReader = func(fn func() error) { work = append(work, fn) }
			advanceLive(h, host)
			require.Len(t, work, 3)
			if !tc.withFile {
				slices.Reverse(work)
			}
			for i, run := range work {
				must(t, run())
				if i == 1 && tc.name == "question" {
					recordInspection(t, "open-running", inspectStable(h))
				}
			}
			require.Zero(t, writer)
			restart()
			for range 5 {
				advanceLive(h, host)
			}
			view := inspectStable(h)
			task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			require.Nil(t, task.CompletedAt)
			if trace.Status == "insufficient" {
				require.Zero(t, writer)
				require.Empty(t, task.PlanningResults)
				require.Equal(t, trace.Status, view.Outcome)
				require.NotNil(t, view.Exit)
				require.Equal(t, ref, view.Exit.Workflow)
				require.Equal(t, trace.Reason, view.Exit.Reason)
				recordInspection(t, "open-empty", view)
				return
			}
			require.Equal(t, "success", trace.Status)
			require.Equal(t, 1, writer)
			sessions := map[string]bool{}
			var presentations int
			for _, step := range view.Steps {
				if step.AgentSession != "" {
					require.NotEmpty(t, step.AgentTurn)
					rec, found, err := h.Store.GetSession(h.ctx, domain.SessionID(step.AgentSession))
					must(t, err)
					require.True(t, found)
					require.Equal(t, h.dir, rec.Metadata.WorkspacePath)
					require.Equal(t, h.id.Root, rec.TaskParentID)
					sessions[step.AgentSession] = true
				}
				if step.Name == "ao.present" {
					presentations++
					require.Equal(t, report, step.Detail)
				}
			}
			require.Len(t, sessions, 4)
			require.Equal(t, 1, presentations)
			require.True(t, task.OutputReady)
			require.Len(t, task.PlanningResults, 1)
			require.Len(t, task.PlanningResults[0].References, 1)
			file := task.PlanningResults[0].References[0]
			require.NotEmpty(t, file.ArtifactID)
			require.True(t, strings.HasSuffix(file.Reference, ".md"))
			versions, err := host.Versions.List(h.ctx, h.id.Root, file.Reference)
			must(t, err)
			require.Len(t, versions, 1)
			require.Equal(t, file.Version, versions[0].Version)
			require.Equal(t, hash([]byte(report)), versions[0].SHA256)
			if !tc.withFile {
				recordInspection(t, "open-presented", view)
			}
			restart()
			advanceLive(h, host)
			after, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			require.Equal(t, task.PlanningResults, after.PlanningResults)
			require.Nil(t, after.CompletedAt)
			runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
			for range 2 {
				advanceLive(h, host)
			}
			require.Equal(t, "success", h.view().State.Outcome)
			require.Equal(t, 1, writer)
		})
	}
}
