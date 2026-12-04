package gitworktree

import (
	"context"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// resolveGeneratedBranch checks every repository before creating refs. Git cannot
// create main/task/root while main exists; suffixing root does not resolve that
// parent conflict. Keep explicit branch policy outside this opt-in fallback.
func (w *Workspace) resolveGeneratedBranch(ctx context.Context, repos []string, branch, fallback string) (string, error) {
	candidates := []string{branch}
	if fallback != branch {
		candidates = append(candidates, fallback)
	}
	var conflictRepo, conflictRef string
	for _, candidate := range candidates {
		if err := w.validateBranch(ctx, repos[0], candidate); err != nil {
			return "", err
		}
		conflictRef = ""
		for _, repo := range repos {
			parts := strings.Split(candidate, "/")
			for i := 1; i < len(parts); i++ {
				parent := strings.Join(parts[:i], "/")
				exists, err := w.refExists(ctx, repo, "refs/heads/"+parent)
				if err != nil {
					return "", err
				}
				if exists {
					conflictRepo, conflictRef = repo, parent
					break
				}
			}
			if conflictRef != "" {
				break
			}
		}
		if conflictRef == "" {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%w: generated branch namespace is blocked by local branch %q in %q; choose a different project session prefix", ports.ErrWorkspaceBranchInvalid, conflictRef, conflictRepo)
}
