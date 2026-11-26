package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type queueInspectionResponse struct {
	Item  domain.WorkQueueItem    `json:"item"`
	Queue domain.ProjectWorkQueue `json:"queue"`
	Lead  *struct {
		ID            string                       `json:"id"`
		ArtifactFiles []domain.SessionArtifactFile `json:"artifactFiles"`
	} `json:"lead"`
	Requests []domain.CoordinationWork `json:"requests"`
}

func queueToolArguments(raw json.RawMessage, args any) error {
	if len(raw) > 20000 {
		return errors.New("queue tool arguments are too long")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(args)
}

func (c *commandContext) callQueueSupervision(ctx context.Context, tool string, raw json.RawMessage) map[string]any {
	var result any
	switch tool {
	case "work_queue_inspect":
		var args struct {
			ItemID string `json:"itemId"`
		}
		if err := queueToolArguments(raw, &args); err != nil {
			return mcpToolError(err)
		}
		var view map[string]json.RawMessage
		if err := c.inspectQueueItem(ctx, args.ItemID, &view); err != nil {
			return mcpToolError(err)
		}
		// Keep recent exact receipts useful without replaying a whole task into
		// the orchestrator's context. Artifact reads use the full scoped API view.
		var requests []domain.CoordinationWork
		if err := json.Unmarshal(view["requests"], &requests); err != nil {
			return mcpToolError(err)
		}
		if len(requests) > 12 {
			requests = requests[len(requests)-12:]
		}
		for i := range requests {
			requests[i].ResultExcerpt = domain.BoundCoordinationText(requests[i].ResultExcerpt, 1600)
		}
		view["requests"], _ = json.Marshal(requests)
		result = view
	case "work_queue_read_artifact":
		var args struct {
			ItemID    string `json:"itemId"`
			SessionID string `json:"sessionId"`
			Path      string `json:"path"`
		}
		if err := queueToolArguments(raw, &args); err != nil {
			return mcpToolError(err)
		}
		if args.SessionID == "" || len(args.SessionID) > 128 || len(args.Path) > 1024 {
			return mcpToolError(errors.New("provide sessionId and a relative registered artifact path"))
		}
		var view queueInspectionResponse
		if err := c.inspectQueueItem(ctx, args.ItemID, &view); err != nil {
			return mcpToolError(err)
		}
		allowed := false
		if view.Lead != nil && view.Lead.ID == args.SessionID {
			for _, file := range view.Lead.ArtifactFiles {
				if file.Registered && file.Path == args.Path {
					allowed = true
				}
			}
		}
		for _, request := range view.Requests {
			if string(request.TargetSessionID) != args.SessionID {
				continue
			}
			for _, artifact := range request.Artifacts {
				if artifact.Path == args.Path {
					allowed = true
				}
			}
		}
		if !allowed {
			return mcpToolError(errors.New("this path is not a registered artifact of the queue item's agents"))
		}
		artifact, err := c.readTextArtifact(ctx, args.SessionID, args.Path)
		if err != nil {
			return mcpToolError(err)
		}
		artifact.Truncated = len([]rune(artifact.Content)) > 64000
		if artifact.Truncated {
			artifact.Content = domain.BoundCoordinationText(artifact.Content, 64000)
		}
		result = artifact
	case "work_queue_message":
		var args struct {
			ItemID    string `json:"itemId"`
			RequestID string `json:"requestId"`
			Message   string `json:"message"`
			Delivery  string `json:"delivery"`
		}
		if err := queueToolArguments(raw, &args); err != nil {
			return mcpToolError(err)
		}
		var err error
		result, err = c.messageQueueItem(ctx, args.ItemID, args.RequestID, args.Message, args.Delivery)
		if err != nil {
			return mcpToolError(err)
		}
	case "work_queue_claim_pr":
		var args struct {
			ItemID string `json:"itemId"`
			PR     string `json:"pr"`
		}
		if err := queueToolArguments(raw, &args); err != nil {
			return mcpToolError(err)
		}
		if strings.TrimSpace(args.PR) == "" || len(args.PR) > 2048 {
			return mcpToolError(errors.New("provide the task PR URL or number"))
		}
		var view queueInspectionResponse
		if err := c.inspectQueueItem(ctx, args.ItemID, &view); err != nil {
			return mcpToolError(err)
		}
		if view.Lead == nil || !view.Queue.Running || view.Item.State != "in_progress" || view.Item.CancelRequested || view.Item.Phase == "paused" || view.Item.Phase == "stopping" || (callerSession() != view.Lead.ID && callerSession() != string(view.Item.OrchestratorID)) {
			return mcpToolError(errors.New("only this running item's lead or orchestrator may track its PR"))
		}
		body := struct {
			PR            string `json:"pr"`
			AllowTakeover bool   `json:"allowTakeover"`
		}{args.PR, false}
		if err := c.postJSON(ctx, "sessions/"+url.PathEscape(view.Lead.ID)+"/pr/claim", body, &result); err != nil {
			return mcpToolError(err)
		}
	default:
		return mcpToolError(fmt.Errorf("unknown queue tool %q", tool))
	}
	text, err := json.Marshal(result)
	if err != nil {
		return mcpToolError(err)
	}
	return map[string]any{"content": []any{mcpText(string(text))}}
}

var queueSupervisionTools = []map[string]any{
	queueSupervisionTool("work_queue_inspect", "Inspect saved work item", "Read this item's saved workflow, existing lead, PRs, registered artifacts and recent completion receipts. Use this instead of sandboxed ao session/work commands. A completed turn is not a completed workflow.", map[string]any{}, []string{"itemId"}, true),
	queueSupervisionTool("work_queue_read_artifact", "Read queue artifact", "Read a registered text artifact from this queue item's lead or task agents. Supply its sessionId and relative path from inspection; unrelated sessions and files are refused.", map[string]any{"sessionId": map[string]any{"type": "string", "maxLength": 128}, "path": map[string]any{"type": "string", "maxLength": 1024}}, []string{"itemId", "sessionId", "path"}, true),
	queueSupervisionTool("work_queue_message", "Guide existing queue lead", "Send a tracked correction to this item's existing lead; requestId makes retries idempotent. delivery steer corrects active Chat work; queue waits and also supports Terminal leads. Completion always wakes this orchestrator. Honour human restrictions and Stop/cancel; never spawn a replacement.", map[string]any{"requestId": map[string]any{"type": "string", "minLength": 1, "maxLength": 96}, "message": map[string]any{"type": "string", "minLength": 1, "maxLength": 2048}, "delivery": map[string]any{"type": "string", "enum": []string{"steer", "queue"}}}, []string{"itemId", "requestId", "message", "delivery"}, false),
	queueSupervisionTool("work_queue_claim_pr", "Track task PR", "After creating the task PR, attach its URL/number to this item's saved lead so review and completion can progress. Existing repository/ownership checks apply; taking over another session's PR is refused. This does not push or merge.", map[string]any{"pr": map[string]any{"type": "string", "minLength": 1, "maxLength": 2048}}, []string{"itemId", "pr"}, false),
}

func queueSupervisionTool(name, title, description string, properties map[string]any, required []string, readOnly bool) map[string]any {
	properties["itemId"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 128}
	return map[string]any{"name": name, "title": title, "description": description, "inputSchema": map[string]any{"type": "object", "additionalProperties": false, "properties": properties, "required": required}, "annotations": map[string]any{"readOnlyHint": readOnly, "destructiveHint": false, "idempotentHint": true, "openWorldHint": !readOnly}}
}
