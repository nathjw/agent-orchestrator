package domain

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var (
	ErrTaskGroupBudget   = errors.New("group budget protects this work. Raise or remove the group limit and finish shutdown before moving or removing it")
	ErrTaskGroupConflict = errors.New("task group or membership changed, is unavailable, or belongs to another project")
	ErrTaskGroupName     = errors.New("choose a unique task group name of 1–120 characters")
	ErrTaskGroupInUse    = errors.New("task group changed or is still referenced by a task or work item")
)

type TaskGroup struct {
	ID        string    `json:"id"`
	ProjectID ProjectID `json:"projectId"`
	Name      string    `json:"name"`
	Revision  int64     `json:"revision"`
}

// TaskGroupRef fences a selection against concurrent rename or deletion.
// The explicit empty pair clears a membership. An omitted queue field preserves it.
type TaskGroupRef struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
}

// TaskGroupLaunch is applied once at root creation. An ungrouped related
// source joins in that same transaction, never while editing the composer.
type TaskGroupLaunch struct {
	SavedAssignment     bool         `json:"-"`
	Group               TaskGroupRef `json:"group"`
	IncludeTaskID       SessionID    `json:"includeTaskId,omitempty"`
	IncludeTaskRevision int64        `json:"includeTaskRevision,omitempty"`
}

func TaskGroupName(input string) (name, key string, err error) {
	name = strings.TrimSpace(input)
	if name == "" || utf8.RuneCountInString(name) > 120 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", "", ErrTaskGroupName
	}
	key = cases.Fold().String(norm.NFKC.String(strings.Join(strings.Fields(name), " ")))
	return name, key, nil
}

// TaskGroupCost is a snapshot of current membership, independent of policy.
// An empty group has a known zero. A nonempty group without any eligible
// readings has no amount. Otherwise the amount is the known subtotal.
type TaskGroupCost struct {
	Revision           int64                 `json:"revision,omitempty"`
	MaxCostUSD         *int64                `json:"maxCostUsd,omitempty"`
	Reached            bool                  `json:"reached,omitempty"`
	PendingStops       int                   `json:"pendingStops,omitempty"`
	ResumeRequired     bool                  `json:"resumeRequired,omitempty"`
	GroupID            string                `json:"groupId"`
	ReportedCostUSD    *float64              `json:"reportedCostUsd,omitempty"`
	TaskCount          int                   `json:"taskCount"`
	ReportingTaskCount int                   `json:"reportingTaskCount"`
	Tasks              []TaskGroupCostMember `json:"tasks,omitempty"`
}

type TaskGroupPreview struct {
	TaskUSD      float64 `json:"taskUsd"`
	ProjectedUSD float64 `json:"projectedUsd"`
	WouldHold    bool    `json:"wouldHold"`
}

type TaskGroupCostMember struct {
	TaskID            SessionID `json:"taskId"`
	DisplayName       string    `json:"displayName"`
	Archived          bool      `json:"archived"`
	ReportedCostUSD   *float64  `json:"reportedCostUsd,omitempty"`
	ExcludedHarnesses []string  `json:"excludedHarnesses,omitempty"`
}
