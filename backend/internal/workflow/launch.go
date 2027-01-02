package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ResolveImplementation binds only the host-authorised lead.
func ResolveImplementation(ref, harness, model, effort, permissions string, queued, merge bool) (domain.WorkflowLaunch, error) {
	return (Selection{Ref: ref, Task: domain.TaskImplementation, Harness: harness, Model: model,
		Effort: effort, Permissions: permissions, Queued: queued, Merge: merge}).Resolve(Builtins())
}

// Recompile validates the stored graph independently of the current catalogue.
func Recompile(raw, approved string) (Plan, error) {
	snap, err := verifiedSnapshot(raw, approved)
	if err != nil {
		return Plan{}, err
	}
	p, err := compile(snap.Root, snap.Sources, snap.Registry, true)
	if err != nil {
		return p, err
	}
	if p.Digest() != approved {
		return Plan{}, errors.New("workflow digest mismatch")
	}
	return p, nil
}

// PinnedImplementation also checks the approved lane contract before provisioning.
func PinnedImplementation(raw, digest, ref string, queued, merge bool) (Plan, error) {
	p, err := Recompile(raw, digest)
	if err != nil {
		return Plan{}, err
	}
	return p.checkPinned(ref, queued, merge)
}

// LoadPinned shares only the immutable compiled graph. The caller still
// reads the current bytes and checks the owner's contract on every poll.
func (cache *InspectionPlans) LoadPinned(raw, digest, ref string) (Plan, error) {
	return cache.Load(raw, digest).checkPinned(ref, false, false)
}

func (p Plan) checkPinned(ref string, queued, merge bool) (Plan, error) {
	if p.snapshot.Root != ref || ref == "" {
		return Plan{}, errors.New("workflow reference mismatch")
	}
	if p.Planning() {
		if queued && (merge || p.snapshot.Registry.RequiredType != "Acceptance") {
			return Plan{}, errors.New("invalid Planning policy")
		}
		return p, nil
	}
	if _, err := p.ImplementationRoute(); err != nil {
		return Plan{}, err
	}
	if queued {
		name, kind := p.GuardedSignal()
		if merge && (name != "merged" || kind != "MergeProof") || !merge && (name != "ready" || kind != "ReadyProof") {
			return Plan{}, errors.New("workflow delivery contract mismatch")
		}
	}
	return p, nil
}

func verifiedSnapshot(raw, approved string) (Snapshot, error) {
	var snap Snapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return Snapshot{}, err
	}
	if snap.Version != ReducerVersion {
		return Snapshot{}, fmt.Errorf("unsupported workflow reducer %d", snap.Version)
	}
	if strings.TrimSpace(raw) != canonical(snap) || digest(snap) != approved {
		return Snapshot{}, errors.New("workflow digest mismatch")
	}
	return snap, nil
}

// ForRoot applies the launch default after the caller has resolved the project,
// saved settings and per-launch overrides. It is never a read-time default.
// Continuations must use their approved snapshot instead.
func (s Selection) ForRoot(kind domain.SessionKind, parent domain.SessionID) (Selection, error) {
	if kind != domain.KindWorker || parent != "" {
		if s.Ref != "" {
			return s, domain.ErrTaskTypeIneligible
		}
		return s, nil
	}
	if s.Task.WithDefault() == domain.TaskImplementation && s.Ref == "" {
		s.Ref = domain.ImplementationWorkflow
	}
	return s, s.Task.ValidateWorkflow(s.Ref)
}
