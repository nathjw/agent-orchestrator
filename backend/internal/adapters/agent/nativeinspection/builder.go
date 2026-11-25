// Package nativeinspection bounds provider-owned history for read-only views.
package nativeinspection

import (
	"encoding/json"
	"time"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Builder enforces shared text/item limits for recorded data, including thinking.
type Builder struct {
	Snapshot         domain.NativeTimelineSnapshot
	remaining        int
	missingTimestamp bool
}

// New creates a bounded native timeline builder.
func New() *Builder {
	return &Builder{Snapshot: domain.NativeTimelineSnapshot{Items: []domain.InspectionTimelineItem{}, Warnings: []string{}}, remaining: 4 << 20}
}

// Text extracts readable content without discarding plaintext thinking.
func Text(raw json.RawMessage) string { return ContentText(raw) }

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
	if len(item.Raw) > min(b.remaining, 256<<10) || !json.Valid(item.Raw) {
		if len(item.Raw) > 0 {
			item.Truncated = true
		}
		item.Raw = nil
	} else {
		item.Raw = append(json.RawMessage(nil), item.Raw...)
		b.remaining -= len(item.Raw)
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

// SafeDetail retains valid recorded JSON, including thinking. The caller owns
// size/identity checks; no process environment or transport headers are supplied.
func SafeDetail(raw json.RawMessage) json.RawMessage {
	if !json.Valid(raw) {
		return nil
	}
	return append(json.RawMessage(nil), raw...)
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
