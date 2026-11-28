package catalogsync

import (
	"crypto/sha1" //nolint:gosec // A git object id is SHA-1 by definition; it names bytes, it does not protect them.
	"encoding/hex"
	"io"
	"strconv"

	"github.com/aoagents/agent-orchestrator/backend/internal/pricing"
)

// Catalog builds a runtime catalog from one copy of LiteLLM's price table, with every provider it prices: a harness can bill through any of them.
func Catalog(upstream []byte) (*pricing.Catalog, error) {
	generated, err := build(upstream)
	if err != nil {
		return nil, err
	}
	manifestBytes, err := canonicalJSON(generated.manifest)
	if err != nil {
		return nil, err
	}
	providers := make(map[string][]byte, len(generated.manifest.Providers))
	for _, ref := range generated.manifest.Providers {
		providers[ref.Path] = generated.blobs[ref.ProviderID]
	}
	return pricing.ParseCatalog(manifestBytes, providers)
}

func gitBlobID(contents []byte) string {
	sum := sha1.New() //nolint:gosec // See the import.
	_, _ = io.WriteString(sum, "blob "+strconv.Itoa(len(contents))+"\x00")
	_, _ = sum.Write(contents)
	return hex.EncodeToString(sum.Sum(nil))
}
