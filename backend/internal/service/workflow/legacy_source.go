package workflow

import (
	"archive/tar"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Pre-selection runs bound $ctx.source to the session root's commit ID.
// Keep that exact reference in the journal and assignment. Once materialised,
// the compatibility pin is inherited by later cycles like other internal pins.
func (a *Implementation) legacyDesignFiles(ctx context.Context, sha string) (map[string]string, error) {
	if !a.Plan.NeedsSource() || len(a.Plan.DesignSource().Required) != 0 || !commit.MatchString(sha) {
		return nil, ErrStale
	}
	row, err := a.Coordinator.Store.WorkflowRun(ctx, a.Run.ID)
	if err != nil {
		return nil, err
	}
	state, err := checkpoint(row)
	if err != nil {
		return nil, err
	}
	ref, ok := state.Context["source"].(flow.Ref)
	if !ok || ref.Kind != "Snapshot" || ref.ID != sha || row.Root != string(a.Run.Root) || row.Snapshot != a.Plan.Digest() {
		return nil, ErrStale
	}
	b, err := a.legacyPin(ctx, "legacy-design/"+sha, sha, func() (repository, error) {
		repo, err := a.repository(ctx, domain.RootWorkspaceRepoName, "")
		if err != nil {
			return repository{}, err
		}
		if repo.dir != row.Checkout {
			return repository{}, errors.New("legacy design checkout differs from the saved session root")
		}
		return repo, nil
	})
	if err != nil {
		return nil, err
	}
	return decodeLegacyFiles(b)
}

func legacyReviewKey(pass, diff, sha string) string {
	return "legacy-review/" + flow.Identity(pass, diff, sha)
}

// Only reader preflight may recover a review archive. It is bound to the
// verified pass and comparison, independently of any design snapshot.
func (a *Implementation) legacyReviewFiles(ctx context.Context, pass, sha string, inputs flow.Record) (map[string]string, error) {
	diff, ok := inputs["diff"].(flow.Ref)
	if !ok || diff.Kind != "Artifact" {
		return nil, ErrStale
	}
	b, err := a.Coordinator.Artifact(ctx, a.Run, legacyReviewKey(pass, diff.ID, sha))
	if err != nil {
		return nil, fmt.Errorf("legacy review source unavailable: %w", err)
	}
	return decodeLegacyFiles(b)
}

func (a *Implementation) legacyPin(ctx context.Context, key, sha string, resolve func() (repository, error)) ([]byte, error) {
	b, err := a.Coordinator.Artifact(ctx, a.Run, key)
	if !errors.Is(err, sql.ErrNoRows) {
		return b, err
	}
	repo, err := resolve()
	if err != nil {
		return nil, err
	}
	files, err := repo.legacyArchive(ctx, sha)
	if err != nil {
		return nil, fmt.Errorf("legacy source commit %s: %w", sha, err)
	}
	content, err := json.Marshal(files)
	if err != nil {
		return nil, err
	}
	// Parallel readers may have raced the first read. Reuse the winner
	// without holding a SQLite writer during Git I/O.
	err = a.Coordinator.Store.WorkflowWrite(ctx, a.Run.Root, func(q *gen.Queries) error {
		existing, err := readPin(ctx, q, a.Run.ID, key)
		if !errors.Is(err, sql.ErrNoRows) {
			b = existing
			return err
		}
		b = content
		return q.PinWorkflowOutput(ctx, gen.PinWorkflowOutputParams{RunID: a.Run.ID, Ref: key, Artifact: key, Session: string(a.Run.Root), Path: key, Version: 1, Sha: hash(content), Content: content})
	})
	return b, err
}

func decodeLegacyFiles(b []byte) (map[string]string, error) {
	var files map[string]string
	if json.Unmarshal(b, &files) != nil || len(files) == 0 {
		return nil, errors.New("damaged legacy source pin")
	}
	return files, nil
}

// Only saved SHA references use the original archive attributes, text
// filtering and aggregate limits. Never apply new per-file selection caps
// to a correction of an already issued assignment.
func (r repository) legacyArchive(ctx context.Context, sha string) (map[string]string, error) {
	resolved, err := r.objects(ctx, 128, "rev-parse", "--verify", sha+"^{commit}")
	if err != nil || strings.TrimSpace(string(resolved)) != sha {
		return nil, errors.New("original source commit unavailable")
	}
	raw, err := r.objects(ctx, 2*maxContext, "archive", "--format=tar", sha)
	if err != nil {
		return nil, err
	}
	reader := tar.NewReader(bytes.NewReader(raw))
	remaining := int64(maxContext)
	files := map[string]string{}
	for {
		h, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		// Archive names are data, never pathspecs. Literal brackets and
		// other characters excluded by the new selector remain valid.
		if !fs.ValidPath(h.Name) || strings.Contains(h.Name, "\\") || strings.Contains("/"+strings.ToLower(h.Name)+"/", "/.git/") {
			return nil, errors.New("unsafe legacy source path")
		}
		if err := r.checkBoundary(h.Name); err != nil {
			return nil, err
		}
		remaining -= int64(len(h.Name)) + h.Size
		if remaining < 0 {
			return nil, errors.New("legacy source snapshot exceeds workflow context limit")
		}
		b, err := io.ReadAll(reader)
		if err != nil {
			return nil, err
		}
		if utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 {
			files[h.Name] = string(b)
		}
	}
	if len(files) == 0 {
		return nil, errors.New("empty legacy source snapshot")
	}
	return files, nil
}
