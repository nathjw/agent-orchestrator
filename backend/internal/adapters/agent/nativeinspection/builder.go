// Package nativeinspection bounds provider-owned history for read-only views.
package nativeinspection

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Builder enforces shared text/item limits and omits structured thinking data.
type Builder struct {
	Snapshot         domain.NativeTimelineSnapshot
	remaining        int
	missingTimestamp bool
}

// New creates a bounded native timeline builder.
func New() *Builder {
	return &Builder{Snapshot: domain.NativeTimelineSnapshot{Items: []domain.InspectionTimelineItem{}, Warnings: []string{}}, remaining: 4 << 20}
}

// Text extracts only literal text content, never reasoning or encoded attachments.
func Text(raw json.RawMessage) string {
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var text strings.Builder
	for _, block := range blocks {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return text.String()
}

// Add retains one bounded span with a real native timestamp.
func (b *Builder) Add(item domain.InspectionTimelineItem) bool {
	if len(b.Snapshot.Items) >= 2000 || b.remaining <= 0 {
		if len(b.Snapshot.Warnings) == 0 {
			b.Snapshot.Warnings = append(b.Snapshot.Warnings, "Native history reached its display limit.")
		}
		return false
	}
	if item.StartedAt.IsZero() {
		if !b.missingTimestamp {
			b.Snapshot.Warnings = append(b.Snapshot.Warnings, "A native event without a recorded timestamp was omitted.")
			b.missingTimestamp = true
		}
		return true
	}
	if len(item.Title) > 140 {
		item.Title = cut(item.Title, 140)
	}
	limit := max(0, min(b.remaining, 64<<10))
	if len(item.Text) > limit {
		item.Text = cut(item.Text, limit)
		item.Truncated = true
	}
	b.remaining -= len(item.Text)
	if len(item.Detail) > min(b.remaining, 32<<10) {
		item.Detail = nil
		item.Truncated = true
	} else {
		item.Detail = SafeDetail(item.Detail)
		if len(item.Detail) > min(b.remaining, 32<<10) {
			item.Detail = nil
			item.Truncated = true
		}
		b.remaining -= len(item.Detail)
	}
	b.Snapshot.Items = append(b.Snapshot.Items, item)
	return true
}
func cut(text string, limit int) string {
	text = text[:limit]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text
}

// SafeDetail removes typed reasoning/signature content from structured tool data.
func SafeDetail(raw json.RawMessage) json.RawMessage {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	var clean func(any) any
	clean = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			if kind, _ := x["type"].(string); kind == "reasoning" || kind == "thinking" || kind == "redacted_thinking" {
				return map[string]any{"type": "omitted"}
			}
			result := map[string]any{}
			for key, value := range x {
				switch strings.ToLower(key) {
				case "reasoning", "thinking", "signature", "encrypted_content":
					continue
				}
				result[key] = clean(value)
			}
			return result
		case []any:
			result := make([]any, 0, len(x))
			for _, item := range x {
				result = append(result, clean(item))
			}
			return result
		default:
			return v
		}
	}
	result, _ := json.Marshal(clean(value))
	return result
}

// Title sets a bounded label on an existing request.
func (b *Builder) Title(index int, title string) {
	if index >= 0 && index < len(b.Snapshot.Items) {
		if len(title) > 140 {
			title = cut(title, 140)
		}
		b.Snapshot.Items[index].Title = title
	}
}

// Complete closes an existing span and bounds newly retained output.
func (b *Builder) Complete(index int, at time.Time, status, text string) {
	if index < 0 || index >= len(b.Snapshot.Items) {
		return
	}
	item := &b.Snapshot.Items[index]
	item.EndedAt = &at
	item.Status = status
	if text != "" {
		limit := max(0, min(b.remaining, 64<<10))
		if len(text) > limit {
			text = cut(text, limit)
			item.Truncated = true
		}
		item.Text = text
		b.remaining -= len(text)
	}
}
