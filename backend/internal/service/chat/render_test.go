package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/renderpage"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/sessionartifacts"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

type renderDetail struct {
	Event  string `json:"event"`
	Render struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Height int    `json:"height"`
		Path   string `json:"path"`
	} `json:"render"`
}

func renderRows(s store.ConversationSnapshot) []domain.ConversationActivity {
	var rows []domain.ConversationActivity
	for _, a := range s.Activities {
		var d renderDetail
		if a.Kind == domain.ActivityKindSystem && json.Unmarshal(a.Detail, &d) == nil && d.Event == "render" {
			rows = append(rows, a)
		}
	}
	return rows
}

func TestPublishRenderLandsOnTheRunningTurn(t *testing.T) {
	h, _ := steerHarness(t)
	ctx := context.Background()

	result, err := h.svc.PublishRender(ctx, testSession, chatsvc.RenderInput{
		HTML: "<!doctype html><p>chart</p>", Title: "  Turns by day  ", Height: 5000,
	})
	if err != nil {
		t.Fatalf("PublishRender: %v", err)
	}
	wantPath := "/api/v1/sessions/" + string(testSession) + "/renders/" + result.RenderID
	if result.Path != wantPath {
		t.Errorf("path = %q, want %q", result.Path, wantPath)
	}

	file, _, err := h.renders.OpenRender(ctx, testSession, result.RenderID)
	if err != nil {
		t.Fatalf("stored page: %v", err)
	}
	page, _ := io.ReadAll(file)
	_ = file.Close()
	// The render route adds the bootstrap when it serves the page.
	if string(page) != "<!doctype html><p>chart</p>" {
		t.Errorf("stored page = %.200q, want the agent's raw page", page)
	}

	snapshot := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return len(renderRows(s)) == 1 })
	row := renderRows(snapshot)[0]
	var d renderDetail
	_ = json.Unmarshal(row.Detail, &d)
	if d.Render.ID != result.RenderID || d.Render.Title != "Turns by day" || d.Render.Height != 2000 || d.Render.Path != wantPath {
		t.Errorf("detail = %+v", d)
	}
	if row.Summary != "Turns by day" || row.Status != domain.ActivityStatusCompleted {
		t.Errorf("row summary=%q status=%q", row.Summary, row.Status)
	}
	var running string
	for _, turn := range snapshot.Turns {
		if turn.ProviderTurnID == "provider-turn-1" {
			running = turn.ID
		}
	}
	if running == "" || row.TurnID != running {
		t.Errorf("render on turn %q, want the running turn %q", row.TurnID, running)
	}
}

// An API client may omit the height; the frame opens at the CLI's 400, not the 80 floor.
func TestPublishRenderWithoutAHeightOpensAt400(t *testing.T) {
	h, _ := steerHarness(t)
	if _, err := h.svc.PublishRender(context.Background(), testSession, chatsvc.RenderInput{HTML: "<p>chart</p>", Title: "Chart"}); err != nil {
		t.Fatalf("PublishRender: %v", err)
	}
	snapshot := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return len(renderRows(s)) == 1 })
	var d renderDetail
	_ = json.Unmarshal(renderRows(snapshot)[0].Detail, &d)
	if d.Render.Height != 400 {
		t.Fatalf("height = %d, want 400", d.Render.Height)
	}
}

func TestPublishRenderWithoutARunningTurnLeavesNoFile(t *testing.T) {
	h := newHarnessForHarness(t, domain.HarnessCodex)
	_, err := h.svc.PublishRender(context.Background(), testSession, chatsvc.RenderInput{
		HTML: "<p>x</p>", Title: "x", Height: 200,
	})
	if !errors.Is(err, chatsvc.ErrNoActiveTurn) {
		t.Fatalf("err = %v, want ErrNoActiveTurn", err)
	}
	entries, _ := os.ReadDir(filepath.Join(h.rendersDir, "attachments", string(testSession)))
	if len(entries) != 0 {
		t.Fatalf("orphan render files: %v", entries)
	}
}

func TestPublishRenderRejectsBadPagesBeforeStoring(t *testing.T) {
	h, _ := steerHarness(t)
	for name, in := range map[string]chatsvc.RenderInput{
		"empty html":  {HTML: "  ", Title: "x"},
		"no title":    {HTML: "<p>x</p>", Title: "   "},
		"over 25 MiB": {HTML: strings.Repeat("a", 25<<20+1), Title: "x"},
	} {
		if _, err := h.svc.PublishRender(context.Background(), testSession, in); !errors.Is(err, chatsvc.ErrRenderInvalid) {
			t.Errorf("%s: err = %v, want ErrRenderInvalid", name, err)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(h.rendersDir, "attachments", string(testSession)))
	if len(entries) != 0 {
		t.Fatalf("invalid pages were stored: %v", entries)
	}
}

// The CLI inlines local images, so a page runs far past the HTML file an agent writes.
func TestRenderAcceptsAPageOf25MiB(t *testing.T) {
	h, _ := steerHarness(t)
	ctx := context.Background()
	h.svc.SetRenderCheck(func(context.Context, domain.SessionID, map[string]any) (any, error) {
		return map[string]any{"data": "iVBORw0KGgo=", "width": 720.0, "height": 200.0, "contentHeight": 200.0}, nil
	})
	page := "<p>" + strings.Repeat("A", 25<<20-len("<p>"))

	if _, err := h.svc.PublishRender(ctx, testSession, chatsvc.RenderInput{HTML: page, Title: "x"}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if _, err := h.svc.CheckRender(ctx, testSession, chatsvc.RenderCheckInput{HTML: page, BaseURL: "http://127.0.0.1:3001"}); err != nil {
		t.Fatalf("check: %v", err)
	}
	if _, err := h.svc.CheckRender(ctx, testSession, chatsvc.RenderCheckInput{HTML: page + "A"}); !errors.Is(err, chatsvc.ErrRenderInvalid) {
		t.Fatalf("check over 25 MiB: err = %v, want ErrRenderInvalid", err)
	}
}

func TestCheckRenderLoadsTheStoredPageAndDeletesIt(t *testing.T) {
	h := newHarnessForHarness(t, domain.HarnessCodex)
	var gotArgs map[string]any
	var pageDuringCheck []byte
	h.svc.SetRenderCheck(func(ctx context.Context, id domain.SessionID, args map[string]any) (any, error) {
		gotArgs = args
		renderID := strings.TrimPrefix(args["url"].(string), "http://127.0.0.1:3001/api/v1/sessions/"+string(id)+"/renders/")
		file, _, err := h.renders.OpenRender(ctx, id, renderID)
		if err != nil {
			t.Fatalf("page not stored during the check: %v", err)
		}
		pageDuringCheck, _ = io.ReadAll(file)
		_ = file.Close()
		return map[string]any{
			"data": "iVBORw0KGgo=", "width": 720.0, "height": 412.0, "contentHeight": 412.0,
			"consoleMessages": []any{map[string]any{"level": "error", "text": "Uncaught ReferenceError: d3 is not defined"}},
		}, nil
	})

	result, err := h.svc.CheckRender(context.Background(), testSession, chatsvc.RenderCheckInput{
		HTML: "<p>chart</p>", BaseURL: "http://127.0.0.1:3001",
	})
	if err != nil {
		t.Fatalf("CheckRender: %v", err)
	}
	if !strings.HasPrefix(gotArgs["url"].(string), "http://127.0.0.1:3001/api/v1/sessions/"+string(testSession)+"/renders/check-") || gotArgs["width"] != 720 ||
		gotArgs["network"] != chatsvc.RenderNetworkPublic || result.Network != chatsvc.RenderNetworkPublic {
		t.Fatalf("args = %v, network = %q", gotArgs, result.Network)
	}
	// The desktop app loads it through the render route, which adds the bootstrap.
	if string(pageDuringCheck) != "<p>chart</p>" {
		t.Fatalf("page during the check = %.200q, want the agent's raw page", pageDuringCheck)
	}
	if result.ContentHeight != 412 || result.PNG != "iVBORw0KGgo=" || len(result.ConsoleMessages) != 1 || result.ConsoleMessages[0].Level != "error" {
		t.Fatalf("result = %+v", result)
	}
	entries, _ := os.ReadDir(filepath.Join(h.rendersDir, "attachments", string(testSession)))
	if len(entries) != 0 {
		t.Fatalf("check left files behind: %v", entries)
	}
}

// The html tools are not a way around the agent's sandbox: an agent with no
// network gets published pages and checks with no network either.
func TestRenderedPagesUseNoMoreNetworkThanTheAgentHas(t *testing.T) {
	h, provider := steerHarness(t)
	provider.noNetwork = true
	var checkArgs map[string]any
	h.svc.SetRenderCheck(func(_ context.Context, _ domain.SessionID, args map[string]any) (any, error) {
		checkArgs = args
		return map[string]any{"data": "iVBORw0KGgo=", "width": 720.0, "height": 120.0, "contentHeight": 120.0}, nil
	})
	result, err := h.svc.CheckRender(context.Background(), testSession, chatsvc.RenderCheckInput{HTML: "<p>x</p>", BaseURL: "http://127.0.0.1:3001"})
	if err != nil || checkArgs["network"] != chatsvc.RenderNetworkNone || result.Network != chatsvc.RenderNetworkNone {
		t.Fatalf("check: err=%v args=%v network=%q, want none", err, checkArgs, result.Network)
	}

	published, err := h.svc.PublishRender(context.Background(), testSession, chatsvc.RenderInput{HTML: "<p>x</p>", Title: "Offline page"})
	if err != nil || !chatsvc.RenderOffline(published.RenderID) {
		t.Fatalf("publish: result=%+v err=%v, want offline page", published, err)
	}
}

// The page runs under the sandbox of the turn in flight; a mode the user picks
// for the next turn does not apply to this one.
func TestRenderNetworkFollowsTheTurnInFlightNotTheNextOne(t *testing.T) {
	h, provider := steerHarness(t)
	provider.networkMode = domain.PermissionModeBypassPermissions
	if _, err := h.svc.SetTurnSettings(context.Background(), testSession, domain.ConversationSettings{
		ApprovalMode: domain.PermissionModeBypassPermissions,
	}); err != nil {
		t.Fatalf("SetTurnSettings: %v", err)
	}
	var checkArgs map[string]any
	h.svc.SetRenderCheck(func(_ context.Context, _ domain.SessionID, args map[string]any) (any, error) {
		checkArgs = args
		return map[string]any{"data": "iVBORw0KGgo=", "width": 720.0, "height": 120.0, "contentHeight": 120.0}, nil
	})
	result, err := h.svc.CheckRender(context.Background(), testSession, chatsvc.RenderCheckInput{HTML: "<p>x</p>", BaseURL: "http://127.0.0.1:3001"})
	if err != nil || checkArgs["network"] != chatsvc.RenderNetworkNone || result.Network != chatsvc.RenderNetworkNone {
		t.Fatalf("check: err=%v args=%v network=%q, want none: the turn in flight was sent without full access", err, checkArgs, result.Network)
	}
}

func TestCheckRenderWithoutTheDesktopAppSaysSo(t *testing.T) {
	h := newHarnessForHarness(t, domain.HarnessCodex)
	h.svc.SetRenderCheck(func(context.Context, domain.SessionID, map[string]any) (any, error) {
		return nil, chatsvc.ErrRenderCheckUnavailable
	})
	_, err := h.svc.CheckRender(context.Background(), testSession, chatsvc.RenderCheckInput{HTML: "<p>x</p>", BaseURL: "http://127.0.0.1:3001"})
	if !errors.Is(err, chatsvc.ErrRenderCheckUnavailable) {
		t.Fatalf("err = %v, want ErrRenderCheckUnavailable", err)
	}
	if _, err := h.svc.CheckRender(context.Background(), testSession, chatsvc.RenderCheckInput{HTML: "<p>x</p>", Width: 100}); !errors.Is(err, chatsvc.ErrRenderInvalid) {
		t.Fatalf("width 100: err = %v, want ErrRenderInvalid", err)
	}
}

func TestSaveRenderAsArtifactWritesTheServedPage(t *testing.T) {
	h := newHarnessForHarness(t, domain.HarnessCodex)
	ctx := context.Background()
	// A failed output-type update is only logged; the file is saved.
	h.reconcileErr = errors.New("store unavailable")
	if err := h.renders.PutRender(ctx, testSession, "r1", []byte("<!doctype html><p>chart</p>")); err != nil {
		t.Fatal(err)
	}

	got, err := h.svc.SaveRenderAsArtifact(ctx, testSession, "r1", "Turns: by day")
	if err != nil {
		t.Fatalf("SaveRenderAsArtifact: %v", err)
	}
	dir := sessionartifacts.Dir(h.rendersDir, testSession)
	if got != (chatsvc.RenderArtifact{Path: "Turns by day.html", Name: "Turns by day.html", Dir: dir}) {
		t.Fatalf("artifact = %+v", got)
	}
	file := filepath.Join(dir, got.Path)
	saved, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	// The bootstrap is included, so the file renders on its own.
	if want := renderpage.Document([]byte("<!doctype html><p>chart</p>")); string(saved) != string(want) {
		t.Fatalf("saved = %.200q, want the served document", saved)
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
	if !reflect.DeepEqual(h.reconciled, []domain.SessionID{testSession}) {
		t.Fatalf("reconciled = %v, want the session once", h.reconciled)
	}

	// The same page again is the same file, and nothing is written.
	again, err := h.svc.SaveRenderAsArtifact(ctx, testSession, "r1", "Turns: by day")
	if err != nil || again != got || len(h.reconciled) != 1 {
		t.Fatalf("second save = %+v, %v; reconciled %v", again, err, h.reconciled)
	}

	// A different page under the same title gets the next free name.
	if err := h.renders.PutRender(ctx, testSession, "r2", []byte("<p>other</p>")); err != nil {
		t.Fatal(err)
	}
	other, err := h.svc.SaveRenderAsArtifact(ctx, testSession, "r2", "Turns: by day")
	if err != nil || other.Path != "Turns by day (2).html" {
		t.Fatalf("different page = %+v, %v", other, err)
	}
	// Every candidate name is checked for the same bytes, not only the first.
	if again, err := h.svc.SaveRenderAsArtifact(ctx, testSession, "r2", "Turns: by day"); err != nil || again != other || len(h.reconciled) != 2 {
		t.Fatalf("re-saving the second page = %+v, %v; reconciled %v", again, err, h.reconciled)
	}
	entries, _ := os.ReadDir(filepath.Dir(file))
	if len(entries) != 2 {
		t.Fatalf("artifact dir = %v, want two files", entries)
	}
}

func TestSaveRenderAsArtifactKeepsNamesWritable(t *testing.T) {
	h := newHarnessForHarness(t, domain.HarnessCodex)
	ctx := context.Background()
	if err := h.renders.PutRender(ctx, testSession, "r1", []byte("<p>x</p>")); err != nil {
		t.Fatal(err)
	}
	// 120 CJK runes are 360 bytes, past the 255-byte NAME_MAX; the stem is cut
	// to 200 bytes on a rune boundary.
	long := strings.Repeat("図", 120)
	for title, want := range map[string]string{
		long:      strings.Repeat("図", 66) + ".html",
		"con":     "_con.html",
		"LPT9":    "_LPT9.html",
		"com10":   "com10.html",
		"console": "console.html",
		"aux.v2":  "_aux.v2.html",
		"auxv2":   "auxv2.html",
	} {
		got, err := h.svc.SaveRenderAsArtifact(ctx, testSession, "r1", title)
		if err != nil || got.Path != want {
			t.Errorf("%q: artifact = %+v, %v; want %q", title, got, err, want)
		}
	}
}

func TestSaveRenderAsArtifactRefusesAMissingRender(t *testing.T) {
	h := newHarnessForHarness(t, domain.HarnessCodex)
	for _, renderID := range []string{"gone", "../attachment-a.png", ""} {
		if _, err := h.svc.SaveRenderAsArtifact(context.Background(), testSession, renderID, "x"); !errors.Is(err, chatsvc.ErrRenderNotFound) {
			t.Errorf("%q: err = %v, want ErrRenderNotFound", renderID, err)
		}
	}
	if _, err := h.svc.SaveRenderAsArtifact(context.Background(), testSession, "gone", " "); !errors.Is(err, chatsvc.ErrRenderInvalid) {
		t.Errorf("blank title: err = %v, want ErrRenderInvalid", err)
	}
}

func TestPublishRenderWithArtifactKeepsThePage(t *testing.T) {
	h, _ := steerHarness(t)
	result, err := h.svc.PublishRender(context.Background(), testSession, chatsvc.RenderInput{
		HTML: "<p>chart</p>", Title: "Chart", Artifact: true,
	})
	if err != nil {
		t.Fatalf("PublishRender: %v", err)
	}
	// An absolute path, so the agent can pass it to ao report --artifact.
	want := filepath.Join(sessionartifacts.Dir(h.rendersDir, testSession), "Chart.html")
	if result.ArtifactPath != want || result.ArtifactError != "" {
		t.Fatalf("result = %+v, want artifact %s", result, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatal(err)
	}
}

func TestPublishRenderStaysPublishedWhenTheArtifactSaveFails(t *testing.T) {
	h, _ := steerHarness(t)
	ctx := context.Background()
	// The stored artifact dir wins over the default one, and here it is a file.
	blocked := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.UpdateSessionArtifactOutput(ctx, testSession, blocked, domain.SessionOutputNone); err != nil {
		t.Fatal(err)
	}

	result, err := h.svc.PublishRender(ctx, testSession, chatsvc.RenderInput{HTML: "<p>chart</p>", Title: "Chart", Artifact: true})
	if err != nil {
		t.Fatalf("PublishRender: %v", err)
	}
	if result.RenderID == "" || result.ArtifactPath != "" || !strings.Contains(result.ArtifactError, "not-a-dir") {
		t.Fatalf("result = %+v", result)
	}
	h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return len(renderRows(s)) == 1 })
}
