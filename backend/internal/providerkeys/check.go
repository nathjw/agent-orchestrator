package providerkeys

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Check statuses. A key is "unverified" when AO has no reviewed endpoint for
// its provider, and "unreachable" when the provider could not answer.
const (
	CheckValid       = "valid"
	CheckInvalid     = "invalid"
	CheckUnverified  = "unverified"
	CheckUnreachable = "unreachable"
)

// CheckResult reports whether a provider accepted a key, with the model IDs
// that key can list. It never carries the key.
type CheckResult struct {
	Status string   `json:"status" enum:"valid,invalid,unverified,unreachable"`
	Models []string `json:"models,omitempty"`
}

// checkEndpoint is one provider's reviewed, fixed model-list request.
type checkEndpoint struct {
	url       string
	authorize func(*http.Request, string)
	// rejectsWith400 marks providers that answer a bad key with HTTP 400
	// (xAI) instead of 401 or 403.
	rejectsWith400 bool
}

func bearer(req *http.Request, key string) { req.Header.Set("Authorization", "Bearer "+key) }

// checkEndpoints is a package variable so tests can point it at a local server.
var checkEndpoints = map[string]checkEndpoint{
	"ANTHROPIC_API_KEY": {url: "https://api.anthropic.com/v1/models?limit=1000", authorize: func(req *http.Request, key string) {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	}},
	"DEEPSEEK_API_KEY": {url: "https://api.deepseek.com/models", authorize: bearer},
	"GROQ_API_KEY":     {url: "https://api.groq.com/openai/v1/models", authorize: bearer},
	"XAI_API_KEY":      {url: "https://api.x.ai/v1/models", authorize: bearer, rejectsWith400: true},
	"MISTRAL_API_KEY":  {url: "https://api.mistral.ai/v1/models", authorize: bearer},
}

// checkClient never follows a redirect: Go drops Authorization on a
// cross-host hop but would re-send x-api-key, and follow an
// https-to-http downgrade. A redirect reads as unreachable.
var checkClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

const (
	// OpenRouter's full catalog alone runs to several megabytes.
	maxCheckBody   = 32 << 20
	maxCheckModels = 1000
)

// Checkable reports whether AO can ask name's provider to accept a key.
func Checkable(name string) bool {
	_, ok := checkEndpoints[name]
	return ok
}

// Check asks name's provider whether it accepts value and lists its models.
func Check(ctx context.Context, name, value string) (CheckResult, error) {
	if !validName(name) || !validValue(value) || value == "" {
		return CheckResult{}, errors.New("invalid provider credential")
	}
	endpoint, ok := checkEndpoints[name]
	if !ok {
		return CheckResult{Status: CheckUnverified}, nil
	}
	status, body := fetch(ctx, endpoint, value)
	if status != CheckValid {
		return CheckResult{Status: status}, nil
	}
	return CheckResult{Status: CheckValid, Models: modelIDs(body)}, nil
}

func fetch(ctx context.Context, endpoint checkEndpoint, key string) (string, []byte) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.url, http.NoBody)
	if err != nil {
		return CheckUnreachable, nil
	}
	endpoint.authorize(req, key)
	req.Header.Set("Accept", "application/json")
	resp, err := checkClient.Do(req)
	if err != nil {
		return CheckUnreachable, nil
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		endpoint.rejectsWith400 && resp.StatusCode == http.StatusBadRequest:
		return CheckInvalid, nil
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return CheckUnreachable, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCheckBody))
	if err != nil {
		return CheckUnreachable, nil
	}
	return CheckValid, body
}

func modelIDs(body []byte) []string {
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &list) != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 256 || seen[id] || strings.ContainsFunc(id, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, item := range list.Data {
		add(item.ID)
	}
	sort.Strings(out)
	if len(out) > maxCheckModels {
		out = out[:maxCheckModels]
	}
	return out
}
