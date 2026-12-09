// Package deepseekharness runs independent reviews through DSH's native ACP Chat.
package deepseekharness

import (
	"context"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Reviewer binds the review lifecycle to native DSH Chat.
type Reviewer struct{}

// New returns the DeepSeek reviewer adapter.
func New() *Reviewer { return &Reviewer{} }

// Harness returns the reviewer registry identity.
func (*Reviewer) Harness() domain.ReviewerHarness { return domain.ReviewerDeepSeek }

// ReviewChatHarness selects the native ACP driver.
func (*Reviewer) ReviewChatHarness() domain.AgentHarness { return domain.HarnessDeepSeek }

var _ ports.Reviewer = (*Reviewer)(nil)
var _ ports.ReviewerChatProfile = (*Reviewer)(nil)
var _ ports.ReviewerRestorer = (*Reviewer)(nil)
var _ ports.ReviewerCanceller = (*Reviewer)(nil)

// ReviewCommand rejects Terminal: its worker bridge does not enforce the reviewer policy. Fail closed
// if Chat is unavailable or a caller explicitly requests Terminal.
func (*Reviewer) ReviewCommand(ctx context.Context, _ ports.ReviewInvocation) (ports.ReviewCommandSpec, error) {
	if err := ctx.Err(); err != nil {
		return ports.ReviewCommandSpec{}, err
	}
	return ports.ReviewCommandSpec{}, fmt.Errorf("%w: DeepSeek reviewer requires Chat", ports.ErrChatUnsupported)
}

// ReviewRestoreCommand rejects Terminal restoration; Chat owns native recovery.
func (r *Reviewer) ReviewRestoreCommand(ctx context.Context, inv ports.ReviewInvocation) (ports.ReviewCommandSpec, bool, error) {
	cmd, err := r.ReviewCommand(ctx, inv)
	return cmd, false, err
}

// ReviewMessage preserves the centrally authored review task.
func (*Reviewer) ReviewMessage(ctx context.Context, inv ports.ReviewInvocation) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return inv.Prompt, nil
}

// ReviewCancel supplies the terminal interruption fallback. Chat uses the shared persistent ACP host lifecycle.
// This fallback cannot launch a worker bridge.
func (*Reviewer) ReviewCancel(ctx context.Context) (ports.ReviewCancelSpec, error) {
	if err := ctx.Err(); err != nil {
		return ports.ReviewCancelSpec{}, err
	}
	return ports.ReviewCancelSpec{Mode: ports.ReviewCancelInterrupt, Interrupts: 2}, nil
}
