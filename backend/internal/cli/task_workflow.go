package cli

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func newSessionWorkflowCommand(c *commandContext) *cobra.Command {
	var requestID, reason, summary string
	var artifacts, artifactSources, responses, proposals []string
	var revision int64
	cmd := &cobra.Command{Use: "workflow <id> [hold|release_hold|complete|archive|stop_and_archive|reopen|restore|recover|deliver|implement]", Short: "Read or transition the durable task lifecycle", Args: func(cmd *cobra.Command, args []string) error {
		if err := cobra.RangeArgs(1, 2)(cmd, args); err != nil {
			return usageError{err}
		}
		return nil
	}}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		id, err := normalizeSessionID(args[0])
		if err != nil {
			return err
		}
		action := ""
		if len(args) > 1 {
			action = args[1]
		}
		if action != "" && action != "recover" && action != "deliver" && action != "implement" {
			switch domain.TaskCommand(action) {
			case domain.TaskHold, domain.TaskReleaseHold, domain.TaskComplete, domain.TaskArchive, domain.TaskStopAndArchive, domain.TaskReopen, domain.TaskRestore:
			default:
				return taskWorkflowUsageError("unknown task command %q", action)
			}
			if action == "complete" && reason != "accepted" && reason != "prs_settled" {
				return taskWorkflowUsageError("complete requires --reason accepted or --reason prs_settled")
			}
		}
		if cmd.Flags().Changed("request-id") && (strings.TrimSpace(requestID) == "" || len(requestID) > 200) {
			return taskWorkflowUsageError("request-id must contain between 1 and 200 characters")
		}
		if reason != "" && reason != "accepted" && reason != "prs_settled" {
			return taskWorkflowUsageError("unknown completion reason %q", reason)
		}
		if action == "implement" && cmd.Flags().Changed("revision") && revision < 1 {
			return taskWorkflowUsageError("implement requires a positive revision")
		}
		if revision < 0 {
			return taskWorkflowUsageError("revision must be nonnegative")
		}
		ownedArtifacts := make([]domain.PlanningReference, 0, len(artifactSources))
		for _, source := range artifactSources {
			owner, path, ok := strings.Cut(source, "=")
			if !ok || strings.TrimSpace(owner) == "" || strings.TrimSpace(path) == "" {
				return taskWorkflowUsageError("--artifact-from requires SESSION=RELATIVE_PATH")
			}
			ownedArtifacts = append(ownedArtifacts, domain.PlanningReference{Kind: "artifact", SessionID: domain.SessionID(strings.TrimSpace(owner)), Reference: path})
		}
		path := "sessions/" + url.PathEscape(id) + "/workflow"
		var result struct {
			Task domain.TaskWorkflow `json:"task"`
		}
		if err := c.getJSON(cmd.Context(), path, &result); err != nil {
			return err
		}
		if len(args) == 1 {
			return writeJSON(cmd.OutOrStdout(), result)
		}
		switch action {
		case "implement":
			if !cmd.Flags().Changed("revision") {
				revision = result.Task.Revision
			}
			if err := c.postJSON(cmd.Context(), path+"/implement", map[string]int64{"expectedRevision": revision}, &result); err != nil {
				return err
			}
		case "deliver":
			if requestID == "" {
				requestID = uuid.NewString()
			}
			if !cmd.Flags().Changed("revision") {
				revision = result.Task.Revision
			}
			delivery := domain.PlanningDelivery{RequestID: requestID, ExpectedRevision: revision, Summary: summary}
			for _, ref := range artifacts {
				delivery.References = append(delivery.References, domain.PlanningReference{Kind: "artifact", Reference: ref})
			}
			delivery.References = append(delivery.References, ownedArtifacts...)
			for _, ref := range responses {
				delivery.References = append(delivery.References, domain.PlanningReference{Kind: "response", Reference: ref})
			}
			for _, ref := range proposals {
				delivery.References = append(delivery.References, domain.PlanningReference{Kind: "proposal", Reference: ref})
			}
			if err := delivery.Validate(); err != nil {
				return usageError{err}
			}
			if err := c.postJSON(cmd.Context(), path+"/deliver", delivery, &result); err != nil {
				return err
			}
		case "recover":
			if result.Task.Operation == nil {
				return fmt.Errorf("task has no unfinished operation")
			}
			if err := c.postJSON(cmd.Context(), path+"/recover", map[string]any{"operationId": result.Task.Operation.ID}, &result); err != nil {
				return err
			}
		default:
			if requestID == "" {
				requestID = uuid.NewString()
			}
			if !cmd.Flags().Changed("revision") {
				revision = result.Task.Revision
			}
			if revision < 0 {
				return taskWorkflowUsageError("revision must be nonnegative")
			}
			body := map[string]any{"requestId": requestID, "command": action, "reason": reason, "expectedRevision": revision}
			if err := c.postJSON(cmd.Context(), path, body, &result); err != nil {
				return err
			}
		}
		return writeJSON(cmd.OutOrStdout(), result)
	}
	cmd.Flags().StringVar(&summary, "summary", "", "Summary of explicitly delivered planning results")
	cmd.Flags().StringArrayVar(&artifacts, "artifact", nil, "Registered relative artifact path (repeatable)")
	cmd.Flags().StringArrayVar(&artifactSources, "artifact-from", nil, "Registered artifact owned by a task agent: SESSION=RELATIVE_PATH (repeatable)")
	cmd.Flags().StringArrayVar(&responses, "response", nil, "Saved assistant message ID from a completed turn (repeatable)")
	cmd.Flags().StringArrayVar(&proposals, "proposal", nil, "Attributed draft work item ID (repeatable)")
	cmd.Flags().StringVar(&requestID, "request-id", "", "Stable ID for an exact command retry")
	cmd.Flags().Int64Var(&revision, "revision", 0, "Expected task revision; use the original value for an exact retry")
	cmd.Flags().StringVar(&reason, "reason", "", "Completion acceptance: accepted or prs_settled")
	return cmd
}

func taskWorkflowUsageError(format string, args ...any) error {
	return usageError{fmt.Errorf(format, args...)}
}
