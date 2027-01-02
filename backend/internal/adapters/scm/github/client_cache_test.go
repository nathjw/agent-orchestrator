package github

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestIncrementalPRListingsBypassResponseCache(t *testing.T) {
	f := newFakeGH(t)
	p := newProviderForTest(t, f)
	repo := ports.SCMRepo{Owner: "octocat", Name: "hello"}
	since := time.Unix(1800000000, 123).UTC()
	f.on(http.MethodGet, "/repos/octocat/hello/pulls", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		incremental := f.callsTo(r.Method, r.URL.Path) <= 4
		if incremental && (q.Get("since") != since.Format(time.RFC3339Nano) || r.Header.Get("If-None-Match") != "") {
			t.Errorf("unexpected incremental request: %s, validator %q", r.URL, r.Header.Get("If-None-Match"))
		} else if !incremental && q.Has("since") {
			t.Errorf("full listing unexpectedly included a cursor: %s", r.URL)
		}
		w.Header().Set("ETag", "fixture")
		if r.Header.Get("If-None-Match") == "fixture" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		switch q.Get("page") {
		case "1":
			_ = json.NewEncoder(w).Encode(make([]restListPull, 100))
		case "2":
			_, _ = w.Write([]byte(`[{"number":101}]`))
		default:
			http.Error(w, "unexpected page", http.StatusBadRequest)
		}
	})
	// Retrying the same cursor must also fetch every page unconditionally.
	for _, cursor := range []time.Time{since, since, {}, {}} {
		prs, err := p.ListPRsByRepo(t.Context(), repo, cursor)
		if err != nil || len(prs) != 101 || prs[100].Number != 101 {
			t.Fatalf("listing returned %d PRs, err %v", len(prs), err)
		}
		if !cursor.IsZero() && (len(p.client.cache) != 0 || p.client.cacheBytes != 0) {
			t.Fatal("incremental pages retained in cache")
		}
	}
	if calls := f.calls(); len(calls) != 8 || calls[6].Header.Get("If-None-Match") != "fixture" || calls[7].Header.Get("If-None-Match") != "fixture" {
		t.Fatal("full listing did not revalidate both pages")
	}
}

func TestResponseCacheLimitsAndReplacements(t *testing.T) {
	c := NewClient(ClientOptions{})
	body := make([]byte, cacheMaxBodyBytes)
	for i := range cacheMaxBytes / cacheMaxBodyBytes {
		c.storeCacheEntry(strconv.Itoa(i), "etag", body)
	}
	if c.cacheBytes != cacheMaxBytes {
		t.Fatalf("cached %d bytes at capacity", c.cacheBytes)
	}
	c.storeCacheEntry("1", "smaller", body[:1])
	c.storeCacheEntry("extra", "etag", body)
	if _, exists := c.cache["0"]; exists || c.cacheBytes != cacheMaxBytes-cacheMaxBodyBytes+1 {
		t.Fatalf("oldest entry was not evicted correctly: %d bytes", c.cacheBytes)
	}
	if got := c.cache["1"]; got.etag != "smaller" || cap(got.body) != 1 {
		t.Fatal("replacement kept the oversized backing array or stale validator")
	}
	c.storeCacheEntry("1", "", body)
	if _, exists := c.cache["1"]; exists || c.cacheBytes != cacheMaxBytes-cacheMaxBodyBytes || len(c.cacheOrder) != len(c.cache) {
		t.Fatal("response without an ETag left stale cache state")
	}

	c = NewClient(ClientOptions{})
	for i := range cacheMaxEntries + 1 {
		c.storeCacheEntry(strconv.Itoa(i), "etag", body[:1])
	}
	if _, exists := c.cache["0"]; exists || len(c.cache) != cacheMaxEntries || c.cacheBytes != cacheMaxEntries {
		t.Fatal("entry limit failed to evict the oldest response")
	}
}

func TestOversizedResponseReplacesCachedBodyWithoutTruncation(t *testing.T) {
	f := newFakeGH(t)
	c := newProviderForTest(t, f).client
	large := strings.Repeat("x", cacheMaxBodyBytes+1)
	f.on(http.MethodGet, "/test", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "large")
		_, _ = w.Write([]byte(large))
	})
	c.storeCacheEntry("GET /test?", "small", []byte("small"))
	for range 2 {
		resp, err := c.doREST(t.Context(), http.MethodGet, "/test", nil, nil)
		if err != nil || string(resp.Body) != large {
			t.Fatalf("oversized response: %d bytes, err %v", len(resp.Body), err)
		}
	}
	if calls := f.calls(); len(calls) != 2 || calls[0].Header.Get("If-None-Match") != "small" || calls[1].Header.Get("If-None-Match") != "" || len(c.cache) != 0 || c.cacheBytes != 0 {
		t.Fatal("oversized response left a cached validator or body")
	}
}

func TestLateRevalidationCannotResurrectEvictedResponse(t *testing.T) {
	f := newFakeGH(t)
	c := newProviderForTest(t, f).client
	const key = "GET /test?"
	c.storeCacheEntry(key, "initial", []byte("original"))
	f.on(http.MethodGet, "/test", func(w http.ResponseWriter, _ *http.Request) {
		// Simulate eviction while the conditional GET is in flight.
		c.storeCacheEntry(key, "", nil)
		w.Header().Set("ETag", "rotated")
		w.WriteHeader(http.StatusNotModified)
	})
	resp, err := c.doREST(t.Context(), http.MethodGet, "/test", nil, nil)
	if err != nil || !resp.NotModified || string(resp.Body) != "original" {
		t.Fatalf("304 replay: %+v, err %v", resp, err)
	}
	if len(c.cache) != 0 || c.cacheBytes != 0 || len(c.cacheOrder) != 0 {
		t.Fatal("stale validator reinserted without its body")
	}
}
