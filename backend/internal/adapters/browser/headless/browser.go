package headless

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	aoprocess "github.com/aoagents/agent-orchestrator/backend/internal/process"
)

const width, height = 1280, 800

// Driver launches only the daemon-configured binary. Clients cannot choose argv.
type Driver struct{ Binary string }

type browser struct {
	pipe        *pipeClient
	session     string
	events      chan ports.RemoteBrowserEvent
	cancel      context.CancelFunc
	processDone chan struct{}
	closeOnce   sync.Once
	eventsMu    sync.RWMutex
	closed      bool
}

// Open starts a fresh sandboxed host browser; CDP never listens on a TCP port.
func (d Driver) Open(ctx context.Context, profile string) (ports.RemoteBrowserView, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("remote browser requires a Linux daemon host")
	}
	if d.Binary == "" || !filepath.IsAbs(d.Binary) {
		return nil, errors.New("install the remote browser runtime on this host")
	}
	for _, name := range []string{"profile", "config", "cache", "tmp", "home"} {
		if err := os.MkdirAll(filepath.Join(profile, name), 0o700); err != nil {
			return nil, err
		}
	}
	commandRead, commandWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = commandRead.Close() }()
	responseRead, responseWrite, err := os.Pipe()
	if err != nil {
		_ = commandWrite.Close()
		return nil, err
	}
	defer func() { _ = responseWrite.Close() }()
	processCtx, cancel := context.WithCancel(ctx)
	args := []string{"--headless=new", "--remote-debugging-pipe", "--user-data-dir=" + filepath.Join(profile, "profile"), "--window-size=1280,800",
		"--no-first-run", "--no-default-browser-check", "--disable-background-networking", "--disable-component-update", "--disable-sync", "--disable-default-apps",
		"--metrics-recording-only", "--password-store=basic", "--disable-breakpad", "--disable-domain-reliability", "--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--disable-features=MediaRouter,OptimizationHints,Translate,AutofillServerCommunication", "about:blank"}
	// Chromium does not read HTTP_PROXY itself. Carry only the host/port of
	// the existing ASB gateway; never inherit credential-bearing process env.
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if proxy, err := url.Parse(os.Getenv(name)); err == nil && (proxy.Scheme == "http" || proxy.Scheme == "https") && proxy.Host != "" && proxy.User == nil {
			args = append(args, "--proxy-server="+proxy.Scheme+"://"+proxy.Host)
			break
		}
	}
	cmd := aoprocess.CommandContext(processCtx, d.Binary, args...)
	aoprocess.ConfigureTreeCancellation(cmd)
	// Chromium binds its singleton Unix socket under TMPDIR. Absolute AO data
	// paths can exceed Linux's 108-byte socket limit. A private working directory
	// keeps that socket path short while every file remains under the AO profile.
	cmd.Dir = filepath.Join(profile, "tmp")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "HOME=" + filepath.Join(profile, "home"), "XDG_CONFIG_HOME=" + filepath.Join(profile, "config"), "XDG_CACHE_HOME=" + filepath.Join(profile, "cache"), "TMPDIR=."}
	// fd 3 receives CDP commands; fd 4 sends responses. No browser listener,
	// daemon bearer token, provider credentials or inherited config enters it.
	cmd.ExtraFiles = []*os.File{commandRead, responseWrite}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		cancel()
		_ = commandWrite.Close()
		_ = responseRead.Close()
		return nil, err
	}
	b := &browser{events: make(chan ports.RemoteBrowserEvent, 4), cancel: cancel, processDone: make(chan struct{})}
	b.pipe = newPipe(responseRead, commandWrite, b.event)
	go func() {
		_ = cmd.Wait()
		_ = responseWrite.Close()
		_ = responseRead.Close()
		<-b.pipe.done
		b.eventsMu.Lock()
		b.closed = true
		close(b.events)
		b.eventsMu.Unlock()
		close(b.processDone)
	}()
	readyCtx, readyCancel := context.WithTimeout(ctx, 15*time.Second)
	defer readyCancel()
	var created struct {
		TargetID string `json:"targetId"`
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err = b.pipe.call(readyCtx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &created); err == nil {
		err = b.pipe.call(readyCtx, "", "Target.attachToTarget", map[string]any{"targetId": created.TargetID, "flatten": true}, &attached)
	}
	if err == nil {
		b.session = attached.SessionID
		for _, setup := range []struct {
			method string
			params any
		}{
			{"Browser.setDownloadBehavior", map[string]any{"behavior": "deny"}},
			{"Page.enable", nil},
			{"Page.bringToFront", nil},
			{"Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height, "deviceScaleFactor": 1, "mobile": false}},
			{"Page.startScreencast", map[string]any{"format": "jpeg", "quality": 70, "maxWidth": width, "maxHeight": height, "everyNthFrame": 1}},
		} {
			session := b.session
			if strings.HasPrefix(setup.method, "Browser.") {
				session = ""
			}
			if err = b.pipe.call(readyCtx, session, setup.method, setup.params, nil); err != nil {
				break
			}
		}
	}
	if err != nil {
		_ = b.Close()
		return nil, fmt.Errorf("remote Chromium could not start with its sandbox: %w", err)
	}
	return b, nil
}

func (b *browser) Events() <-chan ports.RemoteBrowserEvent { return b.events }
func (b *browser) emit(event ports.RemoteBrowserEvent) {
	b.eventsMu.RLock()
	defer b.eventsMu.RUnlock()
	if b.closed {
		return
	}
	select {
	case b.events <- event:
	default:
	}
}
func (b *browser) event(client *pipeClient, message reply) {
	if message.Method == "Page.screencastFrame" {
		var frame struct {
			Data      string `json:"data"`
			SessionID int    `json:"sessionId"`
		}
		if json.Unmarshal(message.Params, &frame) == nil {
			b.emit(ports.RemoteBrowserEvent{Type: "frame", Data: frame.Data, Width: width, Height: height})
			client.acknowledge(message.SessionID, map[string]int{"sessionId": frame.SessionID})
		}
	}
	if message.Method == "Page.frameNavigated" {
		var event struct {
			Frame struct {
				URL      string `json:"url"`
				ParentID string `json:"parentId"`
			} `json:"frame"`
		}
		if json.Unmarshal(message.Params, &event) == nil && event.Frame.ParentID == "" {
			b.emit(ports.RemoteBrowserEvent{Type: "state", URL: event.Frame.URL})
		}
	}
}

// ValidateURL limits navigation to actual remote web content, not host files or
// privileged browser schemes. ASB's existing network policy still applies.
func ValidateURL(value string) error {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || len(value) > 8192 {
		return errors.New("enter an http or https address without embedded credentials")
	}
	return nil
}

func (b *browser) Command(ctx context.Context, command ports.RemoteBrowserCommand) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var method string
	var params any
	switch command.Type {
	case "navigate":
		if err := ValidateURL(command.URL); err != nil {
			return err
		}
		method = "Page.navigate"
		params = map[string]string{"url": command.URL}
	case "reload":
		method = "Page.reload"
	case "stop":
		method = "Page.stopLoading"
	case "back", "forward", "state":
		var history struct {
			CurrentIndex int `json:"currentIndex"`
			Entries      []struct {
				ID         int `json:"id"`
				URL, Title string
			} `json:"entries"`
		}
		if err := b.pipe.call(ctx, b.session, "Page.getNavigationHistory", nil, &history); err != nil {
			return err
		}
		i := history.CurrentIndex
		if i >= 0 && i < len(history.Entries) {
			e := history.Entries[i]
			b.emit(ports.RemoteBrowserEvent{Type: "state", URL: e.URL, Title: e.Title, CanGoBack: i > 0, CanGoForward: i+1 < len(history.Entries)})
		}
		if command.Type == "state" {
			return nil
		}
		if command.Type == "back" {
			i--
		} else {
			i++
		}
		if i < 0 || i >= len(history.Entries) {
			return nil
		}
		method = "Page.navigateToHistoryEntry"
		params = map[string]int{"entryId": history.Entries[i].ID}
	case "mousePressed", "mouseReleased", "mouseMoved", "mouseWheel":
		if command.Buttons < 0 || command.Buttons > 31 || command.Modifiers < 0 || command.Modifiers > 15 {
			return errors.New("invalid pointer modifiers")
		}
		if math.IsNaN(command.X) || math.IsNaN(command.Y) || command.X < 0 || command.X > width || command.Y < 0 || command.Y > height || math.Abs(command.DeltaX) > 10000 || math.Abs(command.DeltaY) > 10000 {
			return errors.New("invalid pointer coordinates")
		}
		button := command.Button
		if button == "" {
			button = "none"
		}
		if button != "left" && button != "middle" && button != "right" && button != "none" {
			return errors.New("invalid pointer button")
		}
		method = "Input.dispatchMouseEvent"
		params = map[string]any{"type": command.Type, "x": command.X, "y": command.Y, "button": button, "buttons": command.Buttons, "clickCount": 1, "deltaX": command.DeltaX, "deltaY": command.DeltaY, "modifiers": command.Modifiers}
	case "keyDown", "keyUp":
		if len(command.Key) > 64 || len(command.Code) > 64 || command.Modifiers < 0 || command.Modifiers > 15 {
			return errors.New("invalid key input")
		}
		method = "Input.dispatchKeyEvent"
		keyCode := map[string]int{"Backspace": 8, "Tab": 9, "Enter": 13, "Escape": 27, "PageUp": 33, "PageDown": 34, "End": 35, "Home": 36, "ArrowLeft": 37, "ArrowUp": 38, "ArrowRight": 39, "ArrowDown": 40, "Delete": 46}[command.Key]
		if keyCode == 0 && len(command.Code) == 4 && strings.HasPrefix(command.Code, "Key") {
			keyCode = int(command.Code[3])
		}
		keyParams := map[string]any{"type": command.Type, "key": command.Key, "code": command.Code, "modifiers": command.Modifiers, "windowsVirtualKeyCode": keyCode}
		if command.Key == "Enter" && command.Type == "keyDown" {
			keyParams["text"] = "\r"
		}
		params = keyParams
	case "text":
		if len(command.Text) > 65536 || strings.ContainsRune(command.Text, 0) {
			return errors.New("text is too large or invalid")
		}
		method = "Input.insertText"
		params = map[string]string{"text": command.Text}
	default:
		return errors.New("unsupported remote browser command")
	}
	var navigation struct {
		ErrorText string `json:"errorText"`
	}
	if err := b.pipe.call(ctx, b.session, method, params, &navigation); err != nil {
		return err
	}
	if navigation.ErrorText != "" {
		return fmt.Errorf("navigation failed: %s", navigation.ErrorText)
	}
	return nil
}

func (b *browser) Close() error {
	b.closeOnce.Do(func() { b.cancel(); _ = b.pipe.writer.Close() })
	select {
	case <-b.processDone:
		return nil
	case <-time.After(10 * time.Second):
		return errors.New("remote browser shutdown unconfirmed")
	}
}
