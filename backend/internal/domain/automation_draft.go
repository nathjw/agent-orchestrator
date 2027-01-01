package domain

import (
	"errors"
	"net/url"
	"time"
)

var ErrAutomationDraftDenied = errors.New("automation draft grant unavailable")
var ErrAutomationDraftLimit = errors.New("automation draft limit reached")

// AutomationDraftGrant is reviewed with the schedule. The destination is
// never used to resolve the scheduled worker's identity or workspace.
type AutomationDraftGrant struct {
	HostID    string       `json:"hostId"`
	ProjectID ProjectID    `json:"projectId"`
	LaneID    string       `json:"laneId"`
	MaxDrafts int64        `json:"maxDrafts" minimum:"1" maximum:"10" description:"Shared by the occurrence and all its retries."`
	ExpiresAt time.Time    `json:"expiresAt"`
	Lead      RoleOverride `json:"lead" description:"Reviewed lead for proposed Planning tasks only."`
}

func (g *AutomationDraftGrant) Allows(host, target string, owner ProjectID, now time.Time) bool {
	return g != nil && host != "" && g.HostID == host && g.ExpiresAt.After(now) &&
		g.MaxDrafts >= 1 && g.MaxDrafts <= 10 && g.ProjectID != "" && g.LaneID != "" &&
		(target == AutomationStandalone && owner == "" || target == AutomationWorktree && owner == g.ProjectID)
}

// No implementation workflow or publisher can be inherited from the project.
func (g AutomationDraftGrant) Settings() WorkQueueSettings {
	return WorkQueueSettings{TaskType: TaskPlanning, Mode: SessionModeChat, Lead: g.Lead, TaskAgents: []AgentPreset{}}
}

type AutomationDraftReceipt struct {
	HostID        string          `json:"hostId"`
	AutomationID  AutomationID    `json:"automationId"`
	Revision      int64           `json:"revision"`
	OriginalRunID AutomationRunID `json:"originalRunId"`
	RunID         AutomationRunID `json:"runId"`
	SessionID     SessionID       `json:"sessionId"`
	ProjectID     ProjectID       `json:"projectId"`
	LaneID        string          `json:"laneId"`
	RequestID     string          `json:"requestId"`
	ItemID        string          `json:"itemId"`
	Link          string          `json:"link" description:"Item resource relative to the issuing host."`
	CreatedAt     time.Time       `json:"createdAt"`
}

func (r AutomationDraftReceipt) ItemLink() string {
	return "/api/v1/projects/" + url.PathEscape(string(r.ProjectID)) + "/work-queue/items/" + url.PathEscape(r.ItemID)
}
