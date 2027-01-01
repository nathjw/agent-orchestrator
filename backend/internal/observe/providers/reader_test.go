package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

const config = `{"provider":"github","account":42,"credential":"private-ref","resource":"Org/Repo"}`
const secret = "private-fixture-token"

func fixture(t *testing.T, entries ...string) (string, []*Reader) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "provider-readers.json"), []byte("["+strings.Join(entries, ",")+"]"), 0600))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "provider-credentials"), 0700))
	readers, err := Load(dir, "host-one")
	require.NoError(t, err)
	for _, r := range readers {
		require.NoError(t, os.WriteFile(string(r.tokens.(tokenFile)), []byte(secret), 0600))
	}
	return dir, readers
}

func TestRegistryIsolation(t *testing.T) {
	dir, readers := fixture(t, config, strings.Replace(config, "Org/Repo", "org/repo", 1), strings.Replace(config, "42", "43", 1), strings.Replace(config, "private-ref", "other", 1), strings.Replace(config, "Repo", "other", 1), strings.Replace(config, "github", "gitlab", 1))
	require.Len(t, readers, 5)
	other, err := Load(dir, "host-two")
	require.NoError(t, err)
	seen := map[string]bool{}
	for i, r := range readers {
		require.False(t, seen[r.Describe().Stream()])
		seen[r.Describe().Stream()] = true
		require.NotEqual(t, r.spec.Scope, other[i].spec.Scope)
		data, err := json.Marshal(r.Describe())
		require.NoError(t, err)
		require.NotContains(t, string(data), "private-ref")
		require.NotContains(t, string(data), secret)
		require.Empty(t, r.spec.Permission)
	}
	require.Same(t, readers[0].budget, readers[2].budget)
	require.NotSame(t, readers[0].budget, readers[4].budget)
	for _, invalid := range []string{"../repo", "org/..", "https://host/repo", "org/repo?script=x", "org/%2e%2e", "org/@evil"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "provider-readers.json"), []byte("["+strings.Replace(config, "Org/Repo", invalid, 1)+"]"), 0600))
		_, err = Load(dir, "host-one")
		require.ErrorIs(t, err, errConfig)
	}
}

func response(status int, body string) *http.Response {
	rec := httptest.NewRecorder()
	rec.WriteHeader(status)
	_, _ = io.WriteString(rec, body)
	return rec.Result()
}

func TestCredentialRotationRevocationAndFixedOrigin(t *testing.T) {
	_, readers := fixture(t, config)
	r := readers[0]
	ctx := t.Context()
	path := string(r.tokens.(tokenFile))
	requests := 0
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		requests++
		require.Equal(t, "https", req.URL.Scheme)
		require.Equal(t, "api.github.com", req.URL.Host)
		require.Equal(t, http.MethodGet, req.Method)
		require.Equal(t, "Bearer "+secret, req.Header.Get("Authorization"))
		if req.URL.Path == "/user" {
			return response(200, `{"id":42}`), nil
		}
		require.Equal(t, "/repos/org/repo/issues", req.URL.Path)
		require.NoError(t, os.WriteFile(path, []byte("rotated"), 0600))
		return response(200, "[]"), nil
	})
	page, err := r.Poll(ctx, "", 1)
	require.ErrorIs(t, err, errRotated)
	require.Empty(t, page.NextCursor)
	require.Equal(t, 2, requests)
	for _, status := range []int{302, 401, 403, 404, 410, 200, 500} {
		r.transport = transport(func(req *http.Request) (*http.Response, error) {
			require.Equal(t, "api.github.com", req.URL.Host)
			require.Equal(t, "Bearer rotated", req.Header.Get("Authorization"))
			require.Equal(t, "/user", req.URL.Path)
			res := response(status, `{"id":999,"token":"`+secret+`"}`)
			res.Header.Set("Location", "https://other.invalid/"+secret)
			return res, nil
		})
		_, err = r.Poll(ctx, "", 1)
		switch status {
		case 302, 500:
			require.ErrorIs(t, err, errRead)
		case 410:
			require.ErrorIs(t, err, errExpired)
		default:
			require.ErrorIs(t, err, errRevoked)
		}
		require.NotContains(t, err.Error(), secret)
	}
	require.NoError(t, os.Remove(path))
	_, err = r.Poll(ctx, "", 1)
	require.ErrorIs(t, err, errRevoked)
}

func TestRateLimitsTimeoutAndBackoff(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	for _, retry := range []string{"120", now.Add(2 * time.Minute).Format(http.TimeFormat)} {
		_, readers := fixture(t, config, strings.Replace(config, "Repo", "other", 1))
		for _, r := range readers {
			r.clock = func() time.Time { return now }
		}
		readers[0].transport = transport(func(*http.Request) (*http.Response, error) {
			res := response(429, secret)
			res.Header.Set("Retry-After", retry)
			return res, nil
		})
		readers[1].transport = transport(func(*http.Request) (*http.Response, error) { t.Fatal("host backoff bypassed"); return nil, nil })
		for _, r := range readers {
			page, err := r.Poll(t.Context(), "", 50)
			next, code, gap := r.Schedule(domain.SourcePosition{}, page, err, now)
			require.False(t, gap)
			require.Equal(t, "rate_limited", code)
			require.WithinRange(t, *next, now.Add(120*time.Second), now.Add(125*time.Second))
		}
	}
	b := &budget{}
	for range 60 {
		require.NoError(t, b.take(now))
	}
	require.Error(t, b.take(now))
	require.NoError(t, b.take(now.Add(time.Minute)))
	_, readers := fixture(t, config)
	r := readers[0]
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		_, ok := req.Context().Deadline()
		require.True(t, ok)
		return nil, fmt.Errorf("%s: %w", secret, context.DeadlineExceeded)
	})
	page, err := r.Poll(t.Context(), "", 50)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	next, code, _ := r.Schedule(domain.SourcePosition{Failures: 3}, page, err, now)
	require.Equal(t, "timeout", code)
	require.WithinRange(t, *next, now.Add(2*time.Minute), now.Add(125*time.Second))
	r.transport = transport(func(*http.Request) (*http.Response, error) { return nil, errors.New(secret) })
	_, err = r.Poll(t.Context(), "", 50)
	require.ErrorIs(t, err, errRead)
	require.NotContains(t, err.Error(), secret)
}

func TestGitLabScopedRead(t *testing.T) {
	_, readers := fixture(t, strings.Replace(strings.Replace(config, "github", "gitlab", 1), "Org/Repo", "group/sub/repo", 1))
	r := readers[0]
	now := time.Unix(1700000000, 0).UTC()
	r.clock = func() time.Time { return now }
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "gitlab.com", req.URL.Host)
		require.Equal(t, secret, req.Header.Get("PRIVATE-TOKEN"))
		require.Empty(t, req.Header.Get("Authorization"))
		if req.URL.Path == "/api/v4/user" {
			return response(200, `{"id":42}`), nil
		}
		require.Equal(t, "/api/v4/projects/group%2Fsub%2Frepo/issues", req.URL.EscapedPath())
		return response(200, `[{"id":234,"iid":7,"state":"opened","updated_at":"2023-11-14T22:13:19Z"}]`), nil
	})
	page, err := r.Poll(t.Context(), "", 50)
	require.NoError(t, err)
	require.Len(t, page.Events, 1)
	require.EqualValues(t, 7, *page.Events[0].Fields["number"].Integer)
}

func TestRestartRestoresSiblingBackoffAndRejectsInvalidPosition(t *testing.T) {
	_, readers := fixture(t, config, strings.Replace(config, "Repo", "other", 1))
	until := time.Now().Add(time.Minute)
	readers[0].RestoreBackoff(domain.SourceHealth{Failure: "rate_limited", NextPollAt: &until})
	r := readers[1]
	r.transport = transport(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected request"); return nil, nil })
	_, err := r.Poll(t.Context(), "", 50)
	var limit *limited
	require.ErrorAs(t, err, &limit)
	require.Equal(t, until, limit.until)
	for _, raw := range []string{"{}", "null", "invalid"} {
		_, err = r.Poll(t.Context(), raw, 50)
		require.ErrorIs(t, err, errExpired)
	}
}
