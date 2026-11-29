package claudecode

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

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

type timelineRequestContext struct {
	system [sha256.Size]byte
	tools  map[[sha256.Size]byte]struct{}
}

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
	b := nativeinspection.New()
	children := []nativeChild{}
	f, err := os.Open(path)
	if err != nil {
		return b.Snapshot, nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return b.Snapshot, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > contextScanLimit {
		b.Snapshot.Warnings = append(b.Snapshot.Warnings, "Native timeline exceeds the bounded reader.")
		return b.Snapshot, nil, nil
	}
	scanner := bufio.NewScanner(io.NewSectionReader(f, 0, info.Size()))
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	request, model := -1, -1
	tools := map[string]int{}
	models := map[string]string{}
	shapes := map[string]json.RawMessage{}
	requestContexts := map[string]timelineRequestContext{}
	shapeBytes := 0
	line := 0
	parent := func() string {
		if model >= 0 {
			return b.Snapshot.Items[model].ID
		}
		if request >= 0 {
			return b.Snapshot.Items[request].ID
		}
		return ""
	}
	add := func(item domain.InspectionTimelineItem) bool { return b.Add(item) }
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return b.Snapshot, children, err
		}
		line++
		raw := scanner.Bytes()
		var r struct {
			timelineRecord
			ID          string          `json:"id"`
			QuerySource string          `json:"querySource"`
			RequestRef  string          `json:"requestRef"`
			ShapeHash   string          `json:"shapeHash"`
			Shape       json.RawMessage `json:"shape"`
		}
		if json.Unmarshal(raw, &r) != nil || r.SessionID != nativeID {
			continue
		}
		if r.Type == "api-request-shape" {
			if shapeBytes+len(r.Shape) <= 4<<20 {
				shapes[r.ShapeHash] = append(json.RawMessage(nil), r.Shape...)
				shapeBytes += len(r.Shape)
			}
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, r.Timestamp)
		if err != nil {
			continue
		}
		if r.Type == "api-request" {
			if model >= 0 && b.Snapshot.Items[model].EndedAt == nil {
				b.Complete(model, at, "completed", "")
			}
			id := r.ID
			if id == "" {
				id = fmt.Sprint(line)
			}
			pid := ""
			if request >= 0 {
				pid = b.Snapshot.Items[request].ID
			}
			model = len(b.Snapshot.Items)
			item := domain.InspectionTimelineItem{ID: prefix + "model:" + id, ParentID: pid, Kind: "model_request", Title: "Model request", Status: "running", StartedAt: at, Raw: raw, RawSource: "native"}
			if r.QuerySource != "" && r.QuerySource != "sdk" && r.QuerySource != "repl_main_thread" {
				item.Title = "System request · " + r.QuerySource
			}
			if !add(item) {
				break
			}
			models[id] = item.ID
			var shape struct {
				System json.RawMessage   `json:"system"`
				Tools  []json.RawMessage `json:"tools"`
			}
			if json.Unmarshal(shapes[r.ShapeHash], &shape) == nil {
				// Keep unchanged setup from crowding out conversation history. Main
				// and auxiliary requests have independent catalogs; removed entries
				// are shown again if a later request reintroduces them.
				scope := r.QuerySource
				if scope == "sdk" || scope == "repl_main_thread" {
					scope = ""
				}
				previous := requestContexts[scope]
				current := timelineRequestContext{system: sha256.Sum256(shape.System), tools: map[[sha256.Size]byte]struct{}{}}
				if len(shape.System) > 0 && current.system != previous.system {
					add(domain.InspectionTimelineItem{ID: item.ID + ":system", ParentID: item.ID, Kind: "system_prompt", Role: "system", Title: "System prompt", Text: contextBlockText(shape.System), Raw: shape.System, RawSource: "native", StartedAt: at, EndedAt: &at, Status: "completed"})
				}
				for n, tool := range shape.Tools {
					hash := sha256.Sum256(tool)
					current.tools[hash] = struct{}{}
					if _, unchanged := previous.tools[hash]; unchanged {
						continue
					}
					var d struct {
						Name string `json:"name"`
					}
					_ = json.Unmarshal(tool, &d)
					add(domain.InspectionTimelineItem{ID: fmt.Sprintf("%s:definition:%d", item.ID, n), ParentID: item.ID, Kind: "tool_definition", Role: "system", Title: d.Name, Text: nativeinspection.JSON(tool), Raw: tool, RawSource: "native", StartedAt: at, EndedAt: &at, Status: "completed"})
				}
				requestContexts[scope] = current
			}
			continue
		}
		if r.Type != "user" && r.Type != "assistant" {
			continue
		}
		if r.UUID == "" {
			r.UUID = fmt.Sprintf("record-%d", line)
		}
		sources := nativeinspection.Sources(prefix+r.UUID, r.Message.Role, r.Message.Content)
		if r.Type == "user" {
			prompt := []string{}
			for _, s := range sources {
				if s.Kind == "user_request" {
					prompt = append(prompt, s.Text)
				}
			}
			if len(prompt) > 0 {
				if request >= 0 && b.Snapshot.Items[request].EndedAt == nil {
					b.Complete(request, at, "recovered", "")
				}
				model = -1
				request = len(b.Snapshot.Items)
				if !add(domain.InspectionTimelineItem{ID: prefix + r.UUID, Kind: "request", Title: strings.Join(prompt, "\n\n"), Text: strings.Join(prompt, "\n\n"), Raw: raw, RawSource: "native", Role: "user", Status: "running", StartedAt: at}) {
					break
				}
			}
		}
		for i, s := range sources {
			pid := parent()
			if r.RequestRef != "" && models[r.RequestRef] != "" {
				pid = models[r.RequestRef]
			}
			item := domain.InspectionTimelineItem{ID: fmt.Sprintf("%s%s:block:%d", prefix, r.UUID, i), ParentID: pid, Kind: s.Kind, Role: s.Role, Title: s.Title, Text: s.Text, Raw: s.Raw, RawSource: "native", StartedAt: at, EndedAt: &at, Status: "completed"}
			var block timelineBlock
			_ = json.Unmarshal(s.Raw, &block)
			if s.Kind == "tool_call" {
				item.ID = prefix + block.ID
				item.NativeID = block.ID
				item.Title = block.Name
				item.Detail = block.Input
				item.EndedAt = nil
				item.Status = "running"
				if block.Name == "Agent" || block.Name == "Task" {
					item.Kind = "subagent"
				}
			}
			if s.Kind == "tool_result" {
				if index, ok := tools[block.ToolUseID]; ok {
					status := "completed"
					if block.IsError {
						status = "failed"
					}
					b.Complete(index, at, status, "")
					item.ParentID = b.Snapshot.Items[index].ID
					var result struct {
						AgentID string `json:"agentId"`
					}
					_ = json.Unmarshal(r.ToolUseResult, &result)
					if result.AgentID != "" && b.Snapshot.Items[index].Kind == "subagent" {
						children = append(children, nativeChild{result.AgentID, b.Snapshot.Items[index].ID})
					}
				}
			}
			index := len(b.Snapshot.Items)
			if !add(item) {
				break
			}
			if s.Kind == "tool_call" && len(b.Snapshot.Items) > index {
				// Results may follow after the display budget is exhausted. Only
				// reference calls the builder actually retained in the snapshot.
				tools[block.ID] = index
			}
		}
		if r.Message.StopReason != "" && model >= 0 {
			b.Complete(model, at, "completed", "")
		}
		if r.Message.StopReason == "end_turn" && request >= 0 {
			b.Complete(request, at, "completed", "")
		}
	}
	if err := scanner.Err(); err != nil {
		return b.Snapshot, children, err
	}
	sort.SliceStable(b.Snapshot.Items, func(i, j int) bool { return b.Snapshot.Items[i].StartedAt.Before(b.Snapshot.Items[j].StartedAt) })
	return b.Snapshot, children, nil
}
