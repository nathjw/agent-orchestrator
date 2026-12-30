package controllers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"unicode/utf8"
)

// Count the encoded bytes without retaining a second copy of a large snapshot.
// On a continuation keep only the requested window while hashing the entire
// sanitized value. Never allocate a buffer sized by the caller's offset.
type metadataWindow struct {
	ctx          context.Context
	offset, size int
	part         []byte
}

func (w *metadataWindow) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	start := max(0, w.offset-w.size)
	if w.offset >= 0 && start < len(b) && len(w.part) < sectionBytes {
		w.part = append(w.part, b[start:start+min(len(b)-start, sectionBytes-len(w.part))]...)
	}
	w.size += len(b)
	return len(b), nil
}

// The display DTO is the authority for both the token and the reader. Never
// encode raw storage rows (which can include provider inputs and credentials).
func (p *ConversationSnapshotResponse) metadata(ctx context.Context, value any, cursor mobileRange, offset int) (*ConversationBodyRef, string) {
	pin := []any{"metadata", p.SessionID, p.ReviewID, p.ConversationID, p.ActiveBranchID, cursor.before, cursor.after, cursor.limit}
	ref, part := structuredSection(ctx, pin, value, offset, "metadata")
	if ref != nil {
		ref.PageLimit, ref.BeforeSequence, ref.AfterSequence = cursor.limit, cursor.before, cursor.after
	}
	return ref, part
}

func structuredSection(ctx context.Context, pin []any, value any, offset int, format string) (*ConversationBodyRef, string) {
	h := sha256.New()
	_ = json.NewEncoder(h).Encode(pin)
	window := metadataWindow{ctx: ctx, offset: offset}
	opts := []jsonv2.Options{json.DefaultOptionsV1()}
	if format == "metadata" {
		opts = append(opts, jsontext.EscapeForHTML(false), jsontext.WithIndent("  "))
	}
	err := jsonv2.MarshalWrite(io.MultiWriter(&window, h), value, opts...)
	if err != nil {
		return nil, ""
	}
	if len(window.part) > 0 && !utf8.RuneStart(window.part[0]) {
		return nil, ""
	}
	// Input is valid UTF-8, but the right edge can split a rune.
	for len(window.part) > 0 && !utf8.Valid(window.part) {
		window.part = window.part[:len(window.part)-1]
	}
	return &ConversationBodyRef{Token: fmt.Sprintf("%x", h.Sum(nil)), Format: format, Bytes: window.size}, string(window.part)
}

type mobileRange struct {
	before, after, limit int64
}

// Keep enough space for the newest row even when the queue alone exceeds
// the entire page. A reference never replaces controller or lifecycle state.
func (p *ConversationSnapshotResponse) projectState(r *http.Request, cursor mobileRange) {
	p.MetadataRef, _ = p.metadata(r.Context(), p, cursor, -1)
	p.DesktopDetails = true
	p.Goal, p.MCPServers, p.Account, p.ModelReroute = nil, nil, nil, nil
	p.RateLimits, p.BranchPoints, p.BranchMaterialization = nil, nil, nil
	p.Title = ""
	if wireSize(p.Usage) > 4096 {
		p.Usage = nil
	}
	if wireSize(p.Settings) > 4096 {
		p.Settings.Model, p.Settings.ReasoningEffort, p.Settings.ApprovalRevision = "", "", nil
		if wireSize(p.Settings) > 4096 {
			p.Settings = ConversationTurnSettingsPayload{}
		}
	}
	if wireSize(p.BatchedDeliveries) > 8192 {
		p.BatchedDeliveries = nil
	}
	if wireSize(p.Capabilities) > 4096 {
		var caps []string
		for _, name := range p.Capabilities {
			switch name {
			case "models", "config_options", "images", "approvals", "user_input", "elicitation", "interrupt", "compaction", "steer":
				caps = append(caps, name)
			}
		}
		p.Capabilities = caps
	}
	if state := p.ThreadState; state != nil && wireSize(state.WaitingOn) > 4096 {
		var flags []string
		seen := map[string]bool{}
		for _, flag := range state.WaitingOn {
			if flag != "waiting_on_user_input" && flag != "waiting_on_approval" {
				flag = "other"
			}
			if !seen[flag] {
				flags = append(flags, flag)
				seen[flag] = true
			}
		}
		state.WaitingOn = flags
	}
	p.projectTurns()
	if wireSize(p) > mobilePageBytes/2 {
		// A malformed or exceptionally large identity must never authorize
		// actions on a different target. Keep a stable read-only view.
		p.LiveStateIncomplete = true
		p.Capabilities = nil
		p.ContinueTurnID = ""
		p.ConversationID = boundedIdentity(p.ConversationID)
		p.ActiveBranchID = boundedIdentity(p.ActiveBranchID)
		p.ThreadState = nil
		p.Settings = ConversationTurnSettingsPayload{}
		p.Usage = nil
		p.BatchedDeliveries = nil
	}
}

// Keep the running turn and an ordered prefix of the queue before spending
// the balance on recent history. Never promote or interrupt a partial queue.
func (p *ConversationSnapshotResponse) projectTurns() {
	turns := p.Turns
	p.Turns = []ConversationTurnResponse{}
	left := mobilePageBytes / 4
	keep := make(map[int]ConversationTurnResponse)
	take := func(i int) bool {
		t := turns[i]
		t.Diff, t.Plan, t.UsageLimit, t.Artifacts = nil, nil, nil, nil
		if len(t.ErrorMessage) > 512 {
			t.ErrorMessage = prefix(t.ErrorMessage, 512) + "…"
		}
		if len(t.ProviderTurnID) > 4096 {
			t.ProviderTurnID = ""
			if t.State == "running" {
				p.TurnsDeferred = true
			}
		}
		if len(t.RetryOfTurnID) > 4096 {
			t.RetryOfTurnID = ""
		}
		size := wireSize(t) + 1
		if size > left {
			return false
		}
		keep[i] = t
		left -= size
		return true
	}
	for i, t := range turns {
		if t.State == "running" && !take(i) {
			p.TurnsDeferred = true
		}
	}
	for i, t := range turns {
		if t.State == "queued" && !take(i) {
			p.TurnsDeferred = true
			break
		}
	}
	for i := len(turns) - 1; i >= 0; i-- {
		if state := turns[i].State; state != "running" && state != "queued" && !take(i) {
			break
		}
	}
	if p.TurnsDeferred {
		p.CompactionBranchGuard = false
	}
	// Budget complete artifact lists only after live state and the retained
	// turns. A large diff or title must not evict a small preview link.
	available := mobilePageBytes/2 - wireSize(p) - (mobilePageBytes/4 - left)
	for i := range turns {
		t, ok := keep[i]
		if !ok {
			continue
		}
		if files := turns[i].Artifacts; files != nil {
			size := len(`,"artifacts":`) + wireSize(files)
			if size <= available {
				t.Artifacts = files
				available -= size
			}
		}
		p.Turns = append(p.Turns, t)
	}
}

func boundedIdentity(id string) string {
	if wireSize(id) <= 4096 {
		return id
	}
	return fmt.Sprintf("mobile:%x", sha256.Sum256([]byte(id)))
}
