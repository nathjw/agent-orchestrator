package cli

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type sendOptions struct {
	intent          string
	summary         string
	session         string
	message         string
	steer           bool
	progress        bool
	clientMessageID string
	recoverOnly     bool
	notification    notificationOptions
}

// sendAPIRequest mirrors the daemon's SendSessionMessageRequest body for
// POST /api/v1/sessions/{id}/send. The CLI keeps its own copy so it need not
// import httpd.
type sendAPIRequest struct {
	Purpose            domain.MessagePurpose `json:"purpose,omitzero"`
	UserAuthored       bool                  `json:"userAuthored,omitempty"`
	SenderSessionID    string                `json:"senderSessionId,omitempty"`
	Message            string                `json:"message"`
	NotificationPolicy string                `json:"notificationPolicy,omitempty"`
}

// The steering DTOs mirror the daemon conversation API without coupling the
// thin CLI to the HTTP controller package.
type conversationMessageAPIRequest struct {
	Purpose            domain.MessagePurpose `json:"purpose,omitzero"`
	Text               string                `json:"text"`
	ClientMessageID    string                `json:"clientMessageId"`
	SenderSessionID    string                `json:"senderSessionId,omitempty"`
	RecoverOnly        bool                  `json:"recoverOnly,omitempty"`
	NotificationPolicy string                `json:"notificationPolicy,omitempty"`
}

type steerOrSendAPIResponse struct {
	Outcome        string `json:"outcome"`
	TurnID         string `json:"turnId"`
	ProviderTurnID string `json:"providerTurnId"`
	ActivityID     string `json:"activityId"`
	State          string `json:"state"`
	Duplicate      bool   `json:"duplicate"`
}

func newSendCommand(ctx *commandContext) *cobra.Command {
	var opts sendOptions
	cmd := &cobra.Command{
		Use:   "send",
		Short: "Send a message to a running agent session",
		Long: "Send a message to a running agent session.\n\n" +
			"This messages agents, not shell terminals. To type a command into one of\n" +
			"this session's terminal tabs, use `ao pane run <tab> <command>` or\n" +
			"`ao pane send <tab> <text>`; `ao pane` lists the terminal tab keys.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return ctx.sendMessage(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.session, "session", "", "Session id (required)")
	cmd.Flags().StringVar(&opts.message, "message", "", "Message body (required unless --recover-only)")
	cmd.Flags().BoolVar(&opts.steer, "steer", false, "Steer an active Chat turn, or start the next turn when idle")
	cmd.Flags().BoolVar(&opts.progress, "progress", false, "Record progress in the recipient's Chat timeline without waking its model (requires --notify none)")
	cmd.Flags().StringVar(&opts.clientMessageID, "client-message-id", "", "Stable steering delivery handle")
	cmd.Flags().BoolVar(&opts.recoverOnly, "recover-only", false, "Recover a steering result without contacting the provider")
	cmd.Flags().StringVar(&opts.intent, "intent", "", "Declared purpose: request, guidance, decision_request, answer, progress, report, response_result, combined_result, task_start_request, workflow_followup or unknown")
	cmd.Flags().StringVar(&opts.summary, "summary", "", "Optional concise message summary (at most 280 characters)")
	opts.notification.flags(cmd.Flags())
	return cmd
}

func (c *commandContext) sendMessage(ctx context.Context, opts sendOptions) error {
	purpose := domain.MessagePurpose{Intent: domain.MessageIntent(opts.intent), Summary: opts.summary}
	if err := purpose.Validate(); err != nil {
		return usageError{err}
	}
	if opts.progress && opts.intent != "" && opts.intent != "progress" {
		return usageError{errors.New("--progress has intent progress")}
	}
	if err := opts.notification.validate(opts.recoverOnly); err != nil {
		return err
	}
	if opts.progress && (opts.notification.policy != "none" || opts.steer || opts.recoverOnly || opts.clientMessageID != "" || opts.notification.requestID != "") {
		return usageError{errors.New("--progress requires --notify none and cannot be combined with steering, recovery or completion-request flags")}
	}
	if opts.recoverOnly && !opts.steer {
		return usageError{errors.New("usage: --recover-only requires --steer")}
	}
	if strings.TrimSpace(opts.clientMessageID) != "" && !opts.steer {
		return usageError{errors.New("usage: --client-message-id requires --steer")}
	}
	if opts.recoverOnly && strings.TrimSpace(opts.clientMessageID) == "" {
		return usageError{errors.New("usage: --recover-only requires --client-message-id")}
	}
	if !opts.recoverOnly && strings.TrimSpace(opts.message) == "" {
		return usageError{errors.New("usage: --message is required")}
	}
	message := opts.message
	if sender := strings.TrimSpace(os.Getenv("AO_SESSION_ID")); !opts.recoverOnly && sender != "" {
		message = "[from " + sender + "] " + message
	}
	session := strings.TrimSpace(opts.session)
	if session == "" {
		return usageError{errors.New("usage: --session is required")}
	}
	if opts.progress {
		sender := strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
		if sender == "" {
			return usageError{errors.New("--progress requires AO_SESSION_ID to identify its sender")}
		}
		request := struct {
			Summary string `json:"summary,omitempty"`
			ID      string `json:"id"`
			Sender  string `json:"senderSessionId"`
			Target  string `json:"targetSessionId"`
			Message string `json:"message"`
		}{opts.summary, uuid.NewString(), sender, session, opts.message}
		if err := c.postJSON(ctx, "work-progress", request, nil); err != nil {
			return err
		}
		_, err := fmt.Fprintf(c.deps.Out, "Recorded progress for %s without waking its model.\n", session)
		return err
	}

	// PathEscape: session ids are already "-"/digit safe, but may later come
	// from sanitized issue refs; keep the URL well-formed regardless.
	path := "sessions/" + url.PathEscape(session)
	if !opts.recoverOnly && opts.notification.policy == "on-completion" {
		if opts.steer && opts.clientMessageID != "" {
			if opts.notification.requestID != "" && opts.notification.requestID != opts.clientMessageID {
				return usageError{fmt.Errorf("--request-id and --client-message-id must identify the same tracked request")}
			}
			opts.notification.requestID = opts.clientMessageID
			if err := opts.notification.validate(false); err != nil {
				return err
			}
		}
		operation := "send"
		if opts.steer {
			operation = "steer"
		}
		_, err := c.submitWork(ctx, opts.notification, workAPIRequest{Purpose: purpose, Operation: operation, TargetSessionID: session, Message: message})
		return err
	}
	if !opts.steer {
		return c.postJSON(ctx, path+"/send", sendAPIRequest{Purpose: purpose, Message: message, SenderSessionID: strings.TrimSpace(os.Getenv("AO_SESSION_ID")), UserAuthored: strings.TrimSpace(os.Getenv("AO_SESSION_ID")) == "", NotificationPolicy: opts.notification.policy}, nil)
	}
	return c.steerMessage(ctx, path, message, strings.TrimSpace(opts.clientMessageID), opts.recoverOnly, purpose)
}

func (c *commandContext) steerMessage(
	ctx context.Context,
	sessionPath, message, clientMessageID string,
	recoverOnly bool,
	purposes ...domain.MessagePurpose,
) error {
	if clientMessageID == "" {
		clientMessageID = uuid.NewString()
	}
	var purpose domain.MessagePurpose
	if len(purposes) > 0 {
		purpose = purposes[0]
	}
	var result steerOrSendAPIResponse
	err := c.postJSON(ctx, sessionPath+"/conversation/steer-or-send", conversationMessageAPIRequest{Purpose: purpose,
		Text: message, ClientMessageID: clientMessageID, SenderSessionID: strings.TrimSpace(os.Getenv("AO_SESSION_ID")), RecoverOnly: recoverOnly,
		NotificationPolicy: "none",
	}, &result)
	if err != nil {
		var responseErr apiResponseError
		hasResponseErr := errors.As(err, &responseErr)
		if hasResponseErr && responseErr.ErrorBody.Code == "CHAT_STEER_UNCERTAIN" {
			if recoverOnly {
				return fmt.Errorf("%w; delivery handle %s remains unresolved and was not resent", err, clientMessageID)
			}
			return fmt.Errorf(
				"%w; recover this delivery without resending it: ao send --session %s --steer --recover-only --client-message-id %s",
				err, strings.TrimPrefix(sessionPath, "sessions/"), clientMessageID)
		}
		if errors.Is(err, errDaemonUnavailable) || !hasResponseErr || responseErr.StatusCode >= 500 {
			return fmt.Errorf(
				"%w; outcome is unknown for delivery handle %s; retry safely with --client-message-id %s",
				err, clientMessageID, clientMessageID)
		}
		return err
	}

	if result.Outcome == "steered" {
		if recoverOnly {
			_, _ = fmt.Fprintf(c.deps.Out,
				"Recovered steering receipt for turn %s with delivery handle %s; agent action is not confirmed.\n",
				result.ProviderTurnID, clientMessageID)
			return nil
		}
		_, _ = fmt.Fprintf(c.deps.Out,
			"Steering accepted by provider for active turn %s with delivery handle %s; agent action is not confirmed.\n",
			result.ProviderTurnID, clientMessageID)
		return nil
	}
	if result.Duplicate {
		_, _ = fmt.Fprintln(c.deps.Out, "Message was already accepted; delivery state is unchanged.")
		return nil
	}
	_, _ = fmt.Fprintf(c.deps.Out,
		"No active turn to steer. Message accepted as a normal Chat turn in %s state with delivery handle %s; provider delivery is not confirmed.\n",
		result.State, clientMessageID)
	return nil
}
