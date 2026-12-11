package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	projectsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/project"
	settingssvc "github.com/aoagents/agent-orchestrator/backend/internal/service/settings"
)

type memoryReadSettings struct {
	SettingsService
	directory string
}

func (s memoryReadSettings) Get(context.Context) (settingssvc.Snapshot, error) {
	return settingssvc.Snapshot{MemoryDirectory: s.directory}, nil
}

type memoryReadProject struct {
	directory string
	err       error
}

func (p memoryReadProject) Get(context.Context, domain.ProjectID) (projectsvc.GetResult, error) {
	if p.err != nil {
		return projectsvc.GetResult{}, p.err
	}
	return projectsvc.GetResult{Project: &projectsvc.Project{Config: &domain.ProjectConfig{MemoryDirectory: p.directory}}}, nil
}
func memoryRequest(t *testing.T, c *SessionsController, route string) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	c.Register(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sessions/task/"+route, nil))
	return w
}
func TestSessionMemoryContextIgnoresOptInAndHarness(t *testing.T) {
	for _, harness := range []domain.AgentHarness{domain.HarnessClaudeCode, domain.HarnessCodex} {
		for _, enabled := range []bool{false, true} {
			c := &SessionsController{Svc: &taskAgentHTTPService{record: domain.SessionRecord{Harness: harness, UseMemories: enabled, ProjectID: "project", Metadata: domain.SessionMetadata{WorkspacePath: "/work"}}}, MemorySettings: memoryReadSettings{directory: "/host"}, Projects: memoryReadProject{}}
			for _, override := range []string{"", "/project"} {
				c.Projects = memoryReadProject{directory: override}
				w := memoryRequest(t, c, "memory-context")
				var got SessionMemoryContextResponse
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
					t.Fatalf("context: %d %s", w.Code, w.Body)
				}
				want := override
				if want == "" {
					want = "/host"
				}
				if got.Directory != want || got.WorkspacePath != "/work" {
					t.Fatalf("context: %+v", got)
				}
			}
		}
	}
}
func TestSessionMemoryFileIsRootedAndBounded(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "memory.md"), []byte("# Memory\nFull saved text\n"))
	write(filepath.Join(outside, "secret.md"), []byte("private"))
	write(filepath.Join(root, "invalid.md"), []byte{0xff})
	write(filepath.Join(root, "binary.md"), []byte{'a', 0, 'b'})
	write(filepath.Join(root, "large.md"), []byte(strings.Repeat("x", maxMemoryFileBytes+1)))
	c := &SessionsController{Svc: &taskAgentHTTPService{}, MemorySettings: memoryReadSettings{directory: root}}
	cases := []struct {
		path   string
		status int
	}{
		{filepath.Join(root, "memory.md"), 200}, {filepath.Join(root, "missing.md"), 404}, {root, 404},
		{filepath.Join(outside, "secret.md"), 404}, {filepath.Join(root+"-other", "memory.md"), 404},
		{root + "/../secret.md", 404}, {"memory.md", 400}, {"", 400},
		{filepath.Join(root, "invalid.md"), 422}, {filepath.Join(root, "binary.md"), 422}, {filepath.Join(root, "large.md"), 422},
	}
	if err := os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(root, "escape.md")); err == nil {
		cases = append(cases, struct {
			path   string
			status int
		}{filepath.Join(root, "escape.md"), 404})
	}
	for _, tt := range cases {
		t.Run(tt.path, func(t *testing.T) {
			w := memoryRequest(t, c, "memory-file?path="+url.QueryEscape(tt.path))
			if w.Code != tt.status {
				t.Fatalf("%d: %s", w.Code, w.Body)
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("memory contents cached")
			}
			if tt.status == 200 {
				var got MemoryFileResponse
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got.Content != "# Memory\nFull saved text\n" {
					t.Fatalf("content: %q", got.Content)
				}
			}
		})
	}
	// Reload current saved bytes and respect a changed/cleared configuration.
	write(filepath.Join(root, "memory.md"), []byte("updated"))
	if w := memoryRequest(t, c, "memory-file?path="+url.QueryEscape(filepath.Join(root, "memory.md"))); !strings.Contains(w.Body.String(), "updated") {
		t.Fatal(w.Body)
	}
	c.MemorySettings = memoryReadSettings{}
	if w := memoryRequest(t, c, "memory-file?path="+url.QueryEscape(filepath.Join(root, "memory.md"))); w.Code != 404 {
		t.Fatal(w.Body)
	}
}
func TestSessionMemoryConfigFailureDoesNotFallBackToHost(t *testing.T) {
	c := &SessionsController{Svc: &taskAgentHTTPService{record: domain.SessionRecord{ProjectID: "project"}}, MemorySettings: memoryReadSettings{directory: t.TempDir()}, Projects: memoryReadProject{err: errors.New("configuration unavailable")}}
	if w := memoryRequest(t, c, "memory-context"); w.Code != 500 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	c.Svc = &taskAgentHTTPService{readErr: errors.New("missing session")}
	if w := memoryRequest(t, c, "memory-context"); w.Code != 500 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
