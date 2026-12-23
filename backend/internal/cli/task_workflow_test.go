package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionWorkflowRejectsInvalidCommandsBeforeConnecting(t *testing.T) {
	for _, args := range [][]string{
		{}, {"demo-1", "unknown"}, {"demo-1", "complete"},
		{"demo-1", "archive", "--revision", "-1"},
		{"demo-1", "implement", "--revision", "0"},
		{"demo-1", "archive", "--request-id", " "},
		{"demo-1", "complete", "--reason", "guess"},
		{"demo-1", "deliver", "--artifact-from", "child"},
		{"demo-1", "deliver", "--artifact-from", "=plan.md"},
		{"demo-1", "deliver", "--artifact-from", "child="},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, append([]string{"session", "workflow"}, args...)...)
			var usage usageError
			if !errors.As(err, &usage) {
				t.Fatalf("expected usage error before connection: %v", err)
			}
		})
	}
}

func TestSessionWorkflowPreservesExactRetryIdentity(t *testing.T) {
	cfg := setConfigEnv(t)
	var posted map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sessions/demo-1/workflow" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
				t.Error(err)
			}
		}
		_, _ = io.WriteString(w, `{"task":{"taskId":"demo-1","lifecycle":"completed","revision":42,"epoch":1}}`)
	}))
	t.Cleanup(srv.Close)
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "session", "workflow", "demo-1", "complete", "--reason", "accepted", "--request-id", "same-request", "--revision", "7")
	if err != nil {
		t.Fatal(err)
	}
	if posted["requestId"] != "same-request" || posted["expectedRevision"] != float64(7) || posted["reason"] != "accepted" || !strings.Contains(out, "completed") {
		t.Fatalf("retry changed identity: body=%v out=%s", posted, out)
	}
}

func TestPlanningDeliveryCLIUsesExplicitReferences(t *testing.T) {
	cfg := setConfigEnv(t)
	var posted map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if r.URL.Path != "/api/v1/sessions/demo-1/workflow/deliver" {
				t.Error(r.URL.Path)
			}
			if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
				t.Error(err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"task":{"taskId":"demo-1","lifecycle":"open","revision":42,"outputReady":true}}`)
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "session", "workflow", "demo-1", "deliver", "--request-id", "result-1", "--summary", "Plan and findings", "--artifact", "plan.md", "--response", "message-1", "--proposal", "draft-1")
	if err != nil {
		t.Fatal(err)
	}
	refs, ok := posted["references"].([]any)
	if !ok || len(refs) != 3 || posted["requestId"] != "result-1" || posted["expectedRevision"] != float64(42) || !strings.Contains(out, `"outputReady": true`) {
		t.Fatal(posted, out)
	}
}

func TestSessionWorkflowImplement(t *testing.T) {
	cfg := setConfigEnv(t)
	var posted map[string]int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if r.URL.Path != "/api/v1/sessions/demo-1/workflow/implement" {
				t.Error(r.URL.Path)
			}
			if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
				t.Error(err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"task":{"taskId":"demo-1","lifecycle":"open","revision":42}}`)
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "session", "workflow", "demo-1", "implement")
	if err != nil || posted["expectedRevision"] != 42 {
		t.Fatal(posted, err)
	}
}

func TestWorkflowsCLI(t *testing.T) {
	cfg := setConfigEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/demo/workflows" || r.Method != "POST" {
			t.Errorf("unexpected request %v", r.URL)
		}
		var in struct {
			Operation, Base string
			Definition      struct{ Ref string }
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.Operation != "copy" || in.Base != "ao.implementation@1" || in.Definition.Ref != "team.work@1" {
			t.Errorf("%+v", in)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"definition":{"ref":"team.work@1","revision":1}}`)
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "workflows", "copy", "--project", "demo", "--base", "ao.implementation@1", "--ref", "team.work@1")
	if err != nil || !strings.Contains(out, "team.work@1") {
		t.Fatal(out, err)
	}
}

func TestWorkflowsRecheckCLI(t *testing.T) {
	cfg := setConfigEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Run, RequestID, Operation, Key, Evidence string
			Revision                                 int
		}
		if r.Method != "POST" || r.URL.Path != "/api/v1/sessions/demo-1/workflow/run" || json.NewDecoder(r.Body).Decode(&in) != nil || in.Operation != "recheck" || in.Run != "run" || in.Key != "cmd" || in.RequestID != "lost" || in.Evidence != "proof" || in.Revision != 9 {
			t.Error(in, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"run":"run","steps":[]}`)
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	path := filepath.Join(t.TempDir(), "lookup.json")
	if err := os.WriteFile(path, []byte(`{"run":"run","key":"cmd","requestId":"lost","evidence":"proof","revision":9}`), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "workflows", "recheck", "demo-1", "--file", path)
		if err != nil {
			t.Fatal(err)
		}
	}
}
