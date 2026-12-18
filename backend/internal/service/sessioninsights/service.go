// Package sessioninsights assembles read-only inspection views from durable
// conversation facts and optional native readers. It never admits agent work.
package sessioninsights

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

// Store is the bounded durable inspection read boundary.
type Store interface {
	ChatCostReadings(context.Context, string, domain.ConversationOwner) ([]domain.ChatCostReading, error)
	GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
	GetReviewByID(context.Context, string) (domain.Review, bool, error)
	ConversationForReview(context.Context, string) (domain.ConversationRecord, error)
	ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error)
	LoadConversationSnapshotPage(context.Context, string, int64, int64, int64) (chatsvc.ConversationRows, error)
	ConversationUsageSamples(context.Context, string, domain.ConversationOwner, int64) ([]domain.ConversationUsageSample, error)
	LatestContextDetails(context.Context, string, domain.ConversationOwner) (domain.ConversationUsageSample, bool, error)
}

// NativeReader resolves text through the owning provider adapter.
type NativeReader interface {
	NativeContext(context.Context, domain.SessionID) (domain.NativeContextSnapshot, error)
}

// LiveReader optionally reads an existing controller without admission.
type LiveReader interface {
	InspectLiveContext(context.Context, domain.ConversationOwner) (ports.ChatUsage, bool)
}

// Service assembles context, timeline and task usage views.
type Service struct {
	costs  nativeCostCache
	usage  UsageReader
	store  Store
	native NativeReader
	live   LiveReader
}

// New constructs read-only inspection services.
func New(store Store, native NativeReader, live LiveReader) *Service {
	return &Service{store: store, native: native, live: live}
}

// ContextView keeps measured token allocation separate from text coverage.
type ContextView struct {
	SessionID  domain.SessionID             `json:"sessionId"`
	Usage      *domain.ConversationUsage    `json:"usage,omitempty"`
	Allocation json.RawMessage              `json:"allocation,omitempty"`
	ObservedAt *time.Time                   `json:"observedAt,omitempty"`
	Live       bool                         `json:"live"`
	Text       domain.NativeContextSnapshot `json:"text"`
	Warnings   []string                     `json:"warnings"`
}

// TimelineItem is the provider-neutral timed span used by the view.
type TimelineItem = domain.InspectionTimelineItem

// UsagePoint is one measurement; cost is cumulative within SourceEpoch.
type UsagePoint struct {
	At              time.Time `json:"at"`
	TurnID          string    `json:"turnId,omitempty"`
	ContextUsed     int64     `json:"contextUsed"`
	ContextWindow   int64     `json:"contextWindow"`
	ContextReported bool      `json:"contextReported"`
	Cost            *float64  `json:"cost,omitempty"`
	Currency        string    `json:"currency,omitempty"`
	SourceEpoch     string    `json:"sourceEpoch,omitempty"`
	EpochKnown      bool      `json:"epochKnown"`
}

// TimelineView is a bounded page of spans and usage points.
type TimelineView struct {
	nativeParents    map[string]string
	currentTurns     map[string]bool
	expectedNativeID string
	SessionID        domain.SessionID `json:"sessionId"`
	Items            []TimelineItem   `json:"items"`
	Usage            []UsagePoint     `json:"usage"`
	OldestSequence   int64            `json:"oldestSequence"`
	HasMore          bool             `json:"hasMore"`
	Warnings         []string         `json:"warnings"`
}

func (s *Service) conversation(ctx context.Context, owner domain.ConversationOwner) (domain.ConversationRecord, error) {
	if owner.Kind == domain.ConversationOwnerReview {
		_, found, err := s.store.GetReviewByID(ctx, owner.ID)
		if err != nil {
			return domain.ConversationRecord{}, err
		}
		if !found {
			return domain.ConversationRecord{}, apierr.NotFound("REVIEW_NOT_FOUND", "Reviewer not found")
		}
		rec, err := s.store.ConversationForReview(ctx, owner.ID)
		if errors.Is(err, domain.ErrNoConversation) {
			return domain.ConversationRecord{}, nil
		}
		return rec, err
	}
	id := domain.SessionID(owner.ID)
	_, found, err := s.store.GetSession(ctx, id)
	if err != nil {
		return domain.ConversationRecord{}, err
	}
	if !found {
		return domain.ConversationRecord{}, apierr.NotFound("SESSION_NOT_FOUND", "Session not found")
	}
	rec, err := s.store.ConversationForSession(ctx, id)
	if errors.Is(err, domain.ErrNoConversation) {
		return domain.ConversationRecord{}, nil
	}
	return rec, err
}

// Context reads the latest available measured allocation and source text.
func (s *Service) Context(ctx context.Context, id domain.SessionID) (ContextView, error) {
	return s.context(ctx, domain.SessionConversationOwner(id))
}

func (s *Service) context(ctx context.Context, owner domain.ConversationOwner) (ContextView, error) {
	id := domain.SessionID(owner.ID)
	native := s.nativeForOwner(owner)
	out := ContextView{SessionID: id, Warnings: []string{}, Text: domain.NativeContextSnapshot{Source: "unavailable", Sources: []domain.ContextSource{}}}
	rec, err := s.conversation(ctx, owner)
	if err != nil {
		return out, err
	}
	out.Usage = rec.Usage
	if s.live != nil && rec.ID != "" {
		if usage, ok := s.live.InspectLiveContext(ctx, owner); ok {
			out.Live = true
			out.Allocation = usage.ContextDetails
			at := usage.ObservedAt
			out.ObservedAt = &at
			if out.Usage == nil {
				out.Usage = &domain.ConversationUsage{}
			}
			copied := *out.Usage
			copied.ContextUsed = usage.ContextUsed
			copied.ContextWindow = usage.ContextWindow
			out.Usage = &copied
		}
	}
	if len(out.Allocation) == 0 && rec.ID != "" {
		sample, found, readErr := s.store.LatestContextDetails(ctx, rec.ID, owner)
		if readErr != nil {
			return out, readErr
		}
		if found {
			out.Allocation = sample.ContextDetails
			at := sample.SampledAt
			out.ObservedAt = &at
		}
	}
	if native != nil {
		text, readErr := native.NativeContext(ctx, id)
		if readErr == nil {
			out.Text = text
		} else {
			out.Warnings = append(out.Warnings, "Native request text could not be read; the recorded conversation remains available.")
		}
	}

	if out.Text.Source == "unavailable" || out.Text.Source == "" {
		if reader, ok := native.(interface {
			NativeTimeline(context.Context, domain.SessionID) (domain.NativeTimelineSnapshot, error)
		}); ok {
			readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			native, readErr := reader.NativeTimeline(readCtx, id)
			cancel()
			if readErr == nil && len(native.Items) > 0 {
				out.Text = domain.NativeContextSnapshot{Source: "native-recorded-history", Sources: []domain.ContextSource{}, Warnings: append(native.Warnings, "Recorded native history is available; exact model request coverage varies by harness.")}
				for _, item := range native.Items {
					if item.Kind == "request" || item.Kind == "model_request" {
						continue
					}
					out.Text.Sources = append(out.Text.Sources, domain.ContextSource{ID: item.ID, Kind: item.Kind, Role: item.Role, Title: item.Title, Text: item.Text, Raw: item.Raw, RawSource: item.RawSource, Bytes: int64(len(item.Raw)), Truncated: item.Truncated})
					if item.StartedAt.After(out.Text.ObservedAt) {
						out.Text.ObservedAt = item.StartedAt
					}
				}
			}
		}
	}
	if (out.Text.Source == "unavailable" || out.Text.Source == "") && rec.ID != "" {
		rows, readErr := s.store.LoadConversationSnapshotPage(ctx, rec.ID, 0, 0, 200)
		if readErr != nil {
			return out, readErr
		}
		out.Text = recordedContext(rows)
	}
	if !out.Live {
		out.Warnings = append(out.Warnings, "Showing the last reported allocation. Inspecting never starts an agent or sends a model request.")
	}
	return out, nil
}

func recordedContext(rows chatsvc.ConversationRows) domain.NativeContextSnapshot {
	out := domain.NativeContextSnapshot{Source: "recorded-conversation", Sources: []domain.ContextSource{}, Warnings: []string{"Recorded AO events are not the complete model context. Native system prompts, tool schemas and exact model inputs may be unavailable."}}
	for _, item := range timelineItems(rows) {
		if item.Kind == "request" {
			continue
		}
		out.Sources = append(out.Sources, domain.ContextSource{ID: item.ID, Kind: item.Kind, Role: item.Role, Title: item.Title, Text: item.Text, Raw: item.Raw, RawSource: item.RawSource, Bytes: int64(len(item.Raw)), Truncated: item.Truncated})
		if item.StartedAt.After(out.ObservedAt) {
			out.ObservedAt = item.StartedAt
		}
	}
	return out
}

// Timeline pages durable events and supplements exact native child spans.
func (s *Service) Timeline(ctx context.Context, id domain.SessionID, before int64) (TimelineView, error) {
	return s.timeline(ctx, domain.SessionConversationOwner(id), before)
}

func (s *Service) timeline(ctx context.Context, owner domain.ConversationOwner, before int64) (TimelineView, error) {
	id := domain.SessionID(owner.ID)
	out := TimelineView{SessionID: id, Items: []TimelineItem{}, Usage: []UsagePoint{}, Warnings: []string{}}
	rec, err := s.conversation(ctx, owner)
	if err != nil {
		return out, err
	}
	if rec.ID == "" {
		out.Warnings = append(out.Warnings, "No recorded conversation yet.")
		return s.withNativeTimeline(ctx, owner, out), nil
	}
	rows, err := s.store.LoadConversationSnapshotPage(ctx, rec.ID, before, 0, 200)
	if err != nil {
		return out, err
	}
	out.Items = timelineItems(rows)
	out.currentTurns = map[string]bool{}
	for _, turn := range rows.Turns {
		if rows.ActiveBranch.ID != "" && turn.BranchID == rows.ActiveBranch.ID {
			out.currentTurns[turn.ID] = true
		}
	}
	out.nativeParents = makeNativeParents(rows, out.Items)
	out.expectedNativeID = rows.ActiveBranch.ProviderConversationID
	out.OldestSequence = rows.OldestSequence
	out.HasMore = rows.HasMoreBefore
	samples, err := s.store.ConversationUsageSamples(ctx, rec.ID, owner, 2000)
	if err != nil {
		return out, err
	}
	for i := len(samples) - 1; i >= 0; i-- {
		sample := samples[i]
		var cost *float64
		if sample.CostReported && sample.Usage.Currency == "USD" {
			cost = sample.Usage.Cost
		}
		out.Usage = append(out.Usage, UsagePoint{At: sample.SampledAt, TurnID: sample.TurnID, ContextUsed: sample.Usage.ContextUsed, ContextWindow: sample.Usage.ContextWindow, ContextReported: sample.ContextReported, Cost: cost, Currency: sample.Usage.Currency, SourceEpoch: sample.SourceEpoch, EpochKnown: sample.EpochKnown})
	}
	if len(samples) == 2000 {
		out.Warnings = append(out.Warnings, "Only the latest 2,000 usage observations are shown.")
	}
	return s.withNativeTimeline(ctx, owner, out), nil
}

func timelineItems(rows chatsvc.ConversationRows) []TimelineItem {
	items := make([]TimelineItem, 0, len(rows.Turns)+len(rows.Messages)+len(rows.Activities))
	titles := map[string]string{}
	for _, m := range rows.Messages {
		if m.Role == domain.MessageRoleUser && titles[m.TurnID] == "" {
			titles[m.TurnID], _ = boundedText(m.Text, 100)
		}
	}
	for _, t := range rows.Turns {
		title := titles[t.ID]
		if title == "" {
			title = "Request"
		}
		start := t.RequestedAt
		if t.StartedAt != nil {
			start = *t.StartedAt
		}
		items = append(items, TimelineItem{ID: t.ID, Kind: "request", Title: title, Status: string(t.State), StartedAt: start, EndedAt: t.CompletedAt})
	}
	budget := 4 << 20
	for _, m := range rows.Messages {
		if budget <= 0 {
			break
		}
		text, truncated := boundedText(m.Text, min(budget, 64<<10))
		budget -= len(text)
		end := m.UpdatedAt
		status := "completed"
		if m.Streaming {
			status = "running"
		}
		var raw json.RawMessage
		if len(m.Text) <= min(budget, 256<<10) {
			raw, _ = json.Marshal(m)
		}
		if len(raw) > min(budget, 256<<10) || len(raw) == 0 {
			raw = nil
			truncated = true
		} else {
			budget -= len(raw)
		}
		kind, title := "user_request", "User request"
		if m.Role == domain.MessageRoleAssistant {
			kind, title = "assistant_response", "Assistant response"
		}
		item := TimelineItem{Raw: raw, RawSource: "ao-event", Role: string(m.Role), ID: m.ID, ParentID: m.TurnID, Kind: kind, Title: title, Status: status, StartedAt: m.CreatedAt, Text: text, Truncated: truncated}
		if !m.Streaming {
			item.EndedAt = &end
		}
		items = append(items, item)
	}
	for _, a := range rows.Activities {
		if a.Kind == domain.ActivityKindUsage || budget <= 0 {
			continue
		}
		detail := safeDetail(a.Detail, min(budget, 64<<10))
		var data map[string]any
		_ = json.Unmarshal(detail, &data)
		tool, _ := data["providerToolName"].(string)
		if tool == "" {
			tool, _ = data["tool"].(string)
		}
		nativeAgent := tool == "Agent" || tool == "Task" || tool == "task"

		budget -= len(detail)
		output, truncated := boundedText(a.CommandOutput, min(budget, 64<<10))
		budget -= len(output)
		kind := string(a.Kind)
		if a.Kind == domain.ActivityKindReasoning {
			kind = "thinking"
			if output == "" {
				if text, ok := data["text"].(string); ok {
					output, truncated = boundedText(text, min(budget, 64<<10))
				} else {
					output, truncated = boundedText(a.Summary, min(budget, 64<<10))
				}
				budget -= len(output)
			}
		}
		if a.Kind == domain.ActivityKindCommand || a.Kind == domain.ActivityKindMCPTool {
			kind = "tool_call"
		}
		// Native agent tools remain linked to their request and retain their actual
		// tool arguments/results. Nested spans are supplied by native readers.
		if nativeAgent {
			kind = "subagent"
		}
		end := a.UpdatedAt
		var raw json.RawMessage
		if len(a.Detail)+len(a.CommandOutput)+len(a.Summary) <= min(budget, 256<<10) {
			raw, _ = json.Marshal(a)
		}
		if len(raw) > min(budget, 256<<10) {
			raw = nil
			truncated = true
		} else {
			budget -= len(raw)
		}
		item := TimelineItem{Raw: raw, RawSource: "ao-event", ID: a.ID, NativeID: a.ProviderItemID, ParentID: a.TurnID, Kind: kind, Title: a.Summary, Status: string(a.Status), StartedAt: a.CreatedAt, Text: output, Detail: detail, Truncated: truncated || len(a.Detail) > len(detail)}
		if a.Status != domain.ActivityStatusRunning {
			item.EndedAt = &end
		}
		items = append(items, item)
	}
	providers := map[string]int{}
	for i, item := range items {
		if item.NativeID != "" {
			providers[item.NativeID] = i
		}
	}
	for i := range items {
		var detail map[string]any
		if json.Unmarshal(items[i].Detail, &detail) != nil {
			continue
		}
		parent, _ := detail["parentProviderItemId"].(string)
		if index, found := providers[parent]; found && items[index].ParentID == items[i].ParentID {
			items[i].ParentID = items[index].ID
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].StartedAt.Before(items[j].StartedAt) })
	return items
}

func boundedText(text string, limit int) (string, bool) {
	if limit < 0 {
		limit = 0
	}
	if len(text) <= limit {
		return text, false
	}
	text = text[:limit]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text, true
}
func safeDetail(raw []byte, limit int) json.RawMessage {
	if len(raw) > limit || !json.Valid(raw) {
		return nil
	}
	return append(json.RawMessage(nil), raw...)
}

// Native children supplement their exact parent tool; native root history is
// used only where AO has no recorded rows (for example a Terminal session).
func (s *Service) withNativeTimeline(ctx context.Context, owner domain.ConversationOwner, out TimelineView) TimelineView {
	reader, ok := s.nativeForOwner(owner).(interface {
		NativeTimeline(context.Context, domain.SessionID) (domain.NativeTimelineSnapshot, error)
	})
	if !ok {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	native, err := reader.NativeTimeline(ctx, domain.SessionID(owner.ID))
	if err != nil {
		out.Warnings = append(out.Warnings, "Native history is unavailable; recorded AO events are still shown.")
		return out
	}
	if out.expectedNativeID != "" && native.BindingID != out.expectedNativeID {
		out.Warnings = append(out.Warnings, "The native binding changed during inspection; refresh to read its child history.")
		return out
	}
	out.Warnings = append(out.Warnings, native.Warnings...)
	if len(out.Items) == 0 {
		out.Items = native.Items
		if out.Items == nil {
			out.Items = []TimelineItem{}
		}
		return out
	}
	hasNativeRoot := false
	var latestNativeRequest time.Time
	for _, item := range native.Items {
		if item.Kind == "request" && !strings.HasPrefix(item.ID, "native-child:") {
			hasNativeRoot = true
			if item.StartedAt.After(latestNativeRequest) {
				latestNativeRequest = item.StartedAt
			}
		}
	}
	if hasNativeRoot && len(out.currentTurns) > 0 {
		byID := map[string]TimelineItem{}
		for _, item := range out.Items {
			byID[item.ID] = item
		}
		kept := []TimelineItem{}
		for _, item := range out.Items {
			root := item
			seen := map[string]bool{}
			for root.ParentID != "" && !seen[root.ID] {
				seen[root.ID] = true
				p, ok := byID[root.ParentID]
				if !ok {
					break
				}
				root = p
			}
			// Native persistence can lag admission of a new turn. Keep its AO
			// events until a native request at that time is actually recorded.
			awaitingNative := root.StartedAt.After(latestNativeRequest.Add(2 * time.Second))
			if !out.currentTurns[root.ID] || root.Status == "queued" || awaitingNative {
				kept = append(kept, item)
			}
		}
		out.Items = kept
		out.Items = append(out.Items, native.Items...)
		return out
	}
	parents := out.nativeParents
	if parents == nil {
		parents = map[string]string{}
	}
	for _, item := range native.Items {
		if strings.HasPrefix(item.ID, "native-child:") {
			if mapped, found := parents[item.ParentID]; found {
				item.ParentID = mapped
				parents[item.ID] = item.ID
				out.Items = append(out.Items, item)
			}
		}
	}
	return out
}

// The native read is for the current binding only. ACP's scoped opaque IDs are
// decoded with their exact branch scope, never by suffix or cross-branch guess.
func makeNativeParents(rows chatsvc.ConversationRows, items []TimelineItem) map[string]string {
	result := map[string]string{}
	present := map[string]bool{}
	for _, item := range items {
		present[item.ID] = true
	}
	current := map[string]bool{}
	for _, turn := range rows.Turns {
		if rows.ActiveBranch.ID != "" && turn.BranchID == rows.ActiveBranch.ID {
			current[turn.ID] = true
		}
	}
	for _, activity := range rows.Activities {
		if !present[activity.ID] || !current[activity.TurnID] {
			continue
		}
		raw, ok := nativeItemID(activity.ProviderItemID, rows.ActiveBranch.ProviderScopeID)
		if ok {
			result["native:"+raw] = activity.ID
		}
	}
	return result
}
func nativeItemID(id, scope string) (string, bool) {
	if id == "" {
		return "", false
	}
	if !strings.HasPrefix(id, "acp:") {
		return id, true
	}
	encoded := strings.TrimPrefix(id, "acp:")
	parts := [2]string{}
	for i := range parts {
		index := strings.IndexByte(encoded, ':')
		if index <= 0 {
			return "", false
		}
		length, err := strconv.Atoi(encoded[:index])
		if err != nil || length < 0 || length > len(encoded)-index-1 {
			return "", false
		}
		encoded = encoded[index+1:]
		parts[i] = encoded[:length]
		encoded = encoded[length:]
	}
	return parts[1], encoded == "" && (parts[0] == scope || parts[0] == scope+":root") && parts[1] != ""
}
