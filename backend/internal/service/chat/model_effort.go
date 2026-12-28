package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

var ErrModelEffortChanged = errors.New("conversation or model choices changed")

// ModelEffort exposes only the two live selectors. A provider model replaces
// the native catalog. Its effort list is valid only for the current model.
type ModelEffort struct {
	ConversationID, ActiveBranchID, Revision string
	Model, ReasoningEffort                   string
	Models                                   []ports.ChatModel
	Options                                  []ports.ChatConfigOption
	FixedModel                               bool
}

type ModelEffortChange struct {
	Revision               string
	Model, ReasoningEffort *string
}

// ModelEffort never wakes a sleeping controller. Changes share the Desktop
// settings lock and the dispatch lock (including automatic queue draining).
func (s *Service) ModelEffort(ctx context.Context, id domain.SessionID, change *ModelEffortChange) (ModelEffort, error) {
	c, record, release, err := s.readingController(ctx, id)
	if err != nil {
		return ModelEffort{}, err
	}
	defer release()
	if change != nil {
		c.sendMu.Lock()
		defer c.sendMu.Unlock()
	}
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if change != nil && c.approvalBlocked {
		return ModelEffort{}, ErrApprovalUnconfirmed
	}
	view, err := c.modelEffort(ctx, record)
	if err != nil || change == nil {
		return view, err
	}
	if change.Revision != view.Revision {
		return ModelEffort{}, ErrModelEffortChanged
	}
	if err := s.checkSettingsOwner(ctx, c, record); err != nil {
		return ModelEffort{}, err
	}
	if err := s.applyModelEffort(ctx, c, record, view, *change); err != nil {
		return ModelEffort{}, err
	}
	return c.modelEffort(ctx, record)
}

// Selection IDs are part of the supported harness contracts. A category
// alone must never grant the phone access to an unrelated option like mode.
func modelEffortOptions(options []ports.ChatConfigOption) []ports.ChatConfigOption {
	var selectors []ports.ChatConfigOption
	for _, o := range options {
		if o.Type != ports.ChatConfigOptionSelect || o.Category == "mode" ||
			slices.ContainsFunc(o.Choices, func(choice ports.ChatConfigOptionChoice) bool { return choice.PermissionMode != "" }) {
			continue
		}
		switch o.ID {
		case "model", "effort", "reasoning_effort", "thought_level":
			selectors = append(selectors, o)
		}
	}
	return selectors
}

func effortSelectors(options []ports.ChatConfigOption) []ports.ChatConfigOption {
	return slices.DeleteFunc(modelEffortOptions(options), func(o ports.ChatConfigOption) bool { return o.ID == "model" })
}

func (c *Controller) modelEffort(ctx context.Context, rec domain.SessionRecord) (ModelEffort, error) {
	c.mu.Lock()
	account := c.accountRevision
	c.mu.Unlock()
	settings := c.Settings()
	view := ModelEffort{ConversationID: c.ConversationID(), ActiveBranchID: c.conversation.ActiveBranchID,
		Model: settings.Model, ReasoningEffort: settings.ReasoningEffort, FixedModel: c.fullTransferModel != ""}
	caps := c.Capabilities()
	providerModel := false
	// Codex advertises Daybreak via config options. Its model and effort
	// are native and do not depend on a successful thread preference read.
	if caps[ports.ChatCapabilityConfigOptions] && rec.Harness != domain.HarnessCodex {
		config, ok := c.conv.(ports.ChatConfigOptionController)
		if !ok {
			return ModelEffort{}, ErrConfigOptionsUnsupported
		}
		options, err := config.ListConfigOptions(ctx)
		if err != nil {
			return ModelEffort{}, err
		}
		view.Options = modelEffortOptions(options)
		// Explicit stored settings win at dispatch. A provider may still
		// describe the previous model until the next prompt reaches it.
		unconfirmed := false
		if c.unconfirmedEfforts != nil {
			unconfirmed = reflect.DeepEqual(c.unconfirmedEfforts, effortSelectors(view.Options))
			if !unconfirmed {
				c.unconfirmedEfforts = nil
			}
		}
		for _, o := range view.Options {
			if o.ID == "model" {
				providerModel = true
				model := settings.Model
				if resolver, ok := config.(ports.ChatModelOptionResolver); ok && model != "" {
					model = resolver.ResolveModelOption(model, o)
				}
				if settings.Model == "" || model == o.Current.Select {
					// Display the provider choice while keeping the full pin in
					// the revision and the stored next-turn settings.
					view.Model = o.Current.Select
				} else {
					unconfirmed = true
				}
			} else if settings.ReasoningEffort == "" {
				view.ReasoningEffort = o.Current.Select
			}
		}
		if unconfirmed {
			view.Options = slices.DeleteFunc(view.Options, func(o ports.ChatConfigOption) bool { return o.ID != "model" })
			view.ReasoningEffort = settings.ReasoningEffort
		}
	}
	if !providerModel && caps[ports.ChatCapabilityModels] {
		models, _, err := listModels(ctx, c)
		if err != nil {
			return ModelEffort{}, err
		}
		view.Models = models
	}
	if !c.settingsReady(rec, account) {
		return ModelEffort{}, ErrNoController
	}
	// Bind the reviewed choices, without including unrelated Desktop
	// preferences. A concurrent permission or plan edit must survive.
	raw, err := json.Marshal([]any{rec.ID, rec.CreatedAt, rec.Harness, c.Generation(), account, settings.Model, settings.ReasoningEffort, view})
	if err != nil {
		return ModelEffort{}, err
	}
	view.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
	return view, nil
}

// Only a model pick can rebuild the dependent effort. Never project
// permissions or unrelated settings from a provider's response here.
func confirmedSelection(previous domain.ConversationSettings, options []ports.ChatConfigOption, id, value string, rebuilt bool) (domain.ConversationSettings, error) {
	selectors := modelEffortOptions(options)
	if !slices.ContainsFunc(selectors, func(o ports.ChatConfigOption) bool {
		return o.ID == id && o.Current.Select == value
	}) {
		return previous, ErrModelEffortChanged
	}
	if id != "model" {
		previous.ReasoningEffort = value
		return previous, nil
	}
	previous.Model = value
	previous.ReasoningEffort = ""
	for _, o := range selectors {
		if rebuilt && o.ID != "model" && slices.ContainsFunc(o.Choices, func(choice ports.ChatConfigOptionChoice) bool {
			return choice.Value == o.Current.Select
		}) {
			previous.ReasoningEffort = o.Current.Select
			break
		}
	}
	return previous, nil
}

func (s *Service) applyModelEffort(ctx context.Context, c *Controller, rec domain.SessionRecord, view ModelEffort, change ModelEffortChange) error {
	model, effort := change.Model, change.ReasoningEffort
	if model == nil && effort == nil || model != nil && view.FixedModel {
		return ports.ErrChatConfigOptionInvalid
	}
	previous := c.Settings()
	next := previous
	for _, o := range view.Options {
		value := effort
		if o.ID == "model" {
			value = model
		}
		if value == nil {
			continue
		}
		// Apply a provider selector individually. The next selector must
		// come from the returned, potentially rebuilt catalog.
		if model != nil && effort != nil || *value == "" || !slices.ContainsFunc(o.Choices, func(choice ports.ChatConfigOptionChoice) bool {
			return choice.Value == *value
		}) {
			return ports.ErrChatConfigOptionInvalid
		}
		_, err := s.setConfigOptionLocked(ctx, rec, c, o.ID, ports.ChatConfigOptionValue{Select: *value}, true)
		return err
	}
	if model != nil {
		next.Model = *model
	}
	var selected *ports.ChatModel
	for i, m := range view.Models {
		if (next.Model != "" && next.Model == m.ID) || (next.Model == "" && m.Default) {
			selected = &view.Models[i]
			break
		}
	}
	if selected == nil {
		return ports.ErrChatConfigOptionInvalid
	}
	if effort != nil {
		if len(selected.Efforts) == 0 || *effort != "" && !slices.Contains(selected.Efforts, *effort) {
			return ports.ErrChatConfigOptionInvalid
		}
		next.ReasoningEffort = *effort
	} else if next.Model != previous.Model && !slices.Contains(selected.Efforts, previous.ReasoningEffort) {
		next.ReasoningEffort = ""
	}
	// Without an advertised default the provider would retain the sticky
	// effort from the preceding turn. Require an explicit supported level.
	if len(selected.Efforts) != 0 && next.ReasoningEffort == "" && selected.DefaultEffort == "" {
		return ports.ErrChatConfigOptionInvalid
	}
	if err := c.SetSettings(ctx, next); err != nil {
		return err
	}
	s.persistPickedModel(rec.ID, previous, next)
	return nil
}

// Both live pickers hold sendMu and configMu through this check and commit.
func (s *Service) checkSettingsOwner(ctx context.Context, c *Controller, record domain.SessionRecord) error {
	id := record.ID
	latest, err := s.requireChatSession(ctx, id)
	if err != nil {
		return err
	}
	if s.archiveIntakeFenced(id) || latest.HibernatedAt != nil ||
		latest.IsTerminated || latest.TaskParentID != record.TaskParentID || latest.ProjectID != record.ProjectID ||
		latest.TaskType != record.TaskType || latest.Harness != record.Harness || !latest.CreatedAt.Equal(record.CreatedAt) ||
		latest.Metadata.ControllerGeneration != c.Generation() {
		return ErrModelEffortChanged
	}
	return c.taskAgentExecutionAllowed(ctx)
}

func (c *Controller) settingsReady(rec domain.SessionRecord, account uint64) bool {
	c.mu.Lock()
	unavailable := c.accountRevision != account || c.handoff != controllerHandoffNone || rec.IsTerminated ||
		rec.ProvisionState.IsProvisioning() || rec.Harness != c.harness ||
		(c.state != ports.ChatControllerReady && c.state != ports.ChatControllerBusy) ||
		c.threadState.Status == domain.ThreadStatusClosed || c.threadState.ArchivedAt != nil || c.threadState.ClosedAt != nil
	c.mu.Unlock()
	return !unavailable
}
