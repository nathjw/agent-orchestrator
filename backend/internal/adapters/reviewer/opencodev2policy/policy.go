// Package opencodev2policy shares the OpenCode 2 reviewer's native and ACP
// permission overlays. Explicit approval postures follow the worker harness;
// the absent/default posture retains AO's restricted reviewer policy.
package opencodev2policy

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Restricted reports whether the reviewer uses AO's default inspection policy.
func Restricted(mode ports.PermissionMode) bool {
	return ports.NormalizePermissionMode(mode) == ports.PermissionModeDefault
}

type permissionRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

// PrepareConfigContent changes only the selected reviewer agent's permissions.
func PrepareConfigContent(content, taskPromptRoot string, mode ports.PermissionMode) (string, error) {
	config := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(content), &config); err != nil || config == nil {
		return "", fmt.Errorf("opencode-v2 reviewer: worker inline config must be a JSON object")
	}
	var defaultAgent string
	if err := json.Unmarshal(config["default_agent"], &defaultAgent); err != nil || strings.TrimSpace(defaultAgent) == "" {
		return "", fmt.Errorf("opencode-v2 reviewer: worker inline config has no default agent")
	}
	agents := map[string]json.RawMessage{}
	if err := json.Unmarshal(config["agents"], &agents); err != nil || agents == nil {
		return "", fmt.Errorf("opencode-v2 reviewer: worker inline config agents must be an object")
	}
	agent := map[string]any{}
	if err := json.Unmarshal(agents[defaultAgent], &agent); err != nil || agent == nil {
		return "", fmt.Errorf("opencode-v2 reviewer: default agent %q must be an object", defaultAgent)
	}
	switch ports.NormalizePermissionMode(mode) {
	case ports.PermissionModeAuto:
		delete(agent, "permissions")
	case ports.PermissionModeAcceptEdits:
		agent["permissions"] = []permissionRule{{Action: "edit", Resource: "*", Effect: "allow"}}
	case ports.PermissionModeBypassPermissions:
		agent["permissions"] = []permissionRule{{Action: "*", Resource: "*", Effect: "allow"}}
	default:
		agent["permissions"] = reviewerPermissions(taskPromptRoot)
	}

	var err error
	agents[defaultAgent], err = json.Marshal(agent)
	if err != nil {
		return "", fmt.Errorf("opencode-v2 reviewer: encode default agent: %w", err)
	}
	config["agents"], err = json.Marshal(agents)
	if err != nil {
		return "", fmt.Errorf("opencode-v2 reviewer: encode agents: %w", err)
	}
	data, err := json.Marshal(config)
	if err != nil {
		return "", fmt.Errorf("opencode-v2 reviewer: encode inline config: %w", err)
	}
	return string(data), nil
}

// OpenCode 2 resolves ordered rules by the last match. The catch-all therefore
// comes first, followed only by the inspection and reporting exceptions AO's
// reviewer task requires. Because these rules belong to the selected agent,
// they are evaluated after caller/project global rules and cannot inherit a
// saved broad approval from that agent's existing config.
func reviewerPermissions(taskPromptRoot string) []permissionRule {
	rules := []permissionRule{
		{Action: "*", Resource: "*", Effect: "deny"},
		{Action: "read", Resource: "*", Effect: "allow"},
		{Action: "glob", Resource: "*", Effect: "allow"},
		{Action: "grep", Resource: "*", Effect: "allow"},
	}
	if taskPromptRoot != "" {
		rules = append(rules, permissionRule{
			Action:   "external_directory",
			Resource: filepath.ToSlash(filepath.Join(taskPromptRoot, "**")),
			Effect:   "allow",
		})
	}
	// OpenCode 2's shell scanner checks each command node separately (a pipeline
	// is split, and a redirected command's resource includes its redirect), so
	// every rule below matches a single command, never a whole pipeline.
	for _, resource := range []string{
		"gh api repos/*",
		"gh pr view",
		"gh pr view *",
		"git diff",
		"git diff *",
		"git log",
		"git log *",
		"git show",
		"git show *",
		"git status",
		"git status *",
		"git branch",
		"git branch -a",
		"git branch --all",
		"git branch -r",
		"git branch --remotes",
		"git branch -v",
		"git branch -vv",
		"git branch -av",
		"git branch -avv",
		"git branch --list",
		"git remote",
		"git remote -v",
		"git remote --verbose",
		"git merge-base *",
		"git rev-parse *",
		"ls",
		"ls *",
		"grep *",
		"head",
		"head *",
		"ao review submit *",
	} {
		rules = append(rules, permissionRule{Action: "shell", Resource: resource, Effect: "allow"})
	}
	// Later rules win, so the mutating shapes below override the broad allows
	// above. Any gh api flag is denied (a positive shape, not a flag blocklist);
	// only the review-submission endpoint is re-allowed afterwards.
	for _, resource := range []string{
		"gh api -*",
		"gh api * -*",
		"gh api *>*",
		"git *>*",
		"ao review submit *>*",
		"gh api *<*",
		"git *<*",
		"ao review submit *<*",
		"gh api *|*",
		"git *|*",
		"ao review submit *|*",
		"gh api *;*",
		"git *;*",
		"ao review submit *;*",
		"gh api *&*",
		"git *&*",
		"ao review submit *&*",
		"gh api *`*",
		"git *`*",
		"ao review submit *`*",
		"gh api *$(*",
		"git *$(*",
		"ao review submit *$(*",
		"git diff *--output*",
		"git log *--output*",
		"git show *--output*",
		"git diff *--ext-diff*",
		"git log *--ext-diff*",
		"git show *--ext-diff*",
		"git diff *--textconv*",
		"git log *--textconv*",
		"git show *--textconv*",
		"gh pr view *-w*",
		"gh pr view *-c*w*",
	} {
		rules = append(rules, permissionRule{Action: "shell", Resource: resource, Effect: "deny"})
	}
	// New inspection commands must not enable redirection, command substitution,
	// or a compound shell resource. OpenCode checks pipeline nodes individually;
	// grep/head are useful there without allowing a mutating downstream node.
	for _, prefix := range []string{"gh pr view", "ls", "grep", "head"} {
		for _, operator := range []string{">", "<", "|", ";", "&", "`", "$(", "\n", "\r"} {
			rules = append(rules, permissionRule{Action: "shell", Resource: prefix + " *" + operator + "*", Effect: "deny"})
		}
	}
	for _, resource := range []string{
		"gh api --method POST repos/*/pulls/*/reviews --input -",
		"gh api --method POST repos/*/pulls/*/reviews --input - --jq '.id'",
		"printf '%s' '*'",
	} {
		rules = append(rules, permissionRule{Action: "shell", Resource: resource, Effect: "allow"})
	}
	for _, resource := range []string{
		"printf '%s' '*' *>*",
		"printf '%s' '*' *<*",
		"printf '%s' '*' *|*",
		"printf '%s' '*' *;*",
		"printf '%s' '*' *&*",
	} {
		rules = append(rules, permissionRule{Action: "shell", Resource: resource, Effect: "deny"})
	}
	return rules
}
