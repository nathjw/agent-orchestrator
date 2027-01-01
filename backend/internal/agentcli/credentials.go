// Package agentcli carries the ordinary daemon HTTP API over private local IPC
// for agent shells which cannot see the daemon's PID or use host networking.
package agentcli

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

const (
	// EnvSocket locates the private Unix socket (named pipe on Windows).
	EnvSocket = "AO_CLI_SOCKET"
	// EnvMailbox is the only additional writable directory a network-isolated
	// worker needs. It contains signed HTTP requests, never a private key.
	EnvMailbox = "AO_CLI_MAILBOX"
	// EnvSigningSeed is a launch-only signing seed. Only its public verifier is persisted.
	// This capability is intentionally inherited by agent-owned shell/MCP
	// children. DSH drops credential-shaped *_KEY names from those children;
	// keep provider API secrets separate from this scoped local signing seed.
	EnvSigningSeed = "AO_CLI_SIGNING_SEED"
	// EnvIdentity selects the daemon-owned public identity record.
	EnvIdentity = "AO_CLI_IDENTITY"
	// EnvAutomationQueue only narrows CLI help. The broker never trusts it.
	EnvAutomationQueue = "AO_CLI_AUTOMATION_QUEUE"
)

// EnvKeys must be protected from project overrides and inherited agent identity.
var EnvKeys = []string{EnvSocket, EnvMailbox, EnvSigningSeed, EnvIdentity, EnvAutomationQueue}

// Principal is issued by the daemon, not read from request bodies or headers.
// A review credential never acts as its worker's credential.
type Principal struct {
	AutomationRunID string `json:"automationRunId,omitempty"`
	SessionID       string `json:"sessionId"`
	ProjectID       string `json:"projectId"`
	ReviewID        string `json:"reviewId,omitempty"`
	Epoch           string `json:"epoch,omitempty"`
}

type identity struct {
	Principal
	PublicKey []byte    `json:"publicKey"`
	CreatedAt time.Time `json:"createdAt"`
}

func validID(s string) bool {
	if s == "" || len(s) > 128 || s == "." || s == ".." {
		return false
	}
	for _, c := range s {
		if c < 'a' || c > 'z' {
			if c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' {
				continue
			}
			return false
		}
	}
	return true
}

func hexID(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// Env issues a fresh launch credential. Public verification records survive
// daemon replacement, so an adopted provider keeps using its original key.
func (b *Broker) Env(ctx context.Context, p Principal) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validID(p.SessionID) || p.ProjectID != "" && !validID(p.ProjectID) || p.ReviewID != "" && !validID(p.ReviewID) {
		return nil, fmt.Errorf("agent CLI: invalid launch identity")
	}
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(pub)
	id := hex.EncodeToString(digest[:16])
	if actor, found, err := b.store.GetSession(ctx, domain.SessionID(p.SessionID)); err != nil {
		return nil, err
	} else if found {
		if actor.AutomationInvocation {
			if actor.AutomationRunID == nil || actor.IsTerminated || p.ReviewID != "" || string(actor.ProjectID) != p.ProjectID || actor.CreatedAt.IsZero() {
				return nil, fmt.Errorf("agent CLI: automation invocation unavailable")
			}
			p.AutomationRunID = string(*actor.AutomationRunID)
		}
		if !actor.CreatedAt.IsZero() {
			p.Epoch = actor.CreatedAt.UTC().Format(time.RFC3339Nano)
		}
	}
	dir := filepath.Join(b.root, "mailboxes", scopeID(p))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := privateDirectory(dir); err != nil {
		return nil, fmt.Errorf("CLI mailbox must be a private directory")
	}
	encoded, err := json.Marshal(identity{Principal: p, PublicKey: pub, CreatedAt: time.Now().UTC()})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(b.root, "identities", id+".json"), encoded, 0o600); err != nil {
		return nil, err
	}
	if err := b.watcher.Add(dir); err != nil {
		return nil, fmt.Errorf("watch agent CLI mailbox: %w", err)
	}
	env := map[string]string{EnvSocket: b.address, EnvMailbox: dir, EnvIdentity: id, EnvSigningSeed: base64.RawURLEncoding.EncodeToString(private.Seed())}
	if p.AutomationRunID != "" {
		env[EnvAutomationQueue] = "off"
		if st, ok := b.store.(interface {
			AutomationDraftOffered(context.Context, string, domain.AutomationRunID) *domain.AutomationDraftGrant
		}); ok {
			if grant := st.AutomationDraftOffered(ctx, b.HostID, domain.AutomationRunID(p.AutomationRunID)); grant != nil {
				env[EnvAutomationQueue] = "draft"
				if grant.MarkPending {
					env[EnvAutomationQueue] = "pending"
				}
			}
		}
	}
	return env, nil
}

// Mailbox returns a validated directory from the protected launch environment.
func Mailbox(env map[string]string) string {
	p := env[EnvMailbox]
	if !filepath.IsAbs(p) || !hexID(filepath.Base(p)) || env[EnvSigningSeed] == "" || !hexID(env[EnvIdentity]) {
		return ""
	}
	return filepath.Clean(p)
}

func scopeID(p Principal) string {
	// Admission checks can precede the session row. Keep the filesystem grant
	// stable between admission and actual launch; the signed identity still
	// carries the persisted epoch and is checked independently on every call.
	p.Epoch = ""
	raw, _ := json.Marshal(p)
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:16])
}

// Clear removes a parent launch's identity before constructing a new one.
func Clear(env map[string]string) {
	for name := range env {
		for _, protected := range EnvKeys {
			if strings.EqualFold(name, protected) {
				delete(env, name)
			}
		}
	}
}
