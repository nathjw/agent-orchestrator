package workflow

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func testReaders(t *testing.T, reply func(string, assignment) string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Content string }
			Tools    any
		}
		if r.Header.Get("Idempotency-Key") == "" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Tools != nil || len(body.Messages) != 2 {
			t.Error("unscoped reader")
			return
		}
		var data assignment
		if json.Unmarshal([]byte(body.Messages[1].Content), &data) != nil {
			t.Error("inputs")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": reply(body.Messages[0].Content, data)}}}})
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	t.Setenv("AO_WORKFLOW_DEEPSEEK_HARNESS_PORT", u.Port())
}

func livePlanning(h *harness, ref string) *Host {
	return provisionPlanning(h, ref, "question", true)
}

func provisionPlanning(h *harness, ref, brief string, assign bool) *Host {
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
	launch.Files = []domain.WorkflowInput{{Path: "notes", Content: []byte("source")}}
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{Mode: domain.SessionModeChat, TaskType: domain.TaskPlanning, WorkflowRef: ref, WorkflowLaunch: launch, ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{ArtifactDir: h.TempDir()}, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
	must(h.T, err)
	h.id.Root = rec.ID
	must(h.T, h.Store.ProvisionWorkflow(h.ctx, rec.ID, brief, assign))
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
	host.Versions = artifactversions.New(h.Store, h.dir, nil)
	return host
}

func TestWorkflowResearchReaders(t *testing.T) {
	h := fixture(t, implementation, false)
	var support, challenge, writer atomic.Int32
	testReaders(t, func(prompt string, data assignment) string {
		if len(data.Source) > 0 || len(data.Files) != 1 {
			t.Error("unexpected reader context", prompt)
		}
		if strings.HasPrefix(prompt, "research-writer") {
			writer.Add(1)
			b, _ := json.Marshal(data.Inputs["evidence"])
			if !strings.Contains(string(b), "supports") || !strings.Contains(string(b), "challenges") {
				t.Error("lost disagreement", string(b))
			}
			return `{"content":"Contradictory evidence"}`
		}
		stance := "supports"
		id := ""
		for k := range data.Files {
			id = k
		}
		if strings.HasPrefix(prompt, "critical-reader") {
			challenge.Add(1)
			stance = "challenges"
		} else if support.Add(1) == 1 {
			id = "invented"
		}
		return `{"claims":[{"statement":"claim","locator":"p1","source":"` + id + `","stance":"` + stance + `"}],"gaps":[]}`
	})
	host := livePlanning(h, "team.research@1")
	for range 6 {
		advanceLive(h, host)
	}
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	if support.Load() != 2 || challenge.Load() != 1 || writer.Load() != 1 || len(view.Blockers) > 0 {
		t.Fatalf("%+v %d %d %d", view, support.Load(), challenge.Load(), writer.Load())
	}
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	if !task.OutputReady || task.CompletedAt != nil {
		t.Fatalf("expected acceptance wait %+v %+v", task, view)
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
	e := flow.Effect{Name: "general-reviewer", Session: "fresh", Attempt: 1}
	role := panelPlan(t, flow.SimulationRegistry()).Role(e.Name)
	if _, err := readerPort(role); err == nil {
		t.Fatal("simulation profile enabled")
	}
	for _, bad := range []string{"looks good", `{"approved":false,"summary":"OK","requiredChanges":[],"suggestions":[]}`, `{"approved":true,"summary":" ","requiredChanges":[],"suggestions":[]}`} {
		if result := submission(Run{}, e, role, bad); !result.NotAccepted || result.Value != nil {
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

func TestWorkflowNestedDesign(t *testing.T) {
	h := fixture(t, implementation, false)
	testReaders(t, func(prompt string, data assignment) string {
		if strings.HasPrefix(prompt, "specification-writer") {
			if data.Source != nil || len(data.Files) != 2 {
				t.Error("unexpected planner scope", data)
			}
			return `{"content":"approved version"}`
		}
		if data.Source["source.txt"] != "committed" {
			t.Error("wrong snapshot", data)
		}
		return `{"content":"private analysis"}`
	})
	for _, d := range flow.ExampleDefinitions() {
		_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
		must(t, err)
	}
	dir := t.TempDir()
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
	approval := h.gate("approve")
	must(t, h.Decide(h.ctx, h.id, approval))
	h.restart()
	host = makeHost()
	for range 3 {
		advanceLive(h, host)
	}
	if len(lead.inputs) != 1 || !strings.Contains(lead.inputs[0], "approved version") || strings.Contains(lead.inputs[0], "private analysis") {
		t.Fatalf("delivery %v %+v", lead.inputs, h.view().State.Failures)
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
	if saved.Outcome != "completed" || len(h.view().Signals) != 1 || h.view().Signals[0].Receipt == "" || l.lead.sends != 1 {
		t.Fatalf("missing receipt %s %+v", saved.Outcome, h.view().Signals)
	}
}

func TestWorkflowArchiveBoundary(t *testing.T) {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, name := range []string{"first", "second"} {
		must(t, w.WriteHeader(&tar.Header{Name: name, Size: 1, Mode: 0600}))
		_, err := w.Write([]byte("x"))
		must(t, err)
	}
	must(t, w.Close())
	files, err := readSnapshot(bytes.NewReader(buf.Bytes()), int64(buf.Len()+1))
	must(t, err)
	if len(files) != 2 {
		t.Fatal(files)
	}
	// 512 bytes for the first header and 512 for its padded contents.
	if files, err := readSnapshot(bytes.NewReader(buf.Bytes()), 1024); err == nil || files != nil {
		t.Fatalf("accepted partial tree %v", files)
	}
}

func TestWorkflowPublishedHandlerReader(t *testing.T) {
	h := fixture(t, implementation, false)
	var calls atomic.Int32
	testReaders(t, func(_ string, data assignment) string {
		calls.Add(1)
		if data.Inputs["brief"] != "task" || len(data.Source) != 0 || len(data.Files) != 0 {
			t.Error("unexpected handler inputs", data)
		}
		return `{"content":"draft"}`
	})
	const ref = "team.on-open@1"
	source := strings.Replace(flow.Implementation, implementation, ref, 1)
	source = strings.Replace(source, "      - {emit: opened", `      - id: reader
        agent: specification-writer
        session: fresh
        prompt: "Write the plan."
        with: {brief: $in.prompt, files: $in.files, changes: ""}
        returns: Artifact
      - {emit: opened`, 1)
	_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: ref, Source: source})
	must(t, err)
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: ref, Harness: "codex"})
	must(t, err)
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{WorkflowRef: ref, WorkflowLaunch: launch, ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	h.id.Root = rec.ID
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "task", false))
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
	advanceLive(h, host)
	pr := domain.PullRequest{URL: "https://github.com/org/repo/pull/1", Number: 1, SessionID: rec.ID, HeadSHA: "A", UpdatedAt: h.now}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	for range 3 {
		advanceLive(h, host)
	}
	v := h.view()
	if calls.Load() != 1 || len(v.Commands) != 0 || len(v.State.Failures) != 0 {
		t.Fatalf("reader calls %d, pending %d, failures %v", calls.Load(), len(v.Commands), v.State.Failures)
	}
}
