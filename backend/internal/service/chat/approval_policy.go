package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

var ErrApprovalChanged = errors.New("conversation or approval choices changed")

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
	if change.ConfigID != "" {
		// A provider setter is immediate. Do not mutate a running agent,
		// or import model/effort defaults from the returned catalog.
		config := c.conv.(ports.ChatConfigOptionController)
		options, err := config.SetConfigOption(ctx, change.ConfigID, ports.ChatConfigOptionValue{Select: change.Value})
		if err != nil {
			return ApprovalPolicy{}, err
		}
		if len(options) == 0 {
			options, err = config.ListConfigOptions(ctx)
			if err != nil {
				return ApprovalPolicy{}, err
			}
		}
		if !slices.ContainsFunc(permissionConfigOptions(rec.Harness, options), func(o ports.ChatConfigOption) bool {
			return o.ID == change.ConfigID && o.Type == ports.ChatConfigOptionSelect && o.Current.Select == change.Value && selectedPermission(o, change.Value) == mode
		}) {
			return ApprovalPolicy{}, ErrApprovalChanged
		}
		if isOpenCodeHarness(rec.Harness) {
			next.OpenCodeMode = change.Value
		}
	}
	next.ApprovalMode = mode
	if err := c.SetSettings(ctx, next); err != nil {
		return ApprovalPolicy{}, err
	}
	return s.approvalPolicy(ctx, c, rec)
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
			view.ProviderBusy = c.busy() || c.State() == ports.ChatControllerBusy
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
