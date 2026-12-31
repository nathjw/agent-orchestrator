package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
)

type workspaceClaimStore struct {
	*fakeStore
	repos         []domain.WorkspaceRepoRecord
	err           error
	listedProject string
}

func (s *workspaceClaimStore) ListWorkspaceRepos(_ context.Context, projectID string) ([]domain.WorkspaceRepoRecord, error) {
	s.listedProject = projectID
	return s.repos, s.err
}

func TestClaimPRWorkspaceRepositories(t *testing.T) {
	transferred := ports.GitHubRepository{ID: 42, FullName: "new/web"}
	for _, root := range []string{"", "https://github.com/acme/parent.git"} {
		for _, tc := range []struct {
			name, ref, wantRepo string
			wantErr             error
		}{
			{"first child", "https://github.com/acme/api/pull/7", "acme/api", nil},
			{"second child", "https://github.com/acme/web/pull/7", "acme/web", nil},
			{"transferred child", "https://github.com/new/web/pull/7", "new/web", nil},
			{"nested GitLab child", "https://gitlab.example.com:8443/group/sub/api/-/merge_requests/7", "group/sub/api", nil},
			{"same name different ID", "https://github.com/other/web/pull/7", "", ErrProjectMismatch},
			{"unknown repo", "https://github.com/other/api/pull/7", "", ErrProjectMismatch},
			{"other GitHub host", "https://example.ghe.io/new/web/pull/7", "", ErrProjectMismatch},
			{"different host", "https://gitlab.other.com:8443/group/sub/api/-/merge_requests/7", "", ErrProjectMismatch},
			{"different port", "https://gitlab.example.com/group/sub/api/-/merge_requests/7", "", ErrProjectMismatch},
			{"different namespace", "https://gitlab.example.com:8443/other/sub/api/-/merge_requests/7", "", ErrProjectMismatch},
			{"different provider", "https://gitlab.com/acme/api/-/merge_requests/7", "", ErrProjectMismatch},
			{"invalid PR URL", "https://github.com/acme/api/-/merge_requests/7", "", ErrInvalidPRRef},
		} {
			t.Run(root+"/"+tc.name, func(t *testing.T) {
				st := &workspaceClaimStore{fakeStore: newFakeStore(), repos: []domain.WorkspaceRepoRecord{
					{RepoOriginURL: ""}, {RepoOriginURL: "/local/repo"},
					{RepoOriginURL: "git@github.com:Acme/API.git"},
					{RepoOriginURL: "https://github.com/acme/web.git"},
					{RepoOriginURL: "ssh://git@gitlab.example.com:8443/group/sub/api.git"},
				}}
				st.projects["ws"] = domain.ProjectRecord{ID: "ws", Kind: domain.ProjectKindWorkspace, RepoOriginURL: root}
				st.sessions["ws-1"] = domain.SessionRecord{ID: "ws-1", ProjectID: "ws", Kind: domain.KindWorker, Metadata: domain.SessionMetadata{WorkspacePath: "/ws", Branch: "ao/ws-1-2"}}
				scm, claimer := &claimTargetSCM{}, &fakePRClaimer{}
				svc := NewWithDeps(Deps{Store: st, SCM: scm, PRClaimer: claimer})
				resolver := &fakeGitHubRepos{repos: map[string]ports.GitHubRepository{
					"acme/api":  {ID: 1, FullName: "acme/api"},
					"acme/web":  transferred,
					"new/web":   transferred,
					"other/web": {ID: 99, FullName: "other/web"},
				}}
				svc.SetGitHubRepositoryResolver(resolver)
				_, err := svc.ClaimPR(context.Background(), "ws-1", tc.ref, ClaimPROptions{})
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ClaimPR error = %v, want %v", err, tc.wantErr)
				}
				if tc.wantErr != nil {
					if len(scm.refs) != 0 || claimer.called {
						t.Fatal("rejected claim reached SCM or storage")
					}
					return
				}
				if tc.wantRepo != transferred.FullName && len(resolver.lookups) != 0 {
					t.Fatalf("exact workspace match triggered lookups: %v", resolver.lookups)
				}
				if st.listedProject != "ws" || len(scm.refs) != 1 || scm.refs[0].Repo.Repo != tc.wantRepo {
					t.Fatalf("project = %q, fetched refs = %+v", st.listedProject, scm.refs)
				}
				if !claimer.called || claimer.gotPR.SessionID != "ws-1" || claimer.gotPR.Repo != tc.wantRepo {
					t.Fatalf("claimed PR = %+v", claimer.gotPR)
				}
			})
		}
	}
}

func transferredWorkspaceChild(t *testing.T, alias string) (*sqlite.Store, *Service) {
	t.Helper()
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	project := domain.ProjectRecord{ID: "ws", Path: t.TempDir(), Kind: domain.ProjectKindWorkspace, RegisteredAt: now}
	// The remote's casing need not match GitHub's spelling of the old PR URL.
	repos := []domain.WorkspaceRepoRecord{{Name: "web", RelativePath: "web", RepoOriginURL: "git@github.com:Acme/Web.git", RegisteredAt: now}}
	if err := st.UpsertWorkspaceProject(t.Context(), project, repos); err != nil {
		t.Fatal(err)
	}
	scm := fakeSCM{obs: ports.SCMObservation{
		Fetched: true, Provider: "github", Host: "github.com", Repo: "new/web",
		PR: ports.SCMPRObservation{Number: 7, URL: "https://github.com/new/web/pull/7", URLAlias: alias, ProviderID: "PR_web_7", HeadSHA: "head"},
	}}
	svc := NewWithDeps(Deps{Store: st, SCM: scm})
	svc.SetGitHubRepositoryResolver(&fakeGitHubRepos{repos: map[string]ports.GitHubRepository{
		"acme/web": {ID: 42, FullName: "new/web"},
		"new/web":  {ID: 42, FullName: "new/web"},
	}})
	return st, svc
}

func TestClaimPRTransferredWorkspaceChildPreservesActiveOwner(t *testing.T) {
	const oldURL = "https://github.com/acme/web/pull/7"
	const newURL = "https://github.com/new/web/pull/7"
	const mixedCaseURL = "https://github.com/New/Web/pull/7"
	for _, tc := range []struct {
		name, ref, storedID, alias string
		distinct                   bool
	}{
		{"new URL with same PR ID", newURL, "PR_web_7", "", false},
		{"redirected URL with no stored ID", oldURL, "", oldURL, false},
		{"new URL with no stored ID or redirect", newURL, "", "", false},
		{"new URL with a case-only redirect", mixedCaseURL, "", mixedCaseURL, false},
		{"new URL with different PR ID", newURL, "PR_other", "", true},
		{"redirected URL with different PR ID", oldURL, "PR_other", oldURL, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			st, svc := transferredWorkspaceChild(t, tc.alias)
			now := time.Now().UTC()
			create := func() domain.SessionID {
				rec, err := st.CreateSession(ctx, domain.SessionRecord{
					ProjectID: "ws", Kind: domain.KindWorker, CreatedAt: now, UpdatedAt: now,
					Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()},
				})
				if err != nil {
					t.Fatal(err)
				}
				return rec.ID
			}
			owner, claimant := create(), create()
			// The observer has not yet refreshed the original owner's PR after the transfer.
			checks := []domain.PullRequestCheck{{Name: "build", CommitHash: "before", Status: domain.PRCheckPassed, CreatedAt: now}}
			if err := st.WriteSCMObservation(ctx, domain.PullRequest{
				URL: oldURL, SessionID: owner, Number: 7, Provider: "github", Host: "github.com",
				Repo: "acme/web", ProviderID: tc.storedID, UpdatedAt: now,
			}, checks, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
				t.Fatal(err)
			}
			_, err := svc.ClaimPR(ctx, claimant, tc.ref, ClaimPROptions{AllowTakeover: false})
			if tc.distinct {
				if err != nil {
					t.Fatalf("claim of distinct PR failed: %v", err)
				}
				if old, ok, err := st.GetPR(ctx, oldURL); err != nil || !ok || old.URL != oldURL || old.SessionID != owner || old.ProviderID != tc.storedID {
					t.Fatalf("conflicting PR was replaced or aliased: %+v, err = %v", old, err)
				}
				if current, ok, err := st.GetPR(ctx, newURL); err != nil || !ok || current.SessionID != claimant || current.ProviderID != "PR_web_7" {
					t.Fatalf("current PR = %+v, err = %v", current, err)
				}
				return
			}
			if !errors.Is(err, ports.ErrPRClaimedByActiveSession) {
				t.Fatalf("claim error = %v, want active owner rejection", err)
			}
			if prs, err := st.ListPRsBySession(ctx, owner); err != nil || len(prs) != 1 || prs[0].URL != oldURL {
				t.Fatalf("owner PRs = %+v, err = %v", prs, err)
			}
			if prs, err := st.ListPRsBySession(ctx, claimant); err != nil || len(prs) != 0 {
				t.Fatalf("claimant PRs = %+v, err = %v", prs, err)
			}
			result, err := svc.ClaimPR(ctx, claimant, tc.ref, ClaimPROptions{AllowTakeover: true})
			if err != nil || len(result.TakenOverFrom) != 1 || result.TakenOverFrom[0] != owner {
				t.Fatalf("takeover from %v, want %s, err = %v", result.TakenOverFrom, owner, err)
			}
			if moved, ok, err := st.GetPR(ctx, oldURL); err != nil || !ok || moved.URL != newURL || moved.SessionID != claimant {
				t.Fatalf("previous URL after takeover = %+v, err = %v", moved, err)
			}
			if prs, err := st.ListPRsBySession(ctx, owner); err != nil || len(prs) != 0 {
				t.Fatalf("previous owner still has PRs = %+v, err = %v", prs, err)
			}
			if history, err := st.ListChecks(ctx, newURL); err != nil || len(history) != 1 || history[0].CommitHash != "before" {
				t.Fatalf("check history after takeover = %+v, err = %v", history, err)
			}
		})
	}
}

func TestReviewTargetFollowsWorkspaceChildTransfer(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	const oldURL = "https://github.com/acme/web/pull/7"
	st, svc := transferredWorkspaceChild(t, oldURL)
	now := time.Now().UTC()
	rec, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "ws", Kind: domain.KindWorker, TaskType: domain.TaskPRReview, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	first, err := svc.RequestPRReview(t.Context(), rec.ID, oldURL, "initial", true)
	if err != nil || first.PR.Repo != "new/web" || first.PR.URL != "https://github.com/new/web/pull/7" {
		t.Fatalf("review repo = %q, URL = %q, err = %v", first.PR.Repo, first.PR.URL, err)
	}
	// Recovery after restart must use the saved receipt, even when GitHub is unavailable.
	offline := NewWithDeps(Deps{Store: st})
	retry, err := offline.RequestPRReview(t.Context(), rec.ID, oldURL, "initial", true)
	if err != nil || retry.ID != first.ID || retry.TargetSHA != first.TargetSHA {
		t.Fatalf("recovered request = %q, head = %q, err = %v", retry.ID, retry.TargetSHA, err)
	}
	if _, err := offline.RequestPRReview(t.Context(), rec.ID, "https://github.com/other/web/pull/7", "initial", true); !errors.Is(err, domain.ErrTaskRequestConflict) {
		t.Fatalf("unrelated URL retry error = %v, want conflict", err)
	}
}

func TestClaimPRWorkspaceBoundaries(t *testing.T) {
	lookupErr := errors.New("workspace repository lookup failed")
	for _, tc := range []struct {
		name, origin, canonical, ref string
		kind                         domain.ProjectKind
		lookupErr, wantErr           error
		wantLookup                   bool
	}{
		{name: "root URL", kind: domain.ProjectKindWorkspace, origin: "https://github.com/acme/parent", ref: "https://github.com/acme/parent/pull/7"},
		{name: "root number", kind: domain.ProjectKindWorkspace, origin: "https://github.com/acme/parent", ref: "#7"},
		{name: "canonical root", kind: domain.ProjectKindWorkspace, origin: "https://github.com/fork/parent", canonical: "https://github.com/acme/parent", ref: "7"},
		{name: "transferred root despite child lookup failure", kind: domain.ProjectKindWorkspace, origin: "https://github.com/old/parent", ref: "https://github.com/acme/parent/pull/7", lookupErr: lookupErr, wantLookup: true},
		{name: "rootless number is not guessed", kind: domain.ProjectKindWorkspace, ref: "7", wantErr: ErrInvalidPRRef},
		{name: "invalid root does not mask child", kind: domain.ProjectKindWorkspace, origin: "/local/root", ref: "https://github.com/acme/api/pull/7", wantLookup: true},
		{name: "lookup failure", kind: domain.ProjectKindWorkspace, ref: "https://github.com/acme/api/pull/7", lookupErr: lookupErr, wantErr: lookupErr, wantLookup: true},
		{name: "single repo ignores children", kind: domain.ProjectKindSingleRepo, origin: "https://github.com/acme/parent", ref: "https://github.com/acme/api/pull/7", wantErr: ErrProjectMismatch},
		{name: "default kind ignores children", origin: "https://github.com/acme/parent", ref: "https://github.com/acme/api/pull/7", wantErr: ErrProjectMismatch},
		{name: "scratch rejects child", kind: domain.ProjectKindScratch, ref: "https://github.com/acme/api/pull/7", wantErr: ErrSessionNotClaimable},
		{name: "scratch rejects root", kind: domain.ProjectKindScratch, origin: "https://github.com/acme/parent", ref: "7", wantErr: ErrSessionNotClaimable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &workspaceClaimStore{fakeStore: newFakeStore(), err: tc.lookupErr, repos: []domain.WorkspaceRepoRecord{{RepoOriginURL: "https://github.com/acme/api"}}}
			st.projects["ws"] = domain.ProjectRecord{ID: "ws", Kind: tc.kind, RepoOriginURL: tc.origin, Config: domain.ProjectConfig{CanonicalRepoURL: tc.canonical}}
			st.sessions["ws-1"] = domain.SessionRecord{ID: "ws-1", ProjectID: "ws", Kind: domain.KindWorker, Metadata: domain.SessionMetadata{WorkspacePath: "/ws"}}
			scm, claimer := &claimTargetSCM{}, &fakePRClaimer{}
			svc := NewWithDeps(Deps{Store: st, SCM: scm, PRClaimer: claimer})
			svc.SetGitHubRepositoryResolver(&fakeGitHubRepos{repos: map[string]ports.GitHubRepository{
				"old/parent":  {ID: 42, FullName: "acme/parent"},
				"acme/parent": {ID: 42, FullName: "acme/parent"},
			}})
			_, err := svc.ClaimPR(context.Background(), "ws-1", tc.ref, ClaimPROptions{})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if (st.listedProject != "") != tc.wantLookup {
				t.Fatalf("workspace lookup = %q, want lookup %v", st.listedProject, tc.wantLookup)
			}
			if tc.wantErr != nil {
				if len(scm.refs) != 0 || claimer.called {
					t.Fatal("rejected claim reached SCM or storage")
				}
			} else if !claimer.called || len(scm.refs) != 1 {
				t.Fatal("accepted claim did not reach SCM and storage")
			}
		})
	}
}
