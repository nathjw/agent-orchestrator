package deepseekharnessacp

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/deepseekharness"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Native replay reads the committed log, not terminal output. Runtime-injected
// system reminders remain provider context and are not presented as human input.
func nativeHistory(id string, snapshot deepseekharness.NativeSessionSnapshot) ([]ports.ChatEvent, error) {
	var events []ports.ChatEvent
	turn := ""
	toolDetails := map[string]map[string]any{}
	emit := func(seq int, suffix string, event ports.ChatEvent) {
		event.ProviderConversationID = id
		event.ProviderTurnID = turn
		event.ProviderEventID = fmt.Sprintf("dsh:%s:%d:%s", id, seq, suffix)
		events = append(events, event)
	}
	for _, e := range snapshot.Events {
		switch e.Type {
		case "turn/start", "turn/end", "user/message", "assistant/message", "tool/call", "tool/result":
		default:
			continue // Provider configuration/log events have unrelated DTO shapes.
		}
		var d struct {
			Turn    int    `json:"turn"`
			Step    int    `json:"step"`
			ID      string `json:"id"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Source struct {
				Kind string `json:"kind"`
			} `json:"source"`
			Message struct {
				ID      string `json:"id"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
				ToolCallID string `json:"toolCallId"`
				IsError    bool   `json:"isError"`
			} `json:"message"`
			Reason struct {
				Kind string `json:"kind"`
			} `json:"reason"`
			CallID    string `json:"callId"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return nil, fmt.Errorf("DSH native event %d is malformed", e.Seq)
		}
		switch e.Type {
		case "turn/start":
			if turn != "" {
				return nil, ports.ErrChatHistoryUnsettled
			}
			turn = fmt.Sprintf("dsh:%s:turn:%d", id, d.Turn)
			emit(e.Seq, "start", ports.ChatEvent{Kind: ports.ChatEventTurnStarted, NativeTurnID: fmt.Sprint(d.Turn)})
		case "user/message":
			if d.Source.Kind != "user" {
				continue
			}
			var text strings.Builder
			for _, b := range d.Content {
				if b.Type == "text" {
					text.WriteString(b.Text)
				} else {
					return nil, fmt.Errorf("%w: DSH native user block %q", ports.ErrChatHistoryUnavailable, b.Type)
				}
			}
			emit(e.Seq, "user", ports.ChatEvent{Kind: ports.ChatEventUserMessageCompleted, NativeUserMessageID: d.ID, ProviderItemID: d.ID, Text: text.String()})
		case "assistant/message":
			var text strings.Builder
			for i, b := range d.Message.Content {
				if b.Type == "text" {
					text.WriteString(b.Text)
				} else if b.Type == "reasoning" {
					emit(e.Seq, fmt.Sprintf("reasoning:%d", i), ports.ChatEvent{Kind: ports.ChatEventActivityCompleted, ProviderItemID: fmt.Sprintf("%s:thinking:%d", d.Message.ID, i), ActivityKind: domain.ActivityKindReasoning, ActivityStatus: domain.ActivityStatusCompleted, Text: b.Text, Summary: "Thinking"})
				}
			}
			if text.Len() > 0 {
				emit(e.Seq, "assistant", ports.ChatEvent{Kind: ports.ChatEventMessageCompleted, ProviderItemID: d.Message.ID, Text: text.String()})
			}
		case "tool/call":
			var input any
			if json.Unmarshal([]byte(d.Arguments), &input) != nil {
				input = d.Arguments
			}
			detail := map[string]any{"protocol": "acp", "toolKind": "other", "input": input, "output": "", "tool": d.Name}
			toolDetails[d.CallID] = detail
			encoded, _ := json.Marshal(detail)
			emit(e.Seq, "tool", ports.ChatEvent{Kind: ports.ChatEventActivityStarted, ProviderItemID: d.CallID, ActivityKind: domain.ActivityKindMCPTool, ActivityStatus: domain.ActivityStatusRunning, Summary: d.Name, Detail: encoded})
		case "tool/result":
			status := domain.ActivityStatusCompleted
			if d.Message.IsError {
				status = domain.ActivityStatusFailed
			}
			var text strings.Builder
			for _, b := range d.Message.Content {
				if b.Type == "text" {
					text.WriteString(b.Text)
				}
			}
			detail := toolDetails[d.Message.ToolCallID]
			if detail == nil {
				return nil, ports.ErrChatHistoryUnsettled
			}
			detail["output"] = text.String()
			encoded, _ := json.Marshal(detail)
			title, _ := detail["tool"].(string)
			emit(e.Seq, "tool-result", ports.ChatEvent{Kind: ports.ChatEventActivityCompleted, ProviderItemID: d.Message.ToolCallID, ActivityKind: domain.ActivityKindMCPTool, ActivityStatus: status, Summary: title, Text: text.String(), Detail: encoded})
		case "turn/end":
			if turn == "" {
				return nil, ports.ErrChatHistoryUnsettled
			}
			var state domain.TurnState
			switch d.Reason.Kind {
			case "completed":
				state = domain.TurnStateRecovered
			case "error", "blocked":
				state = domain.TurnStateFailed
			case "aborted", "interrupted", "forked", "max-tokens":
				state = domain.TurnStateInterrupted
			default:
				return nil, fmt.Errorf("%w: DSH turn outcome %q", ports.ErrChatHistoryUnavailable, d.Reason.Kind)
			}
			emit(e.Seq, "end", ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, TurnState: state})
			turn = ""
		}
	}
	if turn != "" {
		return nil, ports.ErrChatHistoryUnsettled
	}
	return events, nil
}
