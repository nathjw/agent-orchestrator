package httpd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type remoteBrowserFixture struct {
	calls    atomic.Int32
	id       domain.SessionID
	events   chan ports.RemoteBrowserEvent
	commands chan ports.RemoteBrowserCommand
	closed   chan struct{}
	once     sync.Once
}

func (f *remoteBrowserFixture) OpenRemoteBrowser(_ context.Context, id domain.SessionID) (ports.RemoteBrowserView, error) {
	f.id = id
	f.calls.Add(1)
	return f, nil
}
func (f *remoteBrowserFixture) Events() <-chan ports.RemoteBrowserEvent { return f.events }
func (f *remoteBrowserFixture) Command(_ context.Context, command ports.RemoteBrowserCommand) error {
	f.commands <- command
	return nil
}
func (f *remoteBrowserFixture) Close() error { f.once.Do(func() { close(f.closed) }); return nil }

func TestRemoteBrowserOriginGateAndStreamLifetime(t *testing.T) {
	f := &remoteBrowserFixture{events: make(chan ports.RemoteBrowserEvent, 1), commands: make(chan ports.RemoteBrowserCommand, 1), closed: make(chan struct{})}
	r := chi.NewRouter()
	mountRemoteBrowser(r, f, []string{"app://renderer"})
	server := httptest.NewServer(r)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	address := server.URL + "/api/v1/sessions/child/remote-browser"
	_, response, err := websocket.Dial(ctx, address, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{"http://evil.example"}}})
	if err == nil || response == nil || response.StatusCode != http.StatusForbidden || f.calls.Load() != 0 {
		t.Fatal("untrusted origin launched browser", err, response)
	}
	if response.Body != nil {
		_ = response.Body.Close()
	}
	response, err = http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUpgradeRequired || f.calls.Load() != 0 {
		t.Fatal("HTTP read launched browser", response.StatusCode)
	}
	conn, _, err := websocket.Dial(ctx, address, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{"app://renderer"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	f.events <- ports.RemoteBrowserEvent{Type: "frame", Data: "AA==", Width: 1280, Height: 800}
	var event ports.RemoteBrowserEvent
	if err := wsjson.Read(ctx, conn, &event); err != nil || event.Type != "frame" || f.id != "child" {
		t.Fatal(event, err)
	}
	if err := wsjson.Write(ctx, conn, ports.RemoteBrowserCommand{Type: "text", Text: "explicit input"}); err != nil {
		t.Fatal(err)
	}
	select {
	case command := <-f.commands:
		if command.Text != "explicit input" {
			t.Fatal(command)
		}
	case <-ctx.Done():
		t.Fatal("input was not forwarded")
	}
	_ = conn.Close(websocket.StatusNormalClosure, "Done")
	select {
	case <-f.closed:
	case <-ctx.Done():
		t.Fatal("disconnected view left browser running")
	}
}
