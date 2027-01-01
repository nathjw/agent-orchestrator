// Package providers binds installed outbound adapters to host-owned resources.
// No connection parameters come from an automation or an agent session.
package providers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/scmtoken"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// adapter owns the endpoint paths, authentication scheme, resource grammar
// and projection. Pagination links and raw responses never reach the scheduler.
type adapter interface {
	host() string
	authorize(*http.Request, string)
	secondaryLimit([]byte) bool
	resource(string) (string, bool)
	describe(resource string) domain.EventSource
}

type offsetAdapter interface {
	adapter
	accountPath() string
	readPage(ctx context.Context, r *Reader, c cursor, page, limit int, token string) (decodedPage, error)
}

var installed = map[string]adapter{
	"github":         githubIssues{},
	"github-actions": githubActions{},
	"gitlab":         gitlabIssues{},
	"linear":         linearAPI{},
}

type binding struct {
	Provider   string          `json:"provider"`
	Account    json.RawMessage `json:"account"`
	Credential string          `json:"credential"`
	Resource   string          `json:"resource"`
}

var (
	errConfig = errors.New("invalid provider reader configuration")
	reference = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
)

// CooldownStore retains only per-endpoint deadlines shared by polls and probes.
type CooldownStore interface {
	ProviderCooldown(context.Context, string) (time.Time, error)
	ExtendProviderCooldown(context.Context, string, time.Time) error
}

// Load deduplicates identical bindings and lists only explicitly allowed
// resources. Startup performs no credential lookup and no network I/O.
func Load(ctx context.Context, dir, hostID string, store CooldownStore) ([]*Reader, error) {
	file, err := os.Open(filepath.Join(dir, "provider-readers.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errConfig
	}
	defer file.Close()
	const maxConfig = 128 << 10
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxConfig {
		return nil, errConfig
	}
	var entries []binding
	dec := json.NewDecoder(io.LimitReader(file, maxConfig))
	dec.DisallowUnknownFields()
	if dec.Decode(&entries) != nil || dec.Decode(new(any)) != io.EOF || entries == nil || len(entries) > 256 || hostID == "" {
		return nil, errConfig
	}
	seen := map[string]bool{}
	hosts := map[string]*budget{}
	repositories := map[string]map[string]string{}
	var readers []*Reader
	for _, b := range entries {
		a, ok := installed[b.Provider]
		if !ok || !reference.MatchString(b.Credential) {
			return nil, errConfig
		}
		resource, ok := a.resource(b.Resource)
		if !ok {
			return nil, errConfig
		}
		var account string
		if b.Provider == "linear" {
			if json.Unmarshal(b.Account, &account) != nil || !domain.ValidLinearID(account) {
				return nil, errConfig
			}
		} else {
			var id int64
			if json.Unmarshal(b.Account, &id) != nil || id <= 0 {
				return nil, errConfig
			}
			account = strconv.FormatInt(id, 10)
		}
		sum := sha256.Sum256([]byte(strings.Join([]string{hostID, a.host(), b.Provider, account, b.Credential, resource}, "\x00")))
		spec := a.describe(resource)
		spec.Scope = hex.EncodeToString(sum[:])
		spec.Resource = resource
		if seen[spec.Stream()] {
			continue
		}
		seen[spec.Stream()] = true
		host := a.host()
		if hosts[host] == nil {
			shared := &budget{host: host, store: store}
			if store != nil {
				shared.blocked, err = store.ProviderCooldown(ctx, host)
				if err != nil {
					return nil, errors.New("provider cooldown unavailable")
				}
			}
			hosts[host] = shared
		}
		filename := b.Provider + "-" + account + "-" + b.Credential + ".token"
		if spec.DiscoverWorkflows {
			if repositories[filename] == nil {
				repositories[filename] = make(map[string]string)
			}
			repositories[filename][resource] = spec.Scope
		}
		root := &Reader{spec: spec, account: account, adapter: a, repositories: repositories[filename],
			tokens: tokenFile(filepath.Join(dir, "provider-credentials", filename)),
			budget: hosts[host], clock: time.Now}
		readers = append(readers, root)
		if spec.DiscoverWorkflows {
			for _, opening := range []githubOpening{{}, {pull: true}} {
				child := *root
				child.adapter, child.spec = opening, opening.describe(resource)
				child.spec.Resource, child.spec.Scope = resource, spec.Scope
				readers = append(readers, &child)
			}
		}
	}
	return readers, nil
}

type tokenFile string

var _ scmtoken.Source = tokenFile("")

func (path tokenFile) Token(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	info, err := os.Lstat(string(path))
	if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return "", errRevoked
	}
	f, err := os.Open(string(path))
	if err != nil {
		return "", errRevoked
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return "", errRevoked
	}
	data, err := io.ReadAll(io.LimitReader(f, 8193))
	token := strings.TrimSpace(string(data))
	if err != nil || len(data) > 8192 || token == "" || strings.ContainsAny(token, " \r\n\t") {
		return "", errRevoked
	}
	return token, nil
}
