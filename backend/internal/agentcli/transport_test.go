package agentcli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/renderpage"
)

type testStore struct{}

func (testStore) GetCooperativePause(context.Context, string) (domain.CooperativePause, bool, error) {
	return domain.CooperativePause{CallerSessionID: "lead", TargetSessionID: "child"}, true, nil
}

func (testStore) GetSession(_ context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	project := domain.ProjectID("p")
	if id == "foreign" {
		project = "other"
	}
	return domain.SessionRecord{ID: id, ProjectID: project, Kind: domain.KindWorker, TaskAgentLocked: id == "locked"}, id != "missing", nil
}
func (testStore) GetReviewByID(_ context.Context, id string) (domain.Review, bool, error) {
	return domain.Review{ID: id, SessionID: "lead"}, true, nil
}
func (testStore) GetReviewRun(_ context.Context, id string) (domain.ReviewRun, bool, error) {
	review := "review"
	if id == "foreign-run" {
		review = "other-review"
	}
	return domain.ReviewRun{ID: id, ReviewID: review, SessionID: "lead", Status: domain.ReviewRunRunning}, true, nil
}
func (testStore) GetCoordinationWork(context.Context, string) (domain.CoordinationWork, bool, error) {
	return domain.CoordinationWork{CallerSessionID: "lead", TargetSessionID: "child"}, true, nil
}
func (testStore) GetWorkQueueItem(context.Context, string) (domain.WorkQueueItem, bool, error) {
	return domain.WorkQueueItem{ID: "item", ProjectID: "p", OrchestratorID: "lead"}, true, nil
}

func testBroker(t *testing.T) (*Broker, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ao-cli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	b, err := New(dir, testStore{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b, dir
}

func startBroker(t *testing.T, b *Broker, handler http.Handler) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- b.Serve(ctx, handler) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("broker did not shut down")
		}
	})
	return cancel
}

func testTransport(t *testing.T, b *Broker, p Principal, filesystem bool) (*transport, map[string]string) {
	t.Helper()
	env, err := b.Env(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	tr, active, err := Client(func(k string) string { return env[k] })
	if err != nil || !active {
		t.Fatal(active, err)
	}
	client := tr.(*transport)
	if filesystem {
		client.socket = filepath.Join(b.root, "missing.sock")
	}
	return client, env
}

func doCall(t *testing.T, tr http.RoundTripper, method, path, body string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(caller.Header, "foreign")
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(data)
}

func TestSocketAndFilesystemCarrySameAttributedHTTP(t *testing.T) {
	for _, filesystem := range []bool{false, true} {
		t.Run(map[bool]string{false: "socket", true: "filesystem"}[filesystem], func(t *testing.T) {
			b, _ := testBroker(t)
			tr, env := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, filesystem)
			startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(caller.Header) != "lead" || r.RemoteAddr != "127.0.0.1:0" {
					t.Error("caller spoofed or origin lost")
				}
				w.Header().Set("X-Test", "same-handler")
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"ok":true}`))
			}))
			status, text := doCall(t, tr, http.MethodGet, "/api/v1/sessions/lead", "")
			if status != http.StatusAccepted || text != `{"ok":true}` {
				t.Fatal(status, text)
			}
			files, err := os.ReadDir(filepath.Join(b.root, "identities"))
			if err != nil || len(files) != 1 {
				t.Fatal(files, err)
			}
			data, err := os.ReadFile(filepath.Join(b.root, "identities", files[0].Name()))
			if err != nil || bytes.Contains(data, []byte(env[EnvSigningSeed])) {
				t.Fatal("private credential was persisted", err)
			}
		})
	}
}

func TestConcurrentFilesystemRepliesStayWithTheirRequest(t *testing.T) {
	b, _ := testBroker(t)
	tr, env := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, true)
	startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.URL.Query().Get("request")))
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const count = 8
	done := make(chan error, count)
	for i := range count {
		go func() {
			expected := fmt.Sprint(i)
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1/api/v1/sessions/lead?request="+expected, http.NoBody)
			if err != nil {
				done <- err
				return
			}
			resp, err := tr.RoundTrip(req)
			if err != nil {
				done <- err
				return
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err == nil && (resp.StatusCode != http.StatusOK || string(body) != expected) {
				err = fmt.Errorf("request %s received %d: %s", expected, resp.StatusCode, body)
			}
			done <- err
		}()
	}
	for range count {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	entries, err := os.ReadDir(env[EnvMailbox])
	if err != nil || len(entries) != 0 {
		t.Fatalf("request/response files not cleaned up: %v, %v", entries, err)
	}
}

func TestRoleAndProjectBoundaries(t *testing.T) {
	b, _ := testBroker(t)
	var calls atomic.Int32
	startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); _, _ = w.Write([]byte(`{"ok":true}`)) }))
	worker, _ := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, false)
	reviewer, _ := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p", ReviewID: "review"}, true)
	locked, _ := testTransport(t, b, Principal{SessionID: "locked", ProjectID: "p"}, false)
	for _, tc := range []struct {
		tr           http.RoundTripper
		method, path string
		body         string
	}{
		{worker, "GET", "/api/v1/sessions/foreign", ""},
		{worker, "POST", "/shutdown", "{}"},
		{worker, "PUT", "/api/v1/settings", "{}"},
		{worker, "POST", "/api/v1/work-pauses", `{"callerSessionId":"foreign","targetSessionId":"child"}`},
		{worker, "POST", "/api/v1/work-pauses", `{"callerSessionId":"lead","targetSessionId":"foreign"}`},
		{worker, "POST", "/api/v1/work-pauses/pause/ack", `{"callerSessionId":"foreign"}`},
		{worker, "POST", "/api/v1/work-requests", `{"callerSessionId":"foreign"}`},
		{worker, "POST", "/api/v1/work-requests", `{"callerSessionId":"lead","spawn":{"projectId":"foreign"}}`},
		{worker, "POST", "/api/v1/sessions", `{"projectId":"other"}`},
		{worker, "POST", "/api/v1/sessions", `{"projectId":"p","parentSessionId":"foreign"}`},
		{worker, "GET", "/api/v1/sessions?project=other", ""},
		{worker, "GET", "/api/v1/sessions?projectId=other", ""},
		{worker, "POST", "/api/v1/work-joins", `{"leadSessionId":"foreign","requests":["child"]}`},
		{worker, "POST", "/api/v1/work-joins", `{"leadSessionId":"lead","reportTo":"foreign","requests":["child"]}`},
		{worker, "POST", "/api/v1/sessions/child/activity", `{}`},
		{reviewer, "POST", "/api/v1/sessions/lead/pr/claim", `{"pr":"1"}`},
		{reviewer, "POST", "/api/v1/sessions/lead/reviews/submit", `{"runId":"foreign-run","verdict":"approved"}`},
		{reviewer, "POST", "/api/v1/sessions/foreign/reviews/submit", `{"runId":"run","verdict":"approved"}`},
		{reviewer, "GET", "/api/v1/sessions/lead/preview/files/key?source=artifact", ""},
		{locked, "POST", "/api/v1/sessions/locked/send", `{"message":"continue"}`},
	} {
		status, text := doCall(t, tc.tr, tc.method, tc.path, tc.body)
		if status != http.StatusForbidden || !strings.Contains(text, "AGENT_CLI_SCOPE") {
			t.Fatal(tc.path, status, text)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("forbidden call reached daemon handler")
	}
	status, _ := doCall(t, reviewer, "POST", "/api/v1/sessions/lead/reviews/submit", `{"reviews":[{"runId":"run","verdict":"approved","githubReviewId":"123"}]}`)
	if status != http.StatusOK || calls.Load() != 1 {
		t.Fatal("reviewer could not submit its own result", status, calls.Load())
	}
}

func TestCoordinationJoinAndActivityKeepTheirCaller(t *testing.T) {
	b, _ := testBroker(t)
	tr, _ := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, true)
	startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(caller.Header) != "lead" {
			t.Error("lost authenticated caller")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, path := range []string{"work-joins", "sessions/lead/activity"} {
		status, body := doCall(t, tr, http.MethodPost, "/api/v1/"+path, `{"leadSessionId":"lead","requests":["child"]}`)
		if status != http.StatusNoContent {
			t.Fatal(path, status, body)
		}
	}
}

func TestListingsCannotLeakOtherProjects(t *testing.T) {
	b, _ := testBroker(t)
	tr, _ := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, false)
	startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/sessions" {
			if r.URL.Query().Get("project") != "p" || r.URL.Query().Has("projectId") {
				t.Error("session query was not scoped using the real API filter")
			}
			_, _ = w.Write([]byte(`{"sessions":[{"id":"lead","projectId":"p"},{"id":"foreign","projectId":"other"}]}`))
		} else {
			_, _ = w.Write([]byte(`{"projects":[{"id":"p"},{"id":"other"}]}`))
		}
	}))
	for _, path := range []string{"sessions", "projects"} {
		status, body := doCall(t, tr, http.MethodGet, "/api/v1/"+path, "")
		if status != http.StatusOK || strings.Contains(body, "other") || strings.Contains(body, "foreign") {
			t.Fatal(path, status, body)
		}
	}
	standalone := filterListing([]byte(`{"sessions":[{"id":"lead"},{"id":"child","taskParentId":"lead"},{"id":"unrelated"}],"archived":{"byProject":{"other":3}}}`), Principal{SessionID: "lead"}, false)
	if bytes.Contains(standalone, []byte("other")) || bytes.Contains(standalone, []byte("unrelated")) || !bytes.Contains(standalone, []byte("child")) {
		t.Fatal("standalone listing exposed host-wide archive metadata or hid its child", string(standalone))
	}
}

func TestCredentialsAndMailboxSurviveDaemonReplacement(t *testing.T) {
	b, dir := testBroker(t)
	p := Principal{SessionID: "lead", ProjectID: "p"}
	tr, first := testTransport(t, b, p, true)
	second, err := b.Env(t.Context(), p)
	if err != nil || first[EnvMailbox] != second[EnvMailbox] || first[EnvSigningSeed] == second[EnvSigningSeed] {
		t.Fatal("repeated preparation changed mailbox or reused a signing key", err)
	}
	p.Epoch = time.Now().UTC().Format(time.RFC3339Nano)
	if scopeID(p) != filepath.Base(first[EnvMailbox]) {
		t.Fatal("persisting the session changed its admission-time grant")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(dir, testStore{})
	if err != nil {
		t.Fatal(err)
	}
	startBroker(t, restarted, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"ok":true}`)) }))
	status, body := doCall(t, tr, http.MethodGet, "/api/v1/sessions/lead", "")
	if status != http.StatusOK || body != `{"ok":true}` {
		t.Fatal("surviving provider lost its original launch credential", status, body)
	}
}

func signedEnvelope(t *testing.T, tr *transport) envelope {
	t.Helper()
	e := envelope{Request: request{Identity: tr.identity, Nonce: "0123456789abcdef0123456789abcdef", Expires: time.Now().Add(time.Minute).UnixMilli(), Method: "GET", Path: "/api/v1/sessions/lead"}}
	data, err := json.Marshal(e.Request)
	if err != nil {
		t.Fatal(err)
	}
	e.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(tr.private, data))
	return e
}

func TestAuthenticatedJournalNeverReplaysUncertainWork(t *testing.T) {
	b, _ := testBroker(t)
	tr, _ := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, false)
	env := signedEnvelope(t, tr)
	calls := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls++; _, _ = w.Write([]byte(`{"ok":true}`)) })
	for range 2 {
		if result := b.call(t.Context(), handler, env); result.Status != http.StatusOK {
			t.Fatal(result)
		}
	}
	if calls != 1 {
		t.Fatal("retry replayed handler", calls)
	}
	if err := os.Remove(filepath.Join(b.root, "journal", env.Request.Identity+"-"+env.Request.Nonce+".reply")); err != nil {
		t.Fatal(err)
	}
	result := b.call(t.Context(), handler, env)
	if calls != 1 || result.Status != http.StatusConflict || !bytes.Contains(result.Body, []byte("AGENT_CLI_DELIVERY_UNKNOWN")) {
		t.Fatal("uncertain dispatch was replayed", calls, result)
	}
	forged := env
	forged.Request.Path = "/api/v1/sessions/foreign"
	if result := b.call(t.Context(), handler, forged); result.Status != http.StatusForbidden || calls != 1 {
		t.Fatal("altered signed request accepted", result)
	}
}

func TestFilesystemCancellationReachesExistingHandler(t *testing.T) {
	b, _ := testBroker(t)
	tr, _ := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, true)
	entered, cancelled := make(chan struct{}), make(chan struct{})
	startBroker(t, b, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(cancelled)
	}))
	ctx, cancel := context.WithCancel(t.Context())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1/api/v1/sessions/lead", http.NoBody)
	done := make(chan error, 1)
	go func() { _, err := tr.RoundTrip(req); done <- err }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("handler not reached")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled request succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client did not cancel")
	}
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("daemon handler did not cancel")
	}
}

func TestLostSocketResponseNeverFallsBackAndReplays(t *testing.T) {
	b, _ := testBroker(t)
	tr, env := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, false)
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := b.listen.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		req, err := http.ReadRequest(bufio.NewReader(conn))
		if err == nil {
			_, _ = io.Copy(io.Discard, req.Body)
			_ = req.Body.Close()
		}
		// The mutation may have run: deliberately lose the response.
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1/api/v1/sessions/lead/send", strings.NewReader(`{"message":"once"}`))
	if _, err := tr.RoundTrip(req); err == nil {
		t.Fatal("lost response reported success")
	}
	<-done
	files, err := os.ReadDir(env[EnvMailbox])
	if err != nil || len(files) != 0 {
		t.Fatal("uncertain socket request was repeated through the filesystem", files, err)
	}
}

func TestJournalCleanupRetainsUnexpiredReplayProtection(t *testing.T) {
	b, _ := testBroker(t)
	for i, age := range []time.Duration{26 * time.Hour, time.Hour} {
		name := strings.Repeat(string(rune('a'+i)), 32) + "-" + strings.Repeat("c", 32)
		for _, suffix := range []string{".claim", ".reply"} {
			path := filepath.Join(b.root, "journal", name+suffix)
			if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			stamp := time.Now().Add(-age)
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
		}
	}
	b.cleanupJournal()
	files, err := os.ReadDir(filepath.Join(b.root, "journal"))
	if err != nil || len(files) != 2 || !strings.HasPrefix(files[0].Name(), "bbbb") {
		t.Fatal("journal cleanup removed live dispatch protection or retained expired data", files, err)
	}
}

func TestMailboxRejectsSymlinksAndOversizedFiles(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "bad.res")); err == nil {
		if _, err := readFile(root, "bad.res"); err == nil {
			t.Fatal("symlink read accepted")
		}
		if err := writeFile(root, "bad.res", []byte("safe replacement")); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(outside)
		if string(data) != "private" {
			t.Fatal("response write followed symlink")
		}
	}
	f, err := os.Create(filepath.Join(dir, "large.res"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxEnvelope + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := readFile(root, "large.res"); err == nil {
		t.Fatal("oversized response accepted")
	}
}

func TestPartialCredentialsFailClosedInsteadOfUsingHostHTTP(t *testing.T) {
	for _, key := range EnvKeys {
		_, active, err := Client(func(k string) string {
			if k == key {
				return "unavailable"
			}
			return ""
		})
		if !active || err == nil {
			t.Fatalf("partial %s credential allowed an unrestricted connection", key)
		}
	}
	if _, active, err := Client(func(string) string { return "" }); active || err != nil {
		t.Fatal("ordinary user CLI unexpectedly required private IPC", active, err)
	}
}

func TestAgentDraftTransportOnlyAllowsOwnProjectProposal(t *testing.T) {
	b, _ := testBroker(t)
	startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(caller.Header) != "lead" || !caller.AgentScopeMatches(r.Context(), "lead", "p") {
			t.Error("caller not bound to transport")
		}
		w.WriteHeader(http.StatusCreated)
	}))
	worker, _ := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, true)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"POST", "/api/v1/projects/p/work-queue/raise", 201},
		{"GET", "/api/v1/projects/p/work-queue/drafts/item", 201},
		{"PUT", "/api/v1/projects/p/work-queue/drafts/item", 201},
		{"DELETE", "/api/v1/projects/p/work-queue/drafts/item?revision=1", 201},
		{"PUT", "/api/v1/projects/other/work-queue/drafts/item", 403},
		{"DELETE", "/api/v1/projects/other/work-queue/drafts/item?revision=1", 403},
		{"POST", "/api/v1/projects/p/work-queue/drafts/item", 403},
		{"DELETE", "/api/v1/projects/p/work-queue/items/item?revision=1", 403},
		{"POST", "/api/v1/projects/other/work-queue/raise", 403},
		{"POST", "/api/v1/projects/p/work-queue/items", 403},
		{"PUT", "/api/v1/projects/p/work-queue/items/item", 403},
		{"PUT", "/api/v1/projects/p/work-queue", 403},
		{"POST", "/api/v1/projects/p/work-queue/lanes", 403},
	} {
		status, body := doCall(t, worker, tc.method, tc.path, `{"description":"Proposal"}`)
		if status != tc.status {
			t.Fatal(tc.path, status, body)
		}
	}
}

func TestRenderPublishLargeEscapedBodyThroughBothTransports(t *testing.T) {
	const prefix, suffix = "<!doctype html><html><body><!--", "--></body></html>"
	page := prefix + strings.Repeat("<", renderpage.MaxSourceBytes-len(prefix)-len(suffix)) + suffix
	// Simulate local-image embedding too: base64 bytes grow the expanded page
	// but do not expand again when encoded as JSON.
	page += strings.Repeat("A", renderpage.MaxExpandedBytes-len(page))
	body, err := json.Marshal(map[string]string{"html": page, "title": "Synthetic comparison"})
	if err != nil {
		t.Fatal(err)
	}
	if len(body) <= maxBody || len(body) > renderpage.MaxPublishBodyBytes {
		t.Fatal("bad envelope fixture")
	}
	for _, filesystem := range []bool{false, true} {
		t.Run(fmt.Sprint(filesystem), func(t *testing.T) {
			b, _ := testBroker(t)
			tr, _ := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, filesystem)
			startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var got struct{ HTML string }
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got.HTML != page {
					t.Errorf("body changed: %v, %d bytes", err, len(got.HTML))
				}
				if r.Header.Get(caller.Header) != "lead" {
					t.Error("lost owner")
				}
				w.WriteHeader(http.StatusCreated)
			}))
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1/api/v1/sessions/lead/renders", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := tr.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("status=%d", resp.StatusCode)
			}
		})
	}
}

func TestLargeRequestAllowanceIsOnlyForRenderPublishing(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/sessions/lead/conversation/messages"},
		{http.MethodGet, "/api/v1/sessions/lead/renders"},
		{http.MethodPost, "/api/v1/sessions/lead/renders/r1/artifact"},
		{http.MethodPost, "/api/v1/sessions/lead/renders?extra=1"},
		{http.MethodPost, "/api/v1/sessions/../renders"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			b, _ := testBroker(t)
			tr, _ := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, false)
			req, err := http.NewRequestWithContext(t.Context(), tc.method, "http://127.0.0.1"+tc.path, strings.NewReader(strings.Repeat("x", maxBody+1)))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tr.RoundTrip(req); err == nil || !strings.Contains(err.Error(), "request exceeds") {
				t.Fatalf("err=%v", err)
			}
		})
	}
}
