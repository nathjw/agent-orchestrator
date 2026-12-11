package controllers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/skillassets"
)

func TestGuidesCatalogAndRead(t *testing.T) {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	(&GuidesController{}).Register(r)
	call := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	w := call("/guides")
	var catalog GuideListResponse
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &catalog) != nil || len(catalog.Guides) == 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, summary := range catalog.Guides {
		w = call("/guides/" + summary.Topic)
		var got GuideResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		want, _ := skillassets.ReadGuide(t.Context(), summary.Topic)
		if got.GuideSummary != summary || got.Content != want.Content {
			t.Fatalf("guide mismatch: %+v", got)
		}
	}
	w = call("/guides/unknown")
	var failure envelope.APIError
	if w.Code != 404 || json.Unmarshal(w.Body.Bytes(), &failure) != nil || failure.Code != "GUIDE_NOT_FOUND" || failure.RequestID == "" {
		t.Fatal(w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/guides/review", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatal(w.Code)
	}
}
