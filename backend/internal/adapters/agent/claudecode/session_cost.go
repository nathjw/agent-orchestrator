package claudecode

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	aoprocess "github.com/aoagents/agent-orchestrator/backend/internal/process"
)

//go:embed session_cost.py
var sessionCostScript string

var _ ports.AgentSessionCostReader = (*Plugin)(nil)

// ReadSessionCost reuses the owner's status-line estimator when installed in
// Claude's configuration home. It never runs or parses the terminal status line.
func (p *Plugin) ReadSessionCost(ctx context.Context, request ports.SessionCostRequest) (domain.SessionCost, error) {
	result := domain.SessionCost{Supported: true, Currency: "USD", Source: "claude", SubscriptionMetered: request.SubscriptionMetered}
	if validCost(request.NativeCost) {
		amount := *request.NativeCost
		result.Amount = &amount
	}
	if request.NativeSessionID == "" {
		return result, nil
	}
	dir, err := p.NativeSessionConfigDir(ctx, request.Env)
	if err != nil {
		return result, err
	}
	path, found, err := p.LocateTranscript(ctx, ports.NativeSessionRef{NativeSessionID: request.NativeSessionID, ConfigDir: dir})
	if err != nil {
		return result, err
	}
	if !found {
		return result, nil
	}
	module := filepath.Join(dir, "status_line_pricing.py")
	if userDir := strings.TrimSpace(request.Env["CLAUDE_USER_DIR"]); userDir != "" {
		module = filepath.Join(userDir, "status_line_pricing.py")
	}
	info, statErr := os.Stat(module)
	if statErr != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 || !filepath.IsAbs(request.DataDir) {
		result.Warnings = []string{"Status-line pricing helper unavailable; showing Claude's estimate when reported."}
		return result, nil
	}
	digest := sha256.Sum256([]byte(dir + "\x00" + request.NativeSessionID))
	cache := filepath.Join(request.DataDir, "agent-runtime", "claude-code", "cost", fmt.Sprintf("%x", digest[:16]))
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return result, fmt.Errorf("prepare Claude cost cache: %w", err)
	}
	input, err := json.Marshal(map[string]any{
		"module": module, "transcript": path, "sessionId": request.NativeSessionID,
		"configDir": dir, "workspace": request.WorkspacePath, "cache": cache,
		"subscriptionMetered": request.SubscriptionMetered, "env": request.Env,
		"live": request.Running || result.Amount == nil,
	})
	if err != nil {
		return result, err
	}
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	command := aoprocess.CommandContext(readCtx, "python3", "-I", "-c", sessionCostScript)
	command.WaitDelay = 250 * time.Millisecond
	command.Stdin = bytes.NewReader(input)
	command.Stderr = io.Discard // Python/provider exceptions can contain credentials.
	var output costOutput
	command.Stdout = &output
	if err := command.Run(); err != nil || output.overflow {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		result.Incomplete = true
		result.Warnings = []string{"Status-line pricing helper unavailable or timed out; showing Claude's estimate when reported."}
		return result, nil
	}
	var estimate struct {
		Deferred         bool     `json:"deferred"`
		BilledUSD        *float64 `json:"billed_usd"`
		SubscriptionUSD  *float64 `json:"subscription_usd"`
		UnpricedModels   []string `json:"unpriced_models"`
		UnknownModels    []string `json:"unknown_models"`
		RatesUnavailable bool     `json:"rates_unavailable"`
		WebCalls         int      `json:"web_calls"`
		OnSubscription   bool     `json:"on_subscription"`
		ProxyConfigured  *bool    `json:"_aoProxyConfigured"`
		Transcript       bool     `json:"_aoTranscript"`
		LiveUnavailable  bool     `json:"_aoLiveUnavailable"`
	}
	if json.Unmarshal(output.Bytes(), &estimate) != nil || !validCost(estimate.BilledUSD) || !validCost(estimate.SubscriptionUSD) || estimate.WebCalls < 0 {
		result.Incomplete = true
		result.Warnings = []string{"Invalid status-line pricing result; showing Claude's estimate when reported."}
		return result, nil
	}
	result.SubscriptionMetered = result.SubscriptionMetered || estimate.OnSubscription
	if estimate.ProxyConfigured != nil && *estimate.ProxyConfigured {
		result.SubscriptionMetered = estimate.OnSubscription
	}
	if estimate.RatesUnavailable {
		result.Incomplete = true
		result.Warnings = append(result.Warnings, "Proxy rates unavailable; Claude's estimate may differ from proxy charges.")
	}
	if estimate.Deferred {
		if estimate.LiveUnavailable {
			result.Warnings = append(result.Warnings, "Live transcript pricing unavailable; waiting for Claude's next reported estimate.")
			result.Incomplete = true
		}
		return result, nil
	}
	result.Source = "status-line"
	if estimate.Transcript {
		result.Source = "transcript"
		result.Warnings = append(result.Warnings, "Transcript estimate: usage appears as Claude records it; current output and unrecorded harness/web costs may be missing.")
	}
	// The helper's per-route annotations outrank the session's quota signal.
	result.SubscriptionMetered = estimate.OnSubscription
	result.Amount = estimate.BilledUSD
	result.SubscriptionAmount = estimate.SubscriptionUSD
	result.WebCalls = estimate.WebCalls
	if len(estimate.UnpricedModels) > 0 {
		result.Warnings = append(result.Warnings, "Some models have no published price; their cost is excluded.")
	}
	if len(estimate.UnknownModels) > 0 {
		result.Warnings = append(result.Warnings, "Some transcript models are absent from the proxy catalog; their cost is excluded.")
	}
	if result.WebCalls > 0 {
		result.Warnings = append(result.Warnings, "Web-tool summarisation overhead is not recorded in the transcript and is excluded.")
	}
	result.Incomplete = result.Incomplete || len(result.Warnings) > 0
	return result, nil
}

func validCost(amount *float64) bool {
	return amount != nil && *amount >= 0 && !math.IsNaN(*amount) && !math.IsInf(*amount, 0)
}

type costOutput struct {
	buffer   bytes.Buffer
	overflow bool
}

func (b *costOutput) Bytes() []byte { return b.buffer.Bytes() }

func (b *costOutput) Write(data []byte) (int, error) {
	n := len(data)
	remaining := (64 << 10) - b.buffer.Len()
	if len(data) > remaining {
		data = data[:remaining]
		b.overflow = true
	}
	_, _ = b.buffer.Write(data)
	return n, nil
}
