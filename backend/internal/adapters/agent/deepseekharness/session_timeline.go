package deepseekharness

import (
	"context"
	"encoding/json"
	"fmt"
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
	snapshot, err := p.ReadNativeSession(ctx, ref.NativeSessionID, ref.WorkspacePath, ref.DataDir, ref.Env)
	if err != nil {
		return domain.NativeTimelineSnapshot{}, err
	}
	out := dshTimeline(snapshot)
	out.BindingID = ref.NativeSessionID
	return out, nil
}

// ReadNativeInspectionContext projects recorded provider input without prompting.
func (p *Plugin) ReadNativeInspectionContext(ctx context.Context, ref ports.NativeInspectionRequest) (domain.NativeContextSnapshot, error) {
	snapshot, err := p.ReadNativeSession(ctx, ref.NativeSessionID, ref.WorkspacePath, ref.DataDir, ref.Env)
	if err != nil {
		return domain.NativeContextSnapshot{}, err
	}
	return dshContext(snapshot), nil
}
func dshMessage(raw json.RawMessage, id string, fallback ...string) []domain.ContextSource {
	var msg struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
		Source  struct {
			Kind string `json:"kind"`
		} `json:"source"`
	}
	if json.Unmarshal(raw, &msg) != nil {
		return nil
	}
	if msg.Role == "" {
		msg.Role = "user"
		if len(fallback) > 0 {
			msg.Role = fallback[0]
		}
	}
	sources := nativeinspection.Sources(id, msg.Role, msg.Content)
	for i := range sources {
		s := &sources[i]
		if msg.Role == "user" && msg.Source.Kind != "" && msg.Source.Kind != "user" {
			s.Kind = "instructions"
			s.Role = "developer"
			s.Title = "Injected instructions"
			if msg.Source.Kind == "runtime-context" {
				s.Kind = "runtime_context"
				s.Role = "system"
				s.Title = "Runtime context"
			}
		}
		if len(sources) == 1 {
			s.Raw = append(json.RawMessage(nil), raw...)
		}
	}
	return sources
}
func dshDefinitions(header json.RawMessage, id string) []domain.ContextSource {
	var h struct {
		Tools []json.RawMessage `json:"tools"`
	}
	_ = json.Unmarshal(header, &h)
	out := make([]domain.ContextSource, 0, len(h.Tools))
	for i, raw := range h.Tools {
		var t struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(raw, &t)
		out = append(out, domain.ContextSource{ID: fmt.Sprintf("%s:definition:%d", id, i), Kind: "tool_definition", Title: t.Name, Role: "system", Text: nativeinspection.JSON(raw), Raw: raw, RawSource: "native", Bytes: int64(len(raw))})
	}
	return out
}
func dshContext(snapshot NativeSessionSnapshot) domain.NativeContextSnapshot {
	if snapshot.Projection == nil {
		out := nativeinspection.ContextFromTimeline(dshTimeline(snapshot), "native-recorded-history")
		out.Warnings = append(out.Warnings, "The installed harness did not expose a current context projection.")
		return out
	}
	out := domain.NativeContextSnapshot{Source: "native-projected-context", Complete: true, Sources: []domain.ContextSource{}, Warnings: []string{"Native context is projected from the saved surface, including compaction; it is not an HTTP wire capture."}}
	var header struct {
		Config json.RawMessage `json:"config"`
	}
	_ = json.Unmarshal(snapshot.Projection.Header, &header)
	if len(header.Config) > 0 {
		out.Sources = append(out.Sources, domain.ContextSource{ID: "request-settings", Kind: "request_settings", Role: "system", Title: "Request settings", Text: nativeinspection.JSON(header.Config), Raw: header.Config, RawSource: "native", Bytes: int64(len(header.Config))})
	}
	out.Sources = append(out.Sources, dshDefinitions(snapshot.Projection.Header, "header")...)
	for i, raw := range snapshot.Projection.Messages {
		sources := dshMessage(raw, fmt.Sprintf("message:%d", i))
		for n := range sources {
			sources[n].RawSource = "native-projection"
		}
		out.Sources = append(out.Sources, sources...)
	}
	for _, e := range snapshot.Events {
		if e.Time > 0 {
			out.ObservedAt = time.UnixMilli(e.Time)
		}
	}
	out.Sources = nativeinspection.BoundSources(out.Sources)
	for _, s := range out.Sources {
		if s.Truncated {
			out.Complete = false
		}
	}
	return out
}
func dshTimeline(snapshot NativeSessionSnapshot) domain.NativeTimelineSnapshot {
	b := nativeinspection.New()
	request, model := -1, -1
	tools := map[string]int{}
	var header json.RawMessage
	var system []domain.ContextSource
	parent := func() string {
		if model >= 0 {
			return b.Snapshot.Items[model].ID
		}
		if request >= 0 {
			return b.Snapshot.Items[request].ID
		}
		return ""
	}
	addSources := func(sources []domain.ContextSource, pid string, at time.Time) {
		for _, s := range sources {
			b.Add(domain.InspectionTimelineItem{ID: pid + ":" + s.ID, ParentID: pid, Kind: s.Kind, Role: s.Role, Title: s.Title, Text: s.Text, Raw: s.Raw, RawSource: s.RawSource, StartedAt: at, EndedAt: &at, Status: "completed"})
		}
	}
	for _, e := range snapshot.Events {
		if e.Time <= 0 {
			continue
		}
		at := time.UnixMilli(e.Time)
		var d struct {
			Turn      int             `json:"turn"`
			Step      int             `json:"step"`
			Content   json.RawMessage `json:"content"`
			Message   json.RawMessage `json:"message"`
			Header    json.RawMessage `json:"header"`
			Name      string          `json:"name"`
			Arguments string          `json:"arguments"`
			CallID    string          `json:"callId"`
			Reason    json.RawMessage `json:"reason"`
		}
		if json.Unmarshal(e.Data, &d) != nil {
			continue
		}
		item := domain.InspectionTimelineItem{ID: fmt.Sprintf("native:dsh:%d", e.Seq), ParentID: parent(), Raw: e.Data, RawSource: "native", StartedAt: at, EndedAt: &at, Status: "completed"}
		switch e.Type {
		case "turn/start":
			model = -1
			request = len(b.Snapshot.Items)
			item.ParentID = ""
			item.Kind = "request"
			item.Title = "Request"
			item.Status = "running"
			item.EndedAt = nil
		case "step/start":
			model = len(b.Snapshot.Items)
			item.Kind = "model_request"
			item.Title = fmt.Sprintf("Model request · step %d", d.Step)
			item.Status = "running"
			item.EndedAt = nil
			if request >= 0 {
				item.ParentID = b.Snapshot.Items[request].ID
			}
			b.Add(item)
			addSources(system, item.ID, at)
			addSources(dshDefinitions(header, "header"), item.ID, at)
			continue
		case "request/header":
			header = d.Header
			item.Kind = "request_settings"
			item.Title = "Request settings"
			item.Text = nativeinspection.JSON(d.Header)
			b.Add(item)
			addSources(dshDefinitions(header, "header"), parent(), at)
			continue
		case "user/message", "system/message", "developer/message":
			raw := e.Data
			if e.Type != "user/message" {
				raw = d.Message
			}
			sources := dshMessage(raw, fmt.Sprintf("event:%d", e.Seq), strings.TrimSuffix(e.Type, "/message"))
			if e.Type == "system/message" {
				system = sources
			}
			for _, s := range sources {
				if s.Kind == "user_request" {
					b.Title(request, s.Text)
				}
			}
			addSources(sources, parent(), at)
			continue
		case "assistant/message":
			for _, s := range dshMessage(d.Message, fmt.Sprintf("event:%d", e.Seq), "assistant") {
				if s.Kind != "tool_call" {
					addSources([]domain.ContextSource{s}, parent(), at)
				}
			}
			continue
		case "tool/call":
			item.ID = "native:" + d.CallID
			item.NativeID = d.CallID
			item.Kind = "tool_call"
			item.Role = "assistant"
			item.Title = d.Name
			item.Detail = json.RawMessage(d.Arguments)
			item.Text = nativeinspection.JSON(item.Detail)
			item.EndedAt = nil
			item.Status = "running"
			tools[d.CallID] = len(b.Snapshot.Items)
		case "tool/result":
			var result struct {
				ToolCallID string          `json:"toolCallId"`
				Content    json.RawMessage `json:"content"`
				IsError    bool            `json:"isError"`
			}
			_ = json.Unmarshal(d.Message, &result)
			item.Kind = "tool_result"
			item.Role = "tool"
			item.Title = "Tool result"
			item.Text = nativeinspection.ContentText(result.Content)
			if result.IsError {
				item.Status = "failed"
			}
			if i, ok := tools[result.ToolCallID]; ok {
				b.Complete(i, at, item.Status, "")
				item.ParentID = b.Snapshot.Items[i].ID
			}
		case "step/end":
			b.Complete(model, at, "completed", "")
			continue
		case "turn/end":
			var reason struct {
				Kind string `json:"kind"`
			}
			_ = json.Unmarshal(d.Reason, &reason)
			b.Complete(request, at, reason.Kind, "")
			continue
		default:
			if strings.HasPrefix(e.Type, "compaction/") {
				item.Kind = "compaction"
				item.Title = "Compaction"
				item.Text = nativeinspection.ContentText(e.Data)
			} else {
				continue
			}
		}
		if !b.Add(item) {
			break
		}
	}
	return b.Snapshot
}
