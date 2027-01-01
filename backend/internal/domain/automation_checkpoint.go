package domain

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"unicode/utf8"
)

const MaxCheckpointBytes = 256 << 10

// ErrCheckpointMissing means the selected pin is absent or failed verification.
// Storage and cancellation errors are returned separately so claims can retry.
var ErrCheckpointMissing = errors.New("checkpoint file missing or invalid")

// A run consumes the files selected at claim. Outputs identify the exact
// registrations, including candidates that never became the current head.
type CheckpointManifest struct {
	Name       string          `json:"name"`
	Generation int64           `json:"generation"`
	Status     string          `json:"status"`
	Inputs     []CheckpointRef `json:"inputs,omitempty"`
	Outputs    []CheckpointRef `json:"outputs,omitempty"`
}

type CheckpointRef struct {
	Name       string          `json:"name"`
	RunID      AutomationRunID `json:"runId"`
	SessionID  SessionID       `json:"sessionId"`
	ArtifactID string          `json:"artifactId"`
	Version    int64           `json:"version"`
	SHA256     string          `json:"sha256"`
	Size       int64           `json:"size"`
}

type CheckpointPin struct {
	Ref     CheckpointRef
	Content []byte
}

func (r CheckpointRef) Matches(data []byte) bool {
	return len(data) > 0 && len(data) <= MaxCheckpointBytes && int64(len(data)) == r.Size &&
		utf8.Valid(data) && !bytes.ContainsRune(data, 0) && fmt.Sprintf("%x", sha256.Sum256(data)) == r.SHA256
}
