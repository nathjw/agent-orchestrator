// Package opencodev2 adapts the OpenCode 2 worker for read-only code reviews.
package opencodev2

import (
	"context"
	"fmt"
	"strings"
	"time"

	workeragent "github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/opencodev2"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/reviewer/agentrestore"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/reviewer/opencodev2policy"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

const configContentPrefix = "OPENCODE_CONFIG_CONTENT="

// Reviewer is the OpenCode 2 code-review adapter.
type Reviewer struct {
	agent ports.Agent
}

// New builds the OpenCode 2 reviewer adapter.
func New() *Reviewer {
	return &Reviewer{agent: workeragent.New()}
}

var _ ports.Reviewer = (*Reviewer)(nil)
var _ ports.ReviewerCanceller = (*Reviewer)(nil)
var _ ports.ReviewerRestorer = (*Reviewer)(nil)
var _ ports.ReviewerChatProfile = (*Reviewer)(nil)

// ReviewChatHarness selects the same native major-two ACP driver as task Chat.
func (*Reviewer) ReviewChatHarness() domain.AgentHarness { return domain.HarnessOpenCodeV2 }

// Harness identifies this reviewer in the reviewer registry.
func (r *Reviewer) Harness() domain.ReviewerHarness {
	return domain.ReviewerOpenCodeV2
}

// InvalidateBinaryResolution forgets the worker plugin's cached executable, so
// the next review runs the release an install just switched to.
func (r *Reviewer) InvalidateBinaryResolution() {
	if invalidator, ok := r.agent.(ports.AgentBinaryResolutionInvalidator); ok {
		invalidator.InvalidateBinaryResolution()
	}
}

// ReviewCommand applies AO's restricted default or the explicitly selected
// reviewer approval posture to the native worker command.
func (r *Reviewer) ReviewCommand(ctx context.Context, inv ports.ReviewInvocation) (ports.ReviewCommandSpec, error) {
	argv, err := r.agent.GetLaunchCommand(ctx, ports.LaunchConfig{
		Config:           inv.Config,
		SessionID:        inv.ReviewerID,
		WorkspacePath:    inv.WorkspacePath,
		Prompt:           inv.Prompt,
		SystemPrompt:     inv.SystemPrompt,
		SystemPromptFile: inv.SystemPromptFile,
		Permissions:      launchPermissions(inv.Config.Permissions),
	})
	if err != nil {
		return ports.ReviewCommandSpec{}, err
	}
	argv, content, err := applyReviewerPolicy(argv, inv.TaskPromptRoot, inv.Config.Permissions)
	if err != nil {
		return ports.ReviewCommandSpec{}, err
	}
	return ports.ReviewCommandSpec{
		Argv: argv,
		Env:  map[string]string{"OPENCODE_CONFIG_CONTENT": content},
	}, nil
}

// ReviewMessage returns the centrally-authored task for an existing pane.
func (r *Reviewer) ReviewMessage(_ context.Context, inv ports.ReviewInvocation) (string, error) {
	return inv.Prompt, nil
}

// ReviewRestoreCommand resumes the native conversation and reapplies the same
// final agent-level policy used for a fresh reviewer.
func (r *Reviewer) ReviewRestoreCommand(ctx context.Context, inv ports.ReviewInvocation) (ports.ReviewCommandSpec, bool, error) {
	cmd, ok, err := agentrestore.Command(ctx, r.agent, inv, agentrestore.Options{Permissions: launchPermissions(inv.Config.Permissions)})
	if err != nil || !ok {
		return cmd, ok, err
	}
	var content string
	cmd.Argv, content, err = applyReviewerPolicy(cmd.Argv, inv.TaskPromptRoot, inv.Config.Permissions)
	if err != nil {
		return ports.ReviewCommandSpec{}, false, err
	}
	cmd.Env = map[string]string{"OPENCODE_CONFIG_CONTENT": content}
	return cmd, true, nil
}

// ReviewCancel stops the active OpenCode turn while preserving its pane.
func (r *Reviewer) ReviewCancel(context.Context) (ports.ReviewCancelSpec, error) {
	return ports.ReviewCancelSpec{
		Mode:       ports.ReviewCancelInput,
		Inputs:     []string{"\x1b", "\x1b"},
		InputDelay: 150 * time.Millisecond,
	}, nil
}

// The default policy is applied last, but AcceptEdits makes even a direct
// invocation without standing instructions materialize its selected AO agent.
func launchPermissions(mode ports.PermissionMode) ports.PermissionMode {
	if opencodev2policy.Restricted(mode) {
		return ports.PermissionModeAcceptEdits
	}
	return mode
}

func applyReviewerPolicy(argv []string, taskPromptRoot string, mode ports.PermissionMode) ([]string, string, error) {
	for i, arg := range argv {
		if !strings.HasPrefix(arg, configContentPrefix) {
			continue
		}
		content, err := opencodev2policy.PrepareConfigContent(strings.TrimPrefix(arg, configContentPrefix), taskPromptRoot, mode)
		if err != nil {
			return nil, "", err
		}
		argv[i] = configContentPrefix + content
		return argv, content, nil
	}
	return nil, "", fmt.Errorf("opencode-v2 reviewer: worker command has no inline config")
}
