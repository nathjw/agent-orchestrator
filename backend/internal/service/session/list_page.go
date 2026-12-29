package session

import (
	"encoding/base64"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// MaxListLimit bounds one page of a session list.
const MaxListLimit = 200

// ListPage is one page of a session list.
type ListPage struct {
	Sessions []domain.Session
	// NextCursor resumes the list after the page's last session. Empty on the
	// last page, and for an unpaged list.
	NextCursor string
	// Archived counts the terminated sessions an active-only list (Active is
	// true) left out, so a client that does not fetch the archive can still say
	// how big it is. Nil for any other filter.
	Archived   *ArchiveSummary
	TaskCounts *TaskCounts
}

// ArchiveSummary is the size of the archive behind an active-only list, under
// the same project and kind filters.
type ArchiveSummary struct {
	Total     int
	ByProject map[domain.ProjectID]int
}

// selectSessionRecords keeps the rows matching filter and, for an active-only
// filter, counts the terminated rows that the same filter without Active would
// have kept.
func selectSessionRecords(recs []domain.SessionRecord, filter ListFilter) ([]domain.SessionRecord, *ArchiveSummary) {
	matched := make([]domain.SessionRecord, 0, len(recs))
	var archive *ArchiveSummary
	var anyState ListFilter
	if filter.Active != nil && *filter.Active {
		archive = &ArchiveSummary{ByProject: map[domain.ProjectID]int{}}
		anyState = filter
		anyState.Active = nil
	}
	for _, rec := range recs {
		if matchesSessionFilter(rec, filter) {
			matched = append(matched, rec)
			continue
		}
		if archive != nil && rec.IsTerminated && matchesSessionFilter(rec, anyState) {
			archive.Total++
			archive.ByProject[rec.ProjectID]++
		}
	}
	return matched, archive
}

// TaskCounts covers the full project before the cursor and limit.
type TaskCounts struct {
	Active    int `json:"active"`
	OnHold    int `json:"onHold"`
	Completed int `json:"completed"`
}

// SupportsTaskOrder keeps other clients and the archive on the original cursor format.
func (f ListFilter) SupportsTaskOrder() bool {
	return f.ProjectID != "" && f.Active != nil && *f.Active && f.Kind == domain.KindWorker && !f.OrchestratorOnly && f.Limit > 0
}

const (
	workingRank = iota + 1
	waitingRank
	openRank
	heldRank
	completedRank
)

func (s *Service) taskRanks(leads, records []domain.SessionRecord, active map[domain.SessionID]bool, facts map[domain.SessionID]domain.TaskOrderFacts) (map[domain.SessionID]int, *TaskCounts) {
	waiting := make(map[domain.SessionID]bool)
	for _, child := range records {
		if child.TaskParentID == "" || child.IsTerminated || child.TaskAgentArchived || child.IsTaskPreparation ||
			child.TaskAgentLocked || child.TaskAgentStopPending {
			continue
		}
		if child.Activity.State.NeedsInput() && s.sessionStatusReadiness(child) == "ready" {
			waiting[child.TaskParentID] = true
		}
	}
	counts := new(TaskCounts)
	ranks := make(map[domain.SessionID]int, len(leads))
	for _, lead := range leads {
		switch lead.TaskLifecycle {
		case domain.TaskCompleted:
			counts.Completed++
			ranks[lead.ID] = completedRank
		case domain.TaskOnHold:
			counts.OnHold++
			ranks[lead.ID] = heldRank
		default:
			counts.Active++
			current := facts[lead.ID]
			// A replacement session may have reached storage since the list read.
			if !current.CreatedAt.Equal(lead.CreatedAt) {
				current = domain.TaskOrderFacts{}
			}
			ready := s.sessionStatusReadiness(lead) == "ready"
			needsInput := lead.ProvisionState == domain.SessionProvisionFailed || ready && lead.Activity.State.NeedsInput()
			hasOutput := ready && lead.OutputType.HasArtifact() && lead.Activity.State == domain.ActivityIdle
			switch {
			case active[lead.ID] || lead.ProvisionState.IsProvisioning() || ready && lead.Activity.State == domain.ActivityActive:
				ranks[lead.ID] = workingRank
			case lead.TaskCostLimitReached || waiting[lead.ID] || current.AwaitingReview || current.QueueBlockerID != "" ||
				!current.CancelledRequest && (needsInput || hasOutput):
				ranks[lead.ID] = waitingRank
			default:
				ranks[lead.ID] = openRank
			}
		}
	}
	return ranks, counts
}

// listPageKey is a row's position in a paged list.
type listPageKey struct {
	rank      int
	project   domain.ProjectID
	pinned    bool
	updatedAt time.Time
	id        domain.SessionID
}

// before compares task priority (zero for legacy lists), then pinned rows
// first, then the most recently updated, then by id so the order is total and
// a cursor always resumes at one place. Desktop's archive orders by updatedAt
// too, so both apps list the archive the same way.
func (a listPageKey) before(b listPageKey) bool {
	if a.rank != b.rank {
		return a.rank < b.rank
	}
	if a.pinned != b.pinned {
		return a.pinned
	}
	if !a.updatedAt.Equal(b.updatedAt) {
		return a.updatedAt.After(b.updatedAt)
	}
	return a.id > b.id
}

// pageSessionRecords orders the rows, skips everything up to and including the
// cursor's row, and returns at most limit of them with the cursor for the rest.
// The cursor is a position rather than an offset, so rows added or removed
// between pages neither repeat nor go missing.
func pageSessionRecords(recs []domain.SessionRecord, after *listPageKey, limit int, ranks map[domain.SessionID]int) ([]domain.SessionRecord, string) {
	pageKeyOf := func(rec domain.SessionRecord) listPageKey {
		return listPageKey{rank: ranks[rec.ID], project: rec.ProjectID, pinned: rec.IsPinned, updatedAt: rec.UpdatedAt.UTC(), id: rec.ID}
	}
	sort.SliceStable(recs, func(i, j int) bool { return pageKeyOf(recs[i]).before(pageKeyOf(recs[j])) })
	if after != nil {
		start := sort.Search(len(recs), func(i int) bool { return after.before(pageKeyOf(recs[i])) })
		recs = recs[start:]
	}
	if len(recs) <= limit {
		return recs, ""
	}
	page := recs[:limit]
	return page, encodeSessionCursor(pageKeyOf(page[len(page)-1]))
}

func encodeSessionCursor(key listPageKey) string {
	pinned := "0"
	if key.pinned {
		pinned = "1"
	}
	value := pinned + "\n" + key.updatedAt.Format(time.RFC3339Nano) + "\n" + string(key.id)
	if key.rank != 0 {
		value = "tasks1\n" + string(key.project) + "\n" + strconv.Itoa(key.rank) + "\n" + value
	}
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

func decodeSessionCursor(raw string, filter ListFilter) (listPageKey, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return listPageKey{}, invalidSessionCursor()
	}
	value := string(decoded)
	rank := 0
	if filter.TaskOrder {
		var ok bool
		value, ok = strings.CutPrefix(value, "tasks1\n"+string(filter.ProjectID)+"\n")
		if !ok {
			return listPageKey{}, invalidSessionCursor()
		}
		var bucket string
		bucket, value, ok = strings.Cut(value, "\n")
		rank, err = strconv.Atoi(bucket)
		if !ok || err != nil || rank < workingRank || rank > completedRank {
			return listPageKey{}, invalidSessionCursor()
		}
	}
	parts := strings.SplitN(value, "\n", 3)
	if len(parts) != 3 || parts[2] == "" {
		return listPageKey{}, invalidSessionCursor()
	}
	pinned, err := strconv.ParseBool(parts[0])
	if err != nil {
		return listPageKey{}, invalidSessionCursor()
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, parts[1])
	if err != nil {
		return listPageKey{}, invalidSessionCursor()
	}
	return listPageKey{rank: rank, project: filter.ProjectID, pinned: pinned, updatedAt: updatedAt.UTC(), id: domain.SessionID(parts[2])}, nil
}

func invalidSessionCursor() error {
	return apierr.Invalid("INVALID_SESSION_CURSOR", "Session cursor is invalid", nil)
}
