package workflow

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// A new observation cannot repair an invalid selection at the same
// immutable head. Git I/O and provider failures remain retryable.
var errSelection = errors.New("workflow input blocked")

func selectionError(reason string) error { return fmt.Errorf("%w: %s", errSelection, reason) }

const (
	maxSourceFile  = 256 << 10
	maxSourceBytes = 1 << 20
)

type sourceEvidence struct {
	Repository string            `json:"repository"`
	Commit     string            `json:"commit"`
	Diff       string            `json:"diff,omitempty"`
	Omitted    map[string]string `json:"omitted,omitempty"`
}

type sourceBundle struct {
	sourceEvidence
	Files map[string]string `json:"files"`
}

// Monitoring cycles inherit the previously authorised inputs with the
// settled preparation. They must not capture today's checkout instead.
func (a *Implementation) bindDesignSource(ctx context.Context, l *Launch) error {
	if !l.Plan.Planning() && l.Context["assign"] == false && (l.Epoch > 1 || l.Cycle > 0) {
		err := a.Coordinator.Store.WorkflowWrite(ctx, l.Root, func(q *gen.Queries) error {
			id, err := q.PriorWorkflowRun(ctx, gen.PriorWorkflowRunParams{Root: string(l.Root), Snapshot: l.Plan.Digest()})
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			row, err := q.GetWorkflowRun(ctx, id)
			if err != nil {
				return err
			}
			previous, err := checkpoint(row)
			if err != nil {
				return err
			}
			ref, ok := previous.Context["source"].(flow.Ref)
			if !ok || ref.Kind != "Snapshot" {
				return ErrStale
			}
			l.Context["source"] = ref
			return nil
		})
		if err != nil || l.Context["source"] != nil {
			return err
		}
	}
	pin, err := a.designSource(ctx)
	if err != nil {
		return err
	}
	l.Pins = append(l.Pins, pin)
	l.Context["source"] = flow.Ref{Kind: "Snapshot", ID: pin.Ref().ID}
	return nil
}

func (a *Implementation) designSource(ctx context.Context) (Pin, error) {
	scope := a.Plan.DesignSource()
	repo, err := a.repository(ctx, scope.Repository, "")
	if err != nil {
		return Pin{}, err
	}
	b, err := gitOutput(ctx, repo.dir, 128, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Pin{}, fmt.Errorf("cannot pin design HEAD in %s: %w", repo.name, err)
	}
	sha := strings.TrimSpace(string(b))
	return a.selectSource(ctx, repo, scope, "design-"+a.Run.ID, sha, "", Pin{})
}

func (a *Implementation) selectSource(ctx context.Context, repo repository, scope flow.SourceSelection, key, sha, base string, diff Pin) (Pin, error) {
	if !commit.MatchString(sha) {
		return Pin{}, errors.New("expected a full source commit ID")
	}
	if len(scope.Required) == 0 {
		// Compatibility for small single-repository designs. PR passes
		// default to the changed paths still present at the selected head.
		args := []string{"ls-tree", "-r", "-z", "--name-only", sha}
		if base != "" {
			args = []string{"diff", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none", "--diff-filter=d", "--name-only", "-z", base, sha, "--"}
		}
		b, err := repo.objects(ctx, flow.MaxSourcePaths*513, args...)
		if err != nil {
			return Pin{}, fmt.Errorf("cannot enumerate %s at %s, set sourceScope to select files: %w", repo.name, sha, err)
		}
		if len(b) == 0 {
			return Pin{}, selectionError("no source paths at selected commit; set sourceScope to select required files")
		}
		scope.Required = strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
		if len(scope.Required) > flow.MaxSourcePaths {
			return Pin{}, selectionError("more than 64 source paths; set sourceScope to select required files")
		}
	}
	out := sourceBundle{sourceEvidence: sourceEvidence{Repository: repo.name, Commit: sha, Omitted: map[string]string{}}, Files: map[string]string{}}
	remaining := maxSourceBytes
	if base != "" {
		out.Diff = diff.Ref().ID
		// Leave space for the pinned diff (including JSON escaping) and
		// the head, references and omission diagnostics in the assignment.
		encoded, _ := json.Marshal(string(diff.Content))
		remaining = min(remaining, maxContext-len(encoded)-(64<<10))
		if remaining <= 0 {
			return Pin{}, selectionError("encoded review diff leaves no reader context for source; reduce the PR size")
		}
	}
	for group, paths := range [][]string{scope.Required, scope.Optional} {
		for _, name := range paths {
			raw, err := repo.file(ctx, sha, name)
			if err == nil {
				// Include JSON quoting in the source budget.
				encoded, _ := json.Marshal(map[string]string{name: string(raw)})
				if len(encoded) > remaining {
					err = selectionError("exceeds source budget (1 MiB or remaining review context)")
				} else {
					remaining -= len(encoded)
					out.Files[name] = string(raw)
				}
			}
			if err != nil {
				if group == 0 {
					return Pin{}, fmt.Errorf("required source %s:%q at %s: %w", repo.name, name, sha, err)
				}
				out.Omitted[name] = err.Error()
			}
		}
	}
	b, err := json.Marshal(out)
	return Pin{Session: a.Run.Root, Artifact: "source-" + key, Version: 1, Content: b, internal: true}, err
}

func (r repository) checkBoundary(name string) error {
	for _, child := range r.children {
		if name == child || strings.HasPrefix(name, child+"/") {
			return selectionError("path crosses a registered repository boundary")
		}
	}
	return nil
}

func (r repository) file(ctx context.Context, sha, name string) ([]byte, error) {
	if !flow.ValidSourcePath(name) {
		return nil, selectionError("invalid repository-relative path")
	}
	if err := r.checkBoundary(name); err != nil {
		return nil, err
	}
	// Literal, NUL-delimited tree lookup. Never resolve a symlink or
	// submodule, run a checkout filter or read an untracked path.
	entry, err := r.objects(ctx, 1024, "ls-tree", "-z", sha, "--", name)
	if err != nil {
		return nil, err
	}
	meta, path, ok := strings.Cut(string(entry), "\t")
	if !ok || path != name+"\x00" {
		return nil, selectionError("missing committed file")
	}
	fields := strings.Fields(meta)
	if len(fields) != 3 || (fields[0] != "100644" && fields[0] != "100755") || fields[1] != "blob" || !commit.MatchString(fields[2]) {
		return nil, selectionError("expected regular file, not directory, symlink or submodule")
	}
	b, err := r.objects(ctx, maxSourceFile, "cat-file", "blob", fields[2])
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil, selectionError("binary or non-UTF-8 file")
	}
	return b, nil
}
