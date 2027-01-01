package codexappserver

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/codexappserver/codexproto"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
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
	if err := c.checkLogin(ctx, cfg.ExpectedCheckpointLogin); err != nil {
		return err
	}
	var source codexproto.ThreadReadResponse
	if src := cfg.Source; src != nil {
		if method != "thread/fork" || src.ProviderConversationID != params["threadId"] || src.Identity != c.checkpointLogin || src.Model == "" {
			return domain.ErrCheckpointMissing
		}
		if err := c.conn.request(ctx, "thread/read", map[string]any{"threadId": src.ProviderConversationID, "includeTurns": true}, &source); err != nil {
			return err
		}
		anchor, _ := params["lastTurnId"].(string)
		if err := verifyHistory(source.Thread, *src, anchor); err != nil {
			return err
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

// A faithful fork of an incomplete source is still incomplete. Check the
// entire sequence against AO's committed receipts before making any copy.
func checkpointExchange(previous, threadID string, turn codexproto.Turn) (string, error) {
	// A manual compact is its own turn. Only a marker whose exact
	// position and native ID are committed in the digest can be inherited.
	if previous != "" && len(turn.Items) == 1 && turn.Items[0].Type == codexproto.ThreadItemTypeContextCompaction {
		return domain.ExtendCheckpointCompaction(previous, turn.ID), nil
	}
	var prompt, answer, final string
	phased := false
	citations := newCitationFormatter()
	for _, item := range turn.Items {
		citations.observeItem(threadID, turn.ID, item)
		switch item.Type {
		case codexproto.ThreadItemTypeContextCompaction:
			return "", ports.ErrChatHistoryUnavailable
		case itemUserMessage:
			// Scheduled opening turns have one text input and no attachments.
			var inputs []codexproto.UserInput
			if prompt != "" || json.Unmarshal(item.Content, &inputs) != nil || len(inputs) != 1 || inputs[0].Type != codexproto.UserInputTypeText {
				return "", domain.ErrCheckpointMissing
			}
			prompt = deref(inputs[0].Text)
			if prompt == "" {
				return "", domain.ErrCheckpointMissing
			}
		case itemAgentMessage:
			if prompt == "" {
				return "", domain.ErrCheckpointMissing
			}
			text := deref(item.Text)
			if item.Phase != nil && *item.Phase != "" {
				phased = true
			}
			if strings.TrimSpace(text) == "" {
				continue
			}
			answer = text
			if item.Phase != nil && *item.Phase == "final_answer" {
				final = text
			}
		}
	}
	if phased {
		answer = final
	}
	if answer == "" {
		return "", domain.ErrCheckpointMissing
	}
	answer = citations.markdown(answer, threadID, turn.ID)
	return domain.ExtendCheckpointHistory(previous, prompt, domain.CheckpointDigest(answer)), nil
}

func (c *conversation) checkLogin(ctx context.Context, expected string) error {
	var login codexproto.GetAccountResponse
	if err := c.conn.request(ctx, "account/read", map[string]bool{"refreshToken": false}, &login); err != nil {
		return err
	}
	if login.Account == nil || login.Account.Type != codexproto.AccountTypeChatgpt || strings.TrimSpace(deref(login.Account.Email)) == "" {
		return errors.New("conversation continuation requires a verifiable signed-in Codex login")
	}
	fingerprint := domain.CheckpointLoginFingerprint(*login.Account.Email)
	if expected != "" && fingerprint != expected {
		return ports.ErrAgentAccountSignedOut
	}
	if c.checkpointLogin == "" {
		c.checkpointLogin = fingerprint
	}
	return nil
}

func verifyHistory(t codexproto.Thread, src domain.ConversationSource, anchor string) error {
	if t.ID != src.ProviderConversationID || t.Ephemeral || len(t.Status.ActiveFlags) > 0 ||
		(t.Status.Type != "notLoaded" && t.Status.Type != "idle") ||
		len(t.Turns) == 0 || len(t.Turns) != src.TurnCount || t.Turns[len(t.Turns)-1].ID != anchor {
		return ports.ErrChatHistoryUnsettled
	}
	var history string
	for _, turn := range t.Turns {
		if turn.ItemsView != nil && *turn.ItemsView != codexproto.TurnItemsViewFull || turn.Status != "completed" || turn.Error != nil || turn.ID == "" || len(turn.Items) == 0 {
			return ports.ErrChatHistoryUnsettled
		}
		next, err := checkpointExchange(history, t.ID, turn)
		if err != nil {
			return err
		}
		history = next
	}
	if history != src.HistoryDigest {
		return domain.ErrCheckpointMissing
	}
	return nil
}

// RecoverCompaction attaches only to the original app-server. Do not resume
// the thread or recreate the controller (which could restore an interaction).
func (d *Driver) RecoverCompaction(ctx context.Context, id domain.SessionID, dataDir, workspace string, src domain.ConversationSource) (string, error) {
	if !d.persistent {
		return "", ports.ErrChatHostNotRunning
	}
	proc, err := d.connectProcess(ctx, persistenthost.Config{
		SessionID: string(id), DataDir: dataDir, Workdir: workspace, ReconnectOnly: true,
	})
	if err != nil {
		return "", err
	}
	return d.compactionProbe(proc).recoverCompaction(ctx, src)
}

func (d *Driver) compactionProbe(proc *process) *conversation {
	// A probe never parks or restores provider requests for human approval.
	c := &conversation{proc: proc}
	c.conn = newConnAt(proc.stdin, proc.stdout, d.log, func(context.Context, serverRequest) (any, error) {
		return nil, errors.New("checkpoint recovery does not accept provider requests")
	}, proc.nextRequestID, true)
	return c
}

func (c *conversation) recoverCompaction(ctx context.Context, src domain.ConversationSource) (id string, err error) {
	// Drain from handshake through EOF. The host replays before answering
	// requests. A reply can beat the notification relay even so.
	drained := make(chan error, 1)
	go func() {
		var invalid error
		for n := range c.conn.notifs() {
			if persistenthost.CodexInteractionForThread(n.Method, n.Params, src.ProviderConversationID) {
				invalid = domain.ErrCheckpointMissing
			}
			if n.Method != codexproto.MethodModelRerouted {
				continue
			}
			var p codexproto.ModelReroutedNotification
			if json.Unmarshal(n.Params, &p) != nil || (p.ThreadID == "" || p.ThreadID == src.ProviderConversationID) && p.ToModel != src.Model {
				invalid = domain.ErrCheckpointRerouted
			}
		}
		drained <- invalid
	}()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer func() {
		stop()
		_ = c.Close()
		if invalid := <-drained; invalid != nil {
			id, err = "", invalid
		}
	}()
	if !c.proc.reconnected {
		return "", ports.ErrChatRecoveryInconclusive
	}
	if d := c.proc.threadDefaults; d != nil && d.ThreadID == src.ProviderConversationID {
		if d.InteractionRequested {
			return "", domain.ErrCheckpointMissing
		}
		if d.Rerouted {
			return "", domain.ErrCheckpointRerouted
		}
	}
	fresh, err := initializeIfNeeded(ctx, c.conn)
	if err != nil {
		return "", err
	}
	if fresh {
		return "", ports.ErrChatRecoveryInconclusive
	}
	return c.VerifyCompaction(ctx, src)
}

// VerifyCompaction reads the exact history that the next fork would inherit.
func (c *conversation) VerifyCompaction(ctx context.Context, src domain.ConversationSource) (string, error) {
	if err := c.checkLogin(ctx, src.Identity); err != nil {
		return "", err
	}
	var response codexproto.ThreadReadResponse
	if err := c.conn.request(ctx, "thread/read", map[string]any{"threadId": src.ProviderConversationID, "includeTurns": true}, &response); err != nil {
		return "", err
	}
	thread := response.Thread
	if len(thread.Status.ActiveFlags) > 0 {
		return "", domain.ErrCheckpointMissing
	}
	if src.TurnCount < 1 || len(thread.Turns) != src.TurnCount+1 {
		return "", ports.ErrChatHistoryUnsettled
	}
	last := thread.Turns[src.TurnCount]
	if last.ID == "" || last.ID == domain.CodexNativeTurnID(src.ProviderTurnID) || thread.Turns[src.TurnCount-1].ID != domain.CodexNativeTurnID(src.ProviderTurnID) {
		return "", domain.ErrCheckpointMissing
	}
	src.HistoryDigest = domain.ExtendCheckpointCompaction(src.HistoryDigest, last.ID)
	src.TurnCount++
	if err := verifyHistory(thread, src, last.ID); err != nil {
		return "", err
	}
	return last.ID, nil
}
