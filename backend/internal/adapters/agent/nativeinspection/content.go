package nativeinspection

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// JSON formats a recorded JSON value without joining separate content blocks.
func JSON(raw json.RawMessage) string {
	var pretty bytes.Buffer
	if json.Indent(&pretty, raw, "", "  ") == nil {
		return pretty.String()
	}
	return string(raw)
}

// MessageKind classifies semantic message direction, not a transport envelope.
func MessageKind(role string) string {
	switch role {
	case "system":
		return "system_prompt"
	case "developer":
		return "instructions"
	case "assistant":
		return "assistant_response"
	case "tool":
		return "tool_result"
	default:
		return "user_request"
	}
}

// Sources separates mixed provider messages, especially user envelopes carrying
// tool results, into consistently typed records while preserving each raw block.
func Sources(id, role string, content json.RawMessage) []domain.ContextSource {
	var blocks []json.RawMessage
	if json.Unmarshal(content, &blocks) != nil {
		blocks = []json.RawMessage{content}
	}
	out := make([]domain.ContextSource, 0, len(blocks))
	for i, raw := range blocks {
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var block map[string]json.RawMessage
		_ = json.Unmarshal(raw, &block)
		var typ, name string
		_ = json.Unmarshal(block["type"], &typ)
		_ = json.Unmarshal(block["name"], &name)
		kind, semantic := MessageKind(role), role
		switch typ {
		case "image", "image_url", "input_image", "file", "document", "audio":
			kind = "attachment"
		case "thinking", "reasoning", "redacted_thinking":
			kind, semantic = "thinking", "assistant"
		case "tool_use", "tool-call", "function_call", "custom_tool_call":
			kind, semantic = "tool_call", "assistant"
		case "tool_result", "tool-result", "function_call_output", "custom_tool_call_output":
			kind, semantic = "tool_result", "tool"
		}
		title := map[string]string{"system_prompt": "System prompt", "instructions": "Developer instructions", "assistant_response": "Assistant response", "user_request": "User request", "tool_call": "Tool call", "tool_result": "Tool result", "thinking": "Thinking", "attachment": "Attachment"}[kind]
		if name != "" {
			title += " · " + name
		}
		out = append(out, domain.ContextSource{ID: fmt.Sprintf("%s:%d", id, i), Kind: kind, Title: title, Role: semantic, NativeRole: role, Text: ContentText(raw), Raw: append(json.RawMessage(nil), raw...), RawSource: "native", Bytes: int64(len(raw))})
	}
	return out
}

// ContentText retains plaintext reasoning and separates blocks with paragraphs.
// Unknown/opaque fields remain available in the raw view rather than being
// silently reinterpreted as user text.
func ContentText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) == nil {
		parts := []string{}
		for _, b := range blocks {
			if t := ContentText(b); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n\n")
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	for _, key := range []string{"text", "thinking", "reasoning", "content", "summary", "output"} {
		if value, ok := obj[key]; ok {
			if t := ContentText(value); t != "" {
				return t
			}
		}
	}
	for _, key := range []string{"input", "arguments", "parameters", "input_schema"} {
		if value, ok := obj[key]; ok {
			var s string
			if json.Unmarshal(value, &s) == nil {
				if json.Valid([]byte(s)) {
					value = json.RawMessage(s)
				} else {
					return s
				}
			}
			return JSON(value)
		}
	}
	return JSON(raw)
}

// BoundSources shares one budget across raw and parsed views. Oversized raw
// objects are omitted with an explicit truncation marker, never invalid JSON.
func BoundSources(sources []domain.ContextSource) []domain.ContextSource {
	remaining := 4 << 20
	out := make([]domain.ContextSource, 0, min(len(sources), 2000))
	for _, s := range sources {
		if remaining <= 0 || len(out) >= 2000 {
			if len(out) > 0 {
				out[len(out)-1].Truncated = true
			}
			break
		}
		if len(s.Text) > min(remaining, 256<<10) {
			s.Text = cut(s.Text, min(remaining, 256<<10))
			s.Truncated = true
		}
		remaining -= len(s.Text)
		if len(s.Raw) > min(remaining, 256<<10) {
			s.Raw = nil
			s.Truncated = true
		} else {
			remaining -= len(s.Raw)
		}
		out = append(out, s)
	}
	return nameToolResults(out)
}

// ContextFromTimeline preserves the same types, input-before-output order and
// raw provenance across native context readers.
func ContextFromTimeline(t domain.NativeTimelineSnapshot, source string) domain.NativeContextSnapshot {
	out := domain.NativeContextSnapshot{Source: source, Sources: []domain.ContextSource{}, Warnings: append([]string{}, t.Warnings...)}
	byID := map[string]domain.InspectionTimelineItem{}
	for _, item := range t.Items {
		byID[item.ID] = item
	}
	for _, item := range t.Items {
		if item.Kind == "request" || item.Kind == "model_request" {
			continue
		}
		if item.Kind == "tool_result" {
			if call, ok := byID[item.ParentID]; ok {
				item.Title = "Tool result · " + call.Title
			}
		}
		out.Sources = append(out.Sources, domain.ContextSource{ID: item.ID, Kind: item.Kind, Title: item.Title, Role: item.Role, Text: item.Text, Raw: item.Raw, RawSource: item.RawSource, Bytes: int64(len(item.Raw)), Truncated: item.Truncated})
		if item.StartedAt.After(out.ObservedAt) {
			out.ObservedAt = item.StartedAt
		}
	}
	out.Sources = BoundSources(out.Sources)
	return out
}

// RequestSources reads the common OpenAI/Anthropic request-body shapes retained
// by a provider observer. It never reads headers or transport configuration.
func RequestSources(raw json.RawMessage) []domain.ContextSource {
	var request struct {
		System       json.RawMessage   `json:"system"`
		Instructions json.RawMessage   `json:"instructions"`
		Tools        []json.RawMessage `json:"tools"`
		Messages     []json.RawMessage `json:"messages"`
		Input        json.RawMessage   `json:"input"`
	}
	if json.Unmarshal(raw, &request) != nil {
		return nil
	}
	out := []domain.ContextSource{}
	for _, pair := range []struct {
		id, role string
		raw      json.RawMessage
	}{{"system", "system", request.System}, {"instructions", "developer", request.Instructions}} {
		if len(pair.raw) > 0 {
			out = append(out, Sources(pair.id, pair.role, pair.raw)...)
		}
	}
	for i, tool := range request.Tools {
		var d struct {
			Name     string `json:"name"`
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		}
		_ = json.Unmarshal(tool, &d)
		if d.Name == "" {
			d.Name = d.Function.Name
		}
		out = append(out, domain.ContextSource{ID: fmt.Sprintf("definition:%d", i), Kind: "tool_definition", Role: "system", Title: d.Name, Text: JSON(tool), Raw: tool, RawSource: "provider-request-body", Bytes: int64(len(tool))})
	}
	messages := request.Messages
	if len(request.Input) > 0 {
		var input []json.RawMessage
		if json.Unmarshal(request.Input, &input) == nil {
			messages = append(messages, input...)
		} else {
			messages = append(messages, request.Input)
		}
	}
	for i, msg := range messages {
		var m struct {
			Role      string            `json:"role"`
			Content   json.RawMessage   `json:"content"`
			Type      string            `json:"type"`
			ToolCalls []json.RawMessage `json:"tool_calls"`
			Reasoning json.RawMessage   `json:"reasoning_content"`
		}
		_ = json.Unmarshal(msg, &m)
		if m.Role == "" {
			m.Role = "user"
		}
		content := m.Content
		if len(content) == 0 {
			content = msg
		}
		sources := Sources(fmt.Sprintf("message:%d", i), m.Role, content)
		for n := range sources {
			sources[n].RawSource = "provider-request-body"
			if len(sources) == 1 {
				sources[n].Raw = msg
			}
			out = append(out, sources[n])
		}
		if len(m.Reasoning) > 0 && string(m.Reasoning) != "null" {
			out = append(out, domain.ContextSource{ID: fmt.Sprintf("message:%d:thinking", i), Kind: "thinking", Title: "Thinking", Role: "assistant", NativeRole: m.Role, Text: ContentText(m.Reasoning), Raw: m.Reasoning, RawSource: "provider-request-body", Bytes: int64(len(m.Reasoning))})
		}
		for n, call := range m.ToolCalls {
			out = append(out, domain.ContextSource{ID: fmt.Sprintf("message:%d:call:%d", i, n), Kind: "tool_call", Title: "Tool call", Role: "assistant", NativeRole: m.Role, Text: JSON(call), Raw: call, RawSource: "provider-request-body", Bytes: int64(len(call))})
		}
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	settings := map[string]json.RawMessage{}
	for _, key := range []string{"model", "max_tokens", "max_output_tokens", "temperature", "top_p", "thinking", "reasoning_effort", "tool_choice", "generation", "providerOptions"} {
		if value, ok := fields[key]; ok {
			settings[key] = value
		}
	}
	if len(settings) > 0 {
		data, _ := json.Marshal(settings)
		out = append(out, domain.ContextSource{ID: "request-settings", Kind: "request_settings", Role: "system", Title: "Request settings", Text: JSON(data), Raw: data, RawSource: "native-projection", Bytes: int64(len(data))})
	}
	for i := range out {
		if out[i].RawSource != "native-projection" {
			out[i].RawSource = "provider-request-body"
		}
	}
	return BoundSources(out)
}

func nameToolResults(sources []domain.ContextSource) []domain.ContextSource {
	names := map[string]string{}
	fields := func(raw json.RawMessage) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		_ = json.Unmarshal(raw, &m)
		return m
	}
	value := func(m map[string]json.RawMessage, keys ...string) string {
		for _, key := range keys {
			var v string
			_ = json.Unmarshal(m[key], &v)
			if v != "" {
				return v
			}
		}
		return ""
	}
	for _, s := range sources {
		if s.Kind != "tool_call" {
			continue
		}
		m := fields(s.Raw)
		id := value(m, "id", "callId", "call_id")
		name := value(m, "name", "toolName")
		if name == "" {
			name = value(fields(m["function"]), "name")
		}
		if id != "" && name != "" {
			names[id] = name
		}
	}
	for i := range sources {
		if sources[i].Kind != "tool_result" {
			continue
		}
		m := fields(sources[i].Raw)
		id := value(m, "tool_use_id", "toolCallId", "tool_call_id", "call_id")
		if name := names[id]; name != "" {
			sources[i].Title = "Tool result · " + name
		}
	}
	return sources
}
