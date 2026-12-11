package claudecode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// scanClaudeTransferFailures is diagnostic only: admission still uses the active
// lineage. After a refusal, inspect all readable non-sidechain source records so
// the next attempt does not simply reveal the next unsupported feature. Never
// include message bodies, tool arguments or tool output in these diagnostics.
func scanClaudeTransferFailures(ctx context.Context, raw []byte) string {
	type finding struct {
		reason string
		line   int
		count  int
	}
	var findings []finding
	byReason := map[string]int{}
	var add func(error, int)
	add = func(err error, line int) {
		if err == nil {
			return
		}
		var joined interface{ Unwrap() []error }
		if errors.As(err, &joined) {
			for _, child := range joined.Unwrap() {
				add(child, line)
			}
			return
		}
		reason := strings.TrimPrefix(err.Error(), "Claude full transfer refused: ")
		if index, ok := byReason[reason]; ok {
			findings[index].count++
			return
		}
		byReason[reason] = len(findings)
		findings = append(findings, finding{reason: reason, line: line, count: 1})
	}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 64<<10), transferRecordLimit)
	line := 0
	incomplete := ""
	for scanner.Scan() {
		if ctx.Err() != nil {
			incomplete = "cancelled"
			break
		}
		line++
		var r transferRecord
		if json.Unmarshal(scanner.Bytes(), &r) != nil {
			add(transferError("malformed record"), line)
			continue
		}
		if r.Sidechain {
			continue
		}
		if r.Omitted {
			add(transferError("source contains omitted history"), line)
		}
		switch r.Type {
		case "user", "assistant":
			if !r.Summary {
				_, err := transferBlocks(r.Message.Content, r.Type)
				add(err, line)
			}
		case "system":
			if !transferSystemSubtype(r.Subtype) {
				add(transferError("unsupported system record %q", r.Subtype), line)
			}
		case "attachment":
			add(transferAttachmentError(r.Attachment), line)
		default:
			if !transferLineageRecord(r.Type) && !transferBookkeepingRecord(r.Type) {
				add(transferError("unsupported record type %q", r.Type), line)
			}
		}
	}
	if scanner.Err() != nil {
		incomplete = "record read limit reached"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Source compatibility scan (all non-sidechain records, including inactive branches): %d distinct finding(s).", len(findings))
	for _, f := range findings {
		fmt.Fprintf(&out, "\n- %s (first record %d; %d occurrence(s))", f.reason, f.line, f.count)
	}
	if incomplete != "" {
		fmt.Fprintf(&out, "\nScan incomplete: %s; later records were not inspected.", incomplete)
	}
	return out.String()
}

func transferSystemSubtype(subtype string) bool {
	return subtype == "compact_boundary" || subtype == "stop_hook_summary" || subtype == "turn_duration"
}

func transferAttachmentError(raw json.RawMessage) error {
	var attachment struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &attachment) != nil || attachment.Type == "" {
		return transferError("unsupported attachment record (missing or invalid subtype)")
	}
	// These records capture the source harness's prompt/configuration, not
	// user attachments. Keep their complete payload in immutable provenance;
	// the destination supplies its own current instructions, tools and identity.
	// They remain lineage nodes so descendants cannot bypass missing ancestry.
	switch attachment.Type {
	case "environment", "model", "deferred_tools_delta", "agent_listing_delta",
		"mcp_instructions_delta", "skill_listing", "auto_mode", "instructions",
		"session_context", "date", "credential_org", "prompt_snapshot",
		"remote_session_change", "deferred_tools_record":
		return nil
	}
	return transferError("unsupported attachment record %q", attachment.Type)
}
