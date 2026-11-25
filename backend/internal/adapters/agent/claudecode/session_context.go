package claudecode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/nativeinspection"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

const contextScanLimit = 256 << 20
const contextTextLimit = 4 << 20

var _ ports.AgentNativeContextReader = (*Plugin)(nil)

type contextRecord struct {
	Type          string          `json:"type"`
	SessionID     string          `json:"sessionId"`
	QuerySource   string          `json:"querySource"`
	ShapeHash     string          `json:"shapeHash"`
	Hash          string          `json:"hash"`
	Timestamp     string          `json:"timestamp"`
	Keep          int             `json:"keep"`
	Tail          []string        `json:"tail"`
	Params        json.RawMessage `json:"params"`
	Shape         json.RawMessage `json:"shape"`
	Message       json.RawMessage `json:"message"`
	APIBlockIndex *int            `json:"apiBlockIndex"`
}

// ReadNativeContext reconstructs Claude's saved request shapes and message
// hashes. It reads only the adapter-verified transcript, with explicit bounds.
func (p *Plugin) ReadNativeContext(ctx context.Context, ref ports.NativeSessionRef) (domain.NativeContextSnapshot, error) {
	path, found, err := p.LocateTranscript(ctx, ref)
	if err != nil {
		return domain.NativeContextSnapshot{}, err
	}
	if !found {
		return domain.NativeContextSnapshot{Source: "unavailable", Warnings: []string{"Native request history is unavailable."}}, nil
	}
	return readClaudeContext(ctx, path, ref.NativeSessionID)
}

func readClaudeContext(ctx context.Context, path, nativeID string) (domain.NativeContextSnapshot, error) {
	file, err := os.Open(path)
	if err != nil {
		return domain.NativeContextSnapshot{}, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return domain.NativeContextSnapshot{}, err
	}
	out := domain.NativeContextSnapshot{Source: "claude-native-request", Complete: true, Sources: []domain.ContextSource{}}
	if !info.Mode().IsRegular() || info.Size() > contextScanLimit {
		out.Complete = false
		out.Warnings = []string{"Native request history exceeds the bounded reader."}
		return out, nil
	}
	scan := func(visit func(contextRecord)) error {
		scanner := bufio.NewScanner(io.NewSectionReader(file, 0, info.Size()))
		scanner.Buffer(make([]byte, 64<<10), 8<<20)
		for scanner.Scan() {
			if err := ctx.Err(); err != nil {
				return err
			}
			var record contextRecord
			if json.Unmarshal(scanner.Bytes(), &record) != nil || record.SessionID != nativeID {
				continue
			}
			visit(record)
		}
		return scanner.Err()
	}
	var latest contextRecord
	var messages []string
	missingPrefix := false
	if err := scan(func(record contextRecord) {
		if record.Type != "api-request" || record.QuerySource != "sdk" && record.QuerySource != "repl_main_thread" && record.QuerySource != "" {
			return
		}
		if record.Keep == 0 {
			missingPrefix = false
		}
		if record.Keep < 0 || record.Keep > len(messages) {
			missingPrefix = true
			messages = nil
		} else {
			messages = messages[:record.Keep]
		}
		if len(record.Tail) > 10000 || len(messages)+len(record.Tail) > 10000 {
			missingPrefix = true
			messages = nil
			return
		}
		messages = append(messages, record.Tail...)
		latest = record
	}); err != nil {
		return out, err
	}
	if latest.Type == "" {
		out.Source = "unavailable"
		out.Complete = false
		out.Warnings = []string{"This Claude transcript has no recorded model requests."}
		return out, nil
	}
	var params struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(latest.Params, &params)
	out.ModelID = params.Model
	out.ObservedAt, _ = time.Parse(time.RFC3339Nano, latest.Timestamp)
	needed := map[string]bool{}
	for _, hash := range messages {
		needed[hash] = true
	}
	blobs := map[string]json.RawMessage{}
	var shape json.RawMessage
	retained := 0
	retain := func(hash string, message json.RawMessage) {
		if needed[hash] && blobs[hash] == nil && retained+len(message) <= 2*contextTextLimit {
			blobs[hash] = append(json.RawMessage(nil), message...)
			retained += len(message)
		}
	}
	// Ordinary user records and grouped assistant blocks are referenced by
	// canonical SHA-256 rather than duplicated in api-request-blob records.
	var assistantID string
	assistantBlocks := map[int]json.RawMessage{}
	assistantBytes := 0
	flushAssistant := func() {
		if assistantID != "" && assistantBytes <= 2*contextTextLimit {
			blocks := make([]json.RawMessage, 0, len(assistantBlocks))
			for i := 0; i < len(assistantBlocks); i++ {
				block, ok := assistantBlocks[i]
				if !ok {
					blocks = nil
					break
				}
				blocks = append(blocks, block)
			}
			if blocks != nil {
				content, _ := json.Marshal(blocks)
				hash, message := canonicalContextMessage("assistant", content)
				retain(hash, message)
			}
		}
		assistantID = ""
		assistantBlocks = map[int]json.RawMessage{}
		assistantBytes = 0
	}
	if err := scan(func(record contextRecord) {
		if record.Type == "api-request-shape" && record.ShapeHash == latest.ShapeHash && len(record.Shape) <= contextTextLimit {
			shape = append(json.RawMessage(nil), record.Shape...)
		}
		if record.Type == "api-request-blob" {
			retain(record.Hash, record.Message)
		}
		if record.Type == "user" || record.Type == "assistant" {
			var message struct {
				ID      string          `json:"id"`
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			}
			if json.Unmarshal(record.Message, &message) != nil {
				return
			}
			if record.Type == "user" {
				flushAssistant()
				hash, data := canonicalContextMessage(message.Role, message.Content)
				retain(hash, data)
				return
			}
			if assistantID != message.ID {
				flushAssistant()
				assistantID = message.ID
			}
			var blocks []json.RawMessage
			if json.Unmarshal(message.Content, &blocks) != nil {
				return
			}
			start := len(assistantBlocks)
			if record.APIBlockIndex != nil {
				start = *record.APIBlockIndex
			}
			for i, block := range blocks {
				if start+i >= 0 && start+i < 10000 && assistantBytes+len(block) <= 2*contextTextLimit {
					assistantBlocks[start+i] = append(json.RawMessage(nil), block...)
					assistantBytes += len(block)
				}
			}
		}
	}); err != nil {
		return out, err
	}
	flushAssistant()
	budget := contextTextLimit
	add := func(id, kind, title, role, text string, raw json.RawMessage) {
		original := len(text)
		truncated := original > budget
		if truncated {
			text = text[:budget]
			for !utf8.ValidString(text) {
				text = text[:len(text)-1]
			}
			out.Complete = false
		}
		budget -= len(text)
		out.Sources = append(out.Sources, domain.ContextSource{ID: id, Kind: kind, Title: title, Role: role, Raw: raw, RawSource: "native", Text: text, Bytes: int64(original), Truncated: truncated})
	}
	if len(latest.Params) > 0 {
		add("request-settings", "request_settings", "Request settings", "system", nativeinspection.JSON(latest.Params), latest.Params)
	}
	var requestShape struct {
		System json.RawMessage   `json:"system"`
		Tools  []json.RawMessage `json:"tools"`
	}
	if len(shape) == 0 || json.Unmarshal(shape, &requestShape) != nil {
		out.Complete = false
		out.Warnings = append(out.Warnings, "The request's system/tool shape is missing.")
	} else {
		add("system", "system_prompt", "System prompt", "system", contextBlockText(requestShape.System), requestShape.System)
		for i, tool := range requestShape.Tools {
			var descriptor struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(tool, &descriptor)
			var pretty bytes.Buffer
			_ = json.Indent(&pretty, tool, "", "  ")
			add(fmt.Sprintf("tool-%d", i), "tool_definition", descriptor.Name, "system", pretty.String(), tool)
		}
	}
	missing := 0
	for i, hash := range messages {
		var message struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if len(blobs[hash]) == 0 || json.Unmarshal(blobs[hash], &message) != nil {
			missing++
			continue
		}
		out.Sources = append(out.Sources, nativeinspection.Sources(fmt.Sprintf("message-%d", i), message.Role, message.Content)...)
	}
	if missingPrefix || missing > 0 {
		out.Complete = false
		out.Warnings = append(out.Warnings, fmt.Sprintf("Some retained message references are unavailable (%d missing blocks).", missing))
	}
	if budget == 0 {
		out.Warnings = append(out.Warnings, "Context text is bounded to 4 MiB; some sections are truncated.")
	}
	out.Sources = nativeinspection.BoundSources(out.Sources)
	for _, source := range out.Sources {
		if source.Truncated {
			out.Complete = false
			out.Warnings = append(out.Warnings, "Some context sections reached the bounded raw/text reader limit.")
			break
		}
	}
	return out, nil
}

func canonicalContextMessage(role string, content json.RawMessage) (string, json.RawMessage) {
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	if decoder.Decode(&decoded) != nil {
		return "", nil
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(map[string]any{"role": role, "content": decoded}) != nil {
		return "", nil
	}
	data := bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'})
	return fmt.Sprintf("%x", sha256.Sum256(data)), data
}

func contextBlockText(raw json.RawMessage) string { return nativeinspection.ContentText(raw) }
