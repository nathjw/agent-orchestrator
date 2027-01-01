package domain

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"
)

var ErrAutomationDraftDenied = errors.New("automation draft grant unavailable")
var ErrAutomationDraftLimit = errors.New("automation draft limit reached")

// AutomationDraftGrant is reviewed with the schedule. The destination is
// never used to resolve the scheduled worker's identity or workspace.
type AutomationDraftGrant struct {
	MarkPending bool `json:"markPending,omitempty" description:"Allow this run to mark only its own untouched Planning drafts pending within the same limits. Off by default."`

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

// ForRun applies only this occurrence's operator decision. Releasing held
// work against a different configuration never confers Pending authority.
func (g *AutomationDraftGrant) ForRun(run AutomationRun) *AutomationDraftGrant {
	if g == nil {
		return nil
	}
	grant := *g
	if run.MarkPendingOverride != nil {
		grant.MarkPending = *run.MarkPendingOverride
	}
	if run.ReleasedFrom != nil || run.Event != nil && run.Event.AutomationOrigin() {
		grant.MarkPending = false
	}
	return &grant
}

func (e SourceEvent) AutomationOrigin() bool {
	flag := e.Fields["automationOrigin"].Boolean
	return len(e.Origin) != 0 || flag != nil && *flag
}

func AutomationDraftFingerprint(project ProjectID, lane, title, prompt, category string) string {
	payload, _ := json.Marshal([]string{string(project), lane, title, prompt, category})
	return fmt.Sprintf("%x", sha256.Sum256(payload))
}

const AutomationDraftCreationRevision = 1

type AutomationDraftReceipt struct {
	ChangedDraftRefusedAt *time.Time `json:"changedDraftRefusedAt,omitempty" description:"First refusal of this worker’s request to mark a changed draft Pending."`
	ItemRevision          int64      `json:"itemRevision" description:"Immutable item revision at creation."`
	MarkedPendingAt       *time.Time `json:"markedPendingAt,omitempty" description:"When the original scheduled worker made this draft eligible, independent of later item changes."`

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
