package chat

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/renderpage"
	"github.com/aoagents/agent-orchestrator/backend/internal/sessionartifacts"
)

const (
	// The CLI inlines an agent's local images, so a page is far larger than
	// the 5 MiB HTML source file the agent writes.
	maxRenderHTMLBytes  = renderpage.MaxExpandedBytes
	maxRenderTitleRunes = 200
	minRenderHeight     = 80
	maxRenderHeight     = 2000
	// defaultRenderHeight is the frame height for a page published without
	// one, as ao render and html_render default to.
	defaultRenderHeight = 400
)

// ErrRenderInvalid reports a page the agent must fix before publishing. The
// wrapped message says what to change.
var ErrRenderInvalid = errors.New("invalid render")

// ErrRenderNotFound reports a render id that names no stored page.
var ErrRenderNotFound = errors.New("render not found")

// RenderFiles stores render pages; *attachmentstore.Store satisfies it.
type RenderFiles interface {
	PutRender(ctx context.Context, id domain.SessionID, renderID string, data []byte) error
	OpenRender(ctx context.Context, id domain.SessionID, renderID string) (*os.File, fs.FileInfo, error)
	RemoveRender(ctx context.Context, id domain.SessionID, renderID string) error
}

// RenderInput is a self-contained HTML page an agent shows in its thread.
// Artifact also keeps the page as a session artifact.
type RenderInput struct {
	RequestID string
	HTML      string
	Title     string
	Height    int
	Artifact  bool
}

// RenderResult names the stored page and the timeline row that shows it. With
// RenderInput.Artifact, ArtifactPath is the kept page's absolute path, or
// ArtifactError says why it was not kept.
type RenderResult struct {
	RequestID          string
	RetentionAttempted bool
	RenderID           string
	ActivityID         string
	Path               string
	ArtifactPath       string
	ArtifactError      string
	Artifact           domain.ArtifactReference
}

// Render publication and retention are permitted only to the signed
// invocation on its running turn. The ordinary Chat input fence stays closed.
func (s *Service) requireRenderSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, error) {
	rec, err := s.readSessionForChat(ctx, id)
	if err != nil {
		return domain.SessionRecord{}, err
	}
	if !rec.AutomationInvocation {
		return requireChatAccess(rec)
	}
	if rec.AutomationRunID == nil || rec.Mode != domain.SessionModeChat ||
		!caller.AutomationScopeMatches(ctx, string(id), string(rec.ProjectID), rec.CreatedAt.UTC().Format(time.RFC3339Nano), string(*rec.AutomationRunID)) {
		return domain.SessionRecord{}, domain.ErrTaskAgentReadOnly
	}
	c, err := s.Controller(id)
	if err != nil {
		return domain.SessionRecord{}, err
	}
	run, err := c.scheduledRun(ctx, rec)
	if err != nil {
		return domain.SessionRecord{}, err
	}
	turn, err := s.store.TurnByID(ctx, run.ChatTurnID)
	if err != nil {
		return domain.SessionRecord{}, err
	}
	if turn.HandledBySessionID != id || turn.HandledByReviewID != "" || turn.State != domain.TurnStateRunning ||
		turn.RolledBackAt != nil || turn.ProviderTurnID == "" || turn.ConversationID != c.conversation.ID {
		return domain.SessionRecord{}, ErrNoActiveTurn
	}
	return rec, nil
}

// PublishRender stores an agent's HTML page and shows it in the turn the agent
// is running, above its final reply.
func (s *Service) PublishRender(ctx context.Context, id domain.SessionID, in RenderInput) (RenderResult, error) {
	title := strings.TrimSpace(in.Title)
	if runes := []rune(title); len(runes) > maxRenderTitleRunes {
		title = string(runes[:maxRenderTitleRunes])
	}
	switch {
	case strings.TrimSpace(in.HTML) == "":
		return RenderResult{}, fmt.Errorf("%w: the page is empty", ErrRenderInvalid)
	case len(in.HTML) > maxRenderHTMLBytes:
		return RenderResult{}, fmt.Errorf("%w: the page is %d bytes; the limit is %d", ErrRenderInvalid, len(in.HTML), maxRenderHTMLBytes)
	case title == "":
		return RenderResult{}, fmt.Errorf("%w: a title is required", ErrRenderInvalid)
	case s.renders == nil:
		return RenderResult{}, errors.New("render storage is not configured")
	}

	if len(in.RequestID) > 128 {
		return RenderResult{}, fmt.Errorf("%w: request ID exceeds 128 bytes", ErrRenderInvalid)
	}
	if in.RequestID == "" {
		in.RequestID = uuid.NewString()
	}
	st, ok := s.store.(renderOperationStore)
	if !ok {
		return RenderResult{}, errors.New("render operation storage unavailable")
	}
	if _, err := s.requireRenderSession(ctx, id); err != nil {
		return RenderResult{}, err
	}
	key := "publish:" + in.RequestID
	payload, _ := json.Marshal(in)
	hash := fmt.Sprintf(`"%x"`, sha256.Sum256(payload))
	saved, err := st.ReserveArtifactOperation(ctx, id, key, hash)
	if err != nil {
		return RenderResult{}, err
	}
	var result RenderResult
	if saved != "" {
		if err := json.Unmarshal([]byte(saved), &result); err != nil {
			return result, err
		}
		if !in.Artifact || result.RetentionAttempted {
			return result, nil
		}
	} else {
		controller, err := s.Controller(id)
		if err != nil {
			return result, err
		}
		renderID := renderIDFor(controller.renderNetwork(), fmt.Sprintf("%x", sha256.Sum256([]byte(string(id)+"\x00"+key))))
		if err := s.renders.PutRender(ctx, id, renderID, []byte(in.HTML)); err != nil {
			return result, fmt.Errorf("store render: %w", err)
		}
		route := "/api/v1/sessions/" + url.PathEscape(string(id)) + "/renders/" + url.PathEscape(renderID)
		result = RenderResult{RequestID: in.RequestID, RenderID: renderID, ActivityID: "render-" + renderID, Path: route}
		height := min(max(cmp.Or(in.Height, defaultRenderHeight), minRenderHeight), maxRenderHeight)
		detail, _ := json.Marshal(map[string]any{"event": "render", "render": map[string]any{"id": renderID, "title": title, "height": height, "path": route}})
		raw, _ := json.Marshal(result)
		err = st.CommitRenderOperation(ctx, id, key, string(raw), domain.ConversationActivity{ID: result.ActivityID, Summary: title, Detail: detail, ProviderItemID: "render:" + renderID}, s.now())
		if err != nil {
			// Keep deterministic bytes on an uncertain commit: an exact retry uses
			// this same render, never a second file or presentation.
			var api *apierr.Error
			if errors.As(err, &api) && api.Code == "RENDER_NO_ACTIVE_TURN" {
				_ = s.renders.RemoveRender(context.WithoutCancel(ctx), id, renderID)
				return RenderResult{}, ErrNoActiveTurn
			}
			return RenderResult{}, err
		}
	}
	if in.Artifact {
		artifact, saveErr := s.SaveRenderAsArtifact(ctx, id, result.RenderID, title)
		result.RetentionAttempted = true
		if saveErr != nil {
			result.ArtifactError = saveErr.Error()
		} else {
			result.ArtifactPath = filepath.Join(artifact.Dir, artifact.Path)
			result.Artifact = artifact.Reference
			result.ArtifactError = artifact.RegistrationError
		}
		raw, _ := json.Marshal(result)
		if err := st.CommitRenderOperation(ctx, id, key, string(raw), domain.ConversationActivity{}, s.now()); err != nil {
			return result, apierr.New(apierr.KindInternal, "RENDER_PARTIAL_FAILURE", "Inline render succeeded; retention outcome could not be persisted. Retry the same request ID.", map[string]any{"result": result})
		}
		// An overlapping exact retry may have completed retention first. Return
		// that committed outcome rather than the losing caller's local result.
		saved, err := st.ArtifactOperationResult(ctx, id, key)
		if err != nil {
			return result, apierr.New(apierr.KindInternal, "RENDER_PARTIAL_FAILURE", "Inline render succeeded; retention outcome could not be read. Retry the same request ID.", map[string]any{"result": result})
		}
		if err := json.Unmarshal([]byte(saved), &result); err != nil {
			return result, err
		}
	}

	return result, nil
}

// RenderArtifact is a render kept as a session artifact. Path is relative to
// Dir, the session's artifact directory.
type RenderArtifact struct {
	Path              string
	Name              string
	Dir               string
	Saved             bool
	Registered        bool
	RegistrationError string
	Reference         domain.ArtifactReference
}

const (
	// maxRenderArtifactNames bounds the "Name (n).html" names a save tries.
	maxRenderArtifactNames = 100
	// maxRenderArtifactStemBytes keeps "Name (100).html" under the 255-byte
	// NAME_MAX of common file systems; 120 CJK runes alone are 360 bytes.
	maxRenderArtifactStemBytes = 200
)

// windowsDeviceName matches the names Windows reserves for devices. Windows
// ends the device name at the first dot, so "con.v2" is CON too.
var windowsDeviceName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)`)

// renderArtifactStem is the render's file name without ".html", cut to fit
// NAME_MAX on a rune boundary and never a Windows device name.
func renderArtifactStem(title string) string {
	stem := strings.TrimSuffix(renderpage.FileName(title), ".html")
	if len(stem) > maxRenderArtifactStemBytes {
		cut := maxRenderArtifactStemBytes
		for !utf8.RuneStart(stem[cut]) {
			cut--
		}
		stem = strings.TrimSpace(stem[:cut])
	}
	if windowsDeviceName.MatchString(stem) {
		stem = "_" + stem
	}
	return stem
}

// SaveRenderAsArtifact keeps a published render as a session artifact, a
// deliverable the user keeps. The file is the page as the render route serves
// it, bootstrap included, so it renders on its own. A file of that name with
// the same bytes is returned as it is; otherwise the next free "Name (n).html"
// is written, and the session's output type is updated at once.
func (s *Service) SaveRenderAsArtifact(ctx context.Context, id domain.SessionID, renderID, title string) (RenderArtifact, error) {
	s.renderSaveMu.Lock()
	defer s.renderSaveMu.Unlock()
	title = strings.TrimSpace(title)
	if n := len([]rune(title)); n == 0 || n > maxRenderTitleRunes {
		return RenderArtifact{}, fmt.Errorf("%w: the title must be 1-%d characters", ErrRenderInvalid, maxRenderTitleRunes)
	}
	if s.renders == nil {
		return RenderArtifact{}, errors.New("render storage is not configured")
	}
	record, err := s.requireRenderSession(ctx, id)
	if err != nil {
		return RenderArtifact{}, err
	}
	key := fmt.Sprintf("retain-%x", sha256.Sum256([]byte(renderID+"\x00"+title)))
	if st, ok := s.store.(renderOperationStore); ok {
		saved, err := st.ArtifactOperationResult(ctx, id, key)
		if err != nil {
			return RenderArtifact{}, err
		}
		if saved != "" {
			var result domain.ArtifactPresentResult
			if err := json.Unmarshal([]byte(saved), &result); err != nil {
				return RenderArtifact{}, err
			}
			if len(result.Artifacts) == 1 {
				ref := result.Artifacts[0]
				return s.linkRetainedRender(ctx, id, renderID, RenderArtifact{Path: ref.Path, Name: filepath.Base(ref.Path), Dir: cmp.Or(record.Metadata.ArtifactDir, sessionartifacts.Dir(s.dataDir, id)), Saved: true, Registered: ref.Registered, Reference: ref})
			}
		}
	}
	file, _, err := s.renders.OpenRender(ctx, id, renderID)
	if errors.Is(err, fs.ErrNotExist) {
		return RenderArtifact{}, ErrRenderNotFound
	}
	if err != nil {
		return RenderArtifact{}, fmt.Errorf("open render: %w", err)
	}
	stored, err := io.ReadAll(io.LimitReader(file, maxRenderHTMLBytes))
	_ = file.Close()
	if err != nil {
		return RenderArtifact{}, fmt.Errorf("read render: %w", err)
	}
	dir := record.Metadata.ArtifactDir
	if dir == "" {
		dir = sessionartifacts.Dir(s.dataDir, id)
	}
	if dir == "" {
		return RenderArtifact{}, errors.New("the session has no artifact directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return RenderArtifact{}, fmt.Errorf("create artifact directory: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return RenderArtifact{}, fmt.Errorf("open artifact directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	doc := renderpage.Document(stored)
	stem := renderArtifactStem(title)
	for n := 1; n <= maxRenderArtifactNames; n++ {
		name := stem + ".html"
		if n > 1 {
			name = fmt.Sprintf("%s (%d).html", stem, n)
		}
		artifact := RenderArtifact{Path: name, Name: name, Dir: dir}
		if sameRenderArtifact(root, name, doc) {
			return s.registerRenderArtifact(ctx, id, renderID, title, artifact)
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return RenderArtifact{}, fmt.Errorf("save render artifact: %w", err)
		}
		_, err = f.Write(doc)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = root.Remove(name)
			return RenderArtifact{}, fmt.Errorf("save render artifact: %w", err)
		}
		if s.reconcileOutput != nil {
			if err := s.reconcileOutput(ctx, id); err != nil {
				s.log.Warn("render artifact saved; output type not updated", "session", id, "file", name, "error", err)
			}
		}
		return s.registerRenderArtifact(ctx, id, renderID, title, artifact)
	}
	return RenderArtifact{}, fmt.Errorf("save render artifact: %s and the next %d names are taken", stem+".html", maxRenderArtifactNames-1)
}

// sameRenderArtifact reports whether name in root is a regular file holding
// doc. It opens without blocking and checks the open file, so a FIFO or device
// swapped in cannot hang or flood the read.
func sameRenderArtifact(root *os.Root, name string, doc []byte) bool {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(doc)) {
		return false
	}
	existing, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	return err == nil && bytes.Equal(existing, doc)
}

// The network a published page may use. It is never
// more than the agent's own sandbox allows, so the html tools are not a way
// around it.
const (
	RenderNetworkPublic = "public"
	RenderNetworkNone   = "none"
)

// offlineRenderPrefix starts the id of a page made by an agent whose sandbox
// has no network. The id never changes, so the page keeps no network for as
// long as it is shown: publishing a page is not a way around the sandbox.
const offlineRenderPrefix = "offline-"

// renderIDFor names a new page made under network.
func renderIDFor(network, id string) string {
	if network == RenderNetworkNone {
		return offlineRenderPrefix + id
	}
	return id
}

// RenderOffline reports whether the page renderID must be served with no network.
func RenderOffline(renderID string) bool {
	return strings.HasPrefix(renderID, offlineRenderPrefix)
}

// renderNetwork is the network this agent's pages may use: the network of the
// sandbox its turn in flight runs under. The mode picked for the next turn
// does not apply until that turn is sent.
func (c *Controller) renderNetwork() string {
	sandbox, ok := c.conv.(ports.ChatSandboxNetwork)
	if !ok {
		return RenderNetworkPublic
	}
	c.mu.Lock()
	mode, dispatched := c.dispatchedApproval, c.hasDispatchedApproval
	c.mu.Unlock()
	if !dispatched {
		mode = c.Settings().ApprovalMode
	}
	if !sandbox.SandboxAllowsNetwork(mode) {
		return RenderNetworkNone
	}
	return RenderNetworkPublic
}

//nolint:nilerr // Retention failures are structured partial results; the inline render already succeeded.
func (s *Service) registerRenderArtifact(ctx context.Context, id domain.SessionID, renderID, title string, a RenderArtifact) (RenderArtifact, error) {
	a.Saved = true
	if s.registerArtifact == nil {
		a.RegistrationError = "registration_unavailable"
		return a, nil
	}
	key := fmt.Sprintf("retain-%x", sha256.Sum256([]byte(renderID+"\x00"+title)))
	result, err := s.registerArtifact(ctx, id, domain.ArtifactPresentInput{Paths: []string{a.Path}, RequestID: key})
	if err != nil {
		if len(result.Artifacts) == 1 {
			a.Reference = result.Artifacts[0]
			a.Registered = a.Reference.Registered
		}
		a.RegistrationError = "registration_failed"
		return a, nil
	}
	if len(result.Artifacts) != 1 {
		a.RegistrationError = "registration_failed"
		return a, nil
	}
	a.Reference = result.Artifacts[0]
	a.Registered = a.Reference.Registered
	return s.linkRetainedRender(ctx, id, renderID, a)
}

type renderOperationStore interface {
	ReserveArtifactOperation(context.Context, domain.SessionID, string, string) (string, error)
	ArtifactOperationResult(context.Context, domain.SessionID, string) (string, error)
	CommitRenderOperation(context.Context, domain.SessionID, string, string, domain.ConversationActivity, time.Time) error
	LinkRenderArtifact(context.Context, domain.SessionID, string, domain.ArtifactReference) error
}

func (s *Service) linkRetainedRender(ctx context.Context, id domain.SessionID, renderID string, a RenderArtifact) (RenderArtifact, error) {
	if st, ok := s.store.(renderOperationStore); ok && a.Registered {
		if err := st.LinkRenderArtifact(ctx, id, renderID, a.Reference); err != nil {
			a.RegistrationError = "presentation_reference_failed"
		}
	}
	return a, nil
}
