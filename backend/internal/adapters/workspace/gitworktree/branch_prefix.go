package gitworktree

import (
	"context"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// resolveGeneratedBranch checks every repository before creating refs. Git cannot
// create main/task/root while main exists; suffixing root does not resolve that
// parent conflict. Known remote ancestors also block publication; use the same
// conservative all-remote check as other generated-branch collisions. Keep
// explicit branch policy outside this opt-in fallback.
func (w *Workspace) resolveGeneratedBranch(ctx context.Context, repos []string, branch, fallback string) (string, error) {
	candidates := []string{branch}
	if fallback != branch {
		candidates = append(candidates, fallback)
	}
	refsByRepo := make(map[string]map[string]string, len(repos))
	for _, repo := range repos {
		refs, err := w.branchConflictRefs(ctx, repo, true)
		if err != nil {
			return "", err
		}
		refsByRepo[repo] = refs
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
				if ref, exists := refsByRepo[repo][parent]; exists {
					conflictRepo, conflictRef = repo, ref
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
	return "", fmt.Errorf("%w: generated branch namespace is blocked by local or remote branch %q in %q; choose a different project session prefix", ports.ErrWorkspaceBranchInvalid, conflictRef, conflictRepo)
}

// branchConflictRefs maps complete branch names to their local or
// remote-tracking refs. Match whole names, not suffixes: origin/release/dev must
// not block dev/task. Symbolic remote HEAD aliases are not published branches.
func (w *Workspace) branchConflictRefs(ctx context.Context, repo string, includeRemotes bool) (map[string]string, error) {
	args := []string{"-C", repo, "for-each-ref", "--format=%(refname)%00%(symref)", "refs/heads"}
	var remotes []string
	if includeRemotes {
		remoteOutput, err := w.run(ctx, w.binary, "-C", repo, "remote")
		if err != nil {
			return nil, fmt.Errorf("gitworktree: list remotes: %w", err)
		}
		remotes = strings.Fields(string(remoteOutput))
		args = append(args, "refs/remotes")
	}
	output, err := w.run(ctx, w.binary, args...)
	if err != nil {
		return nil, fmt.Errorf("gitworktree: list branch namespace conflicts: %w", err)
	}
	refs := make(map[string]string)
	for _, line := range strings.Split(string(output), "\n") {
		ref, symbolic, _ := strings.Cut(line, "\x00")
		if branch, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
			refs[branch] = ref
			continue
		}
		if symbolic != "" {
			continue
		}
		for _, remote := range remotes {
			if branch, ok := strings.CutPrefix(ref, "refs/remotes/"+remote+"/"); ok {
				refs[branch] = ref
			}
		}
	}
	return refs, nil
}
