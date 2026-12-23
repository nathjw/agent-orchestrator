package workflow

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ResolveImplementation uses the ordinary compiler and an authorised role,
// without granting the caller any of the simulation registry's extra roles.
func ResolveImplementation(ref, harness, model, effort, permissions string, queued, merge bool) (domain.WorkflowLaunch, error) {
	if err := domain.TaskImplementation.ValidateWorkflow(ref); err != nil {
		return domain.WorkflowLaunch{}, err
	}
	reg := ImplementationRegistry()
	reg.BindLead(Role{Harness: harness, Model: cmp.Or(model, "default"), Effort: cmp.Or(effort, "default"), Instructions: "saved task instructions / " + permissions, Context: "selected", Isolated: true})
	if queued {
		reg.RequiredSignal, reg.RequiredType = "ready", "ReadyProof"
		if merge {
			reg.RequiredSignal, reg.RequiredType, reg.RequiredAction = "merged", "MergeProof", "ao.merge"
		}
	}
	p, err := Compile(ref, map[string]string{domain.ImplementationWorkflow: Implementation}, reg)
	if err != nil {
		return domain.WorkflowLaunch{}, err
	}
	if _, err = p.ImplementationRoute(); err != nil {
		return domain.WorkflowLaunch{}, err
	}
	return domain.WorkflowLaunch{Snapshot: p.Digest(), Graph: p.Snapshot()}, nil
}

// Recompile validates the stored graph independently of the current catalogue.
func Recompile(raw, digest string) (Plan, error) {
	var snap Snapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return Plan{}, err
	}
	if snap.Version != ReducerVersion {
		return Plan{}, fmt.Errorf("unsupported workflow reducer %d", snap.Version)
	}
	p, err := Compile(snap.Root, snap.Sources, snap.Registry)
	if err != nil {
		return p, err
	}
	if p.Digest() != digest {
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
	if p.snapshot.Root != ref || ref == "" {
		return Plan{}, errors.New("workflow reference mismatch")
	}
	if p.Planning() {
		if queued && (merge || p.snapshot.Registry.RequiredType != "Acceptance") {
			return Plan{}, errors.New("invalid Planning policy")
		}
		return p, nil
	}
	if _, err = p.ImplementationRoute(); err != nil {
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
