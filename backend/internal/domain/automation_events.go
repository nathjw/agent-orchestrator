package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"time"
)

// TaskCompletionSource identifies the local per-project task journal.
const TaskCompletionSource = "ao.task.completed"

// WorkflowRunSource identifies GitHub Actions workflow completions.
const WorkflowRunSource = "github.workflow.completed"

const IssueOpenedSource = "github.issue.opened"
const PullOpenedSource = "github.pull_request.opened"

// LinearLabelSource identifies additions recorded in Linear issue history.
const LinearLabelSource = "linear.issue.label.added"

var linearUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func ValidLinearID(id string) bool { return linearUUID.MatchString(id) }

type LinearDiscovery struct {
	WorkspaceID   string         `json:"workspaceId,omitempty"`
	WorkspaceName string         `json:"workspaceName,omitempty"`
	Choices       []LinearChoice `json:"choices,omitempty"`
	NextCursor    string         `json:"nextCursor,omitempty" description:"Discovery continuation for the same scope and kind."`
	Health        SourceHealth   `json:"health"`
}

type LinearChoice struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	TeamID string `json:"teamId,omitempty" description:"Owning team of a status or team label."`
	Scope  string `json:"scope,omitempty" description:"Subscription scope for this label."`
}

// WorkflowDiscovery lists accessible host repositories or one repository’s
// workflows. IDs are strings so clients can preserve them exactly.
type WorkflowDiscovery struct {
	Repositories []WorkflowRepository `json:"repositories,omitempty"`
	Repository   string               `json:"repository,omitempty"`
	RepositoryID string               `json:"repositoryId,omitempty"`
	Workflows    []WorkflowChoice     `json:"workflows,omitempty"`
	NextPage     int                  `json:"nextPage,omitempty"`
	Health       SourceHealth         `json:"health"`
}

type WorkflowRepository struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Scope string `json:"scope" description:"Host repository scope for workflow discovery."`
}

type WorkflowChoice struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Scope string `json:"scope" description:"Stable workflow scope to use for subscriptions and probes."`
}

// StandaloneTaskScope is the desktop navigation scope for projectless tasks.
const StandaloneTaskScope = "__standalone__"

// AutomationTrigger selects either the definition's existing timer fields or
// an event subscription. Omitted triggers on legacy requests mean timer.
type AutomationTrigger struct {
	Permission string           `json:"permission,omitempty" description:"Read permission granted only to this automation for the selected source and scope. Must match the catalog."`
	Kind       string           `json:"kind" enum:"timer,event"`
	Source     string           `json:"source,omitempty"`
	Scope      string           `json:"scope,omitempty"`
	Match      string           `json:"match,omitempty" enum:"all,any"`
	Filters    []EventPredicate `json:"filters,omitempty"`
}

// EventValue has exactly one populated member. No string coercion or
// floating point round trip of provider identifiers.
type EventValue struct {
	Text    *string `json:"text,omitempty"`
	Integer *int64  `json:"integer,omitempty"`
	Boolean *bool   `json:"boolean,omitempty"`
}

// EventPredicate compares one declared field with a literal of the same type.
type EventPredicate struct {
	Field    string     `json:"field"`
	Operator string     `json:"operator" enum:"equals,differs,contains"`
	Value    EventValue `json:"value"`
}

// EventField lists only operators the reader supports for this field.
type EventField struct {
	Name      string   `json:"name"`
	Type      string   `json:"type" enum:"text,integer,boolean"`
	Operators []string `json:"operators"`
}

// EventSource describes one host-registered stream. Required predicates always apply.
type EventSource struct {
	DiscoverLinear          bool             `json:"discoverLinear,omitempty" description:"Workspace discovery only. Select a label scope before subscribing."`
	LabelID                 string           `json:"labelId,omitempty"`
	Coverage                string           `json:"coverage,omitempty" description:"Reader coverage and limitations."`
	DiscoverWorkflows       bool             `json:"discoverWorkflows,omitempty" description:"Repository scope for workflow discovery. Select a workflow before subscribing."`
	WorkflowID              string           `json:"workflowId,omitempty"`
	Resource                string           `json:"resource,omitempty" description:"Host-installed read-only resource."`
	Permission              string           `json:"permission,omitempty"`
	ExcludeAutomationOrigin bool             `json:"excludeAutomationOrigin,omitempty"`
	Examples                []SourceEvent    `json:"examples,omitempty" description:"Synthetic samples for match preview, including ineligible events."`
	ID                      string           `json:"id"`
	Scope                   string           `json:"scope"`
	Fields                  []EventField     `json:"fields"`
	Required                []EventPredicate `json:"required,omitempty"`
}

// Stream identifies the cursor and deduplication namespace. Neither part may contain @.
func (s EventSource) Stream() string { return s.ID + "@" + s.Scope }

// WorkflowBranchDigest supports equality when the public branch is scrubbed.
// The comparison value stays in the journal and never enters a run or brief.
func WorkflowBranchDigest(branch string) string {
	sum := sha256.Sum256([]byte(branch))
	return hex.EncodeToString(sum[:])
}

// SourceEvent serializes only safe public data. Identity is stable across
// overlapping pages even for late arrivals or corrected event timestamps.
type SourceEvent struct {
	BranchDigest string                `json:"-"`
	Sequence     int64                 `json:"-"` // Local journal fence. Never accepted from clients or included in briefs.
	ID           string                `json:"id"`
	OccurredAt   time.Time             `json:"occurredAt"`
	Fields       map[string]EventValue `json:"fields"`
	Origin       []AutomationID        `json:"origin,omitempty"`
}

// AutomationEvent binds public input to its verified source and scope.
type AutomationEvent struct {
	Source string `json:"source"`
	Scope  string `json:"scope"`
	SourceEvent
}

// EventPage advances the opaque cursor even when all observations overlap.
// More delays the end of a baseline. Gap reports a loss of coverage.
type EventPage struct {
	// FrozenCutoff means the sweep covers only through its first page's
	// cutoff. A live journal instead reaches the current head on its last page.
	FrozenCutoff bool
	// DeliverThrough holds observed completions newer than this cutoff in
	// the journal until the first sweep that covers them. Zero disables it.
	DeliverThrough time.Time
	// Scheduling and retention are private to managed outbound readers.
	NextPollAt     *time.Time
	RetainSince    time.Time
	ResyncRequired bool
	Events         []SourceEvent
	NextCursor     string
	More, Gap      bool
}

// SourceHealth exposes durable read outcomes without provider diagnostics or cursors.
type SourceHealth struct {
	NextPollAt     *time.Time `json:"nextPollAt,omitempty"`
	ResyncRequired bool       `json:"resyncRequired,omitempty"`
	CheckedAt      *time.Time `json:"checkedAt,omitempty"`
	SucceededAt    *time.Time `json:"succeededAt,omitempty"`
	Failure        string     `json:"failure,omitempty"`
	Gaps           int64      `json:"gaps"`
	More           bool       `json:"more"`
}

// EventCatalogEntry combines a reader declaration with its last known health.
type EventCatalogEntry struct {
	Source EventSource  `json:"source"`
	Health SourceHealth `json:"health"`
}

// SourcePosition is host-private, including in errors and diagnostics.
type SourcePosition struct {
	NextPollAt     *time.Time
	Failures       int64
	ResyncRequired bool
	More           bool
	Generation     int64
	Cursor         string
}

// EventCheck records a committed match or the reason an event was skipped.
type EventCheck struct {
	Event     *SourceEvent    `json:"event,omitempty" description:"Public completion facts at the time of the check, including the issue key or task or workflow run link."`
	Sequence  int64           `json:"sequence"`
	Revision  int64           `json:"revision"`
	Stream    string          `json:"stream"`
	EventID   string          `json:"eventId"`
	Reason    string          `json:"reason"`
	RunID     AutomationRunID `json:"runId,omitempty"`
	CheckedAt time.Time       `json:"checkedAt"`
}

// EventDecision reports the result for a preview sample.
type EventDecision struct {
	Reason  string `json:"reason"`
	Matched bool   `json:"matched"`
}

// EventMatcher evaluates normalized data only. It runs inside the check
// transaction, without reader I/O or session launch.
type EventMatcher func(AutomationID, AutomationTrigger, AutomationEvent) (reason string, runID AutomationRunID)

// AutomationRunCreation is the public metadata retained until the run
// reader advances. It survives the removal of both run and definition.
type AutomationRunCreation struct {
	Sequence     int64
	ID           AutomationRunID
	AutomationID AutomationID
	Source       string
	Origin       []AutomationID
	CreatedAt    time.Time
}
