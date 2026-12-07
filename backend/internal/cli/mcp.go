package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/spf13/cobra"
)

// `ao mcp` is the stdio MCP server AO passes to every chat session, so the
// agent sees html_render. The agent's
// harness spawns it outside the shell sandbox, so it reaches the loopback
// daemon even when the agent's own shell commands cannot. Hand-written, and
// only what these tools need: newline-delimited JSON-RPC 2.0, one request at
// a time, nothing on stdout but replies.

const (
	mcpDefaultProtocolVersion = "2025-06-18"
	// JSON may encode each source byte as six bytes; leave bounded room for
	// the RPC wrapper, title and other arguments.
	maxMCPMessageBytes = 6*maxRenderFileBytes + (64 << 10)
)

var mcpProtocolVersions = []string{mcpDefaultProtocolVersion, "2025-03-26", "2024-11-05"}

func newMCPCommand(ctx *commandContext) *cobra.Command {
	return &cobra.Command{
		Use:    "mcp",
		Short:  "Serve Orchestrator's chat tools over stdio MCP (internal)",
		Hidden: true,
		Args:   noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return ctx.serveMCP(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
}

type mcpRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpError       `json:"error,omitempty"`
}

func (c *commandContext) serveMCP(ctx context.Context, in io.Reader, out io.Writer) error {
	reader := bufio.NewReader(in)
	encoder := json.NewEncoder(out)
	for {
		line, readErr := readMCPLine(reader)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			if resp := c.handleMCP(ctx, line); resp != nil {
				if err := encoder.Encode(resp); err != nil {
					return err
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
	}
}

// readMCPLine bounds allocation even for an unterminated message.
func readMCPLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := reader.ReadSlice('\n')
		if len(line)+len(part) > maxMCPMessageBytes {
			return nil, fmt.Errorf("MCP message exceeds %d bytes", maxMCPMessageBytes)
		}
		line = append(line, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

// handleMCP answers one message; a notification gets no reply.
func (c *commandContext) handleMCP(ctx context.Context, line []byte) *mcpResponse {
	var req mcpRequest
	if err := json.Unmarshal(line, &req); err != nil {
		if !json.Valid(line) {
			return &mcpResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &mcpError{Code: -32700, Message: "parse error: " + err.Error()}}
		}
		// Valid JSON of the wrong shape. Unmarshal still fills a readable id.
		id := req.ID
		if id == nil {
			id = json.RawMessage("null")
		}
		return &mcpResponse{JSONRPC: "2.0", ID: id, Error: &mcpError{Code: -32600, Message: "invalid request: " + err.Error()}}
	}
	if req.ID == nil {
		return nil
	}
	resp := &mcpResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := mcpDefaultProtocolVersion
		if slices.Contains(mcpProtocolVersions, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		resp.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "ao", "version": Version},
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		tools := append([]map[string]any{}, mcpTools...)
		resp.Result = map[string]any{"tools": tools}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		switch p.Name {
		case "artifact_present":
			resp.Result = c.callArtifactPresent(ctx, p.Arguments)
		case "html_render":
			resp.Result = c.callHTMLRender(ctx, p.Arguments)
		default:
			resp.Error = &mcpError{Code: -32602, Message: fmt.Sprintf("unknown tool %q", p.Name)}
		}
	default:
		resp.Error = &mcpError{Code: -32601, Message: fmt.Sprintf("method %q not found", req.Method)}
	}
	return resp
}

type mcpToolArgs struct {
	RequestID string `json:"requestId"`
	HTML      string `json:"html"`
	Title     string `json:"title"`
	Height    int    `json:"height"`
	Artifact  bool   `json:"artifact"`
}

// readMCPToolArgs decodes a call's arguments and returns the session it acts in.
func readMCPToolArgs(raw json.RawMessage) (mcpToolArgs, string, error) {
	var args mcpToolArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return args, "", fmt.Errorf("invalid arguments: %w", err)
		}
	}
	if len(args.HTML) > maxRenderFileBytes {
		return args, "", fmt.Errorf("html is too long; the source limit is %d UTF-8 bytes (5 MiB)", maxRenderFileBytes)
	}
	sessionID, err := renderSessionID()
	return args, sessionID, err
}

// Every failure is a tool result the agent can read and act on, never a
// protocol error.
func mcpToolError(err error) map[string]any {
	result := map[string]any{"content": []any{mcpText(err.Error())}, "isError": true}
	var api *apiResponseError
	if errors.As(err, &api) {
		result["structuredContent"] = api.ErrorBody
	}
	return result
}

func mcpText(text string) map[string]any {
	return map[string]any{"type": "text", "text": text}
}

func (c *commandContext) callHTMLRender(ctx context.Context, raw json.RawMessage) map[string]any {
	args, sessionID, err := readMCPToolArgs(raw)
	if err != nil {
		return mcpToolError(err)
	}
	if args.Height == 0 {
		args.Height = defaultRenderHeight
	}
	resp, err := c.postRender(ctx, sessionID, args.HTML, args.Title, args.Height, args.Artifact, args.RequestID)
	if err != nil {
		return mcpToolError(err)
	}
	text := renderShownText(resp.RenderID)
	if line := renderArtifactLine(resp); line != "" {
		text += "\n" + line
	}
	return map[string]any{"content": []any{mcpText(text)}, "structuredContent": resp}
}

// The tool text follows T3's html tools, with AO's own rules from
// skillassets/using-ao/commands/render.md.
const (
	mcpPageRules = `Write one self-contained HTML document with inline <style> and <script>, at most 5 MiB (5,242,880 UTF-8 bytes) before image embedding. ` +
		`Sibling and network resources are blocked by the sandbox; embed all dependencies. ` +
		`A local image written as an absolute path (src="/abs/shot.png", CSS url(/abs/bg.webp), or a JS string) ` +
		`is put into the page: PNG, JPEG, GIF, WebP, AVIF, SVG, BMP, or ICO, up to 10 MiB each, with a 25 MiB limit for the expanded page.`
	mcpLayoutGuide = `The frame is borderless on the thread background, as wide as the reply column, and its left edge lines up with your text. ` +
		`Use a fluid width with no outer padding, card, border, or banner title: the page is part of your reply. ` +
		`Expansion opens fullscreen and preserves the page state. ` +
		`Give charts fixed pixel heights. Do not size html or body with 100vh or height: 100%; the frame has a bounded height and scrolls. ` +
		`Scripts run in a sandbox with no access to Orchestrator, cookies, or storage. Links open in the user's browser.`
	mcpThemeGuide = `Orchestrator injects its active theme as CSS custom properties on :root, and they follow light/dark mode live: ` +
		`--background (identical to the thread), --foreground, --muted, --muted-foreground, --card, --card-foreground, --popover, ` +
		`--border, --border-strong, --primary, --primary-foreground, --accent, --accent-foreground, --success, --warning, ` +
		`--destructive, --code, --link, --chart-1 ... --chart-6 (categorical series), --radius, --font-sans, --font-mono. ` +
		`The base stylesheet sets the page background, text color, and font from these, sets body margin to 0, and hides the page scrollbar. ` +
		`Use the variables, not hard-coded colors, so the page reads correctly in both themes.`
)

// JSON Schema counts characters; every supported UTF-8 source has no more
// characters than bytes. Enforce the actual byte limit in readMCPToolArgs.
var mcpHTMLSchema = map[string]any{
	"type": "string", "minLength": 1, "maxLength": maxRenderFileBytes,
	"description": "A complete, self-contained HTML document, at most 5 MiB (5,242,880 UTF-8 bytes). The byte limit applies even when the character count is smaller.",
}

var mcpTools = []map[string]any{
	{"name": "artifact_present", "title": "Present artifact", "description": "Register owner-scoped artifact files and show them in the active Chat turn. Returns canonical references and persisted outcomes. Reuse requestId with identical arguments after a lost response. panel_only/unsupported are partial successes, not registration failures. A title requires exactly one path. Optional results explicitly select primary references with ordered supporting evidence; presentation never delivers or completes a task.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"results": resultReferencesSchema(), "paths": map[string]any{"type": "array", "minItems": 0, "maxItems": 100, "items": map[string]any{"type": "string"}}, "title": map[string]any{"type": "string", "maxLength": 200}, "requestId": map[string]any{"type": "string", "maxLength": 128}}, "required": []string{"requestId"}}, "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}},
	{
		"name":  "html_render",
		"title": "Render HTML",
		"description": "Show a finished HTML page (chart, table, diagram, image collage, mockup) inline in this chat thread, " +
			"above your final reply. Call this before you write the reply. " +
			"The reader already sees the page, so the reply must not announce it, say where it is, or restate it: " +
			"add only what the page does not say. Use this tool, not a built-in visualize skill: Orchestrator does not show those. " +
			mcpPageRules + " " + mcpLayoutGuide + " " + mcpThemeGuide,
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"requestId": map[string]any{"type": "string", "maxLength": 128, "description": "Stable exact-retry ID; reuse with identical arguments after a lost response."},
				"html":      mcpHTMLSchema,
				"title": map[string]any{
					"type": "string", "minLength": 1, "maxLength": 200, "description": "Short name for the page.",
				},
				"height": map[string]any{
					"type": "integer", "minimum": 80, "maximum": 2000,
					"description": "Initial frame height in CSS pixels, 80-2000; defaults to 400. The frame remains bounded.",
				},
				"artifact": map[string]any{
					"type": "boolean",
					"description": "Also keep the page as a session artifact, a deliverable the user keeps. " +
						"Retention also registers the page and returns its canonical reference and registration state.",
				},
			},
			"required": []string{"html", "title"},
		},
		"annotations": map[string]any{
			// Not read-only: with artifact it writes a file to the artifact directory.
			"title": "Render HTML", "readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": true,
		},
	},
}

func (c *commandContext) callArtifactPresent(ctx context.Context, raw json.RawMessage) map[string]any {
	var input artifactRegisterRequest
	if err := json.Unmarshal(raw, &input); err != nil {
		return mcpToolError(err)
	}
	if input.RequestID == "" {
		return mcpToolError(errors.New("requestId is required for safe retries"))
	}
	input.Show = true
	result, err := c.registerArtifactRequest(ctx, input)
	if err != nil {
		return mcpToolError(err)
	}
	data, _ := json.Marshal(result)
	return map[string]any{"content": []any{mcpText(string(data))}, "structuredContent": result, "isError": false}
}

func resultReferencesSchema() map[string]any {
	properties := func() map[string]any {
		return map[string]any{
			"kind":      map[string]any{"type": "string", "enum": []string{"artifact", "response", "proposal"}},
			"reference": map[string]any{"type": "string"}, "sessionId": map[string]any{"type": "string"},
			"artifactId": map[string]any{"type": "string"}, "fingerprint": map[string]any{"type": "string"},
			"projectId": map[string]any{"type": "string"}, "caption": map[string]any{"type": "string", "maxLength": 200},
			"group": map[string]any{"type": "string", "maxLength": 100}, "version": map[string]any{"type": "integer", "minimum": 1},
		}
	}
	support := map[string]any{"type": "array", "maxItems": 99, "items": map[string]any{"type": "object", "properties": properties(), "required": []string{"kind", "reference"}}}
	primary := properties()
	primary["supporting"] = support
	return map[string]any{"type": "array", "maxItems": 100, "items": map[string]any{"type": "object", "properties": primary, "required": []string{"kind", "reference"}}}
}
