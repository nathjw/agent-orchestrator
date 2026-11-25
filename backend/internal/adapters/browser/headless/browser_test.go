package headless

import (
	"context"
	"encoding/base64"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestBrowserNavigationAndControlBoundary(t *testing.T) {
	for _, address := range []string{"file:///etc/passwd", "javascript:alert(1)", "data:text/html,hello", "chrome://settings", "devtools://devtools", "http://user:password@localhost", "//example.com", "https:///bad"} {
		if err := ValidateURL(address); err == nil {
			t.Fatal("accepted privileged or malformed URL", address)
		}
	}
	for _, address := range []string{"https://example.com/a", "http://127.0.0.1:3000/", "http://ao-preview-task.localhost:3001/"} {
		if err := ValidateURL(address); err != nil {
			t.Fatal(address, err)
		}
	}
	b := &browser{}
	for _, command := range []ports.RemoteBrowserCommand{{Type: "Runtime.evaluate", Text: "process.exit()"}, {Type: "navigate", URL: "file:///etc/passwd"}, {Type: "text", Text: strings.Repeat("x", 65537)}, {Type: "mousePressed", X: -1}, {Type: "keyDown", Modifiers: 16}} {
		if err := b.Command(t.Context(), command); err == nil {
			t.Fatal("accepted unsafe command", command.Type)
		}
	}
}

// Explicit native integration, run on ASB after installing the pinned browser.
// It never calls an external website or provider. Ordinary CI skips it.
func TestHeadlessBrowserIntegration(t *testing.T) {
	binary := os.Getenv("AO_REMOTE_BROWSER_TEST_BINARY")
	if binary == "" {
		t.Skip("set AO_REMOTE_BROWSER_TEST_BINARY for the native ASB integration")
	}
	typed := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/typed" {
			typed <- r.URL.Query().Get("value")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body style="margin:0;background:rgb(240,220,200)"><input style="position:absolute;left:20px;top:20px;width:300px;height:40px" oninput="fetch('/typed?value='+encodeURIComponent(this.value))"></body></html>`))
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	// Real ASB profiles exceed the Unix socket path limit. Chrome must still
	// start with its sandbox and retain its temporary files under AO state.
	profile := filepath.Join(t.TempDir(), strings.Repeat("nested-profile-", 10))
	view, err := (Driver{Binary: binary}).Open(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := view.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := view.Command(ctx, ports.RemoteBrowserCommand{Type: "navigate", URL: server.URL}); err != nil {
		t.Fatal(err)
	}
	painted := false
	frames := 0
	var lastColor [3]uint32
	for !painted {
		select {
		case <-ctx.Done():
			t.Fatal("page never streamed its rendered pixels", ctx.Err(), "frames", frames, "lastRGB", lastColor)
		case event, ok := <-view.Events():
			if !ok {
				t.Fatal("browser exited")
			}
			if event.Type != "frame" {
				continue
			}
			data, err := base64.StdEncoding.DecodeString(event.Data)
			if err != nil {
				t.Fatal(err)
			}
			frame, err := jpeg.Decode(strings.NewReader(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			r, g, b, _ := frame.At(5, 5).RGBA()
			frames++
			lastColor = [3]uint32{r >> 8, g >> 8, b >> 8}
			painted = r>>8 > 235 && r>>8 < 245 && g>>8 > 215 && g>>8 < 225 && b>>8 > 195 && b>>8 < 205
		}
	}
	for _, command := range []ports.RemoteBrowserCommand{{Type: "mousePressed", X: 100, Y: 40, Button: "left"}, {Type: "mouseReleased", X: 100, Y: 40, Button: "left"}, {Type: "text", Text: "remote-only"}} {
		if err := view.Command(ctx, command); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case value := <-typed:
		if value != "remote-only" {
			t.Fatal("wrong typed value", value)
		}
	case <-ctx.Done():
		t.Fatal("remote input did not reach page", ctx.Err())
	}
	for _, kind := range []string{"keyDown", "keyUp"} {
		if err := view.Command(ctx, ports.RemoteBrowserCommand{Type: kind, Key: "Backspace", Code: "Backspace"}); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case value := <-typed:
		if value != "remote-onl" {
			t.Fatal("navigation key did not edit input", value)
		}
	case <-ctx.Done():
		t.Fatal("remote editing key did not reach page", ctx.Err())
	}
	t.Log("Sandboxed browser streamed real pixels and accepted remote pointer/text input")
}
