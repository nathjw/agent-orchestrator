package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/nativeinspection"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

var _ ports.AgentNativeTimelineReader = (*Plugin)(nil)
var _ ports.AgentNativeInspectionContextReader = (*Plugin)(nil)

// ReadNativeTimeline reads bounded provider-owned spans without admitting work.
func (p *Plugin) ReadNativeTimeline(ctx context.Context, ref ports.NativeInspectionRequest) (domain.NativeTimelineSnapshot, error) {
	path, found, err := p.LocateTranscript(ctx, ref.NativeSessionRef)
	if err != nil || !found {
		return domain.NativeTimelineSnapshot{}, err
	}
	out, err := readCodexInspection(ctx, path, ref.NativeSessionID, ref.WorkspacePath)
	out.BindingID = ref.NativeSessionID
	out.Warnings = append(out.Warnings, "Codex rollout records include saved instructions and tool additions. Exact wire-request boundaries and unrecorded built-in tool schemas are unavailable.")
	return out, err
}

// ReadNativeInspectionContext projects recorded provider input without prompting.
func (p *Plugin) ReadNativeInspectionContext(ctx context.Context, ref ports.NativeInspectionRequest) (domain.NativeContextSnapshot, error) {
	timeline, err := p.ReadNativeTimeline(ctx, ref)
	if err != nil {
		return domain.NativeContextSnapshot{}, err
	}
	if timeline.BindingID == "" {
		return domain.NativeContextSnapshot{Source: "unavailable"}, nil
	}
	out := nativeinspection.ContextFromTimeline(timeline, "codex-native-context")
	out.Warnings = append(out.Warnings, "Codex records instructions, tool additions and rollout items; unrecorded built-in schemas and exact wire-request boundaries may be unavailable.")
	return out, nil
}
func readCodexInspection(ctx context.Context, path, nativeID, cwd string) (domain.NativeTimelineSnapshot, error) {
	b := nativeinspection.New()
	f, err := os.Open(path)
	if err != nil {
		return b.Snapshot, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return b.Snapshot, err
	}
	if !info.Mode().IsRegular() || info.Size() > 256<<20 {
		return b.Snapshot, fmt.Errorf("codex: recorded context exceeds read limit")
	}
	scanner := bufio.NewScanner(io.NewSectionReader(f, 0, info.Size()))
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	verified := false
	request := -1
	tools := map[string]int{}
	line := 0
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return b.Snapshot, err
		}
		line++
		var r struct {
			Type      string          `json:"type"`
			Timestamp string          `json:"timestamp"`
			Payload   json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(scanner.Bytes(), &r) != nil {
			continue
		}
		var p struct {
			Type             string            `json:"type"`
			ID               string            `json:"id"`
			Cwd              string            `json:"cwd"`
			Role             string            `json:"role"`
			TurnID           string            `json:"turn_id"`
			Content          json.RawMessage   `json:"content"`
			BaseInstructions json.RawMessage   `json:"base_instructions"`
			Tools            []json.RawMessage `json:"tools"`
			Name             string            `json:"name"`
			CallID           string            `json:"call_id"`
			Arguments        json.RawMessage   `json:"arguments"`
			Input            json.RawMessage   `json:"input"`
			Output           json.RawMessage   `json:"output"`
			Message          string            `json:"message"`
			Text             string            `json:"text"`
			Item             json.RawMessage   `json:"item"`
		}
		if json.Unmarshal(r.Payload, &p) != nil {
			continue
		}
		if r.Type == "session_meta" {
			if p.ID != nativeID || (cwd != "" && filepath.Clean(p.Cwd) != filepath.Clean(cwd)) {
				return b.Snapshot, fmt.Errorf("codex: native identity or workspace mismatch")
			}
			verified = true
		}
		if !verified {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, r.Timestamp)
		if err != nil {
			continue
		}
		parent := ""
		if request >= 0 {
			parent = b.Snapshot.Items[request].ID
		}
		item := domain.InspectionTimelineItem{ID: fmt.Sprintf("native:codex:%d", line), ParentID: parent, StartedAt: at, EndedAt: &at, Status: "completed", Raw: r.Payload, RawSource: "native"}
		if r.Type == "session_meta" {
			if len(p.BaseInstructions) > 0 {
				item.Kind = "system_prompt"
				item.Role = "system"
				item.Title = "System prompt"
				item.Raw = p.BaseInstructions
				item.Text = nativeinspection.ContentText(p.BaseInstructions)
				b.Add(item)
			}
			continue
		}
		if r.Type == "event_msg" {
			switch p.Type {
			case "task_started", "turn_started":
				request = len(b.Snapshot.Items)
				item.ID = "native:codex:turn:" + p.TurnID
				item.ParentID = ""
				item.Kind = "request"
				item.Title = "Request"
				item.EndedAt = nil
				item.Status = "running"
			case "task_complete", "turn_complete", "turn_aborted":
				status := "completed"
				if p.Type == "turn_aborted" {
					status = "interrupted"
				}
				b.Complete(request, at, status, "")
				continue
			case "agent_reasoning":
				item.Kind = "thinking"
				item.Role = "assistant"
				item.Title = "Thinking"
				item.Text = p.Text
			case "item_completed":
				var nativeItem struct {
					Type string `json:"type"`
				}
				_ = json.Unmarshal(p.Item, &nativeItem)
				if strings.EqualFold(nativeItem.Type, "reasoning") {
					item.Kind = "thinking"
					item.Title = "Thinking"
					item.Role = "assistant"
					item.Raw = p.Item
					item.Text = nativeinspection.ContentText(p.Item)
				} else {
					continue
				}
			default:
				continue
			}
		} else if r.Type == "response_item" {
			switch p.Type {
			case "message":
				for n, s := range nativeinspection.Sources(item.ID, p.Role, p.Content) {
					child := item
					child.ID = fmt.Sprintf("%s:%d", item.ID, n)
					child.Kind = s.Kind
					child.Role = s.Role
					child.Title = s.Title
					child.Text = s.Text
					if p.Role == "user" && codexAmbientContext(s.Text) {
						child.Kind = "runtime_context"
						child.Role = "system"
						child.Title = "Injected context"
					}
					if len(nativeinspection.Sources(item.ID, p.Role, p.Content)) == 1 {
						child.Raw = r.Payload
					} else {
						child.Raw = s.Raw
					}
					if child.Kind == "user_request" {
						b.Title(request, child.Text)
					}
					b.Add(child)
				}
				continue
			case "additional_tools":
				for n, raw := range p.Tools {
					var tool struct {
						Name     string `json:"name"`
						Function struct {
							Name string `json:"name"`
						} `json:"function"`
					}
					_ = json.Unmarshal(raw, &tool)
					if tool.Name == "" {
						tool.Name = tool.Function.Name
					}
					child := item
					child.ID = fmt.Sprintf("%s:definition:%d", item.ID, n)
					child.Kind = "tool_definition"
					child.Role = "system"
					child.Title = tool.Name
					child.Text = nativeinspection.JSON(raw)
					child.Raw = raw
					b.Add(child)
				}
				continue
			case "function_call", "custom_tool_call":
				item.ID = "native:" + p.CallID
				item.NativeID = p.CallID
				item.Kind = "tool_call"
				item.Role = "assistant"
				item.Title = p.Name
				item.Detail = p.Arguments
				if len(item.Detail) == 0 {
					item.Detail = p.Input
				}
				item.Text = nativeinspection.ContentText(item.Detail)
				item.EndedAt = nil
				item.Status = "running"
				tools[p.CallID] = len(b.Snapshot.Items)
			case "function_call_output", "custom_tool_call_output":
				item.Kind = "tool_result"
				item.Role = "tool"
				item.Title = "Tool result"
				item.Text = nativeinspection.ContentText(p.Output)
				if i, ok := tools[p.CallID]; ok {
					b.Complete(i, at, "completed", "")
					item.ParentID = b.Snapshot.Items[i].ID
				}
			case "reasoning":
				item.Kind = "thinking"
				item.Role = "assistant"
				item.Title = "Thinking"
				item.Text = nativeinspection.ContentText(r.Payload)
			default:
				continue
			}
		} else if r.Type == "turn_context" {
			item.Kind = "runtime_context"
			item.Role = "system"
			item.Title = "Turn configuration"
			item.Text = nativeinspection.JSON(r.Payload)
		} else if r.Type == "world_state" {
			item.Kind = "runtime_context"
			item.Role = "system"
			item.Title = "Runtime context"
			item.Text = nativeinspection.JSON(r.Payload)
		} else if r.Type == "compacted" {
			item.Kind = "compaction"
			item.Title = "Context compaction"
			item.Text = nativeinspection.ContentText(r.Payload)
		} else {
			continue
		}
		if !b.Add(item) {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return b.Snapshot, err
	}
	if !verified {
		return b.Snapshot, fmt.Errorf("codex: transcript has no matching native identity")
	}
	return b.Snapshot, nil
}
func codexAmbientContext(text string) bool {
	for _, prefix := range []string{"# AGENTS.md instructions", "<environment_context>", "<user_instructions>", "<INSTRUCTIONS>", "<skill>", "<codex_internal_context>"} {
		if strings.HasPrefix(strings.TrimSpace(text), prefix) {
			return true
		}
	}
	return false
}
