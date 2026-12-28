package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

var ErrApprovalChanged = errors.New("conversation or approval choices changed")

var ErrApprovalUnconfirmed = errors.New("provider permissions could not be restored; confirm the permission mode in Desktop before sending")

type ApprovalChange struct {
	Revision, ConfigID, Value string
}

// ApprovalPolicy binds the effective selection to the exact controller and
// model. Options contains at most one provider selector, with execution
// choices removed. An empty selector list uses native turn settings.
type ApprovalPolicy struct {
	ConversationID, ActiveBranchID, Revision string
	Harness                                  domain.AgentHarness
	Settings                                 domain.ConversationSettings
	Mode                                     domain.PermissionMode
	Modes                                    []domain.PermissionMode
	Options                                  []ports.ChatConfigOption
	Model                                    string
	Unavailable                              []domain.PermissionMode
	ProviderBusy                             bool
}

func (s *Service) ApprovalPolicy(ctx context.Context, id domain.SessionID, change *ApprovalChange) (ApprovalPolicy, error) {
	c, rec, release, err := s.readingController(ctx, id)
	if err != nil {
		return ApprovalPolicy{}, err
	}
	defer release()
	if c.reviewID != "" || rec.TaskType == domain.TaskPRReview {
		return ApprovalPolicy{}, ErrReviewerPermissionsFixed
	}
	if change != nil {
		c.sendMu.Lock()
		defer c.sendMu.Unlock()
	}
	c.configMu.Lock()
	defer c.configMu.Unlock()
	view, err := s.approvalPolicy(ctx, c, rec)
	if err != nil || change == nil {
		return view, err
	}
	if change.Revision != view.Revision || view.ProviderBusy || !slices.Contains(view.Modes, view.Mode) {
		return ApprovalPolicy{}, ErrApprovalChanged
	}
	if err := s.checkSettingsOwner(ctx, c, rec); err != nil {
		return ApprovalPolicy{}, err
	}
	next := view.Settings
	mode := domain.PermissionMode(change.Value)
	if len(view.Options) != 0 {
		option := view.Options[0]
		if change.ConfigID != option.ID {
			return ApprovalPolicy{}, ports.ErrChatConfigOptionInvalid
		}
		mode = selectedPermission(option, change.Value)
	} else if change.ConfigID != "" {
		return ApprovalPolicy{}, ports.ErrChatConfigOptionInvalid
	}
	if !slices.Contains(view.Modes, mode) || mode == view.Mode {
		return ApprovalPolicy{}, ports.ErrChatConfigOptionInvalid
	}
	next.ApprovalMode = mode
	if change.ConfigID != "" {
		// A provider setter is immediate. Do not mutate a running agent,
		// or import model/effort defaults from the returned catalog.
		option := view.Options[0]
		config := c.conv.(ports.ChatConfigOptionController)
		err := setProviderPermission(ctx, config, rec.Harness, change.Value, mode)
		if err == nil {
			if isOpenCodeHarness(rec.Harness) {
				next.OpenCodeMode = change.Value
			}
			err = c.SetSettings(ctx, next)
		}
		if err != nil {
			// Even a cancelled setter can have reached the agent. Retain both
			// locks until the prior selection is verified or dispatch is fenced.
			restore, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if restoreErr := setProviderPermission(restore, config, rec.Harness, option.Current.Select, view.Mode); restoreErr != nil {
				c.approvalBlocked = true
				return ApprovalPolicy{}, errors.Join(ErrApprovalUnconfirmed, err, restoreErr)
			}
			return ApprovalPolicy{}, err
		}
	} else if err := c.SetSettings(ctx, next); err != nil {
		return ApprovalPolicy{}, err
	}
	return s.approvalPolicy(ctx, c, rec)
}

func setProviderPermission(ctx context.Context, config ports.ChatConfigOptionController, harness domain.AgentHarness, value string, mode domain.PermissionMode) error {
	options, err := config.SetConfigOption(ctx, "mode", ports.ChatConfigOptionValue{Select: value})
	if err != nil {
		return err
	}
	if len(options) == 0 {
		options, err = config.ListConfigOptions(ctx)
		if err != nil {
			return err
		}
	}
	if !permissionConfirmed(permissionConfigOptions(harness, options), value, mode) {
		return ErrApprovalChanged
	}
	return nil
}

func permissionConfirmed(options []ports.ChatConfigOption, value string, mode domain.PermissionMode) bool {
	return mode != "" && slices.ContainsFunc(options, func(o ports.ChatConfigOption) bool {
		return o.ID == "mode" && o.Type == ports.ChatConfigOptionSelect && o.Category != "model" && o.Current.Select == value && selectedPermission(o, value) == mode
	})
}

// A surviving provider may have accepted a mode change just before the
// daemon lost its connection. Claude skips session/set_mode for Default, so
// a stale grant would otherwise survive the very next dispatch.
func (c *Controller) reconnectedApprovalUnconfirmed(ctx context.Context) bool {
	if c.harness != domain.HarnessClaudeCode || ports.NormalizePermissionMode(c.settings.ApprovalMode) != domain.PermissionModeDefault ||
		!c.Capabilities()[ports.ChatCapabilityConfigOptions] {
		return false
	}
	config, ok := c.conv.(ports.ChatConfigOptionController)
	if !ok {
		return true
	}
	options, err := config.ListConfigOptions(ctx)
	if err != nil {
		return true
	}
	for _, o := range permissionConfigOptions(c.harness, options) {
		if o.ID == "mode" && o.Type == ports.ChatConfigOptionSelect && o.Category != "model" {
			mode := selectedPermission(o, o.Current.Select)
			return mode != "" && mode != domain.PermissionModeDefault
		}
	}
	return false
}

func selectedPermission(option ports.ChatConfigOption, value string) domain.PermissionMode {
	for _, choice := range option.Choices {
		if choice.Value == value {
			return choice.PermissionMode
		}
	}
	return ""
}

func (s *Service) approvalPolicy(ctx context.Context, c *Controller, rec domain.SessionRecord) (ApprovalPolicy, error) {
	c.mu.Lock()
	account := c.accountRevision
	c.mu.Unlock()
	settings := c.Settings()
	view := ApprovalPolicy{ConversationID: c.ConversationID(), ActiveBranchID: c.conversation.ActiveBranchID,
		Harness: rec.Harness, Settings: settings, Model: settings.Model, Mode: settings.ApprovalMode}
	driver, err := s.drivers.Driver(rec.Harness)
	if err != nil {
		return ApprovalPolicy{}, err
	}
	caps := c.Capabilities()
	for _, mode := range ports.PermissionModesStrictestFirst {
		if chatAdmissionError(driver, rec.Harness, caps, mode) == nil {
			view.Modes = append(view.Modes, mode)
		}
	}
	var providerModel string
	// Codex's only option is Daybreak. Its readiness cannot gate approvals.
	if caps[ports.ChatCapabilityConfigOptions] && rec.Harness != domain.HarnessCodex {
		config, ok := c.conv.(ports.ChatConfigOptionController)
		if !ok {
			return ApprovalPolicy{}, ErrConfigOptionsUnsupported
		}
		options, err := config.ListConfigOptions(ctx)
		if err != nil {
			return ApprovalPolicy{}, err
		}
		for _, o := range permissionConfigOptions(rec.Harness, options) {
			if o.ID == "model" {
				providerModel = o.Current.Select
				if view.Model == "" {
					view.Model = providerModel
				}
			}
			if o.ID != "mode" || o.Type != ports.ChatConfigOptionSelect || o.Category == "model" {
				continue
			}
			if len(view.Options) != 0 || len(o.Choices) == 0 {
				return ApprovalPolicy{}, ErrApprovalChanged
			}
			if !slices.ContainsFunc(o.Choices, func(choice ports.ChatConfigOptionChoice) bool {
				return choice.PermissionMode != ""
			}) {
				continue // Execution modes alone do not own the policy.
			}
			o.Choices = slices.DeleteFunc(o.Choices, func(choice ports.ChatConfigOptionChoice) bool {
				return !slices.Contains(view.Modes, choice.PermissionMode)
			})
			if len(o.Choices) == 0 {
				// The provider owns the choice, but this controller cannot
				// honour any option. Never fall back to a native grant.
				view.Modes = nil
				view.Mode = ""
				break
			}
			view.Options = append(view.Options, o)
			view.Mode = selectedPermission(o, o.Current.Select)
			view.Modes = nil
			for _, choice := range o.Choices {
				view.Modes = append(view.Modes, choice.PermissionMode)
			}
			// Claude rebuilds its modes on model changes and clamps Auto
			// to Default when the model stops offering Auto.
			if rec.Harness == domain.HarnessClaudeCode && !slices.Contains(view.Modes, domain.PermissionModeAuto) &&
				settings.ApprovalMode == domain.PermissionModeAuto && view.Mode == domain.PermissionModeDefault {
				view.Unavailable = []domain.PermissionMode{domain.PermissionModeAuto}
			} else if settings.ApprovalMode != "" && settings.ApprovalMode != view.Mode {
				// A provider may have accepted a setter whose acknowledgement
				// or durable write failed. Do not promise it for dispatch.
				view.Mode = ""
			}
		}
	}
	// ACP reattaches with the saved policy before replaying outstanding
	// requests. A busy change would also change how the old turn is answered.
	if rec.Harness != domain.HarnessCodex {
		view.ProviderBusy = c.busy() || c.State() == ports.ChatControllerBusy
	}
	// Claude's native Default omits session/set_mode. It cannot undo a
	// previously selected mode without a confirmed provider selector.
	if rec.Harness == domain.HarnessClaudeCode && len(view.Options) == 0 && view.Mode != domain.PermissionModeDefault {
		view.Modes = slices.DeleteFunc(view.Modes, func(m domain.PermissionMode) bool { return m == domain.PermissionModeDefault })
	}
	if c.approvalBlocked {
		view.Mode = ""
	}
	if !c.settingsReady(rec, account) {
		return ApprovalPolicy{}, ErrNoController
	}
	raw, err := json.Marshal([]any{rec.ID, rec.CreatedAt, rec.ProjectID, rec.TaskParentID, rec.TaskType, c.Generation(), account, providerModel, caps[ports.ChatCapabilityConfigOptions], view})
	if err != nil {
		return ApprovalPolicy{}, err
	}
	view.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
	return view, nil
}
