package codexappserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/codexappserver/codexproto"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type checkpointOpenResponse struct {
	Thread struct {
		ID         string                  `json:"id"`
		ForkedFrom string                  `json:"forkedFromId"`
		Turns      json.RawMessage         `json:"turns"`
		Status     codexproto.ThreadStatus `json:"status"`
		Ephemeral  bool                    `json:"ephemeral"`
	} `json:"thread"`
	ModelProvider   string                   `json:"modelProvider"`
	Model           string                   `json:"model"`
	ReasoningEffort string                   `json:"reasoningEffort"`
	Cwd             string                   `json:"cwd"`
	ApprovalPolicy  json.RawMessage          `json:"approvalPolicy"`
	Reviewer        string                   `json:"approvalsReviewer"`
	Sandbox         codexproto.SandboxPolicy `json:"sandbox"`
}

func (c *conversation) CheckpointIdentity() (string, string) { return c.checkpointLogin, c.threadModel }

// Validate in the account-bound destination host. Never send source handles
// to a different login, even when the same AO home was signed in again.
func (c *conversation) openThread(ctx context.Context, method string, params map[string]any, cfg ports.ChatStartConfig, out *checkpointOpenResponse) error {
	if !cfg.VerifyCheckpoint {
		return c.conn.request(ctx, method, params, out)
	}
	if !ports.UnattendedPermission(domain.HarnessCodex, cfg.Permissions) || !cfg.CheckLaunchApproval || cfg.ReadOnly || cfg.Ephemeral {
		return ports.ErrChatPermissionModeUnsupported
	}
	var login codexproto.GetAccountResponse
	if err := c.conn.request(ctx, "account/read", map[string]bool{"refreshToken": false}, &login); err != nil {
		return err
	}
	if login.Account == nil || login.Account.Type != codexproto.AccountTypeChatgpt || strings.TrimSpace(deref(login.Account.Email)) == "" {
		return errors.New("conversation continuation requires a verifiable signed-in Codex login")
	}
	c.checkpointLogin = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(*login.Account.Email)))))
	var source codexproto.ThreadReadResponse
	if src := cfg.Source; src != nil {
		if method != "thread/fork" || src.ProviderConversationID != params["threadId"] || src.Identity != c.checkpointLogin || src.Model == "" {
			return domain.ErrCheckpointMissing
		}
		if err := c.conn.request(ctx, "thread/read", map[string]any{"threadId": src.ProviderConversationID, "includeTurns": true}, &source); err != nil {
			return err
		}
		t := source.Thread
		if t.ID != src.ProviderConversationID || t.Ephemeral || len(t.Status.ActiveFlags) > 0 ||
			(t.Status.Type != "notLoaded" && t.Status.Type != "idle") ||
			len(t.Turns) == 0 || len(t.Turns) != src.TurnCount || t.Turns[len(t.Turns)-1].ID != params["lastTurnId"] {
			return ports.ErrChatHistoryUnsettled
		}
		for _, turn := range t.Turns {
			if turn.ItemsView != nil && *turn.ItemsView != codexproto.TurnItemsViewFull || turn.Status != "completed" || turn.ID == "" || len(turn.Items) == 0 {
				return ports.ErrChatHistoryUnsettled
			}
			for _, item := range turn.Items {
				if item.Type == codexproto.ThreadItemTypeContextCompaction {
					return ports.ErrChatHistoryUnavailable
				}
			}
		}
	} else if method != "thread/start" {
		return domain.ErrCheckpointMissing
	}
	if err := c.conn.request(ctx, method, params, out); err != nil {
		return err
	}
	if string(out.ApprovalPolicy) != `"never"` || out.Reviewer != "user" || out.Sandbox.Type != "dangerFullAccess" {
		return ports.ErrChatPermissionModeUnsupported
	}
	if filepath.Clean(out.Cwd) != filepath.Clean(cfg.WorkspacePath) || out.Thread.Ephemeral || out.Thread.Status.Type != "idle" || len(out.Thread.Status.ActiveFlags) > 0 ||
		out.ModelProvider != "openai" || out.Model == "" || cfg.Model != "" && out.Model != cfg.Model {
		return domain.ErrCheckpointMissing
	}
	if cfg.Source == nil {
		if out.Thread.ForkedFrom != "" || len(out.Thread.Turns) > 0 && string(out.Thread.Turns) != "[]" {
			return domain.ErrCheckpointMissing
		}
	} else {
		src := cfg.Source
		var turns []codexproto.Turn
		if out.Thread.ForkedFrom != src.ProviderConversationID || out.Model != src.Model || json.Unmarshal(out.Thread.Turns, &turns) != nil || !reflect.DeepEqual(turns, source.Thread.Turns) {
			return domain.ErrCheckpointMissing
		}
	}
	return nil
}
