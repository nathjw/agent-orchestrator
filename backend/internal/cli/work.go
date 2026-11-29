package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type notificationOptions struct{ policy, requestID string }

func (o *notificationOptions) flags(f *pflag.FlagSet) {
	f.StringVar(&o.policy, "notify", "", "Required for agent delegation: on-completion (daemon wakeup when this turn ends) or none")
	f.StringVar(&o.requestID, "request-id", "", "Stable completion request ID; reuse only for an exact retry")
}

func (o *notificationOptions) validate(recoverOnly bool) error {
	if recoverOnly {
		if o.policy == "on-completion" || o.requestID != "" {
			return usageError{fmt.Errorf("inspect tracked completion requests with ao work get REQUEST_ID; --recover-only is for untracked steering receipts")}
		}
		return nil
	}
	if o.policy != "" && o.policy != "none" && o.policy != "on-completion" {
		return usageError{fmt.Errorf("--notify must be on-completion or none")}
	}
	if o.policy == "" && strings.TrimSpace(os.Getenv("AO_SESSION_ID")) != "" {
		return usageError{fmt.Errorf("choose --notify on-completion or --notify none explicitly; completion means the requested prompt/turn ended")}
	}
	if o.policy == "on-completion" && strings.TrimSpace(os.Getenv("AO_SESSION_ID")) == "" {
		return usageError{fmt.Errorf("--notify on-completion requires AO_SESSION_ID to identify the caller")}
	}
	if o.requestID != "" && (o.policy != "on-completion" || !domain.ValidCoordinationRequestID(o.requestID)) {
		return usageError{fmt.Errorf("--request-id requires --notify on-completion and 1–96 letters, digits, hyphens or underscores")}
	}
	return nil
}

// The CLI mirrors this wire contract without depending on daemon controllers.
type workAPIRequest struct {
	Purpose            domain.MessagePurpose `json:"purpose,omitzero"`
	RequestID          string                `json:"requestId"`
	CallerSessionID    string                `json:"callerSessionId"`
	NotificationPolicy string                `json:"notificationPolicy"`
	Operation          string                `json:"operation"`
	TargetSessionID    string                `json:"targetSessionId,omitempty"`
	Message            string                `json:"message,omitempty"`
	Spawn              json.RawMessage       `json:"spawn,omitempty"`
}

type workAPIRecord struct {
	ID              string `json:"id"`
	TargetSessionID string `json:"targetSessionId"`
	Phase           string `json:"phase"`
	Outcome         string `json:"outcome"`
	ErrorMessage    string `json:"errorMessage"`
}

type workAPIResponse struct {
	Request workAPIRecord `json:"request"`
}

func (c *commandContext) submitWork(ctx context.Context, o notificationOptions, request workAPIRequest) (workAPIRecord, error) {
	if o.requestID == "" {
		o.requestID = uuid.NewString()
	}
	request.RequestID = o.requestID
	request.CallerSessionID = strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
	request.NotificationPolicy = "on-completion"
	if _, err := fmt.Fprintf(c.deps.Out, "Work request %s; inspect with: ao work get %s\n", o.requestID, o.requestID); err != nil {
		return workAPIRecord{}, err
	}
	var response workAPIResponse
	if err := c.postSetupJSON(ctx, "work-requests", request, &response); err != nil {
		return response.Request, fmt.Errorf("%w; inspect request %s before retrying; reuse --request-id %s for an exact retry", err, o.requestID, o.requestID)
	}
	if response.Request.Outcome != "" && response.Request.Outcome != "completed" {
		return response.Request, fmt.Errorf("work request %s %s: %s", o.requestID, response.Request.Outcome, response.Request.ErrorMessage)
	}
	return response.Request, nil
}

func (c *commandContext) spawnWithNotification(ctx context.Context, o notificationOptions, request any) (spawnResult, error) {
	encoded, err := json.Marshal(request)
	if err != nil {
		return spawnResult{}, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		return spawnResult{}, err
	}
	// These are daemon-owned for tracked work. Keep all other fields so unknown
	// future choices fail explicitly instead of silently losing launch settings.
	delete(fields, "parentSessionId")
	delete(fields, "async")
	delete(fields, "notificationPolicy")
	encoded, err = json.Marshal(fields)
	if err != nil {
		return spawnResult{}, err
	}
	work, err := c.submitWork(ctx, o, workAPIRequest{Operation: "spawn", Spawn: encoded})
	if err != nil {
		return spawnResult{}, err
	}
	// This bounded wait establishes the child address, never waits for its turn.
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	for work.TargetSessionID == "" && work.Phase != "finished" {
		select {
		case <-ctx.Done():
			return spawnResult{}, ctx.Err()
		case <-deadline.C:
			return spawnResult{}, fmt.Errorf("request %s is accepted; child is not yet addressable; inspect with ao work get %s", work.ID, work.ID)
		case <-time.After(250 * time.Millisecond):
		}
		var response workAPIResponse
		if err := c.getJSON(ctx, "work-requests/"+url.PathEscape(work.ID), &response); err != nil {
			return spawnResult{}, err
		}
		work = response.Request
	}
	if work.TargetSessionID == "" {
		return spawnResult{}, fmt.Errorf("request %s %s: %s", work.ID, work.Outcome, work.ErrorMessage)
	}
	var result spawnResult
	if err := c.getJSON(ctx, "sessions/"+url.PathEscape(work.TargetSessionID), &result); err != nil {
		return spawnResult{}, err
	}
	return result, nil
}

func newWorkCommand(ctx *commandContext) *cobra.Command {
	cmd := &cobra.Command{Use: "work", Short: "Inspect durable delegated-turn outcomes and completion wakeups"}
	cmd.PersistentFlags().Bool("json", false, "Output JSON (already the default)")
	cmd.AddCommand(newWorkJoinCommand(ctx), newWorkPauseCommand(ctx))
	cmd.AddCommand(&cobra.Command{Use: "get <request-id>", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		var response json.RawMessage
		if err := ctx.getJSON(cmd.Context(), "work-requests/"+url.PathEscape(args[0]), &response); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), response)
	}})
	cmd.AddCommand(&cobra.Command{Use: "result <request-id>", Short: "Read the exact final response and registered artifacts without waking an agent", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		var response json.RawMessage
		if err := ctx.getJSON(cmd.Context(), "work-requests/"+url.PathEscape(args[0])+"/result", &response); err != nil {
			return err
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), response)
		}
		var result struct {
			Text      string `json:"text"`
			Truncated bool   `json:"truncated"`
			Request   struct {
				Artifacts []struct {
					Path string `json:"path"`
					Href string `json:"href"`
				} `json:"artifacts"`
			} `json:"request"`
		}
		if err := json.Unmarshal(response, &result); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), result.Text); err != nil {
			return err
		}
		for _, artifact := range result.Request.Artifacts {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Artifact: %s (%s)\n", artifact.Path, artifact.Href); err != nil {
				return err
			}
		}
		if result.Truncated {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "[Response truncated; read registered artifacts for the full deliverable.]")
			return err
		}
		return nil
	}})
	var caller string
	list := &cobra.Command{Use: "list", Args: noArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if caller == "" {
			caller = strings.TrimSpace(os.Getenv("AO_SESSION_ID"))
		}
		if caller == "" {
			return usageError{fmt.Errorf("--caller or AO_SESSION_ID is required")}
		}
		var response json.RawMessage
		if err := ctx.getJSON(cmd.Context(), "work-requests?callerSessionId="+url.QueryEscape(caller), &response); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), response)
	}}
	list.Flags().StringVar(&caller, "caller", "", "Caller session (default AO_SESSION_ID)")
	cmd.AddCommand(list)
	return cmd
}
