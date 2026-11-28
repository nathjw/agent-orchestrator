package controllers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

type loginGitHubIdentityService struct{ login string }

func (s loginGitHubIdentityService) Login(context.Context) string { return s.login }

func TestGitHubStatusReportsLogin(t *testing.T) {
	for name, tc := range map[string]struct{ login, want string }{
		"signed in": {"octocat", `{"login":"octocat"}`},
		"unknown":   {"", `{}`},
	} {
		router := chi.NewRouter()
		(&GitHubController{Svc: loginGitHubIdentityService{login: tc.login}}).Register(router)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/github/status", nil))
		if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != tc.want {
			t.Errorf("%s: status=%d body=%s, want %s", name, recorder.Code, recorder.Body.String(), tc.want)
		}
	}
}
