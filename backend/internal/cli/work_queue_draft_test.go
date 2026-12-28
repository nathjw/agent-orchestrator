package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDraftCLIValidation(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "agent")
	t.Setenv("AO_PROJECT_ID", "p")
	t.Setenv("AO_SHELL_TERMINAL", "")
	for _, action := range []string{"mark-pending", "return-to-draft"} {
		for _, flags := range [][]string{nil, {"item"}, {"item", "--revision", "0"}, {"item", "--revision", "1", "--title", "New"}} {
			_, _, err := executeCLI(t, Deps{}, append([]string{"work-queue", action}, flags...)...)
			if ExitCode(err) != 2 {
				t.Fatal(action, flags, err)
			}
		}
	}
	for _, args := range [][]string{{"edit", "item", "--title", "New"}, {"edit", "item", "--revision", "1"}, {"edit", "item", "--revision", "1", "--title", ""}, {"edit", "item", "--revision", "1", "--description", ""}, {"edit", "item", "--revision", "1", "--category", ""}, {"edit", "item", "--revision", "1", "--lane", ""}, {"edit", "item", "--revision", "1", "--settings", "{}"}, {"edit", "item", "--revision", "1", "--description", "Brief", "--description-file", "a"}, {"edit", "item", "--revision", "1", "--clear-attachments", "--keep-attachment", "a"}, {"delete"}, {"delete", "item"}, {"delete", "item", "--revision", "0", "--yes"}} {
		_, _, err := executeCLI(t, Deps{}, append([]string{"work-queue"}, args...)...)
		if ExitCode(err) != 2 {
			t.Fatal(args, err)
		}
	}
}

func TestDraftCLIPartialEditFilesAndConflict(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "agent")
	t.Setenv("AO_PROJECT_ID", "p")
	t.Setenv("AO_SHELL_TERMINAL", "")
	file := filepath.Join(t.TempDir(), "brief.txt")
	if err := os.WriteFile(file, []byte("Full brief"), 0600); err != nil {
		t.Fatal(err)
	}
	var bodies []map[string]json.RawMessage
	revision := 7
	conflict := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/p/work-queue/drafts/item" {
			t.Error(r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"item": map[string]any{"id": "item", "revision": revision, "attachments": []map[string]any{{"path": "stable-a", "name": "same.txt"}, {"path": "stable-b", "name": "same.txt"}}}})
			return
		}
		if r.Method != http.MethodPut {
			t.Error(r.Method)
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		bodies = append(bodies, body)
		if conflict {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"kind":"conflict","code":"WORK_QUEUE_CHANGED","message":"Changed","requestId":"draft-request"}`)
			return
		}
		_, _ = io.WriteString(w, `{"item":{"id":"item","revision":8},"changedFields":["title"]}`)
	}))
	defer server.Close()
	writeRunFileFor(t, cfg, server)
	run := func(args ...string) error {
		_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, append([]string{"work-queue", "edit", "item", "--revision", "7"}, args...)...)
		return err
	}
	if err := run("--title", "New"); err != nil {
		t.Fatal(err)
	}
	if len(bodies[0]) != 2 || bodies[0]["attachments"] != nil {
		t.Fatal("partial edit replaced omitted fields", bodies)
	}
	if err := run("--description-file", file); err != nil {
		t.Fatal(err)
	}
	if string(bodies[1]["description"]) != `"Full brief"` {
		t.Fatal(bodies[1])
	}
	for _, flags := range [][]string{
		{"--depends-on", "wq-a", "--clear-dependencies"},
		{"--depends-on", "item"},
		{"--depends-on", " "},
		{"--depends-on", "wq-a,wq-b"},
		{"--depends-on", strings.Repeat("x", 129)},
	} {
		if err := run(flags...); ExitCode(err) != 2 {
			t.Fatal(flags, err)
		}
	}
	if err := run("--depends-on", "wq-a", "--depends-on", "wq-b"); err != nil || string(bodies[2]["dependencyIds"]) != `["wq-a","wq-b"]` {
		t.Fatal("replacement", err, bodies)
	}
	if err := run("--clear-dependencies"); err != nil || string(bodies[3]["dependencyIds"]) != "[]" {
		t.Fatal("clear", err, bodies)
	}
	for _, tc := range []struct {
		args    []string
		paths   []string
		uploads int
	}{{[]string{"--remove-attachment", "stable-a"}, []string{"stable-b"}, 0}, {[]string{"--keep-attachment", "stable-a", "--attach", file}, []string{"stable-a"}, 1}, {[]string{"--clear-attachments"}, nil, 0}, {[]string{"--attach", file}, []string{"stable-a", "stable-b"}, 1}} {
		if err := run(tc.args...); err != nil {
			t.Fatal(err)
		}
		var files []queueDraftAttachment
		if err := json.Unmarshal(bodies[len(bodies)-1]["attachments"], &files); err != nil {
			t.Fatal(err)
		}
		if len(files) != len(tc.paths)+tc.uploads {
			t.Fatal(files)
		}
		for i, path := range tc.paths {
			if files[i].Path != path {
				t.Fatal(files)
			}
		}
	}
	if err := run("--remove-attachment", "same.txt"); ExitCode(err) != 2 {
		t.Fatal("display name accepted", err)
	}
	before := len(bodies)
	revision = 8
	if err := run("--attach", file); ExitCode(err) != 1 || len(bodies) != before {
		t.Fatal("stale read retried", err)
	}
	conflict = true
	if err := run("--title", "New"); ExitCode(err) != 1 || !strings.Contains(err.Error(), "draft-request") || !strings.Contains(err.Error(), "WORK_QUEUE_CHANGED") || len(bodies) != before+1 {
		t.Fatal("conflict envelope or retry", err)
	}
}

func TestDraftCLIDeleteRequiresConfirmationAndReportsMissing(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "agent")
	t.Setenv("AO_PROJECT_ID", "p")
	t.Setenv("AO_SHELL_TERMINAL", "")
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodDelete || r.URL.Query().Get("revision") != "4" {
			t.Error(r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		if calls > 1 {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"code":"WORK_ITEM_NOT_FOUND","message":"Work item not found"}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"item","revision":4,"deleted":true}`)
	}))
	defer server.Close()
	writeRunFileFor(t, cfg, server)
	args := []string{"work-queue", "delete", "item", "--revision", "4"}
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
	if err != nil || calls != 0 || !strings.Contains(out, `"deleted": false`) {
		t.Fatal(out, calls, err)
	}
	args = append(args, "--yes")
	out, _, err = executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
	if err != nil || calls != 1 || !strings.Contains(out, `"deleted": true`) {
		t.Fatal(out, calls, err)
	}
	_, _, err = executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
	if ExitCode(err) != 1 || calls != 2 {
		t.Fatal("repeated delete falsely succeeded", err, calls)
	}
}
