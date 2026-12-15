package store_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func testGroup(t *testing.T, s *sqlite.Store, p domain.ProjectID, name string) domain.TaskGroupRef {
	t.Helper()
	g, err := s.CreateTaskGroup(t.Context(), p, name, name)
	if err != nil {
		t.Fatal(err)
	}
	return domain.TaskGroupRef{ID: g.ID, Revision: g.Revision}
}

func TestTaskGroupMembershipAndPreparedRelatedRoot(t *testing.T) {
	s, p := queueFixture(t)
	ctx := t.Context()
	a := testGroup(t, s, p, "Release")
	b := testGroup(t, s, p, "Design")
	root, err := s.CreateSession(ctx, sampleRecord(string(p)))
	if err != nil {
		t.Fatal(err)
	}
	prepared := sampleRecord(string(p))
	prepared.IsTaskPreparation = true
	prep, err := s.CreateSession(ctx, prepared)
	if err != nil {
		t.Fatal(err)
	}
	rec := sampleRecord(string(p))
	rec.InitialTaskGroup = &domain.TaskGroupLaunch{Group: a, IncludeTaskID: root.ID, IncludeTaskRevision: 1}
	if _, err := s.PromoteTaskPreparation(ctx, prep.ID, rec); !errors.Is(err, domain.ErrTaskGroupConflict) {
		t.Fatal(err)
	}
	rec.InitialTaskGroup.IncludeTaskRevision = 0
	ok, err := s.PromoteTaskPreparation(ctx, prep.ID, rec)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	rows, err := s.ListSessions(ctx, p)
	if err != nil || len(rows) != 2 {
		t.Fatal(len(rows), err)
	}
	for _, r := range rows {
		if r.TaskGroupID != a.ID || r.TaskGroupRevision != 1 || r.TaskParentID != "" {
			t.Fatal(r.ID, r.TaskGroupID)
		}
	}
	results := make(chan error, 2)
	for _, ref := range []domain.TaskGroupRef{b, {}} {
		go func() { results <- s.SetTaskGroup(ctx, p, root.ID, 1, ref) }()
	}
	x, y := <-results, <-results
	if (x == nil) == (y == nil) || !errors.Is(errors.Join(x, y), domain.ErrTaskGroupConflict) {
		t.Fatal(x, y)
	}
	if err = s.SetTaskGroup(ctx, p, root.ID, 2, b); err != nil {
		t.Fatal(err)
	}
	if err = s.SetTaskGroup(ctx, p, root.ID, 3, domain.TaskGroupRef{}); err != nil {
		t.Fatal(err)
	}
	if err = s.SetTaskGroup(ctx, p, root.ID, 0, b); !errors.Is(err, domain.ErrTaskGroupConflict) {
		t.Fatal("ABA", err)
	}
	seedProject(t, s, "other")
	foreign := testGroup(t, s, "other", "Release")
	if err = s.SetTaskGroup(ctx, p, root.ID, 4, foreign); !errors.Is(err, domain.ErrTaskGroupConflict) {
		t.Fatal(err)
	}
	if err = s.SetTaskGroup(ctx, "other", root.ID, 4, foreign); !errors.Is(err, domain.ErrTaskGroupConflict) {
		t.Fatal(err)
	}
	for _, kind := range []string{"standalone", "orchestrator", "helper"} {
		r := sampleRecord(string(p))
		switch kind {
		case "standalone":
			r.ProjectID = ""
		case "orchestrator":
			r.Kind = domain.KindOrchestrator
		case "helper":
			r.TaskParentID = root.ID
		}
		r.InitialTaskGroup = &domain.TaskGroupLaunch{Group: a}
		if _, err = s.CreateSession(ctx, r); !errors.Is(err, domain.ErrTaskGroupConflict) {
			t.Fatal(kind, err)
		}
	}
}

func TestTaskGroupQueueAdmissionAndReplay(t *testing.T) {
	s, p := queueFixture(t)
	ctx := t.Context()
	g := testGroup(t, s, p, "Feature")
	i := queueItem(t, s, p, "work", "lane-a")
	i.TaskGroupChange = &g
	i.Draft = true
	if err := s.EditWorkQueueItem(ctx, i); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTaskGroup(ctx, p, g); !errors.Is(err, domain.ErrTaskGroupInUse) {
		t.Fatal(err)
	}
	if _, err := s.RenameTaskGroup(ctx, p, g, "Next"); err != nil {
		t.Fatal(err)
	}
	i = readQueueItem(t, s, i.ID)
	i.Draft = false
	i.TaskGroupChange = &g
	if err := s.EditWorkQueueItem(ctx, i); !errors.Is(err, domain.ErrTaskGroupConflict) {
		t.Fatal(err)
	}
	i.TaskGroupChange = nil
	if err := s.EditWorkQueueItem(ctx, i); err != nil {
		t.Fatal(err)
	}
	enableQueue(t, s, p)
	claimed, ok, err := s.ClaimWorkQueueItem(ctx, p, "attempt", "dispatch", time.Now())
	if err != nil || !ok || claimed.TaskGroupID != g.ID {
		t.Fatal(ok, claimed.TaskGroupID, err)
	}
	rec := sampleRecord(string(p))
	rec.InitialTaskGroup = &domain.TaskGroupLaunch{Group: domain.TaskGroupRef{ID: claimed.TaskGroupID}, SavedAssignment: true}
	rec.ClientRequestID = domain.CoordinationWorkDeliveryID(domain.WorkQueueLeadRequestID(i.ID))
	rec.ClientRequestHash = "saved"
	root, fresh, err := s.CreateClientRequestSession(ctx, rec)
	if err != nil || !fresh || root.TaskGroupID != g.ID {
		t.Fatal(fresh, root.TaskGroupID, err)
	}
	if err := s.SetTaskGroup(ctx, p, root.ID, 1, domain.TaskGroupRef{}); err != nil {
		t.Fatal(err)
	}
	replay, fresh, err := s.CreateClientRequestSession(ctx, rec)
	if err != nil || fresh || replay.ID != root.ID || replay.TaskGroupID != "" {
		t.Fatal(fresh, replay.ID, replay.TaskGroupID, err)
	}
	g.Revision++
	if err := s.DeleteTaskGroup(ctx, p, g); !errors.Is(err, domain.ErrTaskGroupInUse) {
		t.Fatal(err)
	}
}

func TestTaskGroupDeleteRace(t *testing.T) {
	s, p := queueFixture(t)
	ctx := t.Context()
	for i := range 8 {
		id := fmt.Sprint(i)
		group := testGroup(t, s, p, id)
		result := make(chan error, 1)
		go func() { result <- s.DeleteTaskGroup(ctx, p, group) }()
		_, err := s.CreateWorkQueueItem(ctx, domain.WorkQueueItem{ID: id, ProjectID: p, CreationHash: id, LaneID: "lane-a", Prompt: "Plan", TaskGroupChange: &group, Settings: queueSettings(), CreatedAt: time.Now()})
		deleted := <-result
		if !(err == nil && errors.Is(deleted, domain.ErrTaskGroupInUse) || deleted == nil && errors.Is(err, domain.ErrTaskGroupConflict)) {
			t.Fatal(err, deleted)
		}
	}
}

func TestTaskGroupIndependentOwnersAndFeedback(t *testing.T) {
	s, p := queueFixture(t)
	ctx := t.Context()
	group := testGroup(t, s, p, "Ship")
	var owners []domain.SessionRecord
	for i := range 2 {
		rec := sampleRecord(string(p))
		rec.Metadata.WorkspacePath = t.TempDir()
		rec.Metadata.Branch = fmt.Sprintf("feature/%d", i)
		rec.InitialTaskGroup = &domain.TaskGroupLaunch{Group: group}
		owner, err := s.CreateSession(ctx, rec)
		if err != nil {
			t.Fatal(err)
		}
		owners = append(owners, owner)
		pr := domain.PullRequest{URL: fmt.Sprintf("https://github.com/o/r/pull/%d", i+1), Number: i + 1, SessionID: owner.ID, UpdatedAt: time.Now()}
		if _, err := s.ClaimPR(ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve, false); err != nil {
			t.Fatal(err)
		}
	}
	if owners[0].Metadata.WorkspacePath == owners[1].Metadata.WorkspacePath || owners[0].Metadata.Branch == owners[1].Metadata.Branch {
		t.Fatal("shared workspace")
	}
	if err := s.UpsertPRReviewComment(ctx, "https://github.com/o/r/pull/1", domain.PullRequestComment{ID: "c1", Body: "Please change API", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for i, owner := range owners {
		url := fmt.Sprintf("https://github.com/o/r/pull/%d", i+1)
		pr, ok, err := s.GetPR(ctx, url)
		if err != nil || !ok || pr.SessionID != owner.ID {
			t.Fatal(pr.SessionID, err)
		}
		comments, err := s.ListPRComments(ctx, url)
		if err != nil || len(comments) != 1-i {
			t.Fatal(comments, err)
		}
	}
	helper := sampleRecord(string(p))
	helper.Kind = domain.KindTaskAgent
	helper.TaskParentID = owners[0].ID
	helper.Metadata.WorkspacePath = owners[0].Metadata.WorkspacePath
	child, err := s.CreateSession(ctx, helper)
	if err != nil || child.TaskParentID != owners[0].ID || child.TaskGroupID != "" {
		t.Fatal(child.ID, err)
	}
	if err := s.SetTaskGroup(ctx, p, child.ID, 0, group); !errors.Is(err, domain.ErrTaskGroupConflict) {
		t.Fatal(err)
	}
}

func TestTaskGroupSeedRollbackRespectsManualEdits(t *testing.T) {
	s, project := queueFixture(t)
	ctx := t.Context()
	group := testGroup(t, s, project, "Feature")
	source, err := s.CreateSession(ctx, sampleRecord(string(project)))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskGroup(ctx, project, source.ID, 0, group); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskGroup(ctx, project, source.ID, 1, domain.TaskGroupRef{}); err != nil {
		t.Fatal(err)
	}
	seed := sampleRecord(string(project))
	seed.Metadata = domain.SessionMetadata{}
	seed.InitialTaskGroup = &domain.TaskGroupLaunch{Group: group, IncludeTaskID: source.ID, IncludeTaskRevision: 2}
	for attempt := 0; attempt < 3; attempt++ {
		row, err := s.CreateSession(ctx, seed)
		if err != nil {
			t.Fatal(err)
		}
		if attempt == 2 {
			// Explicitly leave and rejoin the same group while the seed is live.
			if err := s.SetTaskGroup(ctx, project, source.ID, 5, domain.TaskGroupRef{}); err != nil {
				t.Fatal(err)
			}
			if err := s.SetTaskGroup(ctx, project, source.ID, 6, group); err != nil {
				t.Fatal(err)
			}
		}
		if removed, err := s.DeleteSession(ctx, row.ID); err != nil || !removed {
			t.Fatal(removed, err)
		}
	}
	current, _, err := s.GetSession(ctx, source.ID)
	if err != nil || current.TaskGroupID != group.ID || current.TaskGroupRevision != 7 {
		t.Fatal(current.TaskGroupID, current.TaskGroupRevision, err)
	}
}
