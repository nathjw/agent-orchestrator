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

type inspectionMessage struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Text    string `json:"text"`
	Outcome string `json:"outcome"`
	Time    struct {
		Created   int64 `json:"created"`
		Completed int64 `json:"completed"`
	} `json:"time"`
	Content []struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Text string `json:"text"`
		Name string `json:"name"`
		Time struct {
			Created   int64 `json:"created"`
			Completed int64 `json:"completed"`
		} `json:"time"`
		State struct {
			Input   json.RawMessage `json:"input"`
			Content json.RawMessage `json:"content"`
			Status  string          `json:"status"`
		} `json:"state"`
	} `json:"content"`
}

// ReadNativeTimeline uses OpenCode's existing versioned export, never its mutable
// database or model API. Export identity and working directory remain verified.
func (p *Plugin) ReadNativeTimeline(ctx context.Context, ref ports.NativeInspectionRequest) (domain.NativeTimelineSnapshot, error) {
	id := ref.NativeSessionID
	if strings.HasPrefix(id, "ao-harness:") {
		var err error
		id, err = opencodeidentity.Decode(domain.HarnessOpenCodeV2, id)
		if err != nil {
			return domain.NativeTimelineSnapshot{}, err
		}
	}
	doc, err := p.exportSession(ctx, id, ref.WorkspacePath, ref.Env)
	if err != nil {
		return domain.NativeTimelineSnapshot{}, err
	}
	if _, err := validateNativeExport(doc, id, ref.WorkspacePath); err != nil {
		return domain.NativeTimelineSnapshot{}, err
	}
	out := openCodeTimeline(doc)
	out.BindingID = ref.NativeSessionID
	return out, nil
}
func openCodeTimeline(doc map[string]any) domain.NativeTimelineSnapshot {
	builder := nativeinspection.New()
	events, _ := doc["messages"].([]any)
	request := ""
	requestIndex := -1
	for _, raw := range events {
		data, err := json.Marshal(raw)
		if err != nil {
			continue
		}
		var event inspectionMessage
		if json.Unmarshal(data, &event) != nil {
			continue
		}
		at := time.Time{}
		if event.Time.Created > 0 {
			at = time.UnixMilli(event.Time.Created)
		}
		switch event.Type {
		case "user":
			request = "native:" + event.ID
			requestIndex = len(builder.Snapshot.Items)
			if !builder.Add(domain.InspectionTimelineItem{ID: request, Kind: "request", Title: event.Text, Text: event.Text, Status: "running", StartedAt: at}) {
				return builder.Snapshot
			}
		case "idle":
			if requestIndex >= 0 && requestIndex < len(builder.Snapshot.Items) && !at.IsZero() {
				item := &builder.Snapshot.Items[requestIndex]
				item.EndedAt = &at
				item.Status = "completed"
				if event.Outcome != "" && event.Outcome != "success" && event.Outcome != "completed" {
					item.Status = event.Outcome
				}
			}
		case "assistant":
			end := (*time.Time)(nil)
			if event.Time.Completed > 0 {
				value := time.UnixMilli(event.Time.Completed)
				end = &value
			}
			for index, block := range event.Content {
				item := domain.InspectionTimelineItem{ID: fmt.Sprintf("native:%s:%d", event.ID, index), ParentID: request, StartedAt: at, EndedAt: end, Status: "completed"}
				switch block.Type {
				case "text":
					item.Kind = "assistant"
					item.Title = "Response"
					item.Text = block.Text
				case "tool":
					item.ID = "native:" + block.ID
					item.NativeID = block.ID
					item.Kind = "tool"
					item.Title = block.Name
					item.Status = block.State.Status
					item.Text = nativeinspection.Text(block.State.Content)
					item.Detail = block.State.Input
					if block.Name == "task" {
						item.Kind = "subagent"
					}
					if block.Time.Created > 0 {
						item.StartedAt = time.UnixMilli(block.Time.Created)
					}
					if block.Time.Completed > 0 {
						value := time.UnixMilli(block.Time.Completed)
						item.EndedAt = &value
					}
				default:
					continue
				}
				if !builder.Add(item) {
					return builder.Snapshot
				}
			}
		}
	}
	return builder.Snapshot
}
