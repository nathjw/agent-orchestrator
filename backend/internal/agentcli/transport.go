package agentcli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type transport struct {
	identity string
	private  ed25519.PrivateKey
	socket   string
	mailbox  string
}

// Client returns a transport only for daemon-issued agent launch environments.
// Partial/broken configuration is an error, never permission to use loopback.
func Client(getenv func(string) string) (http.RoundTripper, bool, error) {
	active := false
	for _, key := range EnvKeys {
		active = active || getenv(key) != ""
	}
	if !active {
		return nil, false, nil
	}
	seed, err := base64.RawURLEncoding.DecodeString(getenv(EnvSigningSeed))
	if err != nil || len(seed) != ed25519.SeedSize || !hexID(getenv(EnvIdentity)) || !filepath.IsAbs(getenv(EnvMailbox)) || !hexID(filepath.Base(getenv(EnvMailbox))) || getenv(EnvSocket) == "" {
		return nil, true, fmt.Errorf("agent CLI transport environment is incomplete; restore this agent through its host daemon")
	}
	return &transport{identity: getenv(EnvIdentity), private: ed25519.NewKeyFromSeed(seed), socket: getenv(EnvSocket), mailbox: getenv(EnvMailbox)}, true, nil
}

type connectError struct{ error }

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	var source io.Reader = http.NoBody
	if r.Body != nil {
		source = r.Body
	}
	limit := requestBodyLimit(r.Method, r.URL.RequestURI())
	body, err := io.ReadAll(io.LimitReader(source, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(body) > limit {
		return nil, fmt.Errorf("agent CLI request exceeds %d bytes", limit)
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	expires := time.Now().Add(23 * time.Hour)
	if deadline, ok := r.Context().Deadline(); ok && deadline.Before(expires) {
		expires = deadline
	}
	headers := make(http.Header)
	if side := r.Header.Get("X-AO-Side-Conversation"); side != "" {
		headers.Set("X-AO-Side-Conversation", side)
	}
	env := envelope{Request: request{Identity: t.identity, Nonce: hex.EncodeToString(nonce), Expires: expires.UnixMilli(), Method: r.Method, Path: r.URL.RequestURI(), Headers: headers, Body: body}}
	signed, err := json.Marshal(env.Request)
	if err != nil {
		return nil, err
	}
	env.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(t.private, signed))
	encoded, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	result, err := t.socketCall(r.Context(), encoded)
	var cannotConnect connectError
	if errors.As(err, &cannotConnect) {
		// Only a failure before connecting can fall back. A lost response may
		// follow a successful mutation, so it must never dispatch a second time.
		result, err = t.fileCall(r.Context(), env.Request.Nonce, encoded)
	}
	if err != nil {
		return nil, fmt.Errorf("agent CLI connection: %w", err)
	}
	if result.Status < 200 || result.Status > 599 || len(result.Body) > maxBody {
		return nil, fmt.Errorf("invalid agent CLI response")
	}
	return &http.Response{StatusCode: result.Status, Status: fmt.Sprintf("%d %s", result.Status, http.StatusText(result.Status)), Header: result.Headers, Body: io.NopCloser(bytes.NewReader(result.Body)), ContentLength: int64(len(result.Body)), Request: r}, nil
}

func (t *transport) socketCall(ctx context.Context, encoded []byte) (reply, error) {
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		conn, err := dialIPC(ctx, t.socket)
		if err != nil {
			return nil, connectError{err}
		}
		return conn, nil
	}}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1/rpc", bytes.NewReader(encoded))
	if err != nil {
		return reply{}, err
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return reply{}, err
	}
	defer resp.Body.Close() //nolint:errcheck // read errors are returned below
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxEnvelope+1))
	if err != nil {
		return reply{}, err
	}
	var out reply
	if len(data) > maxEnvelope || readJSON(data, &out) != nil {
		return out, fmt.Errorf("invalid local IPC response")
	}
	return out, nil
}

func (t *transport) fileCall(ctx context.Context, nonce string, encoded []byte) (reply, error) {
	root, err := os.OpenRoot(t.mailbox)
	if err != nil {
		return reply{}, err
	}
	defer root.Close() //nolint:errcheck // operations report their own errors
	if err := writeFile(root, nonce+".req", encoded); err != nil {
		return reply{}, fmt.Errorf("cannot write the private CLI request directory: %w", err)
	}
	defer func() { _ = root.Remove(nonce + ".req"); _ = root.Remove(nonce + ".res") }()
	// A watcher per CLI process competes for the host's per-user inotify
	// instances, making unrelated concurrent calls fail before dispatch. The
	// broker retains its shared request watcher; only this nonce's atomic reply
	// is checked here, without allocating another OS watcher or replaying work.
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	for {
		data, err := readFile(root, nonce+".res")
		if err == nil {
			var out reply
			if err := readJSON(data, &out); err != nil {
				return out, err
			}
			return out, nil
		}
		if !os.IsNotExist(err) {
			return reply{}, err
		}
		select {
		case <-ctx.Done():
			_ = writeFile(root, nonce+".can", nil)
			return reply{}, ctx.Err()
		case <-poll.C:
		}
	}
}

func readFile(root *os.Root, name string) ([]byte, error) {
	limit := fileEnvelopeLimit(name)
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, fmt.Errorf("invalid or oversized CLI envelope")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read failure is reported directly
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if len(data) > limit {
		return nil, fmt.Errorf("CLI envelope exceeds size limit")
	}
	return data, err
}

func writeFile(root *os.Root, name string, data []byte) error {
	if strings.ContainsAny(name, "/\\") || len(data) > fileEnvelopeLimit(name) {
		return fmt.Errorf("invalid CLI envelope")
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	tmp := hex.EncodeToString(random) + ".tmp"
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }()
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(tmp, name)
}
