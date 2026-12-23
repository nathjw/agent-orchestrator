package chat

import (
	"errors"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// ErrChatResetCommand refuses native commands that replace a Chat conversation's identity.
var ErrChatResetCommand = errors.New("/new and /clear cannot be used in Chat; use Reset orchestrator from the orchestrator menu to start a fresh context")

func isChatResetCommand(text string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false
	}
	switch strings.ToLower(fields[0]) {
	case "/new", "/clear":
		return true
	default:
		return false
	}
}

// ValidateOpeningPrompt applies Chat command validation before a deferred
// launch can commit a prompt that the controller would refuse.
func ValidateOpeningPrompt(text string) error {
	return validateChatLifecycleCommand(ports.ChatUserMessage{Text: text})
}

func validateChatLifecycleCommand(msg ports.ChatUserMessage) error {
	if isChatResetCommand(msg.Text) {
		return ErrChatResetCommand
	}
	// Structured text is forwarded directly by some providers.
	for _, block := range msg.Content {
		if block.Type == "text" && isChatResetCommand(block.Text) {
			return ErrChatResetCommand
		}
	}
	return nil
}
