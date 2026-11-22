package controllers_test

import (
	"net/http"
	"testing"

	projectsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/project"
)

func TestProjectsAPIArchiveListRestoreAndConflict(t *testing.T) {
	srv := newTestServer(t)
	repo := gitRepo(t, "restore-repo")
	body, status, _ := doRequest(t, srv, "POST", "/api/v1/projects", `{"path":`+quote(repo)+`,"projectId":"restorable","config":{"sessionPrefix":"kept"}}`)
	if status != http.StatusCreated {
		t.Fatalf("create: %d %s", status, body)
	}
	body, status, _ = doRequest(t, srv, "DELETE", "/api/v1/projects/restorable", "")
	if status != http.StatusOK {
		t.Fatalf("archive: %d %s", status, body)
	}
	body, status, _ = doRequest(t, srv, "GET", "/api/v1/projects/archived", "")
	var list struct {
		Projects []projectsvc.Summary `json:"projects"`
	}
	mustJSON(t, body, &list)
	if status != http.StatusOK || len(list.Projects) != 1 || list.Projects[0].ArchivedAt == nil {
		t.Fatalf("archive list: %d %s", status, body)
	}
	body, status, _ = doRequest(t, srv, "POST", "/api/v1/projects", `{"path":`+quote(repo)+`,"projectId":"taken"}`)
	if status != http.StatusCreated {
		t.Fatalf("second registration: %d %s", status, body)
	}
	body, status, _ = doRequest(t, srv, "POST", "/api/v1/projects/restorable/restore", "")
	assertErrorCode(t, body, status, http.StatusConflict, "PROJECT_RESTORE_CONFLICT")
	_, _, _ = doRequest(t, srv, "DELETE", "/api/v1/projects/taken", "")
	body, status, _ = doRequest(t, srv, "POST", "/api/v1/projects/restorable/restore", "")
	var restored struct {
		Project projectsvc.Project `json:"project"`
	}
	mustJSON(t, body, &restored)
	if status != http.StatusOK || restored.Project.Config == nil || restored.Project.Config.SessionPrefix != "kept" {
		t.Fatalf("restore: %d %s", status, body)
	}
	body, status, _ = doRequest(t, srv, "GET", "/api/v1/projects/restorable", "")
	if status != http.StatusOK {
		t.Fatalf("active lookup: %d %s", status, body)
	}
	body, status, _ = doRequest(t, srv, "POST", "/api/v1/projects/unknown/restore", "")
	assertErrorCode(t, body, status, http.StatusNotFound, "PROJECT_NOT_FOUND")
}
