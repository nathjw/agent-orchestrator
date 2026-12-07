package agentcli

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/renderpage"
)

const maxBody = 16 << 20
const maxEnvelope = 24 << 20

// Requests carry their HTTP body as base64. Only render publishing receives
// the larger body allowance; replies and all other routes retain their caps.
const maxRequestEnvelope = (renderpage.MaxPublishBodyBytes+2)/3*4 + (64 << 10)

func requestBodyLimit(method, path string) int {
	u, err := url.ParseRequestURI(path)
	if err == nil && method == http.MethodPost && !u.IsAbs() && u.Host == "" && u.RawQuery == "" {
		parts := strings.Split(u.Path, "/")
		if len(parts) == 6 && parts[1] == "api" && parts[2] == "v1" && parts[3] == "sessions" &&
			parts[4] != "" && parts[4] != "." && parts[4] != ".." && parts[5] == "renders" {
			return renderpage.MaxPublishBodyBytes
		}
	}
	return maxBody
}

func fileEnvelopeLimit(name string) int {
	if strings.HasSuffix(name, ".req") {
		return maxRequestEnvelope
	}
	return maxEnvelope
}

type request struct {
	Identity string      `json:"identity"`
	Nonce    string      `json:"nonce"`
	Expires  int64       `json:"expires"`
	Method   string      `json:"method"`
	Path     string      `json:"path"`
	Headers  http.Header `json:"headers,omitempty"`
	Body     []byte      `json:"body,omitempty"`
}

type envelope struct {
	Request   request `json:"request"`
	Signature string  `json:"signature"`
}

type reply struct {
	Status  int         `json:"status"`
	Headers http.Header `json:"headers,omitempty"`
	Body    []byte      `json:"body,omitempty"`
}

func (e envelope) valid(pub ed25519.PublicKey) bool {
	if !hexID(e.Request.Identity) || !hexID(e.Request.Nonce) || e.Request.Expires < time.Now().UnixMilli() || e.Request.Expires > time.Now().Add(24*time.Hour).UnixMilli() || len(e.Request.Body) > requestBodyLimit(e.Request.Method, e.Request.Path) {
		return false
	}
	u, err := url.ParseRequestURI(e.Request.Path)
	if err != nil || u.IsAbs() || u.Host != "" || u.Fragment != "" || strings.ContainsAny(u.Path, "\\\x00") || strings.Contains(u.Path, "//") {
		return false
	}
	for _, component := range strings.Split(u.Path, "/") {
		if component == "." || component == ".." {
			return false
		}
	}
	signature, err := base64.RawURLEncoding.DecodeString(e.Signature)
	if err != nil {
		return false
	}
	raw, err := json.Marshal(e.Request)
	return err == nil && len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, raw, signature)
}

func errorReply(status int, code, message string) reply {
	body, _ := json.Marshal(map[string]string{"error": http.StatusText(status), "code": code, "message": message})
	return reply{Status: status, Headers: http.Header{"Content-Type": {"application/json"}}, Body: body}
}

func readJSON(raw []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("unexpected data after JSON")
	}
	return nil
}
