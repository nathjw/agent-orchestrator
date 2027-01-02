package usage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// A pass shares filenames across root and child lookups. Never retain a
// directory listing across hooks or passes: transcripts can appear or move.
type discoveryPass struct {
	*Collector
	codexFiles [][]string
}

func (c *Collector) discovery() *discoveryPass {
	return &discoveryPass{Collector: c}
}

func (c *discoveryPass) discoverCodexPath(ctx context.Context, nativeID, parentID string) (string, error) {
	if !nativeUsageIDPattern.MatchString(nativeID) {
		return "", nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.codexFiles == nil {
		var roots [][]string
		for _, root := range []struct{ dir, pattern string }{
			{c.roots.CodexSessions, filepath.Join("*", "*", "*", "*.jsonl")},
			{c.roots.CodexArchived, "*.jsonl"},
		} {
			if root.dir == "" {
				continue
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			paths, _ := filepath.Glob(filepath.Join(root.dir, root.pattern))
			roots = append(roots, paths)
		}
		c.codexFiles = roots
	}

	var newest string
	var modified time.Time
	for _, paths := range c.codexFiles {
		// Match the old *ID*.jsonl glob, including non-UUID and suffixed
		// names. The 128-candidate cap applies to matches in each root.
		matched := 0
		for _, path := range paths {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if !strings.Contains(strings.TrimSuffix(filepath.Base(path), ".jsonl"), nativeID) {
				continue
			}
			matched++
			if matched > 128 {
				break
			}
			// Files and symlink targets can change even within one pass.
			resolved, _, _, err := c.validateSourcePath(ctx, domain.HarnessCodex, path)
			if err != nil || !codexSessionMetaMatches(resolved, nativeID, parentID) {
				continue
			}
			if info, err := os.Stat(resolved); err == nil && (newest == "" || info.ModTime().After(modified)) {
				newest, modified = resolved, info.ModTime()
			}
		}
	}
	return newest, ctx.Err()
}
