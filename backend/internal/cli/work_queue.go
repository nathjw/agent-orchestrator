package cli

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

func newWorkQueueCommand(ctx *commandContext) *cobra.Command {
	cmd := &cobra.Command{Use: "work-queue", Short: "Inspect project work queues or launch a daemon-saved assignment", Long: "The daemon schedules lanes and supplies exact launch commands to the project orchestrator. Never poll a queue, rewrite a saved brief or manually spawn a replacement lead."}
	var project string
	cmd.PersistentFlags().StringVar(&project, "project", "", "Project ID (default AO_PROJECT_ID)")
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
		caller := strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
		if caller == "" || attempt == "" {
			return usageError{fmt.Errorf("launch requires AO_SESSION_ID and the exact --attempt from the daemon startup message")}
		}
		request := struct {
			Attempt         string `json:"attempt"`
			CallerSessionID string `json:"callerSessionId"`
		}{attempt, caller}
		var out any
		if err := ctx.postSetupJSON(cmd.Context(), "work-queue/items/"+url.PathEscape(args[0])+"/launch", request, &out); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), out)
	}}
	launch.Flags().StringVar(&attempt, "attempt", "", "Exact saved startup attempt supplied by the daemon")
	cmd.AddCommand(launch)
	return cmd
}
