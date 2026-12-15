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
