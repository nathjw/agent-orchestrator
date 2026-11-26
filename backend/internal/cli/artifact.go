package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

// maxListedRootFiles bounds how many unregistered root files one
// ao artifact add names; the rest are counted.
const maxListedRootFiles = 5

type artifactRegisterRequest struct {
	Paths []string `json:"paths"`
}

type artifactRegisterResponse struct {
	Registered     []string `json:"registered"`
	OtherFiles     int      `json:"otherFiles"`
	OtherRootFiles []string `json:"otherRootFiles"`
}

func newArtifactCommand(ctx *commandContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "artifact",
		Short: "Manage this session's artifacts",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "add <path>...",
		Short: "Register files in the artifact directory as deliverables",
		Long: "Register files or bundle directories in this session's artifact directory as\n" +
			"its deliverables. Only registered files are listed as artifacts. Other files\n" +
			"stay in the directory, so links between them keep working.\n\n" +
			"A path is absolute, or relative to the artifact directory. Run this once per\n" +
			"path, not after every edit. A file renamed or moved inside the directory stays\n" +
			"registered; a copy is a new file.",
		Example: `  ao artifact add report.html
  ao artifact add brand.html icons/app.icon`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return ctx.artifactAdd(cmd.Context(), cmd.OutOrStdout(), args)
		},
	})
	cmd.AddCommand(newArtifactListCommand(ctx), newArtifactReadCommand(ctx))
	return cmd
}

func artifactSessionID(explicit string) (string, error) {
	if id := strings.TrimSpace(explicit); id != "" {
		return id, nil
	}
	if id := strings.TrimSpace(os.Getenv("AO_SESSION_ID")); id != "" {
		return id, nil
	}
	return "", usageError{errors.New("pass --session or run inside an AO session")}
}

func newArtifactListCommand(ctx *commandContext) *cobra.Command {
	var sessionID string
	cmd := &cobra.Command{Use: "list [session-id]", Aliases: []string{"ls"}, Short: "List a session's artifacts as JSON", Args: func(cmd *cobra.Command, args []string) error {
		if err := cobra.MaximumNArgs(1)(cmd, args); err != nil {
			return usageError{err}
		}
		return nil
	}, RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			if sessionID != "" {
				return usageError{errors.New("use either a session ID argument or --session")}
			}
			sessionID = args[0]
		}
		id, err := artifactSessionID(sessionID)
		if err != nil {
			return err
		}
		session, err := ctx.fetchScopedSession(cmd.Context(), id, "")
		if err != nil {
			return err
		}
		files := session.ArtifactFiles
		if files == nil {
			files = []sessionArtifactDTO{}
		}
		return writeJSON(cmd.OutOrStdout(), struct {
			SessionID string               `json:"sessionId"`
			Artifacts []sessionArtifactDTO `json:"artifacts"`
		}{id, files})
	}}
	cmd.Flags().StringVar(&sessionID, "session", "", "Session to inspect (defaults to AO_SESSION_ID)")
	cmd.Flags().Bool("json", false, "Output JSON (already the default)")
	return cmd
}

func newArtifactReadCommand(ctx *commandContext) *cobra.Command {
	var sessionID string
	cmd := &cobra.Command{Use: "read <path>", Short: "Read a text artifact as JSON without starting its agent", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		id, err := artifactSessionID(sessionID)
		if err != nil {
			return err
		}
		file := args[0]
		response, err := ctx.readTextArtifact(cmd.Context(), id, file)
		if err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), response)
	}}
	cmd.Flags().StringVar(&sessionID, "session", "", "Session to inspect (defaults to AO_SESSION_ID)")
	cmd.Flags().Bool("json", false, "Output JSON (already the default)")
	return cmd
}

type textArtifactResponse struct {
	SessionID string `json:"sessionId"`
	Path      string `json:"path"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated,omitempty"`
}

func (c *commandContext) readTextArtifact(ctx context.Context, id, file string) (textArtifactResponse, error) {
	var out textArtifactResponse
	if strings.Contains(file, "\\") || strings.HasPrefix(file, "/") {
		return out, usageError{errors.New("use a path relative to the session's artifact directory")}
	}
	parts := strings.Split(file, "/")
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return out, usageError{errors.New("invalid artifact path")}
		}
		parts[i] = url.PathEscape(part)
	}
	response := rawAPIResponse{Limit: 4 << 20}
	if err := c.getJSON(ctx, "sessions/"+url.PathEscape(id)+"/preview/files/"+strings.Join(parts, "/")+"?source=artifact&raw=true", &response); err != nil {
		return out, err
	}
	if !utf8.Valid(response.Data) || strings.IndexByte(string(response.Data), 0) >= 0 {
		return out, errors.New("artifact is binary; open it in the desktop")
	}
	return textArtifactResponse{SessionID: id, Path: file, Content: string(response.Data)}, nil
}

func (c *commandContext) artifactAdd(ctx context.Context, out io.Writer, paths []string) error {
	sessionID := strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
	if sessionID == "" {
		return usageError{errors.New("usage: AO_SESSION_ID is required")}
	}
	for _, path := range paths {
		if strings.TrimSpace(path) == "" {
			return usageError{errors.New("usage: paths must be non-empty")}
		}
	}
	var response artifactRegisterResponse
	path := "sessions/" + url.PathEscape(sessionID) + "/artifact-registrations"
	if err := c.postJSON(ctx, path, artifactRegisterRequest{Paths: paths}, &response); err != nil {
		return err
	}
	_, err := io.WriteString(out, artifactAddSummary(response))
	return err
}

// artifactAddSummary tells the agent what the user will and won't see. Files
// left unregistered do not appear as artifacts, and nothing else says so.
func artifactAddSummary(r artifactRegisterResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Registered %s.\n", strings.Join(r.Registered, ", "))
	if r.OtherFiles > 0 {
		noun := "files stay"
		if r.OtherFiles == 1 {
			noun = "file stays"
		}
		fmt.Fprintf(&b, "%d other %s in the folder but won't be listed as artifacts.\n", r.OtherFiles, noun)
	}
	if len(r.OtherRootFiles) > 0 {
		shown := r.OtherRootFiles[:min(len(r.OtherRootFiles), maxListedRootFiles)]
		names := strings.Join(shown, ", ")
		if extra := len(r.OtherRootFiles) - len(shown); extra > 0 {
			names = fmt.Sprintf("%s and %d more", names, extra)
		}
		fmt.Fprintf(&b, "Not listed at the folder root: %s. Run ao artifact add on any that are deliverables.\n", names)
	}
	return b.String()
}
