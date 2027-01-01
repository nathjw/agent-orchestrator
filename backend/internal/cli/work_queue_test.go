package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkQueueLanePauseAndResumeUseDaemonProjectScope(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_PROJECT_ID", "environment")
	var paused bool
	var project string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/v1/projects/"+project+"/work-queue/lanes/lane/paused" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			Paused bool `json:"paused"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Paused != paused {
			t.Error("lost lane pause state", body, err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(srv.Close)
	writeRunFileFor(t, cfg, srv)
	for _, action := range []string{"pause", "resume"} {
		paused = action == "pause"
		for _, explicit := range []bool{false, true} {
			project = "environment"
			args := []string{"work-queue", "lane", action, "lane"}
			if explicit {
				project = "explicit"
				args = append(args, "--project", project)
			}
			out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
			if err != nil || !strings.Contains(out, `"ok": true`) {
				t.Fatal(out, err)
			}
		}
	}
	t.Setenv("AO_PROJECT_ID", "")
	for _, args := range [][]string{{"work-queue", "lane", "pause", "lane"}, {"work-queue", "lane", "resume"}} {
		if _, _, err := executeCLI(t, Deps{}, args...); ExitCode(err) != 2 {
			t.Fatal("missing lane/project is not a usage error", args, err)
		}
	}
}

func setupQueueInspection(t *testing.T, response string) Deps {
	t.Helper()
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "supervisor")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/telemetry/cli-invoked" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/work-queue/items/job/inspect" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, response)
	}))
	t.Cleanup(srv.Close)
	writeRunFileFor(t, cfg, srv)
	return Deps{ProcessAlive: func(int) bool { return true }}
}

func TestWorkQueueCompactInspection(t *testing.T) {
	deps := setupQueueInspection(t, `{
			"item":{"id":"job","leadSessionId":"lead","prompt":"Local only","cancelRequested":true,"settings":{"autoMerge":true}},
			"queue":{"running":false},"workflow":"saved grant",
			"lead":{"id":"lead","interactionState":"queue_hold","prs":[{"number":7,"ci":"failing"}],"artifactFiles":[{"path":"shot.png"}]},
			"requests":[
				{"id":"queue-lead-job","targetSessionId":"lead","resultExcerpt":"old result","messageMetadata":{"sourceKind":"queue_notice","workItemId":"job","intent":"task_start_request"}},
				{"id":"queue-followup-job-abc","targetSessionId":"lead","acceptedAt":"2026-01-01T00:00:00Z","messageMetadata":{"sourceKind":"queue_notice","workItemId":"job","intent":"workflow_followup"},"phase":"finished","resultExcerpt":"cannot publish","artifacts":[{"path":"report.md"}]},
				{"id":"child","targetSessionId":"child","resultExcerpt":"unrelated"}
			]}`)
	compact, _, err := executeCLI(t, deps, "work-queue", "inspect", "job", "--summary")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Local only", "saved grant", "queue_hold", "failing", "cannot publish", `"acceptedFollowupsInView": 1`, `"cancelRequested": true`, `"queueRunning": false`} {
		if !strings.Contains(compact, want) {
			t.Fatal(want, compact)
		}
	}
	full, _, err := executeCLI(t, deps, "work-queue", "inspect", "job")
	if err != nil {
		t.Fatal(err)
	}
	for _, detail := range []string{"old result", "unrelated", "shot.png", "report.md"} {
		if strings.Contains(compact, detail) || !strings.Contains(full, detail) {
			t.Fatal(detail, compact, full)
		}
	}
}

func TestWorkQueueSummaryIncludesCompletedLeadRecovery(t *testing.T) {
	for _, id := range []string{"queue-retry-missing-pr-abc", "queue-retry-abc", "queue-resume-abc"} {
		t.Run(id, func(t *testing.T) {
			deps := setupQueueInspection(t, `{
				"item":{"id":"job","leadSessionId":"lead"},
				"requests":[
					{"id":"queue-lead-job","targetSessionId":"lead","phase":"finished","outcome":"completed","resultExcerpt":"No PR yet",
					 "messageMetadata":{"sourceKind":"queue_notice","workItemId":"job","intent":"task_start_request"}},
					{"id":"`+id+`","operation":"send","callerSessionId":"lead","targetSessionId":"lead","wakeState":"unavailable",
					 "acceptedAt":"2026-01-01T00:00:00Z","phase":"finished","outcome":"completed","resultExcerpt":"Draft awaits design approval",
					 "messageMetadata":{"sourceKind":"queue_notice","workItemId":"job","intent":"workflow_followup","requestId":"`+id+`"}},
					{"id":"queue-retry-other","operation":"send","targetSessionId":"lead","phase":"finished","outcome":"completed",
					 "messageMetadata":{"sourceKind":"queue_notice","workItemId":"other","intent":"workflow_followup"}},
					{"id":"queue-resume-child","operation":"send","targetSessionId":"child","phase":"finished","outcome":"completed",
					 "messageMetadata":{"sourceKind":"queue_notice","workItemId":"job","intent":"workflow_followup"}},
					{"id":"queue-resume-later","operation":"send","callerSessionId":"lead","targetSessionId":"lead","wakeState":"unavailable","phase":"running",
					 "messageMetadata":{"sourceKind":"queue_notice","workItemId":"job","intent":"workflow_followup","requestId":"queue-resume-later"}}
				]}`)
			out, _, err := executeCLI(t, deps, "work-queue", "inspect", "job", "--summary")
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				LatestLeadRequest       struct{ ID, Excerpt string }
				AcceptedFollowupsInView *int
			}
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatal(err)
			}
			if got.LatestLeadRequest.ID != id || got.LatestLeadRequest.Excerpt != "Draft awaits design approval" ||
				got.AcceptedFollowupsInView == nil || *got.AcceptedFollowupsInView != 0 {
				t.Fatalf("expected the completed %s reply and zero supervisor follow-ups, got %s", id, out)
			}
		})
	}
}

func TestWorkQueueLaunchRequiresSavedAttemptAndCaller(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "")
	for _, args := range [][]string{{"work-queue", "launch"}, {"work-queue", "launch", "item", "--attempt", "token"}, {"work-queue", "list"}} {
		_, _, err := executeCLI(t, Deps{}, args...)
		if ExitCode(err) != 2 {
			t.Fatalf("%v: %v", args, err)
		}
	}
	t.Setenv("AO_SESSION_ID", "caller")
	_, _, err := executeCLI(t, Deps{}, "work-queue", "launch", "item")
	if ExitCode(err) != 2 {
		t.Fatal(err)
	}
}
func TestWorkQueueLaunchUsesDaemonAndPreservesErrors(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "caller")
	fail := false
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/telemetry/cli-invoked" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path != "/api/v1/work-queue/items/wq-item/launch" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["attempt"] != "exact-token" || body["callerSessionId"] != "caller" || len(body) != 2 {
			t.Error("lost daemon-owned launch boundary", body)
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		if fail {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"kind":"conflict","code":"WORK_QUEUE_LAUNCH_FENCED","message":"This startup is no longer active","requestId":"queue-test"}`)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"item":{"id":"wq-item","leadSessionId":"lead","state":"in_progress"}}`)
	}))
	t.Cleanup(srv.Close)
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "work-queue", "launch", "wq-item", "--attempt", "exact-token")
	if err != nil || !strings.Contains(out, `"leadSessionId": "lead"`) {
		t.Fatal(out, err)
	}
	fail = true
	_, _, err = executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "work-queue", "launch", "wq-item", "--attempt", "exact-token")
	if err == nil || !strings.Contains(err.Error(), "WORK_QUEUE_LAUNCH_FENCED") || !strings.Contains(err.Error(), "queue-test") || calls != 2 {
		t.Fatal("lost envelope", err, calls)
	}
}
func TestAgentPresetUsesQueueSnapshotInInvokingProject(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "lead")
	t.Setenv("AO_PROJECT_ID", "p")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/telemetry/cli-invoked" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path != "/api/v1/sessions/lead/work-queue-presets" {
			t.Errorf("queue lookup fell through to mutable defaults %s", r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"found":true,"agents":[{"name":"Saved Deepseek","harness":"opencode-v2","agentConfig":{"model":"local/deepseek","effort":"max","permissions":"bypass-permissions"}}]}`)
	}))
	t.Cleanup(srv.Close)
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "agent-preset", "list")
	if err != nil || !strings.Contains(out, `"source": "work-queue"`) || !strings.Contains(out, "Saved Deepseek") {
		t.Fatal(out, err)
	}
}
