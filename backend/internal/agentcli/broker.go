package agentcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Store is read-only. The broker authenticates/scopes calls; existing HTTP
// handlers and services remain responsible for all mutations and lifecycle.
type Store interface {
	GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
	GetReviewByID(context.Context, string) (domain.Review, bool, error)
	GetReviewRun(context.Context, string) (domain.ReviewRun, bool, error)
	GetCoordinationWork(context.Context, string) (domain.CoordinationWork, bool, error)
	GetWorkQueueItem(context.Context, string) (domain.WorkQueueItem, bool, error)
}

// Broker serves authenticated local HTTP, over a private socket or signed
// filesystem envelopes when the caller cannot make network connections.
type Broker struct {
	HostID  string // Set by the daemon before Serve. Empty disables automation drafts.
	root    string
	address string
	store   Store
	listen  net.Listener
	watcher *fsnotify.Watcher
	mu      sync.Mutex
	cancels map[string]context.CancelFunc
	slots   chan struct{}
	wg      sync.WaitGroup
}

// New binds only local IPC. The daemon's TCP listeners are untouched.
func New(dataDir string, store Store) (*Broker, error) {
	if !filepath.IsAbs(dataDir) {
		return nil, fmt.Errorf("agent CLI requires an absolute data directory")
	}
	root := filepath.Join(dataDir, "agent-cli")
	for _, path := range []string{root, filepath.Join(root, "identities"), filepath.Join(root, "mailboxes"), filepath.Join(root, "journal")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, err
		}
		if err := privateDirectory(path); err != nil {
			return nil, fmt.Errorf("agent CLI directory must be private and not a symlink: %s", path)
		}
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	ln, address, err := listenIPC(root)
	if err != nil {
		_ = watcher.Close()
		return nil, err
	}
	b := &Broker{root: root, address: address, listen: ln, watcher: watcher, store: store, cancels: make(map[string]context.CancelFunc), slots: make(chan struct{}, 64)}
	dirs, err := os.ReadDir(filepath.Join(root, "mailboxes"))
	if err != nil {
		_ = b.Close()
		return nil, err
	}
	for _, dir := range dirs {
		if dir.IsDir() && hexID(dir.Name()) {
			if err := watcher.Add(filepath.Join(root, "mailboxes", dir.Name())); err != nil {
				_ = b.Close()
				return nil, err
			}
		}
	}
	return b, nil
}

// Close releases this broker's listeners. It never stops agents or removes
// durable public identity/dispatch records needed by surviving providers.
func (b *Broker) Close() error {
	_ = b.watcher.Close()
	return b.listen.Close()
}

// Serve mounts the same daemon router behind the authenticated role boundary.
func (b *Broker) Serve(ctx context.Context, handler http.Handler) error {
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/rpc" || r.Header.Get("Origin") != "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		select {
		case b.slots <- struct{}{}:
			defer func() { <-b.slots }()
		default:
			_ = json.NewEncoder(w).Encode(errorReply(http.StatusTooManyRequests, "AGENT_CLI_BUSY", "Too many concurrent CLI requests"))
			return
		}
		var env envelope
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestEnvelope))
		result := errorReply(http.StatusBadRequest, "AGENT_CLI_REQUEST", "Invalid agent CLI request")
		if err == nil && readJSON(data, &env) == nil {
			result = b.call(r.Context(), handler, env)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})}
	stop := context.AfterFunc(ctx, func() { _ = server.Close(); _ = b.watcher.Close() })
	defer stop()
	defer func() { _ = b.Close() }()
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(b.listen) }()
	// Recover unclaimed envelopes only. A claimed request is answered from its
	// journal or reported uncertain; it is never dispatched twice after restart.
	dirs, err := os.ReadDir(filepath.Join(b.root, "mailboxes"))
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		if dir.IsDir() && hexID(dir.Name()) {
			entries, _ := os.ReadDir(filepath.Join(b.root, "mailboxes", dir.Name()))
			for _, entry := range entries {
				b.fileEvent(ctx, handler, filepath.Join(b.root, "mailboxes", dir.Name(), entry.Name()))
			}
		}
	}
	cleanup := time.NewTicker(15 * time.Minute)
	defer cleanup.Stop()
	b.cleanupJournal()
	for {
		select {
		case <-ctx.Done():
			b.wg.Wait()
			return nil
		case err := <-serveDone:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case event, ok := <-b.watcher.Events:
			if !ok {
				b.wg.Wait()
				return nil
			}
			if event.Has(fsnotify.Create) || event.Has(fsnotify.Rename) {
				b.fileEvent(ctx, handler, event.Name)
			}
		case err, ok := <-b.watcher.Errors:
			if ok {
				return fmt.Errorf("agent CLI mailbox watcher: %w", err)
			}
		case <-cleanup.C:
			b.cleanupJournal()
		}
	}
}

func (b *Broker) call(ctx context.Context, handler http.Handler, env envelope) (result reply) {
	if ctx.Err() != nil {
		return errorReply(http.StatusRequestTimeout, "AGENT_CLI_CANCELLED", "CLI request was cancelled before dispatch")
	}
	identityFile := filepath.Join(b.root, "identities", env.Request.Identity+".json")
	if !hexID(env.Request.Identity) {
		return errorReply(http.StatusForbidden, "AGENT_CLI_IDENTITY", "Invalid agent CLI identity")
	}
	data, err := os.ReadFile(identityFile)
	var owner identity
	if err != nil || readJSON(data, &owner) != nil || !env.valid(owner.PublicKey) {
		return errorReply(http.StatusForbidden, "AGENT_CLI_IDENTITY", "Invalid or expired agent CLI signature")
	}
	ctx, cancel := context.WithDeadline(ctx, time.UnixMilli(env.Request.Expires))
	defer cancel()
	if project, item, ok := caller.InvocationPendingDraft(env.Request.Method, env.Request.Path); ok && owner.AutomationRunID != "" {
		defer func() {
			slog.InfoContext(ctx, "scheduled draft transition", "session", owner.SessionID, "run", owner.AutomationRunID,
				"project", project, "item", item, "allowed", result.Status == http.StatusOK, "status", result.Status)
		}()
	}
	if err := b.authorize(ctx, owner.Principal, env.Request); err != nil {
		return errorReply(http.StatusForbidden, "AGENT_CLI_SCOPE", err.Error())
	}
	journal := filepath.Join(b.root, "journal", env.Request.Identity+"-"+env.Request.Nonce)
	claim, err := os.OpenFile(journal+".claim", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			data, err := os.ReadFile(journal + ".reply")
			var cached reply
			if err == nil && readJSON(data, &cached) == nil {
				return cached
			}
			return errorReply(http.StatusConflict, "AGENT_CLI_DELIVERY_UNKNOWN", "This request was already dispatched; inspect its receipt before retrying the action")
		}
		return errorReply(http.StatusServiceUnavailable, "AGENT_CLI_JOURNAL", "Could not reserve the CLI request")
	}
	_ = claim.Close()
	request, err := http.NewRequestWithContext(ctx, env.Request.Method, "http://127.0.0.1"+env.Request.Path, bytes.NewReader(env.Request.Body))
	if err != nil {
		return errorReply(http.StatusBadRequest, "AGENT_CLI_REQUEST", "Invalid HTTP request")
	}
	request.RemoteAddr = "127.0.0.1:0"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Request-Id", "ao-cli/"+env.Request.Nonce)
	if owner.ReviewID == "" {
		request.Header.Set(caller.Header, owner.SessionID)
		if owner.AutomationRunID != "" {
			request = request.WithContext(caller.WithAutomationIdentity(request.Context(), owner.SessionID, owner.ProjectID, owner.Epoch, owner.AutomationRunID))
		} else {
			request = request.WithContext(caller.WithAgentIdentity(request.Context(), owner.SessionID, owner.ProjectID, owner.Epoch))
		}
	}
	if side := env.Request.Headers.Get("X-AO-Side-Conversation"); side != "" {
		request.Header.Set("X-AO-Side-Conversation", side)
	}
	// Listing through the agent bridge is scoped without changing the normal
	// CLI syntax. Explicit foreign project filters were rejected by authorize.
	if request.URL.Path == "/api/v1/sessions" && request.Method == http.MethodGet && owner.ProjectID != "" {
		query := request.URL.Query()
		query.Del("projectId")
		query.Set("project", owner.ProjectID)
		request.URL.RawQuery = query.Encode()
	}
	recorder := &boundedRecorder{headers: make(http.Header), status: http.StatusOK}
	handler.ServeHTTP(recorder, request)
	result = reply{Status: recorder.status, Headers: recorder.headers, Body: recorder.body.Bytes()}
	if result.Status == http.StatusOK && (request.URL.Path == "/api/v1/projects" || request.URL.Path == "/api/v1/sessions") {
		result.Body = filterListing(result.Body, owner.Principal, request.URL.Path == "/api/v1/projects")
	}
	if recorder.overflow {
		result = errorReply(http.StatusRequestEntityTooLarge, "AGENT_CLI_RESPONSE_SIZE", "CLI response exceeds the local transport limit")
	}
	// Keep the nonce claim but never journal pinned bytes for later replay.
	// A fresh read must recheck the running assignment, even after restart.
	agentPath := "/api/v1/sessions/" + owner.SessionID + "/workflow/agent"
	if request.URL.Path == agentPath || request.URL.Path == agentPath+"/artifact" {
		return result
	}
	encoded, _ := json.Marshal(result)
	if err := os.WriteFile(journal+".reply", encoded, 0o600); err != nil {
		return errorReply(http.StatusConflict, "AGENT_CLI_DELIVERY_UNKNOWN", "The request ran but its reply could not be saved; inspect its receipt before retrying")
	}
	return result
}

type boundedRecorder struct {
	headers  http.Header
	status   int
	body     bytes.Buffer
	overflow bool
	wrote    bool
}

func (r *boundedRecorder) Header() http.Header { return r.headers }
func (r *boundedRecorder) WriteHeader(status int) {
	if !r.wrote {
		r.status = status
		r.wrote = true
	}
}
func (r *boundedRecorder) Write(data []byte) (int, error) {
	r.wrote = true
	if r.body.Len()+len(data) > maxBody {
		r.overflow = true
		return 0, fmt.Errorf("agent CLI response too large")
	}
	return r.body.Write(data)
}

func filterListing(raw []byte, p Principal, projects bool) []byte {
	var body map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil {
		return nil
	}
	key := "sessions"
	if projects {
		key = "projects"
	}
	var rows []map[string]json.RawMessage
	if json.Unmarshal(body[key], &rows) != nil {
		return nil
	}
	filtered := make([]map[string]json.RawMessage, 0, len(rows))
	for _, row := range rows {
		var id, parent, project string
		_ = json.Unmarshal(row["id"], &id)
		_ = json.Unmarshal(row["taskParentId"], &parent)
		_ = json.Unmarshal(row["projectId"], &project)
		if projects && id == p.ProjectID || !projects && (p.ProjectID != "" && project == p.ProjectID || p.ProjectID == "" && (id == p.SessionID || parent == p.SessionID)) {
			filtered = append(filtered, row)
		}
	}
	body[key], _ = json.Marshal(filtered)
	if !projects && p.ProjectID == "" {
		// The unfiltered host archive summary contains other project names and
		// counts. A standalone agent can only inspect its own task family.
		delete(body, "archived")
	}
	encoded, _ := json.Marshal(body)
	return encoded
}

func (b *Broker) fileEvent(ctx context.Context, handler http.Handler, path string) {
	parent := filepath.Dir(path)
	id, name := filepath.Base(parent), filepath.Base(path)
	if parent != filepath.Join(b.root, "mailboxes", id) || !hexID(id) || len(name) != 36 || !hexID(name[:32]) {
		return
	}
	key := id + "-" + name[:32]
	if strings.HasSuffix(name, ".can") {
		b.mu.Lock()
		cancel := b.cancels[key]
		b.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return
	}
	if !strings.HasSuffix(name, ".req") {
		return
	}
	b.mu.Lock()
	if b.cancels[key] != nil {
		b.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	select {
	case b.slots <- struct{}{}:
	default:
		b.mu.Unlock()
		cancel()
		if root, err := os.OpenRoot(parent); err == nil {
			encoded, _ := json.Marshal(errorReply(http.StatusTooManyRequests, "AGENT_CLI_BUSY", "Too many concurrent CLI requests"))
			_ = writeFile(root, name[:32]+".res", encoded)
			_ = root.Close()
		}
		return
	}
	b.cancels[key] = cancel
	b.mu.Unlock()
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		defer func() { <-b.slots }()
		defer cancel()
		defer func() { b.mu.Lock(); delete(b.cancels, key); b.mu.Unlock() }()
		root, err := os.OpenRoot(parent)
		if err != nil {
			return
		}
		defer func() { _ = root.Close() }()
		data, err := readFile(root, name)
		var env envelope
		if err != nil || readJSON(data, &env) != nil || !hexID(env.Request.Identity) || env.Request.Nonce != name[:32] {
			return
		}
		// A stable mailbox survives provider/daemon replacements, while signing
		// credentials remain launch-scoped. No credential can use another role's
		// filesystem grant, even if it knows that role's public identity ID.
		identityData, err := os.ReadFile(filepath.Join(b.root, "identities", env.Request.Identity+".json"))
		var owner identity
		if err != nil || readJSON(identityData, &owner) != nil || scopeID(owner.Principal) != id {
			return
		}
		if _, err := root.Lstat(name[:32] + ".can"); err == nil {
			cancel()
		}
		result := b.call(ctx, handler, env)
		if _, err := root.Lstat(name[:32] + ".can"); err == nil {
			_ = root.Remove(name[:32] + ".can")
			return
		}
		encoded, _ := json.Marshal(result)
		_ = writeFile(root, name[:32]+".res", encoded)
	}()
}

func (b *Broker) cleanupJournal() {
	entries, err := os.ReadDir(filepath.Join(b.root, "journal"))
	if err != nil {
		return
	}
	before := time.Now().Add(-25 * time.Hour) // every signed request expires within 24h
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".claim")
		if len(name) != 65 || name[32] != '-' || !hexID(name[:32]) || !hexID(name[33:]) || name == entry.Name() {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && info.ModTime().Before(before) {
			_ = os.Remove(filepath.Join(b.root, "journal", name+".reply"))
			_ = os.Remove(filepath.Join(b.root, "journal", name+".claim"))
		}
	}
}
