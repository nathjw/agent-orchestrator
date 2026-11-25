package httpd

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// RemoteBrowserService owns host execution behind the authenticated app API.
type RemoteBrowserService interface {
	OpenRemoteBrowser(context.Context, domain.SessionID) (ports.RemoteBrowserView, error)
}

func mountRemoteBrowser(r chi.Router, service RemoteBrowserService, origins []string) {
	allowed := exactAllowedOrigins(origins)
	r.Get("/api/v1/sessions/{sessionId}/remote-browser", func(w http.ResponseWriter, r *http.Request) {
		if !terminalMuxRequestAllowed(r, allowed) {
			envelope.WriteError(w, r, apierr.Forbidden("ORIGIN_FORBIDDEN", "Origin is not allowed to control a remote browser"))
			return
		}
		if service == nil {
			envelope.WriteError(w, r, apierr.NotImplemented("REMOTE_BROWSER_UNAVAILABLE", "This host has no remote browser support"))
			return
		}
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			envelope.WriteAPIError(w, r, http.StatusUpgradeRequired, "upgrade_required", "WEBSOCKET_REQUIRED", "A browser stream connection is required", nil)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		view, err := service.OpenRemoteBrowser(ctx, domain.SessionID(chi.URLParam(r, "sessionId")))
		if err != nil {
			envelope.WriteError(w, r, err)
			return
		}
		defer func() { _ = view.Close() }()
		// Reuse the terminal's exact Origin/preview-host gate above. The existing
		// LAN listener authenticates the upgrade; the local desktop proxy checks
		// its app Origin before forwarding the host credential.
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "Browser closed") }()
		conn.SetReadLimit(128 << 10)
		errors := make(chan error, 1)
		go func() {
			for {
				_, data, err := conn.Read(ctx)
				if err != nil {
					errors <- err
					return
				}
				var command ports.RemoteBrowserCommand
				if err = json.Unmarshal(data, &command); err == nil {
					err = view.Command(ctx, command)
				}
				if err != nil {
					errors <- err
					return
				}
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case commandErr := <-errors:
				writeCtx, done := context.WithTimeout(ctx, time.Second)
				_ = wsjson.Write(writeCtx, conn, ports.RemoteBrowserEvent{Type: "error", Error: commandErr.Error()})
				done()
				return
			case event, ok := <-view.Events():
				if !ok {
					return
				}
				writeCtx, done := context.WithTimeout(ctx, 5*time.Second)
				err := wsjson.Write(writeCtx, conn, event)
				done()
				if err != nil {
					return
				}
			}
		}
	})
}
