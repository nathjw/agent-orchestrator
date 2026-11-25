package sessioninsights

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

type insightStore struct {
	Store
	record  domain.SessionRecord
	rows    chatsvc.ConversationRows
	samples []domain.ConversationUsageSample
	before  int64
}

func (f *insightStore) GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error) {
	return f.record, f.record.ID != "", nil
}
func (f *insightStore) ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error) {
	return f.rows.Conversation, nil
}
func (f *insightStore) LoadConversationSnapshotPage(_ context.Context, _ string, before, _, _ int64) (chatsvc.ConversationRows, error) {
	f.before = before
	return f.rows, nil
}
func (f *insightStore) ConversationUsageSamples(context.Context, string, domain.ConversationOwner, int64) ([]domain.ConversationUsageSample, error) {
	return f.samples, nil
}
func (f *insightStore) LatestContextDetails(context.Context, string, domain.ConversationOwner) (domain.ConversationUsageSample, bool, error) {
	return domain.ConversationUsageSample{}, false, nil
}

type liveContextReader struct{ calls int }

func (f *liveContextReader) InspectLiveContext(context.Context, domain.ConversationOwner) (ports.ChatUsage, bool) {
	f.calls++
	return ports.ChatUsage{ContextUsed: 100, ContextWindow: 200, ObservedAt: time.Now(), ContextDetails: json.RawMessage(`{"used":100}`)}, true
}
func TestContextKeepsRecordedTextSeparateFromMeasuredAllocation(t *testing.T) {
	st := &insightStore{record: domain.SessionRecord{ID: "s"}, rows: chatsvc.ConversationRows{Conversation: domain.ConversationRecord{ID: "c"}, Messages: []domain.ConversationMessage{{ID: "m", Role: domain.MessageRoleUser, Text: "Saved user text"}}}}
	live := &liveContextReader{}
	out, err := New(st, nil, live).Context(t.Context(), "s")
	if err != nil || !out.Live || live.calls != 1 || out.Usage.ContextUsed != 100 || out.Text.Complete || out.Text.Source != "recorded-conversation" || len(out.Text.Sources) != 1 {
		t.Fatalf("context: %+v %v", out, err)
	}
	if !strings.Contains(strings.Join(out.Text.Warnings, " "), "not the complete") {
		t.Fatal("fallback claims full context")
	}
	if _, err := New(&insightStore{}, nil, live).Context(t.Context(), "missing"); err == nil || live.calls != 1 {
		t.Fatal("missing session reached live reader")
	}
}
func TestTimelinePagingFiltersThinkingAndRetainsToolDetail(t *testing.T) {
	now := time.Now().UTC()
	cost := 1.25
	st := &insightStore{record: domain.SessionRecord{ID: "s"}, rows: chatsvc.ConversationRows{Conversation: domain.ConversationRecord{ID: "c"}, OldestSequence: 50, HasMoreBefore: true,
		Turns:    []domain.ConversationTurn{{ID: "t", State: domain.TurnStateCompleted, RequestedAt: now}},
		Messages: []domain.ConversationMessage{{ID: "m", TurnID: "t", Role: domain.MessageRoleUser, Text: "Review this", CreatedAt: now}},
		Activities: []domain.ConversationActivity{
			{ID: "reason", TurnID: "t", Kind: domain.ActivityKindReasoning, Summary: "secret thought", CreatedAt: now},
			{ID: "tool", TurnID: "t", Kind: domain.ActivityKindMCPTool, Summary: "Agent", CreatedAt: now, Detail: []byte(`{"tool":"Agent","input":{"prompt":"Cross check"},"output":[{"type":"thinking","thinking":"secret nested"},{"type":"text","text":"Result"}]}`)},
		}}, samples: []domain.ConversationUsageSample{{SampledAt: now, SourceEpoch: "claude-sdk:q", EpochKnown: true, CostReported: true, Usage: domain.ConversationUsage{Cost: &cost, Currency: "USD"}}}}
	out, err := New(st, nil, nil).Timeline(t.Context(), "s", 77)
	if err != nil || st.before != 77 || !out.HasMore || out.OldestSequence != 50 || len(out.Items) != 4 || len(out.Usage) != 1 || *out.Usage[0].Cost != cost {
		t.Fatalf("timeline: %+v %v", out, err)
	}
	encoded, _ := json.Marshal(out)
	for _, bad := range []string{"secret thought", "secret nested", "thinking"} {
		if !strings.Contains(string(encoded), bad) {
			t.Fatalf("missing %s", bad)
		}
	}
	if !strings.Contains(string(encoded), "Cross check") || out.Items[3].Kind != "subagent" {
		t.Fatal("lost native tool details")
	}
}

type nativeTimelineReader struct{ binding string }

func (f nativeTimelineReader) NativeContext(context.Context, domain.SessionID) (domain.NativeContextSnapshot, error) {
	return domain.NativeContextSnapshot{Source: "unavailable"}, nil
}
func (f nativeTimelineReader) NativeTimeline(context.Context, domain.SessionID) (domain.NativeTimelineSnapshot, error) {
	return domain.NativeTimelineSnapshot{BindingID: f.binding, Items: []domain.InspectionTimelineItem{{ID: "native-child:a:request", ParentID: "native:tool", Kind: "request", Title: "Child request", StartedAt: time.Now()}, {ID: "native-child:a:tool", ParentID: "native-child:a:request", Kind: "tool", Title: "Read", StartedAt: time.Now()}}}, nil
}
func TestNativeChildJoinsScopedAgentCallWithoutExposingReasoningOrCrossingBindings(t *testing.T) {
	now := time.Now()
	st := &insightStore{record: domain.SessionRecord{ID: "s"}, rows: chatsvc.ConversationRows{Conversation: domain.ConversationRecord{ID: "c"}, ActiveBranch: domain.ConversationBranch{ID: "branch", ProviderScopeID: "scope", ProviderConversationID: "native"}, Turns: []domain.ConversationTurn{{ID: "turn", BranchID: "branch", RequestedAt: now}}, Activities: []domain.ConversationActivity{{ID: "agent", TurnID: "turn", ProviderItemID: "acp:10:scope:root4:tool", Kind: domain.ActivityKindReasoning, Summary: "Agent", CreatedAt: now, Detail: []byte(`{"providerToolName":"Agent","input":{"prompt":"Check"}}`)}, {ID: "thinking", TurnID: "turn", Kind: domain.ActivityKindReasoning, Summary: "secret thought", CreatedAt: now}}}}
	out, err := New(st, nativeTimelineReader{"native"}, nil).Timeline(t.Context(), "s", 0)
	if err != nil || len(out.Items) != 5 || out.Items[1].Kind != "subagent" || out.Items[3].ParentID != "agent" || out.Items[4].ParentID != "native-child:a:request" {
		t.Fatalf("scoped native join: %+v %v", out, err)
	}
	out, err = New(st, nativeTimelineReader{"replaced"}, nil).Timeline(t.Context(), "s", 0)
	if err != nil || len(out.Items) != 3 || len(out.Warnings) != 1 {
		t.Fatal("crossed native binding", out, err)
	}
	for _, bad := range []string{"acp:11:other:scope4:tool", "acp:10:scope:root99:tool", "acp:-1:x4:tool"} {
		if _, ok := nativeItemID(bad, "scope"); ok {
			t.Fatal("accepted foreign/malformed provider scope", bad)
		}
	}
}

type recordedTimelineReader struct {
	nativeTimelineReader
	items []domain.InspectionTimelineItem
}

func (f recordedTimelineReader) NativeTimeline(context.Context, domain.SessionID) (domain.NativeTimelineSnapshot, error) {
	return domain.NativeTimelineSnapshot{BindingID: f.binding, Items: f.items}, nil
}
func TestNativeRequestsRetainOtherBranchesQueuedAndNotYetPersistedTurns(t *testing.T) {
	now := time.Now().UTC()
	st := &insightStore{record: domain.SessionRecord{ID: "s"}, rows: chatsvc.ConversationRows{
		Conversation: domain.ConversationRecord{ID: "c"}, ActiveBranch: domain.ConversationBranch{ID: "current", ProviderConversationID: "native"},
		Turns: []domain.ConversationTurn{
			{ID: "old", BranchID: "old", State: domain.TurnStateCompleted, RequestedAt: now.Add(-time.Hour)},
			{ID: "recorded", BranchID: "current", State: domain.TurnStateCompleted, RequestedAt: now},
			{ID: "queued", BranchID: "current", State: domain.TurnStateQueued, RequestedAt: now.Add(time.Minute)},
			{ID: "pending", BranchID: "current", State: domain.TurnStateRunning, RequestedAt: now.Add(time.Minute)},
		}, Messages: []domain.ConversationMessage{{ID: "pending-message", TurnID: "pending", Role: domain.MessageRoleUser, Text: "Still visible", CreatedAt: now.Add(time.Minute)}},
	}}
	reader := recordedTimelineReader{nativeTimelineReader: nativeTimelineReader{binding: "native"}, items: []domain.InspectionTimelineItem{
		{ID: "native:request", Kind: "request", StartedAt: now},
		{ID: "native:system", ParentID: "native:request", Kind: "system_prompt", Role: "system", Raw: json.RawMessage(`{"system":"Rules"}`), StartedAt: now},
	}}
	out, err := New(st, reader, nil).Timeline(t.Context(), "s", 0)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, item := range out.Items {
		ids[item.ID] = true
	}
	for _, id := range []string{"old", "queued", "pending", "pending-message", "native:request", "native:system"} {
		if !ids[id] {
			t.Fatalf("lost %s: %+v", id, out.Items)
		}
	}
	if ids["recorded"] {
		t.Fatal("duplicated AO request alongside richer native request")
	}
	reader.binding = "foreign"
	out, err = New(st, reader, nil).Timeline(t.Context(), "s", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range out.Items {
		if strings.HasPrefix(item.ID, "native:") {
			t.Fatal("foreign native history escaped binding fence")
		}
	}
}
