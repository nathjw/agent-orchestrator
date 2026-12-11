package claudecode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Resource bounds cause refusal, never a partial successful export.
const transferSourceLimit = 256 << 20
const transferRecordLimit = 32 << 20

type transferRecord struct {
	Type          string          `json:"type"`
	Subtype       string          `json:"subtype"`
	UUID          string          `json:"uuid"`
	Parent        string          `json:"parentUuid"`
	LogicalParent string          `json:"logicalParentUuid"`
	SessionID     string          `json:"sessionId"`
	CWD           string          `json:"cwd"`
	Timestamp     string          `json:"timestamp"`
	Sidechain     bool            `json:"isSidechain"`
	Summary       bool            `json:"isCompactSummary"`
	Omitted       bool            `json:"aoOmitted"`
	Index         *int            `json:"apiBlockIndex"`
	Attachment    json.RawMessage `json:"attachment"`
	Message       struct {
		ID         string          `json:"id"`
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content"`
		StopReason string          `json:"stop_reason"`
		Model      string          `json:"model"`
	} `json:"message"`
}

func transferError(format string, args ...any) error {
	return fmt.Errorf("Claude full transfer refused: "+format, args...)
}

// ExportConversation resolves only the bound account's native transcript. It
// never edits the source or searches another account when history is missing.
func (p *Plugin) ExportConversation(ctx context.Context, req ports.ConversationExportRequest) (ports.ConversationExport, error) {
	var out ports.ConversationExport
	if !filepath.IsAbs(req.ConfigDir) || !filepath.IsAbs(req.Workspace) {
		return out, transferError("absolute account and workspace binding required")
	}
	path := req.TranscriptPath
	if path == "" {
		located, found, err := p.LocateTranscript(ctx, req.NativeSessionRef)
		if err != nil {
			return out, err
		}
		if !found {
			return out, transferError("native transcript missing")
		}
		path = located
	}
	root, err := os.OpenRoot(req.ConfigDir)
	if err != nil {
		return out, err
	}
	defer func() { _ = root.Close() }()
	relative, err := filepath.Rel(req.ConfigDir, path)
	if err != nil {
		return out, err
	}
	f, err := root.Open(relative)
	if err != nil {
		return out, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return out, err
	}
	if !info.Mode().IsRegular() || info.Size() > transferSourceLimit {
		return out, transferError("source exceeds supported resource limit")
	}
	raw, err := io.ReadAll(io.LimitReader(f, transferSourceLimit+1))
	if err != nil {
		return out, err
	}
	if len(raw) > transferSourceLimit {
		return out, transferError("source exceeds supported resource limit")
	}
	out, err = exportClaudeLineage(ctx, raw, req)
	if err != nil {
		return out, err
	}
	// Re-read the same inode: an append or rewrite during capture is not settled.
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return out, err
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, transferSourceLimit+1))
	if err != nil {
		return out, err
	}
	current, statErr := root.Stat(relative)
	if statErr != nil || !os.SameFile(info, current) || n != int64(len(raw)) || hex.EncodeToString(hash.Sum(nil)) != out.Digest {
		return ports.ConversationExport{}, transferError("source changed while exporting")
	}
	return out, nil
}

func exportClaudeLineage(ctx context.Context, raw []byte, req ports.ConversationExportRequest) (ports.ConversationExport, error) {
	out, err := exportClaudeLineageChecked(ctx, raw, req)
	if err != nil && ctx.Err() == nil {
		err = fmt.Errorf("%w\n%s", err, scanClaudeTransferFailures(ctx, raw))
	}
	return out, err
}

func exportClaudeLineageChecked(ctx context.Context, raw []byte, req ports.ConversationExportRequest) (ports.ConversationExport, error) {
	out := ports.ConversationExport{Version: 1, Harness: domain.HarnessClaudeCode, NativeID: req.NativeSessionID, Workspace: req.Workspace, AccountRoot: req.ConfigDir}
	if len(raw) == 0 || raw[len(raw)-1] != '\n' || !utf8.Valid(raw) {
		return out, transferError("empty, torn or non-UTF-8 source")
	}
	sum := sha256.Sum256(raw)
	out.Digest = hex.EncodeToString(sum[:])
	out.RawSource = bytes.Clone(raw)
	nodes := map[string]transferRecord{}
	records := map[string][]byte{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 64<<10), transferRecordLimit)
	line := 0
	offset := 0
	for scanner.Scan() {
		line++
		// ScanLines strips CR in CRLF files; find the original byte boundary.
		offset += bytes.IndexByte(raw[offset:], '\n') + 1
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var r transferRecord
		if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
			return out, transferError("malformed record %d", line)
		}
		if !transferBookkeepingRecord(r.Type) || r.Omitted {
			out.HistoryBytes = offset
		}
		if r.Sidechain {
			continue
		} // Separate private subagent work is not parent context.
		if r.Omitted {
			return out, transferError("source contains omitted history")
		}
		switch {
		case transferLineageRecord(r.Type):
			if r.UUID == "" {
				return out, transferError("record %d has no lineage identity", line)
			}
			if previous, ok := records[r.UUID]; ok {
				if !bytes.Equal(previous, scanner.Bytes()) {
					return out, transferError("conflicting duplicate record %s", r.UUID)
				}
				continue
			}
			nodes[r.UUID] = r
			records[r.UUID] = bytes.Clone(scanner.Bytes())
			out.Leaf = r.UUID
		case transferBookkeepingRecord(r.Type):
			// Native bookkeeping retained in raw provenance, never target instructions.
		default:
			return out, transferError("unsupported record type %q", r.Type)
		}
	}
	if err := scanner.Err(); err != nil {
		return out, transferError("record read limit or malformed source: %v", err)
	}
	if out.Leaf == "" {
		return out, transferError("no active lineage")
	}
	var lineage []transferRecord
	seen := map[string]bool{}
	for id := out.Leaf; id != ""; {
		if seen[id] {
			return out, transferError("lineage cycle at %s", id)
		}
		seen[id] = true
		r, ok := nodes[id]
		if !ok {
			return out, transferError("missing ancestor %s", id)
		}
		lineage = append(lineage, r)
		id = r.Parent
		if id == "" {
			id = r.LogicalParent
		}
		if r.Subtype == "compact_boundary" && id == "" {
			return out, transferError("compaction ancestry is unavailable")
		}
	}
	slices.Reverse(lineage)
	own := false
	var stop string
	for _, r := range lineage {
		if r.SessionID == req.NativeSessionID && r.CWD == req.Workspace {
			own = true
		}
		if r.Summary && r.Parent == "" {
			return out, transferError("compaction summary has no proven ancestry")
		}
		if r.Type == "system" && !transferSystemSubtype(r.Subtype) {
			return out, transferError("unsupported system record %q", r.Subtype)
		}
		if r.Summary || r.Type == "system" || r.Type == "progress" {
			out.Provenance = append(out.Provenance, r.UUID)
			continue
		}
		if r.UUID == out.Leaf && (r.SessionID != req.NativeSessionID || r.CWD != req.Workspace) {
			return out, transferError("active leaf differs from selected task/account binding")
		}
		if r.Type == "attachment" {
			if err := transferAttachmentError(r.Attachment); err != nil {
				return out, fmt.Errorf("%w at record %s", err, r.UUID)
			}
			out.Provenance = append(out.Provenance, r.UUID)
			continue
		}
		if _, err := time.Parse(time.RFC3339Nano, r.Timestamp); err != nil {
			return out, transferError("missing or invalid timestamp at %s", r.UUID)
		}
		if r.Message.Role != r.Type {
			return out, transferError("message role mismatch at %s", r.UUID)
		}
		blocks, err := transferBlocks(r.Message.Content, r.Type)
		if err != nil {
			return out, err
		}
		id := r.UUID
		if r.Type == "assistant" {
			if r.Message.ID == "" {
				return out, transferError("assistant identity missing")
			}
			id = r.Message.ID
		}
		n := len(out.Messages)
		if n > 0 && r.Type == "assistant" && out.Messages[n-1].ID == id {
			m := &out.Messages[n-1]
			start := len(m.Blocks)
			if r.Index != nil {
				start = *r.Index
			}
			if start < 0 || start > len(m.Blocks) {
				return out, transferError("missing assistant blocks at %s", r.UUID)
			}
			for i, b := range blocks {
				at := start + i
				if at < len(m.Blocks) {
					a, _ := json.Marshal(m.Blocks[at])
					c, _ := json.Marshal(b)
					if !bytes.Equal(a, c) {
						return out, transferError("conflicting assistant block at %s", r.UUID)
					}
				} else {
					m.Blocks = append(m.Blocks, b)
				}
			}
			m.RecordIDs = append(m.RecordIDs, r.UUID)
		} else {
			if r.Index != nil && *r.Index != 0 {
				return out, transferError("assistant prefix missing at %s", r.UUID)
			}
			out.Messages = append(out.Messages, ports.TransferMessage{Model: r.Message.Model, ID: id, RecordIDs: []string{r.UUID}, Role: r.Type, Timestamp: r.Timestamp, Blocks: blocks})
		}
		stop = r.Message.StopReason
	}
	if !own {
		return out, transferError("source is not bound to selected native session and workspace")
	}
	if len(out.Messages) == 0 || out.Messages[0].Role != "user" {
		return out, transferError("conversation prefix missing")
	}
	if out.Messages[len(out.Messages)-1].Role != "assistant" || stop != "end_turn" {
		return out, transferError("source has no settled final assistant response")
	}
	pending := map[string]bool{}
	used := map[string]bool{}
	for _, m := range out.Messages {
		if m.Role == "assistant" && len(pending) > 0 {
			return out, transferError("tool results missing before assistant response")
		}
		for _, b := range m.Blocks {
			switch b.Type {
			case "tool_use":
				if used[b.ID] {
					return out, transferError("duplicate tool call %s", b.ID)
				}
				pending[b.ID] = true
				used[b.ID] = true
			case "tool_result":
				if !pending[b.ID] {
					return out, transferError("unpaired tool result %s", b.ID)
				}
				delete(pending, b.ID)
			}
		}
	}
	if len(pending) > 0 {
		return out, transferError("incomplete tool exchange")
	}
	return out, nil
}

func transferLineageRecord(kind string) bool {
	switch kind {
	case "user", "assistant", "system", "progress", "attachment":
		return true
	}
	return false
}

func transferBookkeepingRecord(kind string) bool {
	switch kind {
	case "api-request", "api-request-blob", "api-request-shape", "file-history-snapshot", "queue-operation", "summary", "custom-title", "ai-title", "last-prompt", "agent-name", "agent-color", "pr-link", "session-owner", "atis-latch", "tools-used", "cost-state", "mode":
		return true
	}
	return false
}

func transferBlocks(raw json.RawMessage, role string) ([]ports.TransferBlock, error) {
	return transferContentBlocks(raw, role, false)
}

func transferContentBlocks(raw json.RawMessage, role string, textOnly bool) ([]ports.TransferBlock, error) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if role != "user" {
			return nil, transferError("unsupported assistant content shape")
		}
		return []ports.TransferBlock{{Type: "text", Text: text}}, nil
	}
	var semantic []json.RawMessage
	if json.Unmarshal(raw, &semantic) != nil {
		return nil, transferError("unsupported content encoding")
	}
	if len(semantic) == 0 {
		return nil, transferError("missing message content")
	}
	var failures []error
	out := make([]ports.TransferBlock, 0, len(semantic))
	for _, rawBlock := range semantic {
		var fields map[string]json.RawMessage
		if json.Unmarshal(rawBlock, &fields) != nil || fields == nil {
			failures = append(failures, transferError("unsupported content block encoding"))
			continue
		}
		var kind string
		_ = json.Unmarshal(fields["type"], &kind)
		if textOnly && kind != "text" {
			failures = append(failures, transferError("unsupported tool result block %q", kind))
		}
		allowed := map[string]bool{"type": true}
		switch kind {
		case "text":
			allowed["text"] = true
		case "thinking":
			allowed["thinking"] = true
			allowed["signature"] = true
		case "tool_use":
			for _, k := range []string{"id", "name", "input", "caller"} {
				allowed[k] = true
			}
			// Direct caller metadata adds no execution semantics. Server-tool
			// callers and future extensions need an explicit portable mapping.
			if caller, present := fields["caller"]; present {
				var direct map[string]json.RawMessage
				var callerType string
				if json.Unmarshal(caller, &direct) != nil || len(direct) != 1 || json.Unmarshal(direct["type"], &callerType) != nil || callerType != "direct" {
					failures = append(failures, transferError("unsupported tool_use caller (only direct calls are portable)"))
				}
			}
		case "tool_result":
			for _, k := range []string{"tool_use_id", "content", "is_error"} {
				allowed[k] = true
			}
		default:
			failures = append(failures, transferError("unsupported semantic block %q (including nonportable reasoning)", kind))
			continue
		}
		var unknown []string
		for key := range fields {
			if !allowed[key] {
				unknown = append(unknown, key)
			}
		}
		slices.Sort(unknown)
		for _, key := range unknown {
			failures = append(failures, transferError("unsupported %s block field %q", kind, key))
		}
		if kind == "thinking" {
			var thinking, signature string
			if role != "assistant" || !transferJSONString(fields["thinking"], &thinking) {
				failures = append(failures, transferError("invalid thinking block"))
				continue
			}
			if rawSignature, present := fields["signature"]; present && !transferJSONString(rawSignature, &signature) {
				failures = append(failures, transferError("invalid thinking signature"))
				continue
			}
			// Cross-provider reasoning/signatures are not replayable. Preserve
			// plaintext as labelled history instead of native reasoning, which
			// target model adapters may discard. The signature stays in RawSource.
			out = append(out, ports.TransferBlock{Type: "text", Text: "[Historical Claude thinking]\n" + thinking})
			continue
		}
		var block timelineBlock
		if json.Unmarshal(rawBlock, &block) != nil {
			failures = append(failures, transferError("invalid %s block encoding", kind))
			continue
		}
		if textOnly && strings.Contains(block.Text, "<persisted-output>") {
			failures = append(failures, transferError("external persisted tool output is unsupported"))
		}
		converted, err := transferBlock(block, role)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		out = append(out, converted)
	}
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	return out, nil
}

func transferJSONString(raw json.RawMessage, value *string) bool {
	var decoded *string
	if json.Unmarshal(raw, &decoded) != nil || decoded == nil {
		return false
	}
	*value = *decoded
	return true
}

func transferBlock(b timelineBlock, role string) (ports.TransferBlock, error) {
	v := ports.TransferBlock{Type: b.Type}
	switch b.Type {
	case "text":
		v.Text = b.Text
	case "tool_use":
		if role != "assistant" || b.ID == "" || b.Name == "" || len(b.Input) == 0 {
			return v, transferError("invalid tool call")
		}
		var args map[string]json.RawMessage
		if json.Unmarshal(b.Input, &args) != nil || args == nil {
			return v, transferError("tool arguments must be an object")
		}
		v.ID = b.ID
		v.Name = b.Name
		v.Input = bytes.Clone(b.Input)
	case "tool_result":
		var failures []error
		if role != "user" || b.ToolUseID == "" {
			failures = append(failures, transferError("invalid tool result"))
		}
		if json.Unmarshal(b.Content, &v.Text) != nil {
			parts, err := transferContentBlocks(b.Content, "user", true)
			if err != nil {
				failures = append(failures, err)
			}
			for _, part := range parts {
				v.Content = append(v.Content, ports.TransferText{Type: "text", Text: part.Text})
			}
		}
		if strings.Contains(v.Text, "<persisted-output>") {
			failures = append(failures, transferError("external persisted tool output is unsupported"))
		}
		if err := errors.Join(failures...); err != nil {
			return v, err
		}
		v.ID = b.ToolUseID
		v.IsError = b.IsError
	}
	return v, nil
}

var _ ports.AgentConversationExporter = (*Plugin)(nil)
