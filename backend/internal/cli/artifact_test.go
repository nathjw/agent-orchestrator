package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestArtifactAddPostsPathsAndSummarises(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "worker-1")
	cfg := setConfigEnv(t)
	var gotPath string
	var got artifactRegisterRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(artifactRegisterResponse{
			Registered: []string{"brand.html"}, OtherFiles: 42, OtherRootFiles: []string{"a.md", "b.md", "c.md", "d.md", "e.md", "f.md"},
		})
	}))
	defer srv.Close()

	writeRunFileFor(t, cfg, srv)
	stdout, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "artifact", "add", "brand.html")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/v1/sessions/worker-1/artifact-registrations" {
		t.Fatalf("path = %q", gotPath)
	}
	if !reflect.DeepEqual(got.Paths, []string{"brand.html"}) {
		t.Fatalf("paths = %v", got.Paths)
	}
	for _, want := range []string{
		"Registered brand.html.",
		"42 other files stay in the folder but won't be listed as artifacts.",
		"a.md, b.md, c.md, d.md, e.md and 1 more",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout %q lacks %q", stdout, want)
		}
	}
}

func TestArtifactAddValidation(t *testing.T) {
	t.Run("no session", func(t *testing.T) {
		t.Setenv("AO_SESSION_ID", "")
		if _, _, err := executeCLI(t, Deps{}, "artifact", "add", "a.md"); err == nil || ExitCode(err) != 2 {
			t.Fatalf("err=%v exit=%d", err, ExitCode(err))
		}
	})
	t.Run("no paths", func(t *testing.T) {
		t.Setenv("AO_SESSION_ID", "worker-1")
		if _, _, err := executeCLI(t, Deps{}, "artifact", "add"); err == nil {
			t.Fatal("want an error")
		}
	})
}

func TestArtifactAddSummaryWithNothingElse(t *testing.T) {
	got := artifactAddSummary(artifactRegisterResponse{Registered: []string{"a.md", "b.md"}})
	if got != "Registered a.md, b.md.\n" {
		t.Fatalf("summary = %q", got)
	}
	got = artifactAddSummary(artifactRegisterResponse{Registered: []string{"a.md"}, OtherFiles: 1})
	if !strings.Contains(got, "1 other file stays") {
		t.Fatalf("summary = %q", got)
	}
}

func TestArtifactListAndReadUseSessionAPI(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "worker-1")
	cfg := setConfigEnv(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/telemetry/cli-invoked" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet {
			t.Errorf("unexpected mutation %s", r.Method)
		}
		switch r.URL.Path {
		case "/api/v1/sessions/worker-1":
			_, _ = w.Write([]byte(`{"session":{"id":"worker-1","artifactFiles":[{"path":"docs/report.md","kind":"markdown"}]}}`))
		case "/api/v1/sessions/worker-2/preview/files/docs/report.md":
			if r.URL.Query().Get("source") != "artifact" || r.URL.Query().Get("raw") != "true" {
				t.Error("not a confined raw artifact read")
			}
			w.Header().Set("Content-Type", "text/markdown")
			_, _ = w.Write([]byte("# Report\nFinished.\n"))
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()
	writeRunFileFor(t, cfg, server)
	for _, args := range [][]string{{"artifact", "ls", "worker-1", "--json"}, {"artifact", "list"}, {"artifact", "read", "docs/report.md", "--session", "worker-2"}} {
		out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
		if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, "report.md") {
			t.Fatalf("out=%q err=%v", out, err)
		}
		if args[1] == "read" && !strings.Contains(out, "Finished.") {
			t.Fatalf("missing text: %s", out)
		}
	}
}

func TestArtifactReadRejectsPathsBeforeSending(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "worker-1")
	for _, path := range []string{"", "../outside", "/etc/passwd", "docs/../secret", "docs//file", `docs\secret`} {
		_, _, err := executeCLI(t, Deps{}, "artifact", "read", path)
		if err == nil || ExitCode(err) != 2 {
			t.Fatalf("path=%q err=%v", path, err)
		}
	}
}

func TestArtifactReadPreservesErrorsAndRejectsBinaryAndLargeFiles(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "worker-1")
	for _, mode := range []string{"error", "binary", "large"} {
		t.Run(mode, func(t *testing.T) {
			cfg := setConfigEnv(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch mode {
				case "error":
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"message":"No artifact","code":"NOT_FOUND","requestId":"req-artifact"}`))
				case "binary":
					_, _ = w.Write([]byte{0xff, 0, 1})
				case "large":
					_, _ = w.Write([]byte(strings.Repeat("x", (4<<20)+1)))
				}
			}))
			defer server.Close()
			writeRunFileFor(t, cfg, server)
			_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "artifact", "read", "report.md")
			if err == nil || ExitCode(err) != 1 {
				t.Fatalf("mode=%s err=%v", mode, err)
			}
			if mode == "error" && !strings.Contains(err.Error(), "req-artifact") {
				t.Fatalf("lost envelope: %v", err)
			}
		})
	}
}

func TestArtifactShowStructuredPartialSuccess(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "worker-1")
	cfg := setConfigEnv(t)
	var got artifactRegisterRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"requestId":"proof-1","registered":["page.html"],"partial":true,"artifacts":[{"registered":true,"presentation":"panel_only","reason":"no_active_chat_turn","href":"ao://sessions/p/worker-1/artifacts/page.html"}]}`))
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "artifact", "add", "page.html", "--show", "--title", "Proof", "--request-id", "proof-1", "--json")
	if err != nil || !got.Show || got.Title != "Proof" || got.RequestID != "proof-1" {
		t.Fatalf("request=%+v err=%v", got, err)
	}
	var result artifactRegisterResponse
	if err := json.Unmarshal([]byte(out), &result); err != nil || !result.Partial || !result.Artifacts[0].Registered {
		t.Fatalf("out=%s err=%v", out, err)
	}
}
func TestArtifactShowRejectsAmbiguousTitle(t *testing.T) {
	_, _, err := executeCLI(t, Deps{}, "artifact", "add", "a.png", "b.png", "--show", "--title", "Proof")
	if ExitCode(err) != 2 {
		t.Fatalf("err=%v exit=%d", err, ExitCode(err))
	}
}
func TestArtifactPresentToolUsesRegistrationEndpoint(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "worker-1")
	cfg := setConfigEnv(t)
	capture := &renderCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capture.path = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		capture.body = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"requestId":"tool-1","registered":["image.png"],"partial":false,"artifacts":[{"registered":true,"presentation":"inline"}]}`))
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	result := runMCP(t, mcpCall("artifact_present", map[string]any{"paths": []string{"image.png"}, "requestId": "tool-1"}))[0].Result
	var input artifactRegisterRequest
	_ = json.Unmarshal([]byte(capture.body), &input)
	if result.IsError || capture.path != "/api/v1/sessions/worker-1/artifact-registrations" || !input.Show || input.RequestID != "tool-1" {
		t.Fatalf("result=%+v request=%+v path=%s", result, input, capture.path)
	}
}

func TestArtifactPrimaryAndEvidenceUseRegistrationOperation(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "worker-1")
	cfg := setConfigEnv(t)
	var got artifactRegisterRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"registered":["report.md","before.png"],"results":[],"artifacts":[]}`)
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "artifact", "add", "report.md", "before.png", "--show", "--primary", "report.md", "--support", "before.png", "--request-id", "hierarchy")
	if err != nil || len(got.Results) != 1 || got.Results[0].Reference != "report.md" || got.Results[0].Supporting[0].Reference != "before.png" || got.RequestID != "hierarchy" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

func TestArtifactMetadataOnlyConversationResult(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "worker-1")
	cfg := setConfigEnv(t)
	file := filepath.Join(t.TempDir(), "results.json")
	if err := os.WriteFile(file, []byte(`[{"kind":"response","reference":"saved-message","caption":"Findings"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	var got artifactRegisterRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(artifactRegisterResponse{Results: got.Results})
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "artifact", "add", "--results-file", file, "--request-id", "response")
	if err != nil || len(got.Paths) != 0 || len(got.Results) != 1 || got.Results[0].Kind != "response" || !strings.Contains(out, "workflow state unchanged") {
		t.Fatalf("got=%+v out=%s err=%v", got, out, err)
	}
}
