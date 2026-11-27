package cli

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func newWorkPauseCommand(c *commandContext) *cobra.Command {
	root := &cobra.Command{Use: "pause", Short: "Request, acknowledge and release a cooperative Chat checkpoint"}
	var target, checkpoint, reason, id string
	request := &cobra.Command{Use: "request", Args: noArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		caller := strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
		if caller == "" || target == "" || strings.TrimSpace(checkpoint) == "" || strings.TrimSpace(reason) == "" || len(checkpoint) > 1024 || len(reason) > 1024 {
			return usageError{fmt.Errorf("AO_SESSION_ID, --session, --checkpoint and --reason are required (checkpoint and reason at most 1024 bytes)")}
		}
		if id == "" {
			id = uuid.NewString()
		}
		if !domain.ValidCoordinationRequestID(id) {
			return usageError{fmt.Errorf("--request-id must contain 1–96 letters, digits, hyphens or underscores")}
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Pause %s; inspect with: ao work pause get %s\n", id, id); err != nil {
			return err
		}
		var response json.RawMessage
		if err := c.postJSON(cmd.Context(), "work-pauses", struct {
			ID         string `json:"id"`
			Caller     string `json:"callerSessionId"`
			Target     string `json:"targetSessionId"`
			Checkpoint string `json:"checkpoint"`
			Reason     string `json:"reason"`
		}{id, caller, target, checkpoint, reason}, &response); err != nil {
			return fmt.Errorf("%w; inspect pause %s before retrying the same --request-id", err, id)
		}
		return writeJSON(cmd.OutOrStdout(), response)
	}}
	request.Flags().StringVar(&target, "session", "", "Lead to pause")
	request.Flags().StringVar(&checkpoint, "checkpoint", "", "Exact point at which the lead should yield")
	request.Flags().StringVar(&reason, "reason", "", "Why the lead must wait")
	request.Flags().StringVar(&id, "request-id", "", "Stable pause ID for exact retries")
	root.AddCommand(request)
	root.AddCommand(&cobra.Command{Use: "get <pause-id>", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		var response json.RawMessage
		if err := c.getJSON(cmd.Context(), "work-pauses/"+url.PathEscape(args[0]), &response); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), response)
	}})
	for _, action := range []string{"ack", "resume", "cancel"} {
		var message string
		command := &cobra.Command{Use: action + " <pause-id>", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			caller := strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
			if caller == "" || !domain.ValidCoordinationRequestID(args[0]) || len(message) > 4096 {
				return usageError{fmt.Errorf("AO_SESSION_ID and a safe pause ID are required; resume message at most 4096 bytes")}
			}
			var response json.RawMessage
			if err := c.postJSON(cmd.Context(), "work-pauses/"+url.PathEscape(args[0])+"/"+action, struct {
				Caller  string `json:"callerSessionId"`
				Message string `json:"message,omitempty"`
			}{caller, message}, &response); err != nil {
				return err
			}
			if err := writeJSON(cmd.OutOrStdout(), response); err != nil {
				return err
			}
			if action == "ack" {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "Checkpoint acknowledged. End this turn now; wait for the correlated resume. No report or acknowledgement message is needed.")
				return err
			}
			return nil
		}}
		if action == "resume" {
			command.Flags().StringVar(&message, "message", "", "Instructions for continuing this checkpoint")
		}
		root.AddCommand(command)
	}
	return root
}
