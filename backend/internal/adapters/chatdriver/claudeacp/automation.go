package claudeacp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/providerkeys"
)

// Automation uses only the API key explicitly saved for Claude Code. An ordinary
// CLI launch inherits CLI settings, hooks and tools, so the isolated driver
// sends one stateless text request directly to the inference endpoint.
type Automation struct {
	DataDir   string
	transport http.RoundTripper
}

var _ ports.AutomationChatDriver = Automation{}

func (a Automation) credential() (domain.AutomationProfile, string, error) {
	keys, _, err := providerkeys.ForSession(a.DataDir, string(domain.HarnessClaudeCode))
	key := keys["ANTHROPIC_API_KEY"]
	if err != nil || strings.TrimSpace(key) == "" {
		return domain.AutomationProfile{}, "", errors.New("no dedicated Claude API key")
	}
	// Rotation must invalidate the saved choice instead of silently changing billing.
	digest := sha256.Sum256([]byte(key))
	return domain.AutomationProfile{AccountID: fmt.Sprintf("claude-api-%x", digest[:16]), Harness: domain.HarnessClaudeCode, Model: "claude-sonnet-4-6", Efforts: []string{"low", "medium", "high"}}, key, nil
}

func (a Automation) Profiles(context.Context) []domain.AutomationProfile {
	profile, _, err := a.credential()
	if err != nil {
		return nil
	}
	return []domain.AutomationProfile{profile}
}

func (a Automation) PreflightAutomation(context.Context) error {
	_, _, err := a.credential()
	return err
}

func (a Automation) GenerateAutomation(ctx context.Context, c ports.ChatStartConfig, input string) (string, error) {
	profile, key, err := a.credential()
	if err != nil {
		return "", err
	}
	if c.AutomationAccountID != profile.AccountID || c.Model != profile.Model || !slices.Contains(profile.Efforts, c.Effort) ||
		!c.Ephemeral || !c.ReadOnly || !c.DisableNetwork || !c.DisableTools || !c.ProviderIDsScoped || c.ProviderScopeID == "" {
		return "", errors.New("invalid isolated inference configuration")
	}
	body, err := json.Marshal(map[string]any{
		"model": c.Model, "output_config": map[string]string{"effort": c.Effort}, "max_tokens": 8192, "system": c.SystemPrompt,
		"messages": []map[string]string{{"role": "user", "content": input}},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.anthropic.com/v1/messages", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", key)
	req.Header.Set("anthropic-version", "2023-06-01")
	client := http.Client{Transport: a.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("inference request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("inference returned HTTP %d", res.StatusCode)
	}
	var reply struct {
		Role    string
		Stop    string `json:"stop_reason"`
		Content []struct{ Type, Text string }
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil || json.Unmarshal(data, &reply) != nil || reply.Role != "assistant" || reply.Stop != "end_turn" {
		return "", errors.New("inference did not return a completed answer")
	}
	var answer strings.Builder
	for _, block := range reply.Content {
		if block.Type != "text" {
			return "", errors.New("unexpected non-text content")
		}
		answer.WriteString(block.Text)
	}
	return answer.String(), nil
}
