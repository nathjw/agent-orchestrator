package nativeinspection

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestNativeOutputIsBoundedAndThinkingIsRetained(t *testing.T) {
	b := New()
	now := time.Now()
	b.Add(domain.InspectionTimelineItem{ID: "t", StartedAt: now, Detail: json.RawMessage(`{"output":[{"type":"thinking","thinking":"secret"},{"type":"text","text":"visible"}]}`)})
	b.Title(0, strings.Repeat("x", 1000))
	b.Complete(0, now, "completed", strings.Repeat("y", 100000))
	item := b.Snapshot.Items[0]
	if len(item.Text) > 64<<10 || len(item.Title) > 140 || !item.Truncated || !strings.Contains(string(item.Detail), "secret") {
		t.Fatal("native data escaped output boundary")
	}
}
