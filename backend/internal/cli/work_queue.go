package cli

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func newWorkQueueCommand(ctx *commandContext) *cobra.Command {
	cmd := &cobra.Command{Use: "work-queue", Short: "Raise draft work items and inspect or manage queue work", Long: "The daemon starts saved assignments and records routine progress without waking the supervisor. With authorization, mark a draft pending or return pending work to draft before editing. Use the revision from read. Never rewrite an admitted brief, poll a queue or manually spawn a replacement lead."}
	var project string
	cmd.PersistentFlags().StringVar(&project, "project", "", "Project ID (default AO_PROJECT_ID)")
	if mode := os.Getenv(agentcli.EnvAutomationQueue); mode == "draft" || mode == "pending" {
		cmd.Short = "Propose Planning drafts for human review"
		cmd.Long = "Use raise only in the project and lane specified in this scheduled brief."
		cmd.AddCommand(newWorkQueueRaiseCommand(ctx, &project))
		if mode == "pending" {
			cmd.Short = "Propose Planning drafts and mark your own unchanged drafts pending"
			cmd.Long = cmd.Short + " in the granted destination using the creation receipt."
			addDraftTransitions(cmd, ctx, &project, true)
		}
		return cmd
	}
	cmd.AddCommand(&cobra.Command{Use: "list", Short: "Read the project queue without waking any agents", Args: noArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		id := project
		if id == "" {
			id = strings.TrimSpace(os.Getenv("AO_PROJECT_ID"))
		}
		if id == "" {
			return usageError{fmt.Errorf("--project or AO_PROJECT_ID is required")}
		}
		var out any
		if err := ctx.getJSON(cmd.Context(), "projects/"+url.PathEscape(id)+"/work-queue", &out); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), out)
	}})
	var attempt string
	launch := &cobra.Command{Use: "launch <item-id>", Short: "Start the saved item using its exact daemon-owned settings", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		out, err := ctx.launchWorkQueueItem(cmd.Context(), args[0], attempt)
		if err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), out)
	}}
	launch.Flags().StringVar(&attempt, "attempt", "", "Current saved startup attempt from queue inspection")
	cmd.AddCommand(launch)
	var summary bool
	inspect := &cobra.Command{Use: "inspect <item-id>", Short: "Read this session's saved queue workflow, lead and receipts", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if summary {
			var view queueInspection
			if err := ctx.inspectQueueItem(cmd.Context(), args[0], &view); err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), view.summary())
		}
		var out any
		if err := ctx.inspectQueueItem(cmd.Context(), args[0], &out); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), out)
	}}
	inspect.Flags().BoolVar(&summary, "summary", false, "Show the saved brief, controls, PRs and latest lead receipt without artifact lists")
	cmd.AddCommand(inspect)
	var requestID, message, delivery string
	messageCmd := &cobra.Command{Use: "message <item-id>", Short: "Guide its existing lead and retain the result for inspection", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		out, err := ctx.messageQueueItem(cmd.Context(), args[0], requestID, message, delivery)
		if err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), out)
	}}
	messageCmd.Flags().StringVar(&requestID, "request-id", "", "Stable identity for this correction; reuse it only for an exact retry")
	messageCmd.Flags().StringVar(&message, "message", "", "The next concrete step for the existing lead")
	messageCmd.Flags().StringVar(&delivery, "delivery", "", "steer corrects active work; queue waits for its current turn")
	cmd.AddCommand(messageCmd)
	cmd.AddCommand(newWorkQueueRaiseCommand(ctx, &project))
	addWorkQueueDraftCommands(cmd, ctx, &project)
	lane := &cobra.Command{Use: "lane", Short: "Control new work admissions in a lane"}
	for _, action := range []string{"pause", "resume"} {
		lane.AddCommand(&cobra.Command{Use: action + " <lane-id>", Short: action + " new work admissions in this lane", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(project)
			if id == "" {
				id = strings.TrimSpace(os.Getenv("AO_PROJECT_ID"))
			}
			if id == "" {
				return usageError{fmt.Errorf("--project or AO_PROJECT_ID is required")}
			}
			body := struct {
				Paused bool `json:"paused"`
			}{Paused: action == "pause"}
			var out any
			if err := ctx.putJSON(cmd.Context(), "projects/"+url.PathEscape(id)+"/work-queue/lanes/"+url.PathEscape(args[0])+"/paused", body, &out); err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), out)
		}})
	}
	cmd.AddCommand(lane)
	return cmd
}

// Keep the full brief so a restriction near the end cannot be lost. The
// ordinary inspection still exposes the complete bounded receipt history.
type queueInspection struct {
	Item     domain.WorkQueueItem      `json:"item"`
	Queue    domain.ProjectWorkQueue   `json:"queue"`
	Requests []domain.CoordinationWork `json:"requests"`
	Workflow string                    `json:"workflow"`
	Lead     *struct {
		ID               string          `json:"id"`
		Activity         sessionActivity `json:"activity"`
		InteractionState string          `json:"interactionState,omitempty"`
		TaskLifecycle    string          `json:"taskLifecycle,omitempty"`
		StatusReadiness  string          `json:"statusReadiness,omitempty"`
		IsTerminated     bool            `json:"isTerminated"`
		PRs              []sessionPRDTO  `json:"prs"`
	} `json:"lead"`
}

func (v queueInspection) summary() map[string]any {
	i := v.Item
	out := map[string]any{
		"id": i.ID, "brief": i.Prompt, "workflow": v.Workflow, "state": i.State, "phase": i.Phase,
		"outcome": i.Outcome, "error": i.Error, "cancelRequested": i.CancelRequested, "lead": v.Lead,
		"queueRunning": v.Queue.Running, "queueError": v.Queue.Error, "autoMerge": i.Settings.AutoMerge, "autoReview": i.Settings.AutoReview,
	}
	corrections := 0
	var latest *domain.CoordinationWork
	for j := range v.Requests {
		w := &v.Requests[j]
		m := w.MessageMetadata
		if m == nil || m.SourceKind != domain.MessageSourceQueue || m.WorkItemID != i.ID || w.TargetSessionID != i.LeadSessionID {
			continue
		}
		supervisorFollowup := m.Intent == domain.MessageIntentWorkflowFollowup && strings.HasPrefix(w.ID, "queue-followup-"+i.ID+"-")
		if supervisorFollowup && w.AcceptedAt != nil {
			corrections++
		}
		// Receipts arrive oldest first. The queue can get a newer reply
		// from the lead without the supervisor sending a follow-up.
		completedRecovery := domain.WorkQueueRecoveryInput(*w) && w.Phase == "finished" && w.Outcome == "completed"
		if w.ID == domain.WorkQueueLeadRequestID(i.ID) || supervisorFollowup || completedRecovery {
			latest = w
		}
	}
	if latest != nil {
		out["latestLeadRequest"] = map[string]any{
			"id": latest.ID, "phase": latest.Phase, "outcome": latest.Outcome,
			"excerpt": domain.BoundCoordinationText(latest.ResultExcerpt, 600),
		}
	}
	out["acceptedFollowupsInView"] = corrections
	return out
}

func (c *commandContext) inspectQueueItem(ctx context.Context, item string, out any) error {
	if callerSession() == "" || item == "" || len(item) > 128 {
		return usageError{fmt.Errorf("a valid itemId and AO_SESSION_ID are required")}
	}
	return c.getJSON(ctx, "work-queue/items/"+url.PathEscape(item)+"/inspect", out)
}

func (c *commandContext) messageQueueItem(ctx context.Context, item, requestID, message, delivery string) (any, error) {
	if callerSession() == "" || item == "" || len(item) > 128 || !domain.ValidCoordinationRequestID(requestID) || strings.TrimSpace(message) == "" || len(message) > 2048 || (delivery != "steer" && delivery != "queue") {
		return nil, usageError{fmt.Errorf("provide itemId, --request-id, --message and --delivery steer or queue in an AO session")}
	}
	body := struct {
		RequestID string `json:"requestId"`
		Message   string `json:"message"`
		Delivery  string `json:"delivery"`
	}{requestID, message, delivery}
	var out any
	err := c.postSetupJSON(ctx, "work-queue/items/"+url.PathEscape(item)+"/message", body, &out)
	return out, err
}

// launchWorkQueueItem keeps all saved-item launches on the same daemon boundary.
// The caller comes from the session environment, never a tool-supplied identity.
func (c *commandContext) launchWorkQueueItem(ctx context.Context, item, attempt string) (any, error) {
	caller := strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
	if caller == "" || attempt == "" || item == "" {
		return nil, usageError{fmt.Errorf("launch requires AO_SESSION_ID, an item ID and its current saved startup attempt")}
	}
	request := struct {
		Attempt         string `json:"attempt"`
		CallerSessionID string `json:"callerSessionId"`
	}{attempt, caller}
	var out any
	err := c.postSetupJSON(ctx, "work-queue/items/"+url.PathEscape(item)+"/launch", request, &out)
	return out, err
}
