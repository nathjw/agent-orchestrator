package claudecode

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/nativeinspection"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

var _ ports.AgentNativeTimelineReader = (*Plugin)(nil)
var timelineAgentID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

type timelineRecord struct {
	Type      string `json:"type"`
	UUID      string `json:"uuid"`
	SessionID string `json:"sessionId"`
	Timestamp string `json:"timestamp"`
	Message   struct {
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content"`
		StopReason string          `json:"stop_reason"`
	} `json:"message"`
	ToolUseResult json.RawMessage `json:"toolUseResult"`
}
type timelineBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Text      string          `json:"text"`
	ToolUseID string          `json:"tool_use_id"`
	Input     json.RawMessage `json:"input"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}
type nativeChild struct{ agentID, parentID string }

// ReadNativeTimeline uses explicit native tool/result relationships. It never
// guesses a child's ownership from another AO session or scans unrelated files.
func (p *Plugin) ReadNativeTimeline(ctx context.Context, ref ports.NativeInspectionRequest) (domain.NativeTimelineSnapshot, error) {
	path, found, err := p.LocateTranscript(ctx, ref.NativeSessionRef)
	if err != nil {
		return domain.NativeTimelineSnapshot{}, err
	}
	if !found {
		return domain.NativeTimelineSnapshot{}, nil
	}
	out, children, err := readClaudeTimeline(ctx, path, ref.NativeSessionID, "native:")
	out.BindingID = ref.NativeSessionID
	if err != nil {
		return out, err
	}
	root := strings.TrimSuffix(path, filepath.Ext(path))
	fileBudget := int64(64 << 20)
	textBudget := 4 << 20
	for _, item := range out.Items {
		textBudget -= len(item.Text) + len(item.Detail)
	}
	for i, child := range children {
		if i >= 32 || len(out.Items) >= 2000 {
			out.Warnings = append(out.Warnings, "Native child history reached its display limit.")
			break
		}
		if !timelineAgentID.MatchString(child.agentID) {
			continue
		}
		childPath := filepath.Join(root, "subagents", "agent-"+child.agentID+".jsonl")
		resolved, readErr := filepath.EvalSymlinks(childPath)
		base, baseErr := filepath.EvalSymlinks(root)
		if readErr != nil || baseErr != nil || !strings.HasPrefix(resolved, base+string(filepath.Separator)) {
			out.Warnings = append(out.Warnings, "A native agent's retained child transcript is unavailable.")
			continue
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil || info.Size() > fileBudget {
			out.Warnings = append(out.Warnings, "Native child files reached their read limit.")
			continue
		}
		fileBudget -= info.Size()
		childView, _, readErr := readClaudeTimeline(ctx, resolved, ref.NativeSessionID, "native-child:"+child.agentID+":")
		if readErr != nil {
			out.Warnings = append(out.Warnings, "A native agent's retained child transcript could not be read.")
			continue
		}
		for _, item := range childView.Items {
			if len(out.Items) >= 2000 || len(item.Text)+len(item.Detail) > textBudget {
				out.Warnings = append(out.Warnings, "Native child detail reached its display limit.")
				break
			}
			textBudget -= len(item.Text) + len(item.Detail)
			if item.ParentID == "" {
				item.ParentID = child.parentID
			}
			out.Items = append(out.Items, item)
		}
		out.Warnings = append(out.Warnings, childView.Warnings...)
	}
	return out, nil
}

func readClaudeTimeline(ctx context.Context, path, nativeID, prefix string) (domain.NativeTimelineSnapshot, []nativeChild, error) {
	out := domain.NativeTimelineSnapshot{Items: []domain.InspectionTimelineItem{}, Warnings: []string{}}
	file, err := os.Open(path)
	if err != nil {
		return out, nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return out, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > contextScanLimit {
		out.Warnings = append(out.Warnings, "Native timeline exceeds the bounded reader.")
		return out, nil, nil
	}
	scanner := bufio.NewScanner(io.NewSectionReader(file, 0, info.Size()))
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	request := -1
	tools := map[string]int{}
	children := []nativeChild{}
	budget := 4 << 20
	text := func(value string) string {
		if len(value) > min(budget, 64<<10) {
			value = value[:min(budget, 64<<10)]
			for !utf8.ValidString(value) {
				value = value[:len(value)-1]
			}
		}
		budget -= len(value)
		return value
	}
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return out, children, err
		}
		if len(out.Items) >= 2000 || budget <= 0 {
			out.Warnings = append(out.Warnings, "Native timeline detail reached its display limit.")
			break
		}
		var record timelineRecord
		if json.Unmarshal(scanner.Bytes(), &record) != nil || record.SessionID != nativeID || (record.Type != "user" && record.Type != "assistant") {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, record.Timestamp)
		if err != nil {
			continue
		}
		var blocks []timelineBlock
		if json.Unmarshal(record.Message.Content, &blocks) != nil {
			var plain string
			if json.Unmarshal(record.Message.Content, &plain) == nil {
				blocks = []timelineBlock{{Type: "text", Text: plain}}
			}
		}
		parent := ""
		if request >= 0 {
			parent = out.Items[request].ID
		}
		if record.Type == "user" {
			var prompt strings.Builder
			for _, block := range blocks {
				if block.Type == "text" {
					prompt.WriteString(block.Text)
				}
			}
			if prompt.Len() > 0 {
				if request >= 0 && out.Items[request].EndedAt == nil {
					end := at
					out.Items[request].EndedAt = &end
					out.Items[request].Status = "recovered"
				}
				request = len(out.Items)
				body := text(prompt.String())
				title := body
				if len(title) > 100 {
					title = title[:100]
					for !utf8.ValidString(title) {
						title = title[:len(title)-1]
					}
				}
				out.Items = append(out.Items, domain.InspectionTimelineItem{ID: prefix + record.UUID, Kind: "request", Title: title, Text: body, Status: "running", StartedAt: at})
			}
			for _, block := range blocks {
				if block.Type != "tool_result" {
					continue
				}
				index, found := tools[block.ToolUseID]
				if !found {
					continue
				}
				end := at
				out.Items[index].EndedAt = &end
				out.Items[index].Status = "completed"
				if block.IsError {
					out.Items[index].Status = "failed"
				}
				out.Items[index].Text = text(nativeBlockText(block.Content))
				var result struct {
					AgentID string `json:"agentId"`
				}
				_ = json.Unmarshal(record.ToolUseResult, &result)
				if result.AgentID != "" && out.Items[index].Kind == "subagent" {
					children = append(children, nativeChild{result.AgentID, out.Items[index].ID})
				}
			}
			continue
		}
		for i, block := range blocks {
			switch block.Type {
			case "text":
				if block.Text == "" {
					continue
				}
				end := at
				out.Items = append(out.Items, domain.InspectionTimelineItem{ID: fmt.Sprintf("%s%s:%d", prefix, record.UUID, i), ParentID: parent, Kind: "assistant", Title: "Response", Text: text(block.Text), Status: "completed", StartedAt: at, EndedAt: &end})
			case "tool_use":
				kind := "tool"
				if block.Name == "Agent" || block.Name == "Task" {
					kind = "subagent"
				}
				detail := json.RawMessage(nil)
				if len(block.Input) <= 32<<10 && json.Valid(block.Input) {
					detail = block.Input
					budget -= len(detail)
				}
				tools[block.ID] = len(out.Items)
				out.Items = append(out.Items, domain.InspectionTimelineItem{ID: prefix + block.ID, NativeID: block.ID, ParentID: parent, Kind: kind, Title: block.Name, Detail: detail, Status: "running", StartedAt: at})
			}
		}
		if record.Message.StopReason == "end_turn" && request >= 0 {
			end := at
			out.Items[request].EndedAt = &end
			out.Items[request].Status = "completed"
		}
	}
	if err := scanner.Err(); err != nil {
		return out, children, err
	}
	sort.SliceStable(out.Items, func(i, j int) bool { return out.Items[i].StartedAt.Before(out.Items[j].StartedAt) })

	bounded := nativeinspection.New()
	for _, item := range out.Items {
		if !bounded.Add(item) {
			break
		}
	}
	bounded.Snapshot.Warnings = append(bounded.Snapshot.Warnings, out.Warnings...)
	return bounded.Snapshot, children, nil
}
func nativeBlockText(raw json.RawMessage) string {
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain
	}
	var blocks []timelineBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var out strings.Builder
	for _, block := range blocks {
		if block.Type == "text" {
			out.WriteString(block.Text)
		}
	}
	return out.String()
}
