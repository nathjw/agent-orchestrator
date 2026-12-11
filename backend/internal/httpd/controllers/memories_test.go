package controllers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/memories"
)

type memoryConfig struct{ directory string }

func (c memoryConfig) MemoryDirectory(context.Context) (string, error) { return c.directory, nil }
func (memoryConfig) GetProject(context.Context, string) (domain.ProjectRecord, bool, error) {
	return domain.ProjectRecord{}, false, nil
}
func (memoryConfig) ListProjects(context.Context) ([]domain.ProjectRecord, error) { return nil, nil }
func TestMemoryRoutesCRUDAndValidation(t *testing.T) {
	config := memoryConfig{t.TempDir()}
	controller := MemoriesController{Svc: memories.New(config, config)}
	router := chi.NewRouter()
	controller.Register(router)
	request := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(string(data)))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	res := request(http.MethodGet, "/memories", nil)
	if res.Code != http.StatusOK {
		t.Fatal(res.Code, res.Body.String())
	}
	text := "# Index"
	save := SaveMemoryRequest{Directory: config.directory, Path: "MEMORY.md", Content: &text}
	res = request(http.MethodPut, "/memories/file", save)
	if res.Code != http.StatusOK {
		t.Fatal(res.Code, res.Body.String())
	}
	var file ManagedMemoryFileResponse
	if err := json.Unmarshal(res.Body.Bytes(), &file); err != nil {
		t.Fatal(err)
	}
	res = request(http.MethodPut, "/memories/file", save)
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "MEMORY_CHANGED") {
		t.Fatal(res.Code, res.Body.String())
	}
	res = request(http.MethodGet, "/memories/file?path=MEMORY.md&directory="+url.QueryEscape(config.directory), nil)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "# Index") {
		t.Fatal(res.Code, res.Body.String())
	}
	res = request(http.MethodPost, "/memories/delete", DeleteMemoryRequest{Directory: config.directory, Path: file.Path, Revision: file.Revision})
	if res.Code != http.StatusNoContent {
		t.Fatal(res.Code, res.Body.String())
	}
	res = request(http.MethodGet, "/memories/file?path=MEMORY.md&directory="+url.QueryEscape(config.directory), nil)
	if res.Code != http.StatusNotFound {
		t.Fatal(res.Code, res.Body.String())
	}
	res = request(http.MethodPut, "/memories/file", map[string]any{"directory": config.directory, "path": "new.md", "content": nil})
	if res.Code != http.StatusBadRequest {
		t.Fatal(res.Code, res.Body.String())
	}
	res = request(http.MethodPost, "/memories/sync", SyncMemoriesRequest{Directory: config.directory})
	if res.Code != http.StatusConflict {
		t.Fatal(res.Code, res.Body.String())
	}
}
