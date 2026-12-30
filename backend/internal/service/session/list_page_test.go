package session

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// recordingStore notes which sessions a list read loaded PR facts for.
type recordingStore struct {
	*fakeStore
	prFactIDs     []domain.SessionID
	artifactReads int
}

func (r *recordingStore) ListSessionArtifactsForSessions(ctx context.Context, ids []domain.SessionID) (map[domain.SessionID][]domain.SessionArtifactRecord, error) {
	r.artifactReads++
	return r.fakeStore.ListSessionArtifactsForSessions(ctx, ids)
}

func TestListPageStandaloneChatBeforePaging(t *testing.T) {
	st := &recordingStore{fakeStore: newFakeStore()}
	for i := range 80 {
		id := domain.SessionID(fmt.Sprintf("p-%d", i))
		st.sessions[id] = domain.SessionRecord{ID: id, ProjectID: "p", Mode: domain.SessionModeChat, Kind: domain.KindWorker, IsPinned: true}
	}
	st.sessions["terminal"] = domain.SessionRecord{ID: "terminal", Kind: domain.KindWorker, Mode: domain.SessionModeTUI, IsPinned: true}
	st.sessions["other"] = archivedRecord("other", "p", time.Now())
	for _, id := range []domain.SessionID{"a", "b", "old"} {
		st.sessions[id] = domain.SessionRecord{ID: id, Kind: domain.KindWorker, Mode: domain.SessionModeChat,
			OutputType: domain.SessionOutputArtifact, IsTerminated: id == "old"}
	}
	svc := &Service{store: st}
	f := ListFilter{StandaloneChat: true, Compact: true, Kind: domain.KindWorker, Active: boolPtr(true), Limit: 1}
	for _, id := range []string{"b", "a", "old"} {
		if id == "old" {
			f.Active = boolPtr(false)
		}
		page, err := svc.ListPage(t.Context(), f)
		if err != nil || !reflect.DeepEqual(pageIDs(page), []string{id}) || (page.NextCursor != "") != (id == "b") {
			t.Fatalf("want %s, got %v, cursor %q, err %v", id, pageIDs(page), page.NextCursor, err)
		}
		if *f.Active && (page.Archived == nil || page.Archived.Total != 1 || page.Archived.ByProject[""] != 1) {
			t.Fatalf("archive = %+v", page.Archived)
		}
		if page.Sessions[0].OutputType != domain.SessionOutputArtifact || st.artifactReads != 0 {
			t.Fatal("compact list inspected or reclassified artifacts")
		}
		f.Cursor = page.NextCursor
	}
	if !reflect.DeepEqual(st.prFactIDs, []domain.SessionID{"b", "a", "old"}) {
		t.Fatalf("unexpected fact reads %v", st.prFactIDs)
	}
	if _, err := svc.ListPage(t.Context(), ListFilter{Kind: domain.KindWorker}); err != nil || st.artifactReads != 1 {
		t.Fatalf("ordinary list artifact reads = %d, err %v", st.artifactReads, err)
	}
}

func (r *recordingStore) ListPRFactsForSessions(ctx context.Context, ids []domain.SessionID) (map[domain.SessionID][]domain.PRFacts, error) {
	r.prFactIDs = append(r.prFactIDs, ids...)
	return r.fakeStore.ListPRFactsForSessions(ctx, ids)
}

func archivedRecord(id string, project domain.ProjectID, updated time.Time) domain.SessionRecord {
	return domain.SessionRecord{ID: domain.SessionID(id), ProjectID: project, Kind: domain.KindWorker, IsTerminated: true, CreatedAt: updated, UpdatedAt: updated}
}

func pageIDs(page ListPage) []string {
	out := make([]string, 0, len(page.Sessions))
	for _, sess := range page.Sessions {
		out = append(out, string(sess.ID))
	}
	return out
}

func boolPtr(v bool) *bool { return &v }

// The archive pages pinned first, then most recently updated (desktop's
// archive order), with the id breaking ties, whatever order the store returns.
func TestListPageOrdersTheArchiveAndResumesAfterTheCursor(t *testing.T) {
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	st := newFakeStore()
	for i := 1; i <= 7; i++ {
		rec := archivedRecord(fmt.Sprintf("a-%d", i), "ao", base.Add(time.Duration(i)*time.Hour))
		st.sessions[rec.ID] = rec
	}
	tie := archivedRecord("a-9", "ao", base.Add(4*time.Hour)) // same updatedAt as a-4
	st.sessions[tie.ID] = tie
	pinned := archivedRecord("a-0", "ao", base)
	pinned.IsPinned = true
	st.sessions[pinned.ID] = pinned
	st.sessions["live"] = domain.SessionRecord{ID: "live", ProjectID: "ao", Kind: domain.KindWorker}

	svc := &Service{store: st}
	filter := ListFilter{Active: boolPtr(false), Limit: 4}
	var got []string
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("cursor never ran out")
		}
		page, err := svc.ListPage(context.Background(), filter)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Sessions) > filter.Limit {
			t.Fatalf("page of %d, limit %d", len(page.Sessions), filter.Limit)
		}
		got = append(got, pageIDs(page)...)
		if page.NextCursor == "" {
			break
		}
		filter.Cursor = page.NextCursor
	}
	want := []string{"a-0", "a-7", "a-6", "a-5", "a-9", "a-4", "a-3", "a-2", "a-1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("archive order = %v, want %v", got, want)
	}
}

// A cursor is a position, not an offset: a session archived between two page
// reads lands at the top and neither repeats nor pushes a row out of page two.
func TestListPageCursorSurvivesNewArchiveRowsBetweenPages(t *testing.T) {
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	st := newFakeStore()
	for i := 1; i <= 4; i++ {
		rec := archivedRecord(fmt.Sprintf("a-%d", i), "ao", base.Add(time.Duration(i)*time.Hour))
		st.sessions[rec.ID] = rec
	}
	svc := &Service{store: st}
	first, err := svc.ListPage(context.Background(), ListFilter{Active: boolPtr(false), Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	newest := archivedRecord("a-new", "ao", base.Add(10*time.Hour))
	st.sessions[newest.ID] = newest
	second, err := svc.ListPage(context.Background(), ListFilter{Active: boolPtr(false), Limit: 2, Cursor: first.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := pageIDs(first), []string{"a-4", "a-3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("first page = %v, want %v", got, want)
	}
	if got, want := pageIDs(second), []string{"a-2", "a-1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("second page = %v, want %v", got, want)
	}
	if second.NextCursor != "" {
		t.Fatalf("last page cursor = %q, want none", second.NextCursor)
	}
}

// Paging happens before the read model is built, so a page of a big archive
// loads PR facts for that page only.
func TestListPageLoadsFactsForThePageOnly(t *testing.T) {
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	st := &recordingStore{fakeStore: newFakeStore()}
	for i := 1; i <= 60; i++ {
		rec := archivedRecord(fmt.Sprintf("a-%02d", i), "ao", base.Add(time.Duration(i)*time.Minute))
		st.sessions[rec.ID] = rec
	}
	page, err := (&Service{store: st}).ListPage(context.Background(), ListFilter{Active: boolPtr(false), Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Sessions) != 5 || len(st.prFactIDs) != 5 {
		t.Fatalf("page %d sessions, PR facts loaded for %d; want 5 and 5", len(page.Sessions), len(st.prFactIDs))
	}
}

// The live list says how big the archive it left out is, per project and
// under the same kind filter, so a phone can show Archive's count without
// downloading it.
func TestListPageSummarisesTheArchiveBehindAnActiveList(t *testing.T) {
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	st := newFakeStore()
	st.sessions["live"] = domain.SessionRecord{ID: "live", ProjectID: "ao", Kind: domain.KindWorker}
	st.sessions["legacy-live"] = domain.SessionRecord{ID: "legacy-live", ProjectID: "ao"} // written before kinds
	st.sessions["ao-1"] = archivedRecord("ao-1", "ao", now)
	st.sessions["ao-2"] = archivedRecord("ao-2", "ao", now)
	st.sessions["web-1"] = archivedRecord("web-1", "web", now)
	st.sessions["solo"] = archivedRecord("solo", "", now)
	orch := archivedRecord("ao-orch", "ao", now)
	orch.Kind = domain.KindOrchestrator
	st.sessions[orch.ID] = orch
	st.sessions["prep"] = domain.SessionRecord{ID: "prep", ProjectID: "ao", Kind: domain.KindWorker, IsTerminated: true, IsTaskPreparation: true}
	svc := &Service{store: st}

	page, err := svc.ListPage(context.Background(), ListFilter{Active: boolPtr(true), Kind: domain.KindWorker})
	if err != nil {
		t.Fatal(err)
	}
	ids := pageIDs(page)
	if len(ids) != 2 {
		t.Fatalf("live workers = %v, want live and legacy-live", ids)
	}
	want := &ArchiveSummary{Total: 4, ByProject: map[domain.ProjectID]int{"ao": 2, "web": 1, "": 1}}
	if !reflect.DeepEqual(page.Archived, want) {
		t.Fatalf("archive summary = %+v, want %+v", page.Archived, want)
	}

	scoped, err := svc.ListPage(context.Background(), ListFilter{ProjectID: "web", Active: boolPtr(true), Kind: domain.KindWorker})
	if err != nil {
		t.Fatal(err)
	}
	if scoped.Archived == nil || scoped.Archived.Total != 1 {
		t.Fatalf("project-scoped summary = %+v, want total 1", scoped.Archived)
	}

	for _, filter := range []ListFilter{{}, {Active: boolPtr(false)}} {
		page, err := svc.ListPage(context.Background(), filter)
		if err != nil {
			t.Fatal(err)
		}
		if page.Archived != nil {
			t.Fatalf("filter %+v reported an archive summary %+v", filter, page.Archived)
		}
	}
}

func TestListPageRejectsBadPagingInput(t *testing.T) {
	svc := &Service{store: newFakeStore()}
	cursor := encodeSessionCursor(listPageKey{id: "a-1", updatedAt: time.Now().UTC()})
	for name, filter := range map[string]ListFilter{
		"garbage cursor":       {Limit: 10, Cursor: "%%%"},
		"cursor without id":    {Limit: 10, Cursor: "MAoyMDI2LTEwLTAxVDAwOjAwOjAwWgo"},
		"cursor without limit": {Cursor: cursor},
		"limit too large":      {Limit: MaxListLimit + 1},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.ListPage(context.Background(), filter)
			var apiErr *apierr.Error
			if !errors.As(err, &apiErr) || apiErr.Kind != apierr.KindInvalid {
				t.Fatalf("err = %v, want an invalid-input error", err)
			}
		})
	}
}

// An unpaged list is unchanged: every match, no cursor.
func TestListWithoutLimitReturnsEveryMatch(t *testing.T) {
	st := newFakeStore()
	for i := 0; i < MaxListLimit+5; i++ {
		rec := archivedRecord(fmt.Sprintf("a-%03d", i), "ao", time.Now())
		st.sessions[rec.ID] = rec
	}
	page, err := (&Service{store: st}).ListPage(context.Background(), ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Sessions) != MaxListLimit+5 || page.NextCursor != "" {
		t.Fatalf("unpaged list = %d sessions, cursor %q", len(page.Sessions), page.NextCursor)
	}
}

func (f *fakeStore) ListTaskOrderFacts(_ context.Context, project domain.ProjectID) (map[domain.SessionID]domain.TaskOrderFacts, error) {
	out := map[domain.SessionID]domain.TaskOrderFacts{}
	for id, pr := range f.pr {
		if f.sessions[id].ProjectID == project && !pr.Merged && !pr.Closed && !pr.Draft {
			out[id] = domain.TaskOrderFacts{CreatedAt: f.sessions[id].CreatedAt, AwaitingReview: true}
		}
	}
	return out, nil
}

func TestListPageProjectTaskOrder(t *testing.T) {
	st := &recordingStore{fakeStore: newFakeStore()}
	svc := &Service{store: st}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	add := func(rec domain.SessionRecord) {
		rec.ProjectID = "lab"
		rec.Kind = domain.KindWorker
		rec.CreatedAt = now
		if rec.UpdatedAt.IsZero() {
			rec.UpdatedAt = now
		}
		st.sessions[rec.ID] = rec
	}
	for i := range 81 {
		add(domain.SessionRecord{ID: domain.SessionID(fmt.Sprintf("done-%02d", i)), TaskLifecycle: domain.TaskCompleted, IsPinned: i == 0, UpdatedAt: now.Add(time.Hour)})
	}
	add(domain.SessionRecord{ID: "parent"})
	add(domain.SessionRecord{ID: "child", TaskParentID: "parent", Activity: domain.Activity{State: domain.ActivityActive}})
	add(domain.SessionRecord{ID: "starting", ProvisionState: domain.SessionProvisionProvisioning})
	add(domain.SessionRecord{ID: "playing", Activity: domain.Activity{State: domain.ActivityActive}, IsPinned: true})
	add(domain.SessionRecord{ID: "waiting", Activity: domain.Activity{State: domain.ActivityWaitingInput}})
	add(domain.SessionRecord{ID: "artifact", OutputType: domain.SessionOutputArtifact, Activity: domain.Activity{State: domain.ActivityIdle}})
	add(domain.SessionRecord{ID: "review"})
	st.pr["review"] = domain.PRFacts{URL: "open"}
	add(domain.SessionRecord{ID: "unknown", IsPinned: true})
	st.pr["unknown"] = domain.PRFacts{URL: "merged", Merged: true}
	add(domain.SessionRecord{ID: "hold", TaskLifecycle: domain.TaskOnHold, Activity: domain.Activity{State: domain.ActivityActive}})
	add(domain.SessionRecord{ID: "archive", IsTerminated: true})
	filter := ListFilter{ProjectID: "lab", Kind: domain.KindWorker, Active: boolPtr(true), Limit: 40, TaskOrder: true}
	read := func(f ListFilter) ListPage {
		t.Helper()
		page, err := svc.ListPage(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	first := read(filter)
	want := []string{"playing", "starting", "parent", "waiting", "review", "artifact", "unknown", "hold", "done-00", "done-80"}
	if len(first.Sessions) != 40 || len(st.prFactIDs) != 40 || !reflect.DeepEqual(pageIDs(first)[:len(want)], want) || !first.Sessions[2].HasActiveTaskAgent {
		t.Fatalf("first page %v, enriched %d", pageIDs(first), len(st.prFactIDs))
	}
	if first.Archived.Total != 1 || *first.TaskCounts != (TaskCounts{Active: 7, OnHold: 1, Completed: 81}) {
		t.Fatalf("counts %+v archive %+v", first.TaskCounts, first.Archived)
	}
	seen := map[string]bool{}
	for page := first; ; page = read(filter) {
		for _, id := range pageIDs(page) {
			if seen[id] || id == "child" || id == "archive" {
				t.Fatalf("unexpected %s", id)
			}
			seen[id] = true
		}
		filter.Cursor = page.NextCursor
		if filter.Cursor == "" {
			break
		}
	}
	if len(seen) != 89 {
		t.Fatal(len(seen))
	}
	legacy := filter
	legacy.TaskOrder = false
	old := read(legacy)
	if pageIDs(old)[0] != "done-00" || old.TaskCounts != nil {
		t.Fatalf("legacy %v", pageIDs(old))
	}
	other := filter
	other.ProjectID = "other"
	for _, f := range []ListFilter{legacy, other, filter} {
		f.Cursor = first.NextCursor
		if f.TaskOrder && f.ProjectID == "lab" {
			f.Cursor = old.NextCursor
		}
		if _, err := svc.ListPage(t.Context(), f); err == nil {
			t.Fatal("accepted incompatible cursor")
		}
	}
	add(domain.SessionRecord{ID: "done-01", Activity: domain.Activity{State: domain.ActivityActive}, UpdatedAt: now.Add(2 * time.Hour)})
	if got := pageIDs(read(filter)); got[1] != "done-01" {
		t.Fatalf("refresh %v", got)
	}
}
