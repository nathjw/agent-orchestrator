package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/gob"
	"errors"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Only the trusted journal uses gob. In particular a model record with keys
// Kind, ID and Fields must never deserialize as a daemon-issued Ref.
func init() {
	gob.Register(flow.Ref{})
	gob.Register(flow.Record{})
	gob.Register([]any{})
}
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	err := gob.NewEncoder(&b).Encode(v)
	return b.Bytes(), err
}
func decode(b []byte, out any) error { return gob.NewDecoder(bytes.NewReader(b)).Decode(out) }
func hash(b []byte) string           { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Gob coalesces zero-length slices with nil. Restore empty workflow lists
// before hashing inputs. Absence is the untyped nil interface.
func restore(v any) any {
	switch x := v.(type) {
	case flow.Record:
		for k, item := range x {
			x[k] = restore(item)
		}
	case []any:
		if x == nil {
			return []any{}
		}
		for i, item := range x {
			x[i] = restore(item)
		}
	case flow.Ref:
		restore(x.Fields)
	}
	return v
}
func restoreInput(in *flow.RecordedInput) {
	for i, f := range in.Facts {
		in.Facts[i].Value = restore(f.Value)
	}
	for i, r := range in.Responses {
		in.Responses[i].Result = restore(r.Result)
	}
}
func checkpoint(r gen.WorkflowRun) (flow.RunState, error) {
	var s flow.RunState
	if err := decode(r.Checkpoint, &s); err != nil {
		return s, err
	}
	if s.Run != r.ID || s.Plan != r.Snapshot {
		return s, ErrStale
	}
	restore(s.Inputs)
	restore(s.Preparation)
	restore(s.Context)
	restore(s.Results)
	restore(s.Outputs)
	for _, frame := range s.Frames {
		restore(frame)
	}
	for k, o := range s.Facts {
		o.Value = restore(o.Value)
		s.Facts[k] = o
	}
	for _, e := range s.Pending {
		restore(e.Inputs)
	}
	for k, r := range s.Replies {
		r.Result = restore(r.Result)
		s.Replies[k] = r
	}
	return s, nil
}

func plan(ctx context.Context, q *gen.Queries, digest string) (flow.Plan, error) {
	raw, err := q.WorkflowGraph(ctx, digest)
	if err != nil {
		return flow.Plan{}, err
	}
	return flow.Recompile(raw, digest)
}

// Pin is supplied by the trusted artifact reader. The store validates the
// version and producing task in the transaction that first exposes the ref.
type Pin struct {
	internal bool
	Artifact string
	Session  domain.SessionID
	Version  int64
	Content  []byte
}

func (p Pin) Ref() flow.Ref {
	return flow.Ref{Kind: "Artifact", ID: fmt.Sprintf("%s/%s/%d/%s", p.Session, p.Artifact, p.Version, hash(p.Content))}
}

func seal(ctx context.Context, q *gen.Queries, r gen.WorkflowRun, pins []Pin, values ...any) error {
	for _, p := range pins {
		if len(p.Content) > attachmentstore.MaxFileBytes {
			return errors.New("workflow artifact too large")
		}
		if p.internal {
			if string(p.Session) != r.Root || p.Version != 1 {
				return ErrStale
			}
			if err := q.PinWorkflowOutput(ctx, gen.PinWorkflowOutputParams{RunID: r.ID, Ref: p.Ref().ID, Artifact: p.Artifact, Session: r.Root, Path: p.Artifact, Version: p.Version, Sha: hash(p.Content), Content: p.Content}); err != nil {
				return err
			}
			continue
		}
		n, err := q.PinWorkflowArtifact(ctx, gen.PinWorkflowArtifactParams{RunID: r.ID, Root: sql.NullString{String: r.Root, Valid: true}, Ref: p.Ref().ID, Artifact: p.Artifact, Session: p.Session, Version: p.Version, Sha: hash(p.Content), Size: int64(len(p.Content)), Content: p.Content})
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("missing artifact version %s", p.Ref().ID)
		}
	}
	return verifyPins(ctx, q, r.ID, values)
}

func verifyPins(ctx context.Context, q *gen.Queries, run string, values any) error {
	var verify func(any) error
	verify = func(value any) error {
		switch x := value.(type) {
		case flow.Ref:
			if x.Kind == "Artifact" {
				_, err := readPin(ctx, q, run, x.ID)
				return err
			}
			return verify(x.Fields)
		case flow.Record:
			for _, v := range x {
				if err := verify(v); err != nil {
					return err
				}
			}
		case []any:
			for _, v := range x {
				if err := verify(v); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return verify(values)
}

func readPin(ctx context.Context, q *gen.Queries, id, ref string) ([]byte, error) {
	pin, err := q.WorkflowPin(ctx, gen.WorkflowPinParams{RunID: id, Ref: ref})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("missing pinned artifact: %w", err)
	}
	if err != nil {
		return nil, fmt.Errorf("artifact %s: %w", ref, err)
	}
	if len(pin.Content) > attachmentstore.MaxFileBytes {
		return nil, errors.New("workflow artifact too large")
	}
	if hash(pin.Content) != pin.Sha || !strings.HasSuffix(ref, "/"+pin.Sha) {
		return nil, fmt.Errorf("damaged artifact %s", ref)
	}
	return pin.Content, nil
}
