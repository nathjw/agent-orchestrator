package workflow

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func livePlanning(h *harness, ref string) *Host {
	return provisionPlanning(h, ref, "question", true)
}

func provisionPlanning(h *harness, ref, brief string, assign bool, files ...domain.WorkflowInput) *Host {
	h.Helper()
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref == ref {
			_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
			must(h.T, err)
		}
	}
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: ref, Task: domain.TaskPlanning, Harness: "codex"})
	must(h.T, err)
	launch.ReserveChatOpening = true
	if files == nil {
		files = []domain.WorkflowInput{{Path: "notes", Content: []byte("source")}}
	}
	launch.Files = files
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{Mode: domain.SessionModeChat, TaskType: domain.TaskPlanning, WorkflowRef: ref, WorkflowLaunch: launch, ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{WorkspacePath: h.dir, ArtifactDir: h.TempDir()}, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
	must(h.T, err)
	h.id.Root = rec.ID
	must(h.T, h.Store.ProvisionWorkflow(h.ctx, rec.ID, brief, assign))
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
	host.Versions = artifactversions.New(h.Store, h.dir, nil)
	return host
}

func TestWorkflowResearchReaders(t *testing.T) {
	h := fixture(t, implementation, false)
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Kind: domain.ProjectKindScratch, Path: h.dir, RegisteredAt: h.now}))
	var support, challenge, writer atomic.Int32
	h.Agents.(*controlledAgents).onAssignment = func(ctx context.Context, id domain.SessionID, request string, data assignment) {
		for ref, file := range data.Files {
			got, err := h.AgentArtifact(ctx, id, request, ref, 0)
			if err != nil || string(got) != map[string]string{"summary": "p1: adoption rose", "interviews": "p1: adoption fell"}[file.Name] {
				t.Errorf("wrong research source %v: %v", file, err)
			}
		}
	}
	testReaders(t, func(prompt string, data assignment) string {
		if len(data.Files) != 2 {
			t.Error("unexpected reader context", prompt)
		}
		if strings.HasPrefix(prompt, "research-writer") {
			writer.Add(1)
			b, _ := json.Marshal(data.Inputs["evidence"])
			var evidence struct {
				Claims []struct {
					Stance, Locator string
					Source          flow.Ref
				}
			}
			if json.Unmarshal(b, &evidence) != nil || len(evidence.Claims) != 2 ||
				evidence.Claims[0].Stance != "supports" || evidence.Claims[1].Stance != "challenges" ||
				data.Files[evidence.Claims[0].Source.ID].Name != "summary" || data.Files[evidence.Claims[1].Source.ID].Name != "interviews" ||
				evidence.Claims[0].Locator != "p1" || evidence.Claims[1].Locator != "p1" {
				t.Error("lost disagreement or citation", string(b))
			}
			return `{"content":"Contradictory evidence"}`
		}
		stance := "supports"
		id := ""
		if strings.HasPrefix(prompt, "critical-reader") {
			challenge.Add(1)
			stance = "challenges"
		}
		statement := map[string]string{"supports": "adoption rose", "challenges": "adoption fell"}[stance]
		for k, doc := range data.Files {
			if doc.Name == map[string]string{"supports": "summary", "challenges": "interviews"}[stance] {
				id = k
			}
		}
		if stance == "supports" && support.Add(1) == 1 {
			id = "invented"
		}
		return `{"claims":[{"statement":"` + statement + `","locator":"p1","source":"` + id + `","stance":"` + stance + `"}],"gaps":[]}`
	})
	h.Agents.(*controlledAgents).correctSubmission = func(prompt string, data assignment) string {
		fn, _ := responses.Load(t)
		return fn.(func(string, assignment) string)(prompt, data)
	}
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref == "team.research@1" {
			d.Ref = "team.mixed@1"
			d.Source = strings.Replace(d.Source, "team.research@1", d.Ref, 1)
			d.Source = inlineAgent(t, d.Source, "critical-reader", "codex", "test", "high")
			d.Source = inlineAgent(t, d.Source, "research-writer", "opencode-v2", "provider/model", "default")
			_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
			must(t, err)
		}
	}
	host := provisionPlanning(h, "team.mixed@1", "Did adoption rise?", true,
		domain.WorkflowInput{Path: "summary", Content: []byte("p1: adoption rose")},
		domain.WorkflowInput{Path: "interviews", Content: []byte("p1: adoption fell")})
	for range 6 {
		advanceLive(h, host)
	}
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	sessions := map[string]bool{}
	harnesses := map[domain.AgentHarness]bool{}
	for _, step := range view.Steps {
		if step.AgentSession == "" {
			continue
		}
		rec, found, err := h.Store.GetSession(h.ctx, domain.SessionID(step.AgentSession))
		must(t, err)
		if !found || sessions[step.AgentSession] || step.AgentTurn == "" || rec.TaskParentID != h.id.Root || rec.Metadata.WorkspacePath != h.dir {
			t.Fatal(step)
		}
		sessions[step.AgentSession] = true
		harnesses[rec.Harness] = true
	}
	if len(sessions) != 3 || len(harnesses) != 3 {
		t.Fatal(sessions, harnesses)
	}
	if support.Load() != 2 || challenge.Load() != 1 || writer.Load() != 1 || len(view.Blockers) > 0 {
		t.Fatalf("%+v %d %d %d", view, support.Load(), challenge.Load(), writer.Load())
	}
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	if !task.OutputReady || task.CompletedAt != nil {
		t.Fatalf("expected acceptance wait %+v %+v", task, view)
	}
	recordInspection(t, "planning-presented", view)
	runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
	for range 2 {
		advanceLive(h, host)
	}
	if h.view().State.Outcome != "success" || writer.Load() != 1 {
		t.Fatal("acceptance lost or writer repeated")
	}
}

func TestWorkflowDecisionAfterRestart(t *testing.T) {
	h := fixture(t, implementation, false)
	testReaders(t, func(_ string, _ assignment) string { return `{"content":"draft"}` })
	host := livePlanning(h, "team.specification@1")
	advanceLive(h, host)
	h.restart()
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	for _, s := range view.Steps {
		if s.Status == "gate" {
			in := GateInput{Run: view.Run, Revision: s.Revision, Key: s.Key, Evidence: s.Evidence, Choice: "revise", RequestID: "a"}
			if _, err := h.InspectRun(h.ctx, h.id.Root, &in); err == nil {
				t.Fatal("missing feedback")
			}
			in.Choice = "approve"
			for range 2 {
				_, err = h.InspectRun(h.ctx, h.id.Root, &in)
				must(t, err)
			}
			in.Choice = "reject"
			if _, err := h.InspectRun(h.ctx, h.id.Root, &in); err == nil {
				t.Fatal("conflicting duplicate")
			}
			return
		}
	}
	t.Fatalf("missing decision %+v", view)
}

func TestWorkflowRestrictedSubmission(t *testing.T) {
	e := flow.Effect{Name: "general", Session: "fresh", Attempt: 1}
	role := panelPlan(t, flow.SimulationRegistry()).PanelRole(e.Name)
	for _, bad := range []string{"looks good", `{"approved":false,"summary":"OK","requiredChanges":[],"suggestions":[]}`, `{"approved":true,"summary":" ","requiredChanges":[],"suggestions":[]}`} {
		if result := submission(Run{}, e, role, bad); result.NotAccepted || result.Failure == "" || result.Value != nil {
			t.Fatal(result)
		}
	}
}

type designLead struct {
	Sessions
	inputs []string
}

func (l *designLead) SendWorkflowBrief(_ context.Context, _ domain.SessionID, brief, key string) error {
	l.inputs = append(l.inputs, brief)
	return nil
}

func TestWorkflowNestedDesign(t *testing.T)   { nestedDesign(t, false) }
func TestRunEvidenceFinalDesign(t *testing.T) { nestedDesign(t, true) }

func nestedDesign(t *testing.T, final bool) {
	var drafts atomic.Int32
	h := fixture(t, implementation, false)
	h.Agents.(*controlledAgents).onAssignment = func(ctx context.Context, id domain.SessionID, request string, data assignment) {
		if previous, ok := data.Inputs["previous"].(flow.Record); ok {
			got, err := h.AgentArtifact(ctx, id, request, previous["ID"].(string), 0)
			if err != nil || string(got) != "first version" {
				t.Errorf("wrong previous version: %v", err)
			}
		}
	}
	testReaders(t, func(prompt string, data assignment) string {
		if data.Inputs["changes"] != nil {
			if drafts.Add(1) == 1 {
				if len(data.Files) != 2 {
					t.Error("unexpected planner scope", data)
				}
				return `{"content":"first version"}`
			}
			if drafts.Load() == 3 {
				return `{"content":"last version"}`
			}
			previous, _ := data.Inputs["previous"].(flow.Record)
			previousID, _ := previous["ID"].(string)
			if len(data.Files) != 3 || data.Inputs["changes"] != "add a boundary test" || data.Files[previousID].Size != int64(len("first version")) {
				t.Error("lost revision context", data)
			}
			return `{"content":"approved version"}`
		}
		if len(data.Files) != 0 || !strings.Contains(prompt, "shared worktree") ||
			!strings.Contains(prompt, "Leave the shared checkout unchanged") || !strings.Contains(prompt, "Keep any edits") {
			t.Error("wrong shared workspace assignment", data)
		}
		return `{"content":"private analysis"}`
	})
	writerRef := "team.specification@1"
	if !final {
		writerRef = "lab.revisions@1"
	}
	for _, d := range flow.ExampleDefinitions() {
		if !final && d.Ref == "team.specification@1" {
			d.Ref, d.Document = writerRef, ""
			d.Source = strings.NewReplacer("team.specification@1", writerRef, "session: fresh", "session: reuse").Replace(d.Source)
		}
		if !final && d.Ref == design {
			d.Document = ""
			d.Source = strings.Replace(d.Source, "team.specification@1", writerRef, 1)
		}
		// The caller and child intentionally use the same local alias.
		if final && d.Ref == design {
			d.Source = strings.ReplaceAll(d.Source, "impact-reader:", "specification-writer:")
			d.Source = strings.ReplaceAll(d.Source, "agent: impact-reader", "agent: specification-writer")
		}
		_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
		must(t, err)
	}
	dir := t.TempDir()
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Path: dir, RegisteredAt: h.now}))
	must(t, os.WriteFile(filepath.Join(dir, "source.txt"), []byte("committed"), 0600))
	for _, args := range [][]string{{"init", "-q"}, {"add", "source.txt"}, {"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		must(t, cmd.Run())
	}
	must(t, os.WriteFile(filepath.Join(dir, "source.txt"), []byte("private workspace"), 0600))
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: design, Harness: "codex"})
	must(t, err)
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{WorkflowRef: design, WorkflowLaunch: launch, ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{WorkspacePath: dir}, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	h.id.Root = rec.ID
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "brief", true))
	lead := &designLead{}
	makeHost := func() *Host {
		host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
		host.Sessions = lead
		return host
	}
	host := makeHost()
	for range 3 {
		advanceLive(h, host)
	}
	if len(lead.inputs) != 0 {
		t.Fatal("early assignment")
	}
	// Retiring a dependency mid-run must leave inspection, recovery and
	// future exact resolutions of this published caller untouched.
	spec := flow.LibraryRequest{Ref: writerRef, Generation: 1, Revision: 1, Action: "archive"}
	_, err = h.Store.ManageWorkflow(h.ctx, "project", spec)
	must(t, err)
	if !final {
		recordInspection(t, "draft-one", inspectStable(h))
	}
	change := h.gate("revise")
	change.Notes = "add a boundary test"
	must(t, h.Decide(h.ctx, h.id, change))
	for range 3 {
		advanceLive(h, host)
	}
	h.restart()
	if drafts.Load() != 2 || len(lead.inputs) != 0 {
		t.Fatal("wrong draft or premature assignment")
	}
	again, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: design, Harness: "codex"})
	must(t, err)
	if again.Graph != launch.Graph || again.Snapshot != launch.Snapshot {
		t.Fatal("archiving changed the pinned graph")
	}
	spec.Action, spec.Generation = "assess", 2
	usage, err := h.Store.ManageWorkflow(h.ctx, "project", spec)
	must(t, err)
	if len(usage.Uncertain) != 0 || !slices.Contains(usage.Uses, "Run · "+inspectStable(h).Run) ||
		!slices.Contains(usage.Uses, "Task · "+string(rec.ID)) {
		t.Fatal("missing nested live usage", usage)
	}
	activity := func(ref string, all bool) store.WorkflowActivityPage {
		t.Helper()
		page, err := h.WorkflowActivity(h.ctx, "project", store.WorkflowActivityRequest{Ref: ref, Runs: true, AllVersions: all})
		must(t, err)
		if page.Incomplete {
			t.Fatal("incomplete activity", page)
		}
		return page
	}
	nested := activity(spec.Ref, false)
	if len(nested.Items) != 1 || nested.Items[0].ID != string(rec.ID) || len(nested.Items[0].Calls) != 1 ||
		nested.Items[0].Calls[0] != "design · "+spec.Ref || nested.Items[0].Run != inspectStable(h).Run {
		t.Fatal("two revisions inside one call should be one participation", nested)
	}
	for _, item := range activity(domain.ImplementationWorkflow, false).Items {
		if item.ID == string(rec.ID) {
			t.Fatal("unreached lead was reported as participation")
		}
	}
	second := inspectStable(h)
	if !final {
		recordInspection(t, "draft-two", second)
		var writers []StepView
		for _, step := range second.Steps {
			if step.Workflow == writerRef && step.Conversation != nil {
				writers = append(writers, step)
			}
		}
		require.Len(t, writers, 2)
		require.Equal(t, writers[0].AgentRequest, writers[1].Conversation.Previous)
		require.Equal(t, "continued", writers[1].Conversation.State)
	}
	if s := second.Steps[len(second.Steps)-1]; s.Guidance == nil || s.Guidance.Choices[0].Kind != "implement" {
		t.Fatalf("missing implementation consequence %#v", s.Guidance)
	}
	if final {
		must(t, h.Decide(h.ctx, h.id, h.gate("revise")))
		h.restart()
		host = makeHost()
		for range 3 {
			advanceLive(h, host)
		}
		third := inspectStable(h)
		step := third.Steps[len(third.Steps)-1]
		if step.Guidance == nil || step.Guidance.Choices[0].Kind != "implement" || !step.Guidance.Choices[1].FinalRevision {
			t.Fatalf("wrong final draft %+v", step)
		}
		recordInspection(t, "final-design", third)
		must(t, h.Decide(h.ctx, h.id, h.gate("revise")))
		if h.view().State.Outcome != "exhausted" || len(lead.inputs) != 0 {
			t.Fatal("revision limit did not stop implementation")
		}
		return
	}
	approval := h.gate("approve")
	must(t, h.Decide(h.ctx, h.id, approval))
	must(t, h.Decide(h.ctx, h.id, approval))
	h.restart()
	host = makeHost()
	for range 3 {
		advanceLive(h, host)
	}
	if drafts.Load() != 2 || len(lead.inputs) != 1 || strings.Contains(lead.inputs[0], "first version") || !strings.Contains(lead.inputs[0], "Approved plan ") || !strings.Contains(lead.inputs[0], "approved version") || strings.Contains(lead.inputs[0], "private analysis") {
		t.Fatalf("delivery %v %+v", lead.inputs, h.view().State.Failures)
	}
	before := inspectStable(h)
	fresh, err := h.Store.EditWorkflow(h.ctx, "project", "copy", design, flow.Definition{Ref: "team.design-first@12"})
	must(t, err)
	_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", fresh.Definition)
	must(t, err)
	if len(activity(fresh.Definition.Ref, false).Items) != 0 {
		t.Fatal("new version inherited a previous run")
	}
	all := activity(fresh.Definition.Ref, true)
	if len(all.Items) != 1 || all.Items[0].Root != design || all.Items[0].Historical || all.Items[0].Started == 0 {
		t.Fatal("missing original run", all)
	}
	after := inspectStable(h)
	if after.Snapshot != before.Snapshot || after.Revision != before.Revision || after.Run != before.Run {
		t.Fatal("activity changed the approved run")
	}
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}

func TestWorkflowQueuePlanning(t *testing.T) {
	l := launchQueueDefinition(t, false, uninterrupted, domain.PlanningWorkflow, domain.TaskPlanning)
	h := l.h
	key := domain.WorkQueueLeadRequestID(l.item.ID)
	must(t, h.Store.FinishCoordinationWork(h.ctx, key, "completed", "plan", "", h.now))
	advanceLive(h, l.host)
	before := inspectStable(h)
	if before.WorkflowRef != domain.PlanningWorkflow || len(before.Signals) > 0 || !before.Active || len(before.WaitDetails) == 0 || len(before.Reviews) > 0 {
		t.Fatal("incorrect Planning evidence", before)
	}
	if len(h.view().Signals) > 0 {
		t.Fatal("delivery without acceptance")
	}
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	_, err = taskworkflow.New(h.Store, stopEffects{h: h}).Run(h.ctx, taskworkflow.Request{TaskID: h.id.Root, Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision, RequestID: "accept-plan"})
	must(t, err)
	for range 3 {
		advanceLive(h, l.host)
	}
	saved, _, err := h.Store.GetWorkQueueItem(h.ctx, l.item.ID)
	must(t, err)
	after := inspectStable(h)
	if len(after.Signals) != 1 || !after.Signals[0].Consumed || after.Signals[0].Name != "planAccepted" || after.Signals[0].Location.Event != "ao.planAccepted" {
		t.Fatal(after.Signals)
	}
	if saved.Outcome != "completed" || len(h.view().Signals) != 1 || h.view().Signals[0].Receipt == "" || l.lead.sends != 1 {
		t.Fatalf("missing receipt %s %+v", saved.Outcome, h.view().Signals)
	}
}

func TestWorkflowPublishedHandlerReader(t *testing.T) {
	h := fixture(t, implementation, false)
	var calls atomic.Int32
	testReaders(t, func(_ string, data assignment) string {
		calls.Add(1)
		if data.Inputs["brief"] != "task" || len(data.Files) != 0 {
			t.Error("unexpected handler inputs", data)
		}
		return `{"content":"draft"}`
	})
	host, _ := publishedHandlerReader(h)
	for range 3 {
		advanceLive(h, host)
	}
	v := h.view()
	if calls.Load() != 1 || len(v.Commands) != 0 || len(v.State.Failures) != 0 {
		t.Fatalf("reader calls %d, pending %d, failures %v", calls.Load(), len(v.Commands), v.State.Failures)
	}
}

func TestRunEvidenceRetargetedDraft(t *testing.T) {
	h := fixture(t, implementation, false)
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref == "team.specification@1" {
			_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
			must(t, err)
		}
	}
	testReaders(t, func(_ string, data assignment) string {
		if data.Inputs["changes"] == "" {
			return `{"content":"original"}`
		}
		return `{"content":"draft-` + data.Inputs["changes"].(string) + `"}`
	})
	host, pr := publishedOnOpen(h, "      - {id: design, call: team.specification@1, with: {prompt: $in.prompt, files: $in.files}}")
	revise := func(notes string) Inspection {
		t.Helper()
		for range 3 {
			advanceLive(h, host)
		}
		change := h.gate("revise")
		change.Notes = notes
		must(t, h.Decide(h.ctx, h.id, change))
		for range 3 {
			advanceLive(h, host)
		}
		v := inspectStable(h)
		last := v.Steps[len(v.Steps)-1]
		if last.Control != "decide" || last.Candidate == nil || last.Candidate.Content != "draft-"+notes {
			t.Fatal("expected a decision on draft-" + notes)
		}
		return v
	}
	recordInspection(t, "original-draft", revise("X"))
	pr.HeadSHA = "B"
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	recordInspection(t, "retargeted-draft", revise("Y"))
}

func publishedHandlerReader(h *harness) (*Host, domain.PullRequest) {
	h.Helper()
	return publishedOnOpen(h, `      - id: reader
        agent: specification-writer
        session: fresh
        prompt: "Write the plan."
        with: {brief: $in.prompt, files: $in.files, changes: ""}
        returns: Artifact`)
}

func publishedOnOpen(h *harness, steps string) (*Host, domain.PullRequest) {
	h.Helper()
	t := h.T
	const ref = "team.on-open@1"
	source := strings.Replace(flow.Implementation, implementation, ref, 1) + "\nagents: {specification-writer: {template: ao.specification-writer@1}}\n"
	source = strings.Replace(source, "      - {emit: opened", steps+"\n      - {emit: opened", 1)
	_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: ref, Source: source})
	must(t, err)
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: ref, Harness: "codex"})
	must(t, err)
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{WorkflowRef: ref, WorkflowLaunch: launch, ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{WorkspacePath: h.dir}, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	h.id.Root = rec.ID
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "task", false))
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
	advanceLive(h, host)
	pr := domain.PullRequest{URL: "https://github.com/org/repo/pull/1", Number: 1, SessionID: rec.ID, HeadSHA: "A", BaseSHA: "base", UpdatedAt: h.now}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	return host, pr
}

func TestOpenedReaderClosureBeforeHostWake(t *testing.T) {
	h := fixture(t, implementation, false)
	testReaders(t, func(string, assignment) string {
		t.Error("reader dispatched after PR closure")
		return ""
	})
	host, pr := publishedHandlerReader(h)
	owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	a, err := host.receiver(h.ctx, owner)
	must(t, err)
	claims, err := a.Claims(h.ctx, h.view().State, "open")
	must(t, err)
	h.observe(claims)
	write := func(closed bool) {
		pr.Closed = closed
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	}
	write(true)
	if _, ok, err := h.claimOne(); err != nil || ok {
		t.Fatal("claim bypassed persisted closure", err)
	}
	write(false)
	c := h.claim("specification-writer")
	write(true)
	out := a.launchAgent(h.ctx, c, "")
	if !out.retryUnsent {
		t.Fatal(out)
	}
	must(t, h.finish(h.ctx, c, out))
	advanceLive(h, host)
	if v := h.view(); len(v.Commands) != 0 || len(v.State.Pending) != 0 {
		t.Fatal("unsent work retained after host wake", len(v.Commands))
	}
}

func TestWorkflowActivityImmediateReturn(t *testing.T) {
	h := fixture(t, implementation, false)
	publish := func(ref, source string) {
		t.Helper()
		_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: ref, Source: source})
		must(t, err)
	}
	publish("team.echo@1", `apiVersion: ao/v1
id: team.echo@1
inputs: {brief: Text}
outputs: {text: Text}
steps:
  - end: {text: $in.brief}
`)
	publish(design, `apiVersion: ao/v1
id: team.design-first@1
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {result: Settlement}
steps:
  - id: echo
    call: team.echo@1
    with: {brief: $in.prompt}
  - id: approval
    human: "Begin work?"
    with: {brief: $echo.text}
    choices: [approve, reject]
  - if: {eq: [$approval.choice, reject]}
    then:
      - end: rejected
  - id: build
    call: ao.implementation@1
    with: {prompt: $echo.text, files: $in.files}
  - end: {result: $build.result}
`)
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: design, Harness: "codex"})
	must(t, err)
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{WorkflowRef: design, WorkflowLaunch: launch, ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{WorkspacePath: h.dir}, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	h.id.Root = rec.ID
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "private brief", true))
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
	advanceLive(h, host)
	h.gate("approve")
	for _, ref := range []string{implementation, "team.echo@1"} {
		page, err := h.WorkflowActivity(h.ctx, "project", store.WorkflowActivityRequest{Ref: ref, Runs: true})
		must(t, err)
		if page.Incomplete || ref == implementation && len(page.Items) != 0 || ref == "team.echo@1" &&
			(len(page.Items) != 1 || !slices.Equal(page.Items[0].Calls, []string{"echo · team.echo@1"})) {
			t.Fatalf("wrong participation for %s: %+v", ref, page)
		}
	}
}
