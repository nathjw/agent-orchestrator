package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type reportOptions struct {
	json                                bool
	note                                string
	noteSet                             bool
	artifacts, prsCreated, prsReviewed  []string
	checkpoint, needsInput, stuck, done bool
}

type reportAPIOutput struct {
	Kind      string `json:"kind"`
	Reference string `json:"reference"`
}

type reportAPIRequest struct {
	SessionID string            `json:"sessionId"`
	State     string            `json:"state,omitempty"`
	Note      string            `json:"note,omitempty"`
	Message   string            `json:"message,omitempty"`
	Outputs   []reportAPIOutput `json:"outputs,omitempty"`
}

type reportAPIResponse struct {
	ID string `json:"id"`
}

func newReportCommand(ctx *commandContext) *cobra.Command {
	var o reportOptions
	cmd := &cobra.Command{Use: "report <free-form text>", Short: "Report worker progress to the orchestrator", Args: cobra.ArbitraryArgs, RunE: func(cmd *cobra.Command, args []string) error {
		o.noteSet = cmd.Flags().Changed("note")
		return ctx.report(cmd.Context(), args, o)
	}}
	f := cmd.Flags()
	cmd.PersistentFlags().BoolVar(&o.json, "json", false, "Return the saved report ID as JSON (list already returns JSON)")
	f.StringVar(&o.note, "note", "", "Short state summary, at most 1000 characters; attach the full deliverable with --artifact")
	f.StringArrayVar(&o.artifacts, "artifact", nil, "Attach an absolute path inside this session's artifact directory; register it with ao artifact add first (repeatable)")
	f.StringArrayVar(&o.prsCreated, "pr-created", nil, "Attach a created GitHub PR or GitLab MR (repeatable)")
	f.StringArrayVar(&o.prsReviewed, "pr-reviewed", nil, "Attach a reviewed GitHub PR or GitLab MR (repeatable)")
	f.BoolVar(&o.checkpoint, "checkpoint", false, "Report a checkpoint")
	f.BoolVar(&o.needsInput, "needs-input", false, "Report that input is needed")
	f.BoolVar(&o.stuck, "stuck", false, "Report that work is stuck")
	f.BoolVar(&o.done, "done", false, "Report that work is done")
	cmd.AddCommand(newReportListCommand(ctx))
	return cmd
}

func newReportListCommand(ctx *commandContext) *cobra.Command {
	var projectID, sessionID string
	cmd := &cobra.Command{Use: "list", Short: "Read saved reports without resending them", Args: noArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		pid, sid := strings.TrimSpace(projectID), strings.TrimSpace(sessionID)
		if pid == "" && sid == "" {
			sid = strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
		}
		if pid == "" && sid != "" {
			session, err := ctx.fetchScopedSession(cmd.Context(), sid, "")
			if err != nil {
				return err
			}
			pid = session.ProjectID
		}
		if pid == "" {
			pid = strings.TrimSpace(os.Getenv("AO_PROJECT_ID"))
		}
		if pid == "" {
			return usageError{errors.New("pass --project or --session for a project report list")}
		}
		var result struct {
			Reports []json.RawMessage `json:"reports"`
		}
		if err := ctx.getJSON(cmd.Context(), "reports?projectId="+url.QueryEscape(pid), &result); err != nil {
			return err
		}
		if result.Reports == nil {
			result.Reports = []json.RawMessage{}
		}
		if sid != "" {
			filtered := make([]json.RawMessage, 0, len(result.Reports))
			for _, raw := range result.Reports {
				var report struct {
					SessionID string `json:"sessionId"`
				}
				if err := json.Unmarshal(raw, &report); err != nil {
					return err
				}
				if report.SessionID == sid {
					filtered = append(filtered, raw)
				}
			}
			result.Reports = filtered
		}
		return writeJSON(cmd.OutOrStdout(), result)
	}}
	cmd.Flags().StringVar(&projectID, "project", "", "Project reports (without this flag, defaults to this worker's reports)")
	cmd.Flags().StringVar(&sessionID, "session", "", "Filter to one worker session")
	return cmd
}

func (c *commandContext) report(ctx context.Context, args []string, o reportOptions) error {
	states := []struct {
		on    bool
		state domain.ReportState
	}{{o.checkpoint, domain.ReportCheckpoint}, {o.needsInput, domain.ReportNeedsInput}, {o.stuck, domain.ReportStuck}, {o.done, domain.ReportDone}}
	selected := domain.ReportState("")
	count := 0
	for _, candidate := range states {
		if candidate.on {
			selected = candidate.state
			count++
		}
	}
	if count > 1 {
		return usageError{errors.New("usage: state flags are mutually exclusive")}
	}

	outputs := make([]domain.ReportOutput, 0, len(o.artifacts)+len(o.prsCreated)+len(o.prsReviewed))
	for _, reference := range o.artifacts {
		outputs = append(outputs, domain.ReportOutput{Kind: domain.ReportOutputArtifact, Reference: reference})
	}
	for _, reference := range o.prsCreated {
		outputs = append(outputs, domain.ReportOutput{Kind: domain.ReportOutputPRCreated, Reference: reference})
	}
	for _, reference := range o.prsReviewed {
		outputs = append(outputs, domain.ReportOutput{Kind: domain.ReportOutputPRReviewed, Reference: reference})
	}

	if len(args) == 1 && positionalReportStatus(args[0]) {
		return usageError{errors.New("usage: positional report status is unsupported; use a state flag and --note")}
	}
	message := strings.Join(args, " ")
	if len(args) > 0 && (selected != "" || o.noteSet || len(outputs) > 0) {
		return usageError{errors.New("usage: free-form text cannot be combined with --note, a state flag, or output options")}
	}
	if selected != "" && strings.TrimSpace(o.note) == "" {
		return usageError{errors.New("usage: --note is required for structured state reports")}
	}
	if selected == "" && o.noteSet {
		return usageError{errors.New("usage: --note requires a structured state flag")}
	}
	if strings.TrimSpace(message) == "" && selected == "" && len(outputs) == 0 {
		return usageError{errors.New("usage: free-form text, a state flag, or at least one output option is required")}
	}
	if utf8.RuneCountInString(message) > domain.MaxReportTextCharacters || utf8.RuneCountInString(o.note) > domain.MaxReportTextCharacters {
		return usageError{errors.New("usage: report text must be at most 1000 characters; use a short --note and attach the full deliverable with --artifact after ao artifact add")}
	}
	for _, output := range outputs {
		if strings.TrimSpace(output.Reference) == "" {
			return usageError{errors.New("usage: output references must be non-empty")}
		}
		if output.Kind == domain.ReportOutputPRCreated || output.Kind == domain.ReportOutputPRReviewed {
			if _, err := domain.ParseChangeRequestURL(output.Reference); err != nil {
				return usageError{errors.New("usage: --pr-created and --pr-reviewed require complete GitHub PR or GitLab MR URLs")}
			}
		}
	}

	sessionID := strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
	if sessionID == "" {
		return usageError{errors.New("usage: AO_SESSION_ID is required")}
	}
	apiOutputs := make([]reportAPIOutput, len(outputs))
	for i, output := range outputs {
		apiOutputs[i] = reportAPIOutput{Kind: string(output.Kind), Reference: output.Reference}
	}
	var response reportAPIResponse
	if err := c.postJSON(ctx, "reports", reportAPIRequest{SessionID: sessionID, State: string(selected), Note: o.note, Message: message, Outputs: apiOutputs}, &response); err != nil {
		return err
	}
	if o.json {
		return writeJSON(c.deps.Out, response)
	}
	_, err := fmt.Fprintf(c.deps.Out, "Recorded report %s. Queued for the project orchestrator; do not resend. Inspect saved reports with ao report list.\n", response.ID)
	return err
}

func positionalReportStatus(value string) bool {
	switch strings.ToLower(strings.ReplaceAll(value, "-", "_")) {
	case "working", "checkpoint", "needs_input", "stuck", "done", "pr_created", "pr_reviewed", "artifact":
		return true
	default:
		return false
	}
}
