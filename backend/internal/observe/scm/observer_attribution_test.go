package scm

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

// Model real conditional requests: an acknowledged ETag returns 304, and an
// incremental cursor excludes PRs last updated before it.
type discoveryRecoveryProvider struct {
	*fakeProvider
	listedAfter []time.Time
	guardETags  []string
}

func (p *discoveryRecoveryProvider) RepoPRListGuard(_ context.Context, _ ports.SCMRepo, etag string) (ports.SCMGuardResult, error) {
	p.guardETags = append(p.guardETags, etag)
	return ports.SCMGuardResult{ETag: "v2", NotModified: etag == "v2"}, nil
}

func (p *discoveryRecoveryProvider) ListPRsByRepo(ctx context.Context, repo ports.SCMRepo, after time.Time) ([]ports.SCMPRObservation, error) {
	p.listedAfter = append(p.listedAfter, after)
	prs, err := p.fakeProvider.ListPRsByRepo(ctx, repo, after)
	var out []ports.SCMPRObservation
	for _, pr := range prs {
		if after.IsZero() || !pr.UpdatedAtProvider.Before(after) {
			out = append(out, pr)
		}
	}
	return out, err
}

func TestPoll_IdentityRecoveryRetriesMissedDiscoveries(t *testing.T) {
	for _, initialETag := range []string{"", "v1", "v2"} {
		t.Run("initial ETag="+initialETag, func(t *testing.T) {
			store := testStoreWithSession()
			store.prs["p-1"] = []domain.PullRequest{knownPR(1)}
			now := time.Unix(1_800_000_000, 0).UTC()
			existing := testObs(1)
			existing.PR.Merged, existing.PR.State = true, "merged"
			missed := testObs(2)
			missed.PR.Author, missed.PR.HeadRepo = "alice", "o/r"
			missed.PR.UpdatedAtProvider = now.Add(-2 * time.Hour)
			provider := &discoveryRecoveryProvider{fakeProvider: &fakeProvider{
				identityErr:  errors.New("identity temporarily unavailable"),
				openPRs:      map[string][]ports.SCMPRObservation{prKey(testRepo, 0): {missed.PR}},
				observations: map[string]ports.SCMObservation{prKey(testRepo, 1): existing, prKey(testRepo, 2): missed},
			}}
			obs := New(provider, store, &fakeLifecycle{}, Config{Logger: quietSlog(), Clock: func() time.Time { return now }, ScopedIdentityResolver: provider})
			key := prKey(testRepo, 0)
			if initialETag != "" {
				obs.cacheSetString(obs.Cache.RepoPRListETag, &obs.Cache.repoOrder, key, initialETag)
				obs.Cache.LastSyncCursor[key] = now.Add(-time.Hour)
			}
			if err := obs.Poll(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(store.writes) == 0 || !store.writes[0].pr.Merged {
				t.Fatal("existing PR did not refresh during identity outage")
			}
			if obs.Cache.RepoPRListETag[key] != "" || !obs.Cache.LastSyncCursor[key].IsZero() {
				t.Fatal("successful existing PR refresh acknowledged incomplete discovery")
			}
			now = now.Add(time.Hour) // beyond the five-minute overlap
			provider.identityErr = nil
			provider.identity = ports.SCMIdentity{Login: "alice", Human: true}
			if err := obs.Poll(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(provider.listedAfter) != 1 || !provider.listedAfter[0].IsZero() || provider.guardETags[1] != "" {
				t.Fatalf("recovery did not retry full listing: cursors=%v etags=%v", provider.listedAfter, provider.guardETags)
			}
			found := false
			for _, write := range store.writes {
				if write.pr.Number == 2 {
					found = true
				}
			}
			if !found {
				t.Fatal("missed PR was not discovered after identity recovered")
			}
			if obs.Cache.RepoPRListETag[key] != "v2" || !obs.Cache.LastSyncCursor[key].Equal(now) {
				t.Fatal("successful recovery did not advance discovery cache")
			}
		})
	}
}

func TestPoll_ExistingAndExplicitAttachmentsStayStable(t *testing.T) {
	ctx := context.Background()
	store := sqlitetest.MustOpen(t)
	now := time.Unix(1_800_000_000, 0).UTC()
	if err := store.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RepoOriginURL: "https://github.com/o/r.git", RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	owner, err := store.CreateSession(ctx, domain.SessionRecord{
		ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex,
		Activity:  domain.Activity{State: domain.ActivityActive, LastActivityAt: now},
		Metadata:  domain.SessionMetadata{Branch: "feat/root", WorkspacePath: t.TempDir()},
		CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	// An older association no longer matches the owner's namespace. A second
	// session now exactly matches both branches; discovery must not take over.
	other := owner
	other.ID = ""
	other.Metadata.Branch = "renamed"
	other, err = store.CreateSession(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	pr := domain.PullRequest{URL: "https://github.com/o/r/pull/1", SessionID: owner.ID, Number: 1, Provider: "github", Host: "github.com", Repo: "o/r", SourceBranch: "feat/child", Author: "former-account", UpdatedAt: now}
	if err := store.WriteSCMObservation(ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
		t.Fatal(err)
	}
	pr.URL, pr.Number = "https://github.com/o/r/pull/2", 2
	pr.Author = "someone-else"
	if _, err := store.ClaimPR(ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve, false); err != nil {
		t.Fatal(err)
	}
	for i, identity := range []ports.SCMIdentity{{Login: "original", Human: true}, {Login: "new-account", Human: true}, {}, {Login: "bot", Human: false}} {
		now = now.Add(time.Hour)
		provider := &fakeProvider{identity: identity, observations: map[string]ports.SCMObservation{}, openPRs: map[string][]ports.SCMPRObservation{}}
		for _, num := range []int{1, 2} {
			observed := testObs(num)
			observed.PR.SourceBranch, observed.PR.HeadRepo = "renamed", "o/r"
			observed.PR.Author = "new-account"
			observed.PR.Title = now.String()
			observed.Review.Decision = "approved"
			if i == 3 {
				observed.PR.Merged, observed.PR.State = true, "merged"
			}
			provider.observations[prKey(testRepo, num)] = observed
			if !observed.PR.Merged {
				provider.openPRs[prKey(testRepo, 0)] = append(provider.openPRs[prKey(testRepo, 0)], observed.PR)
			}
		}
		// Recreate the observer to prove ownership is durable, not cache state.
		obs := New(provider, store, nil, Config{Logger: quietSlog(), Clock: func() time.Time { return now }, ScopedIdentityResolver: provider})
		if err := obs.Poll(ctx); err != nil {
			t.Fatal(err)
		}
		got, err := store.ListPRsBySession(ctx, owner.ID)
		if err != nil || len(got) != 2 {
			t.Fatalf("attachments changed: %+v, %v", got, err)
		}
		for _, attached := range got {
			if attached.SourceBranch != "renamed" || attached.CI != domain.CIPassing || attached.Merged != (i == 3) || attached.Title != now.String() || attached.Review != domain.ReviewApproved {
				t.Fatalf("existing attachment failed to refresh: %+v", attached)
			}
		}
		if got, err := store.ListPRsBySession(ctx, other.ID); err != nil || len(got) != 0 {
			t.Fatalf("attachment reassigned to matching session: %+v, %v", got, err)
		}
	}
}

func TestPoll_TaskRecoveryDoesNotBlockUnrelatedPRRefresh(t *testing.T) {
	store := sqlitetest.MustOpen(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	now := time.Now().UTC()
	repo := t.TempDir()
	worktree := filepath.Join(t.TempDir(), "task")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-b", "main")
	git("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "initial")
	git("worktree", "add", "-b", "feat/task", worktree)
	if err := store.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: repo, RepoOriginURL: "https://github.com/o/r.git", RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	var sessions []domain.SessionRecord
	provider := &fakeProvider{observations: map[string]ports.SCMObservation{}}
	for _, num := range []int{1, 2} {
		rec, err := store.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{Branch: "feat/task", WorkspacePath: worktree, DiffBaseRef: "main"}, Activity: domain.Activity{State: domain.ActivityActive, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, rec)
		observed := testObs(num)
		observed.PR.Title = "refreshed"
		provider.observations[prKey(testRepo, num)] = observed
		pr := domain.PullRequest{URL: observed.PR.URL, SessionID: rec.ID, Number: num, Provider: "github", Host: "github.com", Repo: "o/r", Title: "original", UpdatedAt: now}
		if err := store.WriteSCMObservation(ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
			t.Fatal(err)
		}
	}
	task, _, err := store.GetTaskWorkflow(ctx, sessions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	op, _, err := store.BeginTaskOperation(ctx, task.TaskID, "interrupted-stop", domain.TaskStopAndArchive, "", task.Revision, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []domain.TaskOperationPhase{domain.TaskOperationDraining, domain.TaskOperationStopping, domain.TaskOperationRecovery} {
		op, err = store.AdvanceTaskOperation(ctx, op.ID, op.Revision, phase, "shutdown uncertain", now)
		if err != nil {
			t.Fatal(err)
		}
	}
	observer := New(provider, store, nil, Config{BranchStates: sessionsvc.NewWithDeps(sessionsvc.Deps{Store: store}), Logger: quietSlog(), Clock: func() time.Time { return now.Add(time.Minute) }})
	if err := observer.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if err := ctx.Err(); err != nil {
		t.Fatalf("one task stalled the poll: %v", err)
	}
	for i, rec := range sessions {
		fresh, found, err := store.GetSession(ctx, rec.ID)
		if err != nil || !found {
			t.Fatalf("session: %v %v", found, err)
		}
		if (fresh.BranchState != nil) != (i == 1) {
			t.Fatalf("task %s branch observation: %+v", rec.ID, fresh.BranchState)
		}
		prs, err := store.ListPRsBySession(ctx, rec.ID)
		if err != nil || len(prs) != 1 {
			t.Fatalf("PRs: %+v %v", prs, err)
		}
		want := "original"
		if i == 1 {
			want = "refreshed"
		}
		if prs[0].Title != want {
			t.Fatalf("task %s title = %q, want %q", rec.ID, prs[0].Title, want)
		}
	}
}

// A paused input must not block refresh of another PR. Planning retains
// bounded archive admission. An unbound Implementation waits for adoption.
func TestPoll_AutomaticArchiveBoundsRootAdmissionAndRefreshesOtherPR(t *testing.T) {
	t.Run("Planning", func(t *testing.T) { checkArchiveAdmission(t, domain.TaskPlanning) })
	t.Run("unbound Implementation", func(t *testing.T) { checkArchiveAdmission(t, "") })
}

type unexpectedArchive struct{ t *testing.T }

func (a unexpectedArchive) ArchiveCompletedDelivery(_ context.Context, id domain.SessionID) (bool, error) {
	a.t.Errorf("SCM attempted to archive unbound Implementation %s", id)
	return false, nil
}

func checkArchiveAdmission(t *testing.T, taskType domain.TaskType) {
	t.Helper()
	store := sqlitetest.MustOpen(t)
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	now := time.Now().UTC()
	if err := store.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RepoOriginURL: "https://github.com/o/r.git", RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	root, err := store.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, TaskType: taskType, TerminateOnPRMerge: true, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir(), Branch: "feat"}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityActive, LastActivityAt: now}, Metadata: domain.SessionMetadata{Branch: "feat"}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	provider := &fakeProvider{observations: map[string]ports.SCMObservation{}}
	for i, r := range []domain.SessionRecord{root, other} {
		obs := testObs(i + 1)
		obs.PR.Title = "refreshed"
		if i == 0 {
			obs.PR.Merged = true
			obs.PR.State = "merged"
			obs.PR.MergedAtProvider = now
		}
		provider.observations[prKey(testRepo, i+1)] = obs
		pr := domain.PullRequest{URL: obs.PR.URL, SessionID: r.ID, Number: i + 1, Provider: "github", Host: "github.com", Repo: "o/r", Title: "original", UpdatedAt: now}
		if err := store.WriteSCMObservation(ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
			t.Fatal(err)
		}
	}
	life := lifecycle.New(store, nil)
	manager := sessionmanager.New(sessionmanager.Deps{Store: store, Lifecycle: life, DataDir: t.TempDir()})
	if taskType == domain.TaskPlanning {
		life.SetCompletionTerminator(manager)
	} else {
		life.SetCompletionTerminator(unexpectedArchive{t})
	}
	release, ok := manager.AcquireSessionInput(root.ID)
	if !ok {
		t.Fatal("could not admit initial input")
	}
	defer release()
	observer := New(provider, store, life, Config{Logger: quietSlog(), Clock: func() time.Time { return now.Add(time.Minute) }})
	started := time.Now()
	if err := observer.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if taskType == domain.TaskPlanning && time.Since(started) < 29*time.Second {
		t.Fatal("test did not reach the blocked root admission")
	}
	if err := ctx.Err(); err != nil {
		t.Fatalf("busy task pinned the poll: %v", err)
	}
	prs, err := store.ListPRsBySession(ctx, other.ID)
	if err != nil || len(prs) != 1 || prs[0].Title != "refreshed" {
		t.Fatalf("unrelated PR not refreshed: %+v %v", prs, err)
	}
	observed, err := store.ListPRsBySession(ctx, root.ID)
	if err != nil || len(observed) != 1 || !observed[0].Merged {
		t.Fatalf("missing merge: %+v %v", observed, err)
	}
	task, _, err := store.GetTaskWorkflow(ctx, root.ID)
	if err != nil || task.Operation != nil || task.Lifecycle != domain.TaskOpen {
		t.Fatalf("observer changed task: %+v %v", task, err)
	}
}
