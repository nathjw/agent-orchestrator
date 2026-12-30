package sessionmanager

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type nativeOutgoingStore interface {
	ReserveNativeOutgoing(context.Context, domain.SessionID, string, string, string, *domain.MessageMetadata, time.Time) (string, error)
	FailNativeOutgoing(context.Context, domain.SessionID, string, string, string, time.Time) error
}

// A retained attempt from a replaced runtime is never replayable, but need not
// block later outbox input once the current controller is ready for delivery.
var errRetiredNativeOutgoing = fmt.Errorf("%w: original native runtime was replaced", ErrDeliveryUnconfirmed)

func nativeOutgoingAuthor(options ports.MessageDeliveryOptions) bool {
	if options.AuthoredByUser || options.SenderSessionID == "" {
		return false
	}
	metadata := options.MessageMetadata
	return metadata == nil || (metadata.Emitter.Kind == "session" && metadata.RequestID == "")
}

func (m *Manager) replayNativeOutgoing(ctx context.Context, target domain.SessionID, text, key string, options ports.MessageDeliveryOptions) (bool, error) {
	reader, ok := m.store.(interface {
		NativeOutgoingState(context.Context, domain.SessionID, string, string, *domain.MessageMetadata) (string, string, error)
	})
	if !ok || key == "" || !nativeOutgoingAuthor(options) {
		return false, nil
	}
	metadata := domain.NewMessageMetadata(domain.MessageSourceAgent, key, options.Purpose, domain.MessageIdentity{Kind: "session", SessionID: domain.SessionID(options.SenderSessionID)})
	metadata.Sender = &metadata.Emitter
	state, launch, err := reader.NativeOutgoingState(ctx, target, key, text, metadata)
	if err != nil {
		return true, err
	}
	switch state {
	case "sent":
		return true, nil
	case "", "pending", "failed":
		return false, nil
	case "unconfirmed":
		current, found, err := m.store.GetSession(ctx, target)
		if err != nil {
			return true, err
		}
		if found && launch != "" && current.Metadata.RuntimeLaunchID != launch {
			return true, errRetiredNativeOutgoing
		}
		return true, ErrDeliveryUnconfirmed
	default:
		return true, ErrDeliveryUnconfirmed
	}
}

func (m *Manager) reserveNativeOutgoing(ctx context.Context, target domain.SessionID, text, key string, options ports.MessageDeliveryOptions) (string, func(error, bool), func(context.Context, domain.SessionRecord) error, bool, error) {
	noop := func(error, bool) {}
	store, ok := m.store.(nativeOutgoingStore)
	if !ok || !nativeOutgoingAuthor(options) || text == "" {
		return key, noop, nil, false, nil
	}
	sender, found, err := m.store.GetSession(ctx, domain.SessionID(options.SenderSessionID))
	if err != nil {
		return key, noop, nil, false, err
	}
	if !found {
		return key, noop, nil, false, nil
	}
	recipient, found, err := m.store.GetSession(ctx, target)
	if err != nil {
		return key, noop, nil, false, err
	}
	if !found {
		return key, noop, nil, false, nil
	}
	if key == "" {
		key = "session-send:" + m.newLaunchID()
	}
	metadata := domain.NewMessageMetadata(domain.MessageSourceAgent, key, options.Purpose, domain.SessionMessageIdentity(sender))
	metadata.Sender = &metadata.Emitter
	identity := domain.SessionMessageIdentity(recipient)
	metadata.Recipient = &identity
	state, err := store.ReserveNativeOutgoing(ctx, target, key, recipient.Metadata.RuntimeLaunchID, text, metadata, m.clock())
	if err != nil {
		return key, noop, nil, false, err
	}
	if state == "sent" {
		return key, noop, nil, true, nil
	}
	if state != "" {
		return key, noop, nil, false, ErrDeliveryUnconfirmed
	}
	finish := func(sendErr error, writeAttempted bool) {
		if sendErr == nil {
			return
		} // Exit success is not exact-message acceptance.
		state := "unconfirmed"
		if !writeAttempted {
			state = "failed"
		}
		if err := store.FailNativeOutgoing(context.WithoutCancel(ctx), target, key, state, sendErr.Error(), m.clock()); err != nil {
			m.logger.Warn("record outgoing native attempt", "err", err)
		}
	}
	preWrite := func(_ context.Context, current domain.SessionRecord) error {
		if domain.NormalizeSessionMode(current.Mode) != domain.SessionModeTUI || current.Metadata.RuntimeLaunchID != recipient.Metadata.RuntimeLaunchID {
			return fmt.Errorf("%w: native delivery runtime changed before write", ErrOperationInProgress)
		}
		return nil
	}
	return key, finish, preWrite, false, nil
}

// initialMessageMetadata attributes agent-created prompts without classifying
// human-created tasks or daemon queue launches as model-authored sends.
func (m *Manager) initialMessageMetadata(ctx context.Context, cfg ports.SpawnConfig, target domain.SessionRecord) *domain.MessageMetadata {
	if cfg.ParentSessionID == "" || cfg.CoordinationRequestID != "" {
		return nil
	}
	sender, found, err := m.store.GetSession(ctx, cfg.ParentSessionID)
	if err != nil || !found {
		return nil
	}
	metadata := domain.NewMessageMetadata(domain.MessageSourceAgent, "spawn:"+string(target.ID), domain.MessagePurpose{Intent: domain.MessageIntentTaskStartRequest}, domain.SessionMessageIdentity(sender))
	metadata.Sender = &metadata.Emitter
	recipient := domain.SessionMessageIdentity(target)
	metadata.Recipient = &recipient
	return metadata
}

func (m *Manager) initialChatPrompt(ctx context.Context, cfg ports.SpawnConfig, target domain.SessionRecord, text string, queued bool) (string, error) {
	metadata := m.initialMessageMetadata(ctx, cfg, target)
	if launcher, ok := m.chat.(interface {
		InitialChatPrompt(context.Context, domain.SessionID, string, *domain.MessageMetadata, bool) (string, error)
	}); ok && metadata != nil {
		return launcher.InitialChatPrompt(ctx, target.ID, text, metadata, queued)
	}
	var turn string
	var err error
	if queued {
		turn, err = m.chat.QueueChatPrompt(ctx, target.ID, text)
	} else {
		turn, err = m.chat.StartChatTurn(ctx, target.ID, text)
	}
	// A human launch has no client message ID. Bind its canonical uploads to
	// the accepted turn, never to an ordinal extracted from conversation text.
	if err == nil && turn != "" && cfg.CoordinationRequestID == "" {
		m.recordOpeningUploads(ctx, target, "turn:"+turn, text, cfg.Attachments)
	}
	return turn, err
}

func (m *Manager) recordOpeningUploads(ctx context.Context, target domain.SessionRecord, key, text string, uploads []ports.SpawnAttachment) {
	if len(uploads) == 0 || m.attachments == nil {
		return
	}
	refs := spawnAttachmentRefs(uploads)
	if !strings.HasSuffix(text, appendAttachmentReferences("", refs)) {
		return
	}
	files := make([]attachmentstore.PromptFile, len(refs))
	for i, a := range uploads {
		files[i] = attachmentstore.Uploaded(refs[i], "", "", a.Ext, a.Data)
	}
	if err := m.attachments.SavePrompt(ctx, target, key, text, files); err != nil {
		m.logger.Warn("save opening attachment references", "err", err)
	}
}

// The workflow reserves the opening before it assigns a delivery key. Join
// the saved upload to that key and the complete text, including any plan.
func (m *Manager) bindWorkflowUploads(ctx context.Context, target domain.SessionRecord, key, text string) {
	store, ok := m.store.(interface {
		DirectWorkflowBrief(context.Context, domain.SessionID) (string, error)
	})
	if !ok || key == "" || m.attachments == nil || !strings.Contains(text, attachmentsDir+"/") {
		return
	}
	original, err := store.DirectWorkflowBrief(ctx, target.ID)
	if err != nil || original == "" || !strings.HasPrefix(text, original) {
		return
	}
	files := m.attachments.Prompt(ctx, target, "workflow", original)
	if len(files) == 0 {
		return
	}
	files[0].BriefBytes = len(original)
	if err := m.attachments.SavePrompt(ctx, target, "send:"+key, text, files); err != nil && !errors.Is(err, attachmentstore.ErrExists) {
		m.logger.Warn("bind workflow opening attachments", "err", err)
	}
}
