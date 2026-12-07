package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"syscall"

	"github.com/aoagents/agent-orchestrator/backend/internal/renderpage"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

const (
	maxRenderFileBytes  = renderpage.MaxSourceBytes
	defaultRenderHeight = 400
)

type renderAPIRequest struct {
	RequestID string `json:"requestId"`
	HTML      string `json:"html"`
	Title     string `json:"title"`
	Height    int    `json:"height"`
	Artifact  bool   `json:"artifact,omitempty"`
}

type renderAPIResponse struct {
	RequestID     string                   `json:"requestId"`
	Artifact      domain.ArtifactReference `json:"artifact"`
	RenderID      string                   `json:"renderId"`
	ActivityID    string                   `json:"activityId"`
	Path          string                   `json:"path"`
	ArtifactPath  string                   `json:"artifactPath"`
	ArtifactError string                   `json:"artifactError"`
}

func newRenderCommand(ctx *commandContext) *cobra.Command {
	var title string
	var height int
	var artifact bool
	cmd := &cobra.Command{
		Use:   "render <file.html>",
		Short: "Show a self-contained HTML page inline in this chat session's thread",
		Long: "Show a chart, table, diagram, or mockup inline in the current chat session's\n" +
			"thread, above your final reply. Call it before that reply, and do not announce\n" +
			"or restate the page in it.\n\n" +
			"The file must be one self-contained HTML document (inline <style> and <script>,\n" +
			"at most 5 MiB / 5,242,880 UTF-8 bytes before image embedding).\n" +
			"Sibling and network resources are blocked; embed all dependencies.\n" +
			" A local image given by absolute path\n" +
			"(src=\"/abs/shot.png\", CSS url(/abs/bg.webp), or a JS string) is put into\n" +
			"the page, up to 10 MiB each and 25 MiB for the expanded page.\n" +
			"Orchestrator stores its own copy, so write the\n" +
			"file outside the repository.\n\n" +
			"Style with the theme variables Orchestrator injects on :root, which follow\n" +
			"light/dark live: --background --foreground --muted --muted-foreground --card\n" +
			"--card-foreground --popover --border --border-strong --primary\n" +
			"--primary-foreground --accent --accent-foreground --success --warning\n" +
			"--destructive --code --link --chart-1..--chart-6 --radius --font-sans --font-mono.\n" +
			"Use a fluid width with no outer padding, card, or border; give charts fixed\n" +
			"pixel heights; never size html/body with 100vh. Chat sessions only: in a\n" +
			"terminal session register the file with `ao artifact add` instead.",
		Example: `ao render "$TMPDIR/turns-by-day.html" --title "Turns by day" --height 420`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(title) == "" {
				return usageError{errors.New("--title is required")}
			}
			return ctx.publishRender(cmd, args[0], title, height, artifact)
		},
	}
	cmd.Flags().String("request-id", "", "Exact retry ID; reuse with identical arguments")
	cmd.Flags().Bool("json", false, "Return render and retention state as JSON")
	cmd.Flags().StringVar(&title, "title", "", "short name for the page (required)")
	cmd.Flags().IntVar(&height, "height", defaultRenderHeight, "first-paint frame height in CSS pixels, 80-2000; the frame then fits the page")
	cmd.Flags().BoolVar(&artifact, "artifact", false, "also keep the page as a session artifact; only when the user asks to keep it")
	return cmd
}

func renderSessionID() (string, error) {
	sessionID := strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
	if sessionID == "" {
		return "", usageError{errors.New("ao render must run inside an Orchestrator chat session (AO_SESSION_ID is not set)")}
	}
	return sessionID, nil
}

// Open without blocking so a FIFO swapped in after stat cannot hang the command.
var openRenderFile = func(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

func readRenderFile(file string) (string, error) {
	info, err := os.Stat(file)
	if err != nil {
		return "", usageError{fmt.Errorf("read %s: %w", file, err)}
	}
	if !info.Mode().IsRegular() {
		return "", usageError{fmt.Errorf("%s must be a regular file", file)}
	}
	if info.Size() > maxRenderFileBytes {
		return "", usageError{fmt.Errorf("%s is %d bytes; ao render accepts at most %d", file, info.Size(), maxRenderFileBytes)}
	}
	f, err := openRenderFile(file)
	if err != nil {
		return "", usageError{fmt.Errorf("read %s: %w", file, err)}
	}
	defer func() { _ = f.Close() }()
	if opened, err := f.Stat(); err != nil || !opened.Mode().IsRegular() {
		return "", usageError{fmt.Errorf("%s must be a readable regular file", file)}
	}
	html, err := io.ReadAll(io.LimitReader(f, maxRenderFileBytes+1))
	if err != nil {
		return "", usageError{fmt.Errorf("read %s: %w", file, err)}
	}
	if len(html) > maxRenderFileBytes {
		return "", usageError{fmt.Errorf("%s exceeds the source HTML limit of %d bytes (5 MiB)", file, maxRenderFileBytes)}
	}
	return string(html), nil
}

func (c *commandContext) publishRender(cmd *cobra.Command, file, title string, height int, artifact bool) error {
	sessionID, err := renderSessionID()
	if err != nil {
		return err
	}
	html, err := readRenderFile(file)
	if err != nil {
		return err
	}
	requestID, _ := cmd.Flags().GetString("request-id")
	resp, err := c.postRender(cmd.Context(), sessionID, html, title, height, artifact, requestID)
	if err != nil {
		return err
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return writeJSON(cmd.OutOrStdout(), resp)
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), renderShownText(resp.RenderID)); err != nil {
		return err
	}
	line := renderArtifactLine(resp)
	if line == "" {
		return nil
	}
	out := cmd.OutOrStdout()
	if resp.ArtifactError != "" {
		out = cmd.ErrOrStderr()
	}
	_, err = fmt.Fprintln(out, line)
	return err
}

// postRender inlines a page's local images and shows it in the session's
// thread. ao render and the html_render MCP tool both publish through it.
func (c *commandContext) postRender(ctx context.Context, sessionID, html, title string, height int, artifact bool, requestIDs ...string) (renderAPIResponse, error) {
	var resp renderAPIResponse
	html, missing, err := inlineLocalImages(html)
	if err != nil {
		return resp, usageError{err}
	}
	if len(missing) > 0 {
		return resp, usageError{missingImagesError(missing)}
	}
	requestID := ""
	if len(requestIDs) > 0 {
		requestID = requestIDs[0]
	}
	if requestID == "" {
		requestID = uuid.NewString()
	}
	path := "sessions/" + url.PathEscape(sessionID) + "/renders"
	err = c.postJSON(ctx, path, renderAPIRequest{RequestID: requestID, HTML: html, Title: title, Height: height, Artifact: artifact}, &resp)
	return resp, err
}

func renderShownText(renderID string) string {
	return fmt.Sprintf("Shown above your reply (render %s). Do not describe the page; add only what it does not say.", renderID)
}

// renderArtifactLine reports retention independently from the successful inline render.
func renderArtifactLine(resp renderAPIResponse) string {
	if resp.ArtifactError != "" {
		return "Inline render succeeded; artifact retention incomplete: " + resp.ArtifactError + " (saved path: " + resp.ArtifactPath + ")"
	}
	if resp.Artifact.Registered {
		return "Saved and registered: " + resp.Artifact.Href
	}
	return ""
}
