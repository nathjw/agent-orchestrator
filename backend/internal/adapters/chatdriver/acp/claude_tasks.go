package acp

import (
	"encoding/json"
	"encoding/xml"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/commanddetail"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type claudeSDKMessage struct {
	Type        string `json:"type"`
	Subtype     string `json:"subtype"`
	State       string `json:"state"`
	UUID        string `json:"uuid"`
	TaskID      string `json:"task_id"`
	ToolUseID   string `json:"tool_use_id"`
	Status      string `json:"status"`
	Description string `json:"description"`
	Summary     string `json:"summary"`
	IsSynthetic bool   `json:"isSynthetic"`
	Origin      struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Patch struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	} `json:"patch"`
}

// Keep the provider's task facts as completed system events: a Monitor's launch
// tool has finished, but the watch can outlive its turn. A running activity would
// be settled by turn completion. No task output files or processes are read here.
func claudeBackgroundTaskEvent(message claudeSDKMessage) (ports.ChatEvent, bool) {
	if message.UUID == "" {
		return ports.ChatEvent{}, false
	}
	eventName := "claude.background_task"
	taskID, toolID, status, text := message.TaskID, message.ToolUseID, message.Status, message.Summary
	switch {
	case message.Type == "system":
		switch message.Subtype {
		case "init":
			eventName = "claude.background_tasks_reset"
		case "task_started":
			status, text = "running", message.Description
		case "task_progress":
			if text == "" {
				text = message.Description
			}
		case "task_updated":
			status, text = message.Patch.Status, message.Patch.Error
		case "task_notification":
		default:
			return ports.ChatEvent{}, false
		}
	case message.Type == "user" && (message.Origin.Kind == "task-notification" || (message.Origin.Kind == "" && message.IsSynthetic)):
		var content string
		if json.Unmarshal(message.Message.Content, &content) != nil {
			var blocks []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if json.Unmarshal(message.Message.Content, &blocks) != nil {
				return ports.ChatEvent{}, false
			}
			for _, block := range blocks {
				if block.Type == "text" {
					content += block.Text
				}
			}
		}
		content = strings.TrimSpace(content)
		if !strings.HasPrefix(content, "<task-notification>") {
			return ports.ChatEvent{}, false
		}
		var note struct {
			TaskID  string `xml:"task-id"`
			ToolID  string `xml:"tool-use-id"`
			Status  string `xml:"status"`
			Summary string `xml:"summary"`
			Event   string `xml:"event"`
		}
		// Decode the envelope only; Claude may append a reminder after it.
		// Claude XML-escapes stdout but leaves terminal control sequences intact.
		// Strip those before XML validation so colored command output is readable.
		if xml.NewDecoder(strings.NewReader(ansi.Strip(content))).Decode(&note) != nil {
			return ports.ChatEvent{}, false
		}
		taskID, toolID, status, text = note.TaskID, note.ToolID, note.Status, note.Event
		if !strings.HasPrefix(note.Summary, "Monitor event:") {
			return ports.ChatEvent{}, false
		}
		// Output can contain terminal-looking text. The SDK's structured task
		// status reports completion; stdout alone must not settle a watch.
	default:
		return ports.ChatEvent{}, false
	}
	if taskID == "" && eventName != "claude.background_tasks_reset" {
		return ports.ChatEvent{}, false
	}
	text, truncated := commanddetail.TailChars(text, commanddetail.MaxOutputChars)
	detail := map[string]any{"event": eventName}
	if taskID != "" {
		detail["backgroundTask"] = map[string]any{"id": taskID, "status": status, "toolUseId": toolID}
	}
	if text != "" {
		detail["text"] = text
		if message.Type == "user" {
			detail["output"] = text
		}
		if truncated {
			detail["textTruncated"] = true
		}
	}
	encoded, _ := json.Marshal(detail)
	return ports.ChatEvent{
		Kind: ports.ChatEventActivityCompleted, ActivityKind: domain.ActivityKindSystem,
		ActivityStatus: domain.ActivityStatusCompleted, Summary: "Background task", Detail: encoded,
	}, true
}
