package domain

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxCheckpointBytes = 256 << 10

// ErrCheckpointMissing means the selected pin is absent or failed verification.
// Storage and cancellation errors are returned separately so claims can retry.
var ErrCheckpointMissing = errors.New("checkpoint missing or invalid")

var (
	ErrCheckpointCompacted = fmt.Errorf("%w: provider compacted the conversation", ErrCheckpointMissing)
	ErrCheckpointRerouted  = fmt.Errorf("%w: provider rerouted the turn", ErrCheckpointMissing)
)

// CheckpointLoginFingerprint binds the fresh account observation and the
// live provider check without recording the email in the run.
func CheckpointLoginFingerprint(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return ""
	}
	return CheckpointDigest(email)
}

func CheckpointDigest(text string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
}

// ExtendCheckpointHistory binds each exchange to the ordered history that
// preceded it. The full answer digest survives truncation of the run receipt.
func ExtendCheckpointHistory(previous, prompt, answerDigest string) string {
	return CheckpointDigest(previous + ":" + CheckpointDigest(prompt) + ":" + answerDigest)
}

// A claim selects conversation and file inputs independently. Outputs are
// candidates until the run and its generation commit together.
type CheckpointManifest struct {
	Compaction         *CheckpointCompaction      `json:"compaction,omitempty"`
	ConversationInput  *ConversationCheckpointRef `json:"conversationInput,omitempty"`
	ConversationOutput *ConversationCheckpointRef `json:"conversationOutput,omitempty"`
	Name               string                     `json:"name"`
	Generation         int64                      `json:"generation"`
	Status             string                     `json:"status"`
	Inputs             []CheckpointRef            `json:"inputs,omitempty"`
	Outputs            []CheckpointRef            `json:"outputs,omitempty"`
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

// ConversationCheckpointRef names the single committed turn. Native thread handles
// and login evidence stay private to storage and the provider launch.
type ConversationCheckpointRef struct {
	ProviderTurnID string          `json:"providerTurnId"`
	TurnCount      int             `json:"turnCount"`
	RunID          AutomationRunID `json:"runId"`
	SessionID      SessionID       `json:"sessionId"`
	TurnID         string          `json:"turnId"`
	Driver         AgentHarness    `json:"driver"`
	AccountID      string          `json:"accountId"`
	Model          string          `json:"model"`
}

type ConversationBinding struct {
	InputHistoryDigest     string
	ProviderConversationID string
	AccountID              string
	Identity               string
	Model                  string
}

type ConversationSource struct {
	HistoryDigest string
	TurnCount     int
	ConversationBinding
	ProviderTurnID string
}

// CheckpointCompaction is the receipt for one operation on a candidate.
// A start acknowledgement alone leaves the operation compacting.
type CheckpointCompaction struct {
	OperationID    string     `json:"operationId,omitempty"`
	Recovered      bool       `json:"recovered,omitempty" description:"Verified directly on the surviving provider after losing the controller."`
	Status         string     `json:"status" enum:"requested,compacting,compacted,failed"`
	StartedAt      *time.Time `json:"startedAt,omitempty"`
	ProviderTurnID string     `json:"providerTurnId,omitempty"`
}

// CompactionTarget is internal. The native handle and login never enter API receipts.
type CompactionTarget struct {
	OperationID, ConversationID, BranchID string
	CompletedTurnID                       string // set only for a projected marker and successful completion
	Source                                ConversationSource
}

// ExtendCheckpointCompaction authenticates the position of a native
// compaction boundary in the sequence of retained exchanges.
func ExtendCheckpointCompaction(previous, nativeTurnID string) string {
	return CheckpointDigest(previous + ":compaction:" + nativeTurnID)
}

// CodexNativeTurnID strips the "codex:<len>:<scope>" prefix AO adds to Codex
// turn ids, giving the id Codex knows.
func CodexNativeTurnID(id string) string {
	rest, ok := strings.CutPrefix(id, "codex:")
	if !ok {
		return id
	}
	lengthText, rest, ok := strings.Cut(rest, ":")
	if !ok {
		return id
	}
	length, err := strconv.Atoi(lengthText)
	if err != nil || length < 0 || length >= len(rest) {
		return id
	}
	return rest[length:]
}
