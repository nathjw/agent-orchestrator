package opencodev2

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/nativeinspection"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type capturedRequest struct {
	ID   string          `json:"id"`
	At   string          `json:"at"`
	Kind string          `json:"kind"`
	Body json.RawMessage `json:"body"`
}

func readRequestCapture(ctx context.Context, ref ports.NativeInspectionRequest, id string) ([]capturedRequest, string) {
	if ctx.Err() != nil {
		return nil, "Request inspection was canceled."
	}
	if ref.OwnerSessionID == "" || !nativeSessionID.MatchString(id) || !filepath.IsAbs(ref.DataDir) {
		return nil, ""
	}
	f, err := os.Open(filepath.Join(ref.DataDir, "agent-runtime", "opencode-v2", "inspection", id+".json"))
	if os.IsNotExist(err) {
		return nil, ""
	}
	if err != nil {
		return nil, "Recorded request bodies could not be read."
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	if err != nil || len(data) > 8<<20 {
		return nil, "Recorded request bodies exceed the inspection limit."
	}
	var doc struct {
		Version   int               `json:"version"`
		Owner     domain.SessionID  `json:"ownerSessionId"`
		NativeID  string            `json:"nativeId"`
		Truncated bool              `json:"truncated"`
		Requests  []capturedRequest `json:"requests"`
	}
	if json.Unmarshal(data, &doc) != nil || doc.Version != 1 || doc.Owner != ref.OwnerSessionID || doc.NativeID != id {
		return nil, "Recorded request identity did not match this session; ignored."
	}
	if len(doc.Requests) > 64 {
		return nil, "Recorded request count exceeds the inspection limit."
	}
	if doc.Truncated {
		return doc.Requests, "Only recent captured model requests are retained."
	}
	return doc.Requests, ""
}
func addCapturedRequests(out domain.NativeTimelineSnapshot, captures []capturedRequest) domain.NativeTimelineSnapshot {
	if len(captures) == 0 {
		return out
	}
	primary := []capturedRequest{}
	for _, c := range captures {
		if c.Kind == "primary" {
			primary = append(primary, c)
		}
	}
	generations := []int{}
	for i, item := range out.Items {
		if item.Kind == "model_request" {
			generations = append(generations, i)
		}
	}
	matched := map[string]int{}
	if len(generations) == len(primary) {
		valid := true
		for i, c := range primary {
			at, err := time.Parse(time.RFC3339Nano, c.At)
			if err != nil || out.Items[generations[i]].StartedAt.Sub(at).Abs() > 2*time.Minute {
				valid = false
				break
			}
		}
		if valid {
			for i, c := range primary {
				matched[c.ID] = generations[i]
			}
		}
	}
	extra := []domain.InspectionTimelineItem{}
	for _, c := range captures {
		at, err := time.Parse(time.RFC3339Nano, c.At)
		if err != nil {
			continue
		}
		parent := ""
		for _, item := range out.Items {
			if item.Kind == "request" && !item.StartedAt.After(at) {
				parent = item.ID
			}
		}
		id := "native:captured:" + c.ID
		if i, ok := matched[c.ID]; ok {
			out.Items[i].Raw = c.Body
			out.Items[i].RawSource = "provider-request-body"
			out.Items[i].Title = "Model request"
			id = out.Items[i].ID
		} else {
			extra = append(extra, domain.InspectionTimelineItem{ID: id, ParentID: parent, Kind: "model_request", Title: "Captured request · " + c.Kind, Raw: c.Body, RawSource: "provider-request-body", StartedAt: at, EndedAt: &at, Status: "completed"})
		}
		for _, s := range nativeinspection.RequestSources(c.Body) {
			extra = append(extra, domain.InspectionTimelineItem{ID: id + ":" + s.ID, ParentID: id, Kind: s.Kind, Role: s.Role, Title: s.Title, Text: s.Text, Raw: s.Raw, RawSource: s.RawSource, StartedAt: at, EndedAt: &at, Status: "completed", Truncated: s.Truncated})
		}
	}
	b := nativeinspection.New()
	for _, item := range append(out.Items, extra...) {
		if !b.Add(item) {
			break
		}
	}
	b.Snapshot.BindingID = out.BindingID
	b.Snapshot.Warnings = append(b.Snapshot.Warnings, out.Warnings...)
	return b.Snapshot
}
