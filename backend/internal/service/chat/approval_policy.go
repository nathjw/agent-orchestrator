package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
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
	ConfirmationRequired                     bool
	Project                                  *domain.ProjectPermissions
}

func (s *Service) ApprovalPolicy(ctx context.Context, id domain.SessionID, change *ApprovalChange) (ApprovalPolicy, error) {
	return s.withApprovalPolicy(ctx, id, change, nil)
}

// WithProjectPolicy holds the same controller and settings locks as Apply
// through the guarded project write. It never calls a provider setter.
func (s *Service) WithProjectPolicy(ctx context.Context, id domain.SessionID, commit func(ApprovalPolicy) error) error {
	_, err := s.withApprovalPolicy(ctx, id, nil, commit)
	return err
}

func (s *Service) withApprovalPolicy(ctx context.Context, id domain.SessionID, change *ApprovalChange, commit func(ApprovalPolicy) error) (ApprovalPolicy, error) {
	c, rec, release, err := s.readingController(ctx, id)
	if err != nil {
		return ApprovalPolicy{}, err
	}
	defer release()
	if rec.AutomationInvocation && (change != nil || commit != nil) {
		return ApprovalPolicy{}, ErrApprovalChanged
	}
	if c.reviewID != "" || rec.TaskType == domain.TaskPRReview {
		return ApprovalPolicy{}, ErrReviewerPermissionsFixed
	}
	if change != nil || commit != nil {
		c.sendMu.Lock()
		defer c.sendMu.Unlock()
	}
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if c.approvalBlocked {
		return ApprovalPolicy{}, ErrApprovalUnconfirmed
	}
	view, err := s.approvalPolicy(ctx, c, rec)
	if err == nil && commit != nil {
		if view.Project == nil || view.ProviderBusy || s.checkSettingsOwner(ctx, c, rec) != nil {
			return ApprovalPolicy{}, ErrApprovalChanged
		}
		return view, commit(view)
	}
	if err != nil || change == nil {
		return view, err
	}
	if change.Revision != view.Revision || view.ProviderBusy || !slices.Contains(view.Modes, view.Mode) {
		return ApprovalPolicy{}, ErrApprovalChanged
	}
	if err := s.checkSettingsOwner(ctx, c, rec); err != nil {
		return ApprovalPolicy{}, err
	}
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
	if !slices.Contains(view.Modes, mode) || (mode == view.Mode && !view.ConfirmationRequired) {
		return ApprovalPolicy{}, ports.ErrChatConfigOptionInvalid
	}
	if change.ConfigID != "" {
		if _, err := c.changeProviderPermission(ctx, view, change.Value, mode); err != nil {
			return ApprovalPolicy{}, err
		}
	} else {
		next := view.Settings
		next.ApprovalMode = mode
		if err := c.SetSettings(ctx, next); err != nil {
			return ApprovalPolicy{}, err
		}
	}
	return s.approvalPolicy(ctx, c, rec)
}

// Only an explicit Desktop selection can recover a blocked controller. Even
// if the cached mode already matches, require a new provider acknowledgement.
func (s *Service) confirmBlockedPermission(ctx context.Context, c *Controller, rec domain.SessionRecord, value string) ([]ports.ChatConfigOption, error) {
	view, err := s.approvalPolicy(ctx, c, rec)
	if err != nil || view.ProviderBusy || len(view.Options) != 1 {
		return nil, errors.Join(ErrApprovalUnconfirmed, err)
	}
	mode := selectedPermission(view.Options[0], value)
	if mode == "" {
		return nil, ErrApprovalUnconfirmed
	}
	if err := s.checkSettingsOwner(ctx, c, rec); err != nil {
		return nil, err
	}
	return c.changeProviderPermission(ctx, view, value, mode)
}

// Both sendMu and configMu are held. The provider can outlive this process,
// and a legacy ACP relay may replay setup modes instead of the last setter.
func (c *Controller) changeProviderPermission(ctx context.Context, view ApprovalPolicy, value string, mode domain.PermissionMode) ([]ports.ChatConfigOption, error) {
	recovering := c.approvalBlocked
	if err := c.store.SetConversationPermissionPending(ctx, view.ConversationID, c.harness, true); err != nil {
		return nil, err
	}
	c.approvalBlocked = true
	config := c.conv.(ports.ChatConfigOptionController)
	options, err := setProviderPermission(ctx, config, c.harness, value, mode)
	if err == nil {
		next := view.Settings
		next.ApprovalMode = mode
		if isOpenCodeHarness(c.harness) {
			next.OpenCodeMode = value
		}
		err = c.SetSettings(ctx, next)
	}
	// Even a cancelled setter can have reached the agent. Restore only a
	// previously confirmed policy, never the cache of a blocked controller.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err != nil {
		if recovering {
			return nil, errors.Join(ErrApprovalUnconfirmed, err)
		}
		if _, restoreErr := setProviderPermission(cleanup, config, c.harness, view.Options[0].Current.Select, view.Mode); restoreErr != nil {
			return nil, errors.Join(ErrApprovalUnconfirmed, err, restoreErr)
		}
	}
	if clearErr := c.store.SetConversationPermissionPending(cleanup, view.ConversationID, c.harness, false); clearErr != nil {
		return nil, errors.Join(ErrApprovalUnconfirmed, err, clearErr)
	}
	c.approvalBlocked = false
	if err != nil {
		return nil, err
	}
	return options, nil
}

func setProviderPermission(ctx context.Context, config ports.ChatConfigOptionController, harness domain.AgentHarness, value string, mode domain.PermissionMode) ([]ports.ChatConfigOption, error) {
	options, err := config.SetConfigOption(ctx, "mode", ports.ChatConfigOptionValue{Select: value})
	if err != nil {
		return nil, err
	}
	options = permissionConfigOptions(harness, options)
	if !permissionConfirmed(options, value, mode) {
		return nil, ErrApprovalChanged
	}
	return options, nil
}

func permissionConfirmed(options []ports.ChatConfigOption, value string, mode domain.PermissionMode) bool {
	return mode != "" && slices.ContainsFunc(options, func(o ports.ChatConfigOption) bool {
		return o.ID == "mode" && o.Type == ports.ChatConfigOptionSelect && o.Category != "model" && o.Current.Select == value && selectedPermission(o, value) == mode
	})
}

// displayConfigOptions operates only on the annotated copy returned to Desktop,
// under configMu. A legacy ACP relay can replay the setup mode, but Claude
// reapplies an explicit non-default permission on the next prompt. Never use
// this projection to confirm a provider write or rollback.
func (c *Controller) displayConfigOptions(options []ports.ChatConfigOption) []ports.ChatConfigOption {
	if c.harness != domain.HarnessClaudeCode || c.approvalBlocked {
		return options
	}
	mode := c.Settings().ApprovalMode
	if mode == "" || mode == domain.PermissionModeDefault {
		return options
	}
	for i, option := range options {
		if option.ID != "mode" || option.Type != ports.ChatConfigOptionSelect || option.Category == "model" ||
			selectedPermission(option, option.Current.Select) == "" {
			continue // Keep Plan and other execution modes intact.
		}
		// In particular, keep the provider's fallback when Auto is unavailable.
		for _, choice := range option.Choices {
			if choice.PermissionMode == mode {
				options[i].Current.Select = choice.Value
				break
			}
		}
	}
	return options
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

func unattendedPolicy(h domain.AgentHarness, mode ports.PermissionMode, caps ports.ChatCapabilities) bool {
	return ports.UnattendedPermission(h, mode) && (mode != ports.PermissionModeAuto || caps[ports.ChatCapabilityUnattendedAuto])
}

// Some providers expose model-dependent permissions only after session/new.
// Check their selected mode before publishing the controller or sending a turn.
func launchApprovalMatches(ctx context.Context, harness domain.AgentHarness, conv ports.ChatConversation, expected ports.PermissionMode, unattended bool) bool {
	if unattended && !unattendedPolicy(harness, expected, conv.Capabilities()) {
		return false
	}
	if harness != domain.HarnessClaudeCode && harness != domain.HarnessOpenCodeV2 {
		return true
	}
	if !conv.Capabilities()[ports.ChatCapabilityConfigOptions] {
		return !unattended
	}
	config, ok := conv.(ports.ChatConfigOptionController)
	if !ok {
		return false
	}
	options, err := config.ListConfigOptions(ctx)
	if err != nil {
		return false
	}
	matched := false
	for _, option := range permissionConfigOptions(harness, options) {
		if option.ID != "mode" || option.Category == "model" || option.Type != ports.ChatConfigOptionSelect {
			continue
		}
		if !unattended && !slices.ContainsFunc(option.Choices, func(c ports.ChatConfigOptionChoice) bool { return c.PermissionMode != "" }) {
			continue
		}
		if selectedPermission(option, option.Current.Select) != expected {
			return false
		}
		matched = true
	}
	return !unattended || matched
}

func selectedPermission(option ports.ChatConfigOption, value string) domain.PermissionMode {
	for _, choice := range option.Choices {
		if choice.Value == value {
			return choice.PermissionMode
		}
	}
	return ""
}

// Execution-only Build and Agent selectors leave the native approval setting
// in force. Never turn Plan or an unmapped custom mode into a project grant.
var nativeExecution = regexp.MustCompile(`(?i)^(build|agent)([\s_-]mode)?$`)

func (s *Service) approvalPolicy(ctx context.Context, c *Controller, rec domain.SessionRecord) (ApprovalPolicy, error) {
	c.mu.Lock()
	account := c.accountRevision
	pendingLaunch := c.launchApprovalPending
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
	portable := !settings.PlanMode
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
			if (o.ID == "mode" || o.Category == "mode") && o.Type == ports.ChatConfigOptionSelect && o.Category != "model" &&
				selectedPermission(o, o.Current.Select) == "" && !nativeExecution.MatchString(strings.TrimSpace(o.Current.Select)) {
				portable = false
			}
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
				// The provider clamped to Default, but a guarded opening cannot
				// use that choice until the operator confirms and saves it.
				view.ConfirmationRequired = pendingLaunch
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
	if !c.settingsReady(rec, account) {
		return ApprovalPolicy{}, ErrNoController
	}
	raw, err := json.Marshal([]any{rec.ID, rec.CreatedAt, rec.ProjectID, rec.Kind, rec.TaskParentID, rec.TaskType, c.Generation(), account, providerModel, caps[ports.ChatCapabilityConfigOptions], view})
	if err != nil {
		return ApprovalPolicy{}, err
	}
	view.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
	// The project has its own revision. Editing defaults on Desktop must
	// never invalidate an unrelated live chat edit.
	if portable && !rec.IsStandalone() && !view.ConfirmationRequired && view.Mode != "" && slices.Contains(view.Modes, view.Mode) {
		if reader, ok := s.store.(interface {
			GetProject(context.Context, string) (domain.ProjectRecord, bool, error)
		}); ok {
			p, found, err := reader.GetProject(ctx, string(rec.ProjectID))
			if err == nil && found && p.ArchivedAt.IsZero() && p.ID == string(rec.ProjectID) {
				v := p.PermissionDefaults()
				view.Project = &v
			}
		}
	}
	return view, nil
}
