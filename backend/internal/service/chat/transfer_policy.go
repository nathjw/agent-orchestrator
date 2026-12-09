package chat

import (
	"encoding/json"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// A replacement must restore both transport and controller policy from the same
// durable branch. Remembering only its model lock or only its native ID is unsafe.
type transferPolicy struct {
	full   bool
	digest string
	model  string
}

func transferPolicyForBranch(branch domain.ConversationBranch, providerID, model string) (transferPolicy, error) {
	if branch.Strategy != domain.ConversationBranchStrategyFullTransfer {
		return transferPolicy{}, nil
	}
	var binding ports.ConversationSeed
	if json.Unmarshal([]byte(branch.TransferManifest), &binding) != nil || binding.NativeID != providerID || len(binding.BundleDigest) != 64 || model == "" {
		return transferPolicy{}, errors.New("full transfer durable manifest binding missing")
	}
	return transferPolicy{full: true, digest: binding.BundleDigest, model: model}, nil
}

func (p transferPolicy) initializeController(controller *Controller) {
	if p.full {
		controller.fullTransferModel = p.model
	}
}
