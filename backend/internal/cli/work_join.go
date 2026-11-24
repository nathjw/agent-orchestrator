package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func newWorkJoinCommand(ctx *commandContext) *cobra.Command {
	var requests []string
	var message, reportTo string
	var notification notificationOptions
	cmd := &cobra.Command{Use: "join", Short: "Wait for selected children, run one lead synthesis, and deliver its final result automatically", Args: noArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := notification.validate(false); err != nil {
			return err
		}
		lead := strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
		if lead == "" || notification.policy != "on-completion" || len(requests) == 0 || len(requests) > 16 || strings.TrimSpace(message) == "" {
			return usageError{fmt.Errorf("join requires AO_SESSION_ID, 1–16 --request IDs, --message and --notify on-completion")}
		}
		for _, id := range requests {
			if !domain.ValidCoordinationRequestID(id) {
				return usageError{fmt.Errorf("invalid child request ID %q", id)}
			}
		}
		if notification.requestID == "" {
			notification.requestID = uuid.NewString()
		}
		request := struct {
			ID       string   `json:"requestId"`
			Lead     string   `json:"leadSessionId"`
			ReportTo string   `json:"reportTo,omitempty"`
			Requests []string `json:"requests"`
			Message  string   `json:"message"`
			Policy   string   `json:"notificationPolicy"`
		}{notification.requestID, lead, reportTo, requests, message, notification.policy}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Join request %s; inspect with: ao work get %s\n", notification.requestID, notification.requestID); err != nil {
			return err
		}
		var response workAPIResponse
		if err := ctx.postJSON(cmd.Context(), "work-joins", request, &response); err != nil {
			return fmt.Errorf("%w; inspect join %s before retrying; reuse --request-id %s for an exact retry", err, notification.requestID, notification.requestID)
		}
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "Registered. Launch the declared child requests with those exact IDs, then end your turn. The daemon schedules one synthesis and returns its final result automatically; do not poll or send completion pings.")
		return err
	}}
	cmd.Flags().StringArrayVar(&requests, "request", nil, "Child work request ID (repeat; may be declared before launching the child)")
	cmd.Flags().StringVar(&message, "message", "", "Instructions for the lead's final synthesis")
	cmd.Flags().StringVar(&reportTo, "report-to", "", "Final result recipient (default: this lead's tracked original caller)")
	notification.flags(cmd.Flags())
	return cmd
}
