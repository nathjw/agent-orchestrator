package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// maxListedRootFiles bounds how many unregistered root files one
// ao artifact add names; the rest are counted.
const maxListedRootFiles = 5

type artifactRegisterRequest = domain.ArtifactPresentInput
type artifactRegisterResponse = domain.ArtifactPresentResult

func newArtifactCommand(ctx *commandContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "artifact",
		Short: "Manage this session's artifacts",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	var show, asJSON bool
	var title, requestID, primary, resultsFile string
	var support []string
	add := &cobra.Command{
		Use:   "add [path]...",
		Short: "Register files in the artifact directory as deliverables",
		Long: "Register existing files or bundles in this session's artifact directory.\n" +
			"Paths are absolute or relative to that directory. Return the canonical links;\n" +
			"Chat chooses contextual previews. Edits need no re-registration.\n\n" +
			"--show deliberately records presentation independently of reports. No active\n" +
			"turn returns panel_only; unsupported resources keep registration with a reason.\n" +
			"Check --json for partial success. Reuse request IDs with identical arguments.\n" +
			"Select --primary/--support or --results-file for a curated result. Registration\n" +
			"and presentation never deliver, accept or complete a task. Self-contained HTML\n" +
			"is required for inline previews; sibling assets and network access are blocked.\n" +
			"See commands/artifact.md in the using-ao guide for examples and result schemas.",
		Example: `  ao artifact add report.html
  ao artifact add before.png after.png --show --request-id comparison-1
  ao artifact add plan.md before.png --show --primary plan.md --support before.png`,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 && resultsFile == "" {
				return usageError{errors.New("provide paths or --results-file")}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if title != "" && (!show || len(args) != 1) {
				return usageError{errors.New("--title requires --show and exactly one path")}
			}
			input := artifactRegisterRequest{Paths: args, Show: show, Title: title, RequestID: requestID}
			if resultsFile != "" {
				if primary != "" || len(support) > 0 {
					return usageError{errors.New("use --results-file or --primary/--support")}
				}
				raw, err := os.ReadFile(resultsFile)
				if err != nil {
					return err
				}
				if err := json.Unmarshal(raw, &input.Results); err != nil {
					return usageError{err}
				}
			}
			if primary != "" {
				ref := domain.PlanningReference{Kind: "artifact", Reference: primary}
				for _, path := range support {
					ref.Supporting = append(ref.Supporting, domain.PlanningReference{Kind: "artifact", Reference: path})
				}
				input.Results = []domain.PlanningReference{ref}
			} else if len(support) > 0 {
				return usageError{errors.New("--support requires --primary")}
			}
			return ctx.artifactAddOptions(cmd.Context(), cmd.OutOrStdout(), input, asJSON)
		},
	}
	add.Flags().StringVar(&primary, "primary", "", "Primary artifact path; references an already registered file or one in this call")
	add.Flags().StringArrayVar(&support, "support", nil, "Supporting artifact path in authored order (repeatable, with --primary)")
	add.Flags().StringVar(&resultsFile, "results-file", "", "JSON array of primary result references with captions, groups and supporting references")
	add.Flags().BoolVar(&show, "show", false, "Present registered files in the active Chat turn")
	add.Flags().StringVar(&title, "title", "", "Presentation title (one path, with --show)")
	add.Flags().StringVar(&requestID, "request-id", "", "Exact retry identity; reuse with identical arguments")
	add.Flags().BoolVar(&asJSON, "json", false, "Return registration and presentation results as JSON")
	cmd.AddCommand(add)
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

func (c *commandContext) registerArtifactRequest(ctx context.Context, input artifactRegisterRequest) (artifactRegisterResponse, error) {
	var response artifactRegisterResponse
	if (len(input.Paths) == 0 && len(input.Results) == 0) || len(input.Paths) > domain.MaxArtifactRegistrationPaths || len(input.RequestID) > 128 || utf8.RuneCountInString(input.Title) > 200 || (input.Title != "" && (!input.Show || len(input.Paths) != 1)) {
		return response, usageError{errors.New("invalid artifact arguments: title requires --show and one path; title limit 200 characters, request ID limit 128 bytes")}
	}
	if err := domain.ValidateResultReferences(input.Results); err != nil {
		return response, usageError{err}
	}
	sessionID := strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
	if sessionID == "" {
		return response, usageError{errors.New("usage: AO_SESSION_ID is required")}
	}
	for _, path := range input.Paths {
		if strings.TrimSpace(path) == "" {
			return response, usageError{errors.New("usage: paths must be non-empty")}
		}
	}
	if input.RequestID == "" {
		input.RequestID = uuid.NewString()
	}
	path := "sessions/" + url.PathEscape(sessionID) + "/artifact-registrations"
	if err := c.postJSON(ctx, path, input, &response); err != nil {
		return response, err
	}
	return response, nil
}

func (c *commandContext) artifactAddOptions(ctx context.Context, out io.Writer, input artifactRegisterRequest, asJSON bool) error {
	response, err := c.registerArtifactRequest(ctx, input)
	if err != nil {
		var api *apiResponseError
		if asJSON && errors.As(err, &api) {
			if writeErr := writeJSON(out, api.ErrorBody); writeErr != nil {
				return writeErr
			}
		}
		return err
	}
	if asJSON {
		return writeJSON(out, response)
	}
	_, err = io.WriteString(out, artifactAddSummary(response))
	return err
}

// artifactAddSummary tells the agent what the user will and won't see. Files
// left unregistered do not appear as artifacts, and nothing else says so.
func artifactAddSummary(r artifactRegisterResponse) string {
	var b strings.Builder
	if len(r.Registered) > 0 {
		fmt.Fprintf(&b, "Registered %s.\n", strings.Join(r.Registered, ", "))
	}
	if len(r.Results) > 0 {
		fmt.Fprintf(&b, "Recorded %d primary result(s) in the result area; workflow state unchanged.\n", len(r.Results))
		for _, ref := range r.Results {
			writeResultReference(&b, "Primary", ref)
			for _, support := range ref.Supporting {
				writeResultReference(&b, "Supporting", support)
			}
		}
	}
	if r.Partial {
		b.WriteString("Presentation incomplete; registration preserved. See each reference for its state and reason.\n")
	}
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
	for _, artifact := range r.Artifacts {
		fmt.Fprintf(&b, "%s: %s", artifact.Href, artifact.Presentation)
		if artifact.Reason != "" {
			fmt.Fprintf(&b, " (%s)", artifact.Reason)
		}
		b.WriteByte('\n')
	}
	if r.RequestID != "" {
		fmt.Fprintf(&b, "Request ID: %s\n", r.RequestID)
	}
	return b.String()
}

// Use resolved owner identity returned by presentation, never the current session.
// Canonical navigation opens the live artifact; the typed result retains its version.
func writeResultReference(b *strings.Builder, role string, ref domain.PlanningReference) {
	if ref.Kind != "artifact" {
		fmt.Fprintf(b, "%s %s: %s (owner %s)\n", role, ref.Kind, ref.Reference, ref.SessionID)
		return
	}
	project := string(ref.ProjectID)
	if project == "" {
		project = "__standalone__"
	}
	href := "ao://sessions/" + url.PathEscape(project) + "/" + url.PathEscape(string(ref.SessionID)) + "/artifacts/" + (&url.URL{Path: ref.Reference}).EscapedPath()
	fmt.Fprintf(b, "%s artifact: %s", role, href)
	if ref.Version > 0 {
		fmt.Fprintf(b, " (evidence version %d; link opens latest)", ref.Version)
	}
	b.WriteByte('\n')
}
