package providerkeys

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func withCheckEndpoint(t *testing.T, name string, endpoint checkEndpoint) {
	t.Helper()
	previous, had := checkEndpoints[name]
	checkEndpoints[name] = endpoint
	t.Cleanup(func() {
		if had {
			checkEndpoints[name] = previous
		} else {
			delete(checkEndpoints, name)
		}
	})
}

func TestCheckListsModelsForAcceptedKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"b-model"},{"id":"a-model"},{"id":"a-model"},{"id":"bad\nid"}]}`))
	}))
	t.Cleanup(server.Close)
	withCheckEndpoint(t, "GROQ_API_KEY", checkEndpoint{url: server.URL, authorize: bearer})
	result, err := Check(context.Background(), "GROQ_API_KEY", "good")
	if err != nil || result.Status != CheckValid || len(result.Models) != 2 || result.Models[0] != "a-model" {
		t.Fatalf("Check(good) = %+v, %v", result, err)
	}
	result, err = Check(context.Background(), "GROQ_API_KEY", "bad")
	if err != nil || result.Status != CheckInvalid || len(result.Models) != 0 {
		t.Fatalf("Check(bad) = %+v, %v", result, err)
	}
}

func TestCheckLeavesUnknownProvidersUnverified(t *testing.T) {
	result, err := Check(context.Background(), "CURSOR_API_KEY", "key")
	if err != nil || result.Status != CheckUnverified || Checkable("CURSOR_API_KEY") {
		t.Fatalf("Check = %+v, %v", result, err)
	}
	if _, err := Check(context.Background(), "GROQ_API_KEY", "line\nbreak"); err == nil {
		t.Fatal("accepted a multiline key")
	}
}

func TestCheckReadsEachProvidersRejection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`))
	}))
	t.Cleanup(server.Close)
	// xAI answers a mistyped key with 400, which must not read as an outage.
	withCheckEndpoint(t, "XAI_API_KEY", checkEndpoint{url: server.URL, authorize: bearer, rejectsWith400: true})
	if result, err := Check(context.Background(), "XAI_API_KEY", "typo"); err != nil || result.Status != CheckInvalid {
		t.Fatalf("Check(xAI 400) = %+v, %v", result, err)
	}
	withCheckEndpoint(t, "GROQ_API_KEY", checkEndpoint{url: server.URL, authorize: bearer})
	if result, err := Check(context.Background(), "GROQ_API_KEY", "key"); err != nil || result.Status != CheckUnreachable {
		t.Fatalf("Check(Groq 400) = %+v, %v", result, err)
	}
}

func TestCheckNeverFollowsARedirectWithTheKey(t *testing.T) {
	leaked := make(chan string, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked <- r.Header.Get("x-api-key")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(target.Close)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	t.Cleanup(redirecting.Close)
	withCheckEndpoint(t, "ANTHROPIC_API_KEY", checkEndpoint{url: redirecting.URL, authorize: func(req *http.Request, key string) { req.Header.Set("x-api-key", key) }})
	if result, err := Check(context.Background(), "ANTHROPIC_API_KEY", "secret"); err != nil || result.Status != CheckUnreachable {
		t.Fatalf("Check(redirect) = %+v, %v", result, err)
	}
	select {
	case key := <-leaked:
		t.Fatalf("followed the redirect and sent %q", key)
	default:
	}
}
