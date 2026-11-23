package controllers

import (
	"net/http"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

// Attribution is cooperative metadata, not authentication. These checks make a
// forgotten policy visible; they do not grant or restrict loopback authority.
func legacyNotificationPolicy(w http.ResponseWriter, r *http.Request, caller, policy string, recoverOnly bool) bool {
	if recoverOnly {
		return true
	}
	message := ""
	if policy == "on-completion" {
		message = "Use POST /api/v1/work-requests for on-completion so the caller and turn are durably correlated before dispatch"
	} else if policy != "" && policy != "none" {
		message = "notificationPolicy must be none or on-completion"
	} else if localprofile.Enabled && strings.TrimSpace(caller) != "" && policy == "" {
		message = "Choose notificationPolicy explicitly: none, or on-completion through POST /api/v1/work-requests"
	}
	if message != "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "NOTIFICATION_POLICY_REQUIRED", message, nil)
		return false
	}
	return true
}
