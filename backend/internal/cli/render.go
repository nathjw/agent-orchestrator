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
		Long: "Record a self-contained page preview in the active Chat turn. Use ordinary\n" +
			"prose or tables when sufficient; return a canonical link for a durable result.\n\n" +
			renderPageRules + "\n\n" + renderLayoutGuide + "\n\n" +
			"Write transient inputs outside the repository. --artifact saves and registers\n" +
			"the page automatically; check retention state and return its canonical link.\n" +
			"Without an active Chat turn this command fails. Use ao artifact add FILE --show\n" +
			"for an existing deliverable; no-turn presentation returns panel_only.\n" +
			"See commands/artifact.md and commands/render.md in the using-ao guide.",
		Example: `ao render /tmp/turns-by-day.html --title "Turns by day" --height 420`,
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
	cmd.Flags().IntVar(&height, "height", defaultRenderHeight, renderHeightGuide)
	cmd.Flags().BoolVar(&artifact, "artifact", false, "Save and register the page as a durable artifact; returns its canonical reference")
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
	return fmt.Sprintf("Preview recorded for the active turn (render %s); display depends on the connected client.", renderID)
}

// renderArtifactLine reports retention independently from the successful inline render.
func renderArtifactLine(resp renderAPIResponse) string {
	if resp.ArtifactError != "" {
		return "Preview recorded; artifact retention incomplete: " + resp.ArtifactError + " (saved path: " + resp.ArtifactPath + ")"
	}
	if resp.Artifact.Registered {
		return "Saved and registered: " + resp.Artifact.Href
	}
	return ""
}
