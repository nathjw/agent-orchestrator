package deepseekharnessacp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/deepseekharness"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Hold the first inference open until the native inbox has accepted guidance.
// Use synthetic SSE unless an explicit V4.1 Flash gateway is supplied.
func TestInstalledDSHSteering(t *testing.T) {
	if os.Getenv("AO_TEST_DSH_STEERING") != "1" {
		t.Skip("set AO_TEST_DSH_STEERING=1 to test installed DSH")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	var model http.Handler
	key := "synthetic"
	if endpoint := os.Getenv("AO_DSH_STEERING_URL"); endpoint != "" {
		target, err := url.Parse(endpoint)
		key = os.Getenv("LITELLM_API_KEY")
		if err != nil || target.Host == "" || key == "" {
			t.Fatal("explicit gateway URL and LITELLM_API_KEY required")
		}
		model = &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(target) }}
	}
	var requests atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if n == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			case <-ctx.Done():
				return
			}
		}
		if model != nil {
			model.ServeHTTP(w, r)
			return
		}
		reply := "FIRST"
		if n == 2 {
			reply = "CEDAR-7912"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":null}]}\n\n", dshFlashModel, reply)
		fmt.Fprint(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	root := t.TempDir()
	env := flashTestEnv(t, root, server.URL, key, false)
	driver := New(transferTestPlugin{deepseekharness.New()}, nil)
	conv, err := driver.Start(ctx, ports.ChatStartConfig{
		SessionID: "steer", DataDir: root, WorkspacePath: root, Env: env, Model: `["verification","deepseek-v4.1-flash"]`,
		Effort: "low", SystemPrompt: "Do not use tools. Reply with exactly the requested token.",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = conv.Close()
		stop, end := context.WithTimeout(context.Background(), 10*time.Second)
		defer end()
		if err := persistenthost.Shutdown(stop, root, "steer"); err != nil {
			t.Error(err)
		}
	}()
	if !conv.Capabilities().Has(ports.ChatCapabilitySteer) {
		t.Fatal("DSH did not negotiate steering")
	}
	ref, err := conv.SendTurn(ctx, ports.ChatUserMessage{Text: "Reply with exactly FIRST.", Origin: domain.MessageOriginHuman})
	if err != nil {
		t.Fatal(err)
	}
	if err := conv.(ports.ChatDeferredTurnStarter).StartDeferredTurn(ref.ProviderTurnID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	steerer := conv.(ports.ChatSteerer)
	const guidance = "Correction. Reply with exactly CEDAR-7912."
	msg := ports.ChatUserMessage{Text: guidance, Origin: domain.MessageOriginHuman}
	if _, err := steerer.Steer(ctx, "stale", msg); !errors.Is(err, ports.ErrChatNoSteerableTurn) {
		t.Fatalf("wrong turn: %v", err)
	}
	image := msg
	image.Content = []ports.ChatContent{{Type: "image", MIMEType: "image/png", Data: "AA=="}}
	if _, err := steerer.Steer(ctx, ref.ProviderTurnID, image); !errors.Is(err, ports.ErrChatSteerContentUnsupported) {
		t.Fatalf("unsupported attachment: %v", err)
	}
	restore := conv.(ports.ChatSteerWithdrawer).WithdrawPendingSteers()
	if _, err := steerer.Steer(ctx, ref.ProviderTurnID, msg); !errors.Is(err, ports.ErrChatTurnNotSteerable) {
		t.Fatalf("stopping turn: %v", err)
	}
	restore()
	landed, err := steerer.Steer(ctx, ref.ProviderTurnID, msg)
	if err != nil || landed.ProviderTurnID != ref.ProviderTurnID {
		t.Fatalf("steer: %+v, %v", landed, err)
	}
	close(release)
	var reply strings.Builder
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case ev, ok := <-conv.Events():
			if !ok {
				t.Fatal("provider stream closed")
			}
			if ev.ProviderEventID != "" {
				if err := conv.(ports.ChatProviderEventAcknowledger).AcknowledgeProviderEvent(ctx, ev.ProviderEventID); err != nil {
					t.Fatal(err)
				}
			}
			switch ev.Kind {
			case ports.ChatEventMessageDelta:
				reply.WriteString(ev.Delta)
			case ports.ChatEventError:
				t.Fatal(ev.Err)
			case ports.ChatEventTurnCompleted:
				if ev.TurnState != domain.TurnStateCompleted || ev.ProviderTurnID != ref.ProviderTurnID || requests.Load() != 2 || reply.String() != "FIRSTCEDAR-7912" {
					t.Fatalf("completion %+v, requests %d, reply %q", ev, requests.Load(), reply.String())
				}
				history, err := conv.(ports.ChatHistoryRefresher).ReadHistory(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var turns, steers int
				for _, event := range history {
					if event.Kind == ports.ChatEventTurnStarted {
						turns++
					}
					if event.Kind == ports.ChatEventUserMessageCompleted && event.Text == guidance {
						steers++
					}
				}
				if turns != 1 || steers != 1 {
					t.Fatalf("native history has %d turns and %d steers", turns, steers)
				}
				t.Logf("%s, one native turn, one steer, two model requests, reply %q", dshFlashModel, reply.String())
				return
			}
		}
	}
}
