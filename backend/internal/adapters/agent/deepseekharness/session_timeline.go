package deepseekharness

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/nativeinspection"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

var _ ports.AgentNativeTimelineReader = (*Plugin)(nil)

// ReadNativeTimeline uses the installed versioned DSH persistence reader without
// applying handoff's settled-history requirement to this read-only snapshot.
func (p *Plugin) ReadNativeTimeline(ctx context.Context, ref ports.NativeInspectionRequest) (domain.NativeTimelineSnapshot, error) {
	snapshot, err := p.ReadNativeSession(ctx, ref.NativeSessionID, ref.WorkspacePath, ref.DataDir, ref.Env)
	if err != nil {
		return domain.NativeTimelineSnapshot{}, err
	}
	out := dshTimeline(snapshot)
	out.BindingID = ref.NativeSessionID
	return out, nil
}
func dshTimeline(snapshot NativeSessionSnapshot) domain.NativeTimelineSnapshot {
	builder := nativeinspection.New()
	parent := ""
	request := -1
	tools := map[string]int{}
	for _, event := range snapshot.Events {
		if event.Time <= 0 {
			continue
		}
		at := time.UnixMilli(event.Time)
		var data struct {
			Turn      int             `json:"turn"`
			ID        string          `json:"id"`
			Content   json.RawMessage `json:"content"`
			Name      string          `json:"name"`
			Arguments string          `json:"arguments"`
			CallID    string          `json:"callId"`
			Message   struct {
				Content    json.RawMessage `json:"content"`
				ToolCallID string          `json:"toolCallId"`
				IsError    bool            `json:"isError"`
			} `json:"message"`
			Reason struct {
				Kind string `json:"kind"`
			} `json:"reason"`
		}
		if json.Unmarshal(event.Data, &data) != nil {
			continue
		}
		item := domain.InspectionTimelineItem{ID: fmt.Sprintf("native:dsh:%d", event.Seq), ParentID: parent, StartedAt: at, Status: "completed", EndedAt: &at}
		switch event.Type {
		case "turn/start":
			parent = fmt.Sprintf("native:dsh:turn:%d", data.Turn)
			item.ID = parent
			item.ParentID = ""
			item.Kind = "request"
			item.Title = "Request"
			item.Status = "running"
			item.EndedAt = nil
			request = len(builder.Snapshot.Items)
		case "user/message":
			item.Kind = "user"
			item.Title = "Request text"
			item.Text = nativeinspection.Text(data.Content)
			builder.Title(request, item.Text)
		case "assistant/message":
			item.Kind = "assistant"
			item.Title = "Response"
			item.Text = nativeinspection.Text(data.Message.Content)
		case "tool/call":
			item.ID = "native:" + data.CallID
			item.NativeID = data.CallID
			item.Kind = "tool"
			item.Title = data.Name
			item.Status = "running"
			item.EndedAt = nil
			item.Detail = json.RawMessage(data.Arguments)
			tools[data.CallID] = len(builder.Snapshot.Items)

		case "tool/result":
			if index, found := tools[data.Message.ToolCallID]; found {
				status := "completed"
				if data.Message.IsError {
					status = "failed"
				}
				builder.Complete(index, at, status, nativeinspection.Text(data.Message.Content))
			}
			continue
		case "turn/end":
			builder.Complete(request, at, data.Reason.Kind, "")
			continue

		default:
			continue
		}
		if !builder.Add(item) {
			break
		}
	}
	return builder.Snapshot
}
