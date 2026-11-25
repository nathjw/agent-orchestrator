package opencodev2

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/nativeinspection"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/opencodeidentity"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

var _ ports.AgentNativeTimelineReader = (*Plugin)(nil)
var _ ports.AgentNativeInspectionContextReader = (*Plugin)(nil)

type inspectionMessage struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Text    string `json:"text"`
	Outcome string `json:"outcome"`
	Time    struct {
		Created   int64 `json:"created"`
		Completed int64 `json:"completed"`
	} `json:"time"`
	Content []json.RawMessage `json:"content"`
}

func (p *Plugin) inspectionExport(ctx context.Context, ref ports.NativeInspectionRequest) (map[string]any, string, error) {
	id := ref.NativeSessionID
	if strings.HasPrefix(id, "ao-harness:") {
		var err error
		id, err = opencodeidentity.Decode(domain.HarnessOpenCodeV2, id)
		if err != nil {
			return nil, "", err
		}
	}
	doc, err := p.exportSession(ctx, id, ref.WorkspacePath, ref.Env)
	if err != nil {
		return nil, "", err
	}
	if _, err = validateNativeExport(doc, id, ref.WorkspacePath); err != nil {
		return nil, "", err
	}
	return doc, id, nil
}

// ReadNativeTimeline reads bounded provider-owned spans without admitting work.
func (p *Plugin) ReadNativeTimeline(ctx context.Context, ref ports.NativeInspectionRequest) (domain.NativeTimelineSnapshot, error) {
	doc, id, err := p.inspectionExport(ctx, ref)
	if err != nil {
		return domain.NativeTimelineSnapshot{}, err
	}
	out := openCodeTimeline(doc)
	out.BindingID = ref.NativeSessionID
	captures, warning := readRequestCapture(ctx, ref, id)
	if warning != "" {
		out.Warnings = append(out.Warnings, warning)
	}
	if len(captures) == 0 {
		out.Warnings = append(out.Warnings, "Exact model request bodies were not recorded for this run. Initial system prompts and tool definitions may be unavailable; fresh provider launches capture future requests.")
	}
	return addCapturedRequests(out, captures), nil
}

// ReadNativeInspectionContext projects recorded provider input without prompting.
func (p *Plugin) ReadNativeInspectionContext(ctx context.Context, ref ports.NativeInspectionRequest) (domain.NativeContextSnapshot, error) {
	doc, id, err := p.inspectionExport(ctx, ref)
	if err != nil {
		return domain.NativeContextSnapshot{}, err
	}
	captures, warning := readRequestCapture(ctx, ref, id)
	if len(captures) > 0 {
		latest := captures[len(captures)-1]
		for i := len(captures) - 1; i >= 0; i-- {
			if captures[i].Kind == "primary" {
				latest = captures[i]
				break
			}
		}
		at, _ := time.Parse(time.RFC3339Nano, latest.At)
		out := domain.NativeContextSnapshot{Source: "opencode-recorded-request", ObservedAt: at, Complete: true, Sources: nativeinspection.RequestSources(latest.Body)}
		if warning != "" {
			out.Warnings = append(out.Warnings, warning)
		}
		for _, s := range out.Sources {
			if s.Truncated {
				out.Complete = false
			}
		}
		return out, nil
	}
	out := nativeinspection.ContextFromTimeline(openCodeTimeline(doc), "native-recorded-history")
	out.Warnings = append(out.Warnings, "This run predates full request capture. Its recorded messages, thinking and tools are available; initial system/tool definitions were not saved. Fresh provider launches capture future request bodies.")
	return out, nil
}
func openCodeTimeline(doc map[string]any) domain.NativeTimelineSnapshot {
	b := nativeinspection.New()
	events, _ := doc["messages"].([]any)
	request := -1
	for _, event := range events {
		raw, err := json.Marshal(event)
		if err != nil {
			continue
		}
		var e inspectionMessage
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		if e.Time.Created <= 0 {
			continue
		}
		at := time.UnixMilli(e.Time.Created)
		parent := ""
		if request >= 0 {
			parent = b.Snapshot.Items[request].ID
		}
		base := domain.InspectionTimelineItem{ID: "native:" + e.ID, ParentID: parent, StartedAt: at, EndedAt: &at, Status: "completed", Raw: raw, RawSource: "native"}
		switch e.Type {
		case "user":
			request = len(b.Snapshot.Items)
			base.Kind = "request"
			base.Title = e.Text
			base.Text = e.Text
			base.ParentID = ""
			base.Status = "running"
			base.EndedAt = nil
			b.Add(base)
			user := base
			user.ID += ":prompt"
			user.ParentID = base.ID
			user.Kind = "user_request"
			user.Role = "user"
			user.Title = "User request"
			user.Status = "completed"
			user.EndedAt = &at
			b.Add(user)
		case "idle":
			b.Complete(request, at, "completed", "")
		case "system":
			base.Kind = "system_message"
			base.Role = "system"
			base.Title = "System message"
			base.Text = e.Text
			b.Add(base)
		case "model-switched", "agent-switched":
			base.Kind = "request_settings"
			base.Role = "system"
			base.Title = "Agent/model settings"
			base.Text = nativeinspection.JSON(raw)
			b.Add(base)
		case "assistant":
			gen := base
			gen.ID = "native:generation:" + e.ID
			gen.Kind = "model_request"
			gen.Title = "Model response cycle"
			gen.Raw = nil
			gen.RawSource = "native-generation"
			if e.Time.Completed > 0 {
				end := time.UnixMilli(e.Time.Completed)
				gen.EndedAt = &end
			} else {
				gen.Status = "running"
				gen.EndedAt = nil
			}
			b.Add(gen)
			for i, block := range e.Content {
				var v struct {
					Type string `json:"type"`
					ID   string `json:"id"`
					Name string `json:"name"`
					Text string `json:"text"`
					Time struct {
						Created   int64 `json:"created"`
						Completed int64 `json:"completed"`
					} `json:"time"`
					State struct {
						Input   json.RawMessage `json:"input"`
						Content json.RawMessage `json:"content"`
						Status  string          `json:"status"`
					} `json:"state"`
				}
				if json.Unmarshal(block, &v) != nil {
					continue
				}
				item := base
				item.ID = fmt.Sprintf("native:%s:%d", e.ID, i)
				item.ParentID = gen.ID
				item.Role = "assistant"
				item.Raw = block
				item.EndedAt = gen.EndedAt
				switch v.Type {
				case "text":
					item.Kind = "assistant_response"
					item.Title = "Assistant response"
					item.Text = v.Text
				case "reasoning", "thinking":
					item.Kind = "thinking"
					item.Title = "Thinking"
					item.Text = v.Text
				case "tool":
					item.ID = "native:" + v.ID
					item.NativeID = v.ID
					item.Kind = "tool_call"
					item.Title = v.Name
					item.Status = v.State.Status
					item.Detail = v.State.Input
					item.Text = nativeinspection.JSON(v.State.Input)
					if v.Name == "task" {
						item.Kind = "subagent"
					}
					if v.Time.Created > 0 {
						item.StartedAt = time.UnixMilli(v.Time.Created)
					}
					if v.Time.Completed > 0 {
						end := time.UnixMilli(v.Time.Completed)
						item.EndedAt = &end
					} else if v.State.Status != "completed" && v.State.Status != "error" {
						item.EndedAt = nil
					}
					b.Add(item)
					if len(v.State.Content) > 0 {
						result := item
						result.ID += ":result"
						result.NativeID = ""
						result.ParentID = item.ID
						result.Kind = "tool_result"
						result.Role = "tool"
						result.Title = "Tool result"
						result.Detail = nil
						result.Raw = v.State.Content
						result.Text = nativeinspection.ContentText(v.State.Content)
						if item.EndedAt != nil {
							result.StartedAt = *item.EndedAt
						}
						b.Add(result)
					}
					continue
				default:
					continue
				}
				b.Add(item)
			}
		}
	}
	return b.Snapshot
}
