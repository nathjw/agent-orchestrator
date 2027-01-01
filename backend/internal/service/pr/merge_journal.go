package pr

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecyclelog"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type mergeJournal interface {
	StartAOMerge(context.Context, string, domain.SessionID, []domain.AOMergeLayer, time.Time) error
	FinishAOMerge(context.Context, string, string, string) error
	CompleteAOMerge(context.Context, string, string, int64, string) error
}

var providerSecret = regexp.MustCompile(`(?i)(github_pat_|gh[pousr]_|glpat-)[a-z0-9_-]+`)

func mergeText(v string) string {
	if len(v) > 512 || strings.IndexFunc(v, unicode.IsControl) >= 0 || providerSecret.MatchString(v) {
		return "[redacted]"
	}
	return lifecyclelog.Scrub(v, "", 0)
}

// Capture all layers in one transaction before any provider mutation.
// The caller still runs the final workflow consent guard after this write.
func (s *ActionService) beginMerge(ctx context.Context, tracked domain.PullRequest, repo ports.SCMRepo, action, base string, landing []ports.SCMObservation) (string, error) {
	if s.journal == nil {
		return "", nil
	}
	scope := domain.MergeRepository("https://" + repo.Host + "/" + repo.Repo)
	layers := make([]domain.AOMergeLayer, 0, len(landing))
	for i, o := range landing {
		pr := o.PR
		branch := pr.TargetBranch
		var layer int64
		if action == "stack" {
			layer = int64(i + 1)
			if base != "" {
				branch = base
			}
		}
		if scope == "" || !strings.EqualFold(pr.URL, domain.MergePRLink(scope, int64(pr.Number))) || branch == "" {
			return "", fmt.Errorf("%w: cannot verify merge repository or target", ErrPRPreconditions)
		}
		layers = append(layers, domain.AOMergeLayer{
			Repository: scope, Number: int64(pr.Number), URL: pr.URL, Head: strings.ToLower(pr.HeadSHA),
			Branch: mergeText(branch), BranchDigest: domain.WorkflowBranchDigest(branch),
			Title: mergeText(pr.Title), Action: action, Layer: layer,
		})
	}
	id := uuid.NewString()
	if err := s.journal.StartAOMerge(ctx, id, tracked.SessionID, layers, s.clock().UTC()); err != nil {
		return "", fmt.Errorf("save merge intent: %w", err)
	}
	return id, nil
}

func mergeResponse(err error) string {
	if err == nil {
		return "merged"
	}
	for _, known := range []error{ports.ErrSCMMergeNotSubmitted, ports.ErrSCMHeadChanged, ports.ErrSCMNotMergeable, ports.ErrSCMRejected, ports.ErrSCMUnsupported, ports.ErrSCMForbidden, ports.ErrSCMNotFound} {
		if errors.Is(err, known) {
			return "failed"
		}
	}
	return "unknown"
}

func (s *ActionService) finishMerge(ctx context.Context, attempt, response, sha string) {
	if attempt == "" {
		return
	}
	sha = strings.ToLower(sha)
	if response != "merged" || !domain.ValidMergeCommit(sha) {
		sha = ""
	}
	record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// Retrying the idempotent receipt write is safe. Never retry the merge.
	if err := s.journal.FinishAOMerge(record, attempt, response, sha); err != nil {
		if err := s.journal.FinishAOMerge(record, attempt, response, sha); err != nil {
			s.logger.Error("merge response persistence failed", "attempt", attempt, "err", err)
		}
	}
}

// The stack endpoint confirms the operation, but supplies no per-layer
// commits. Fetch once here, including layers with no local PR record. The
// regular SCM writer can also supply late commits for the exact same head.
func (s *ActionService) refreshMergeCommits(ctx context.Context, repo ports.SCMRepo, landing []ports.SCMObservation) {
	if s.journal == nil {
		return
	}
	refs := make([]ports.SCMPRRef, 0, len(landing))
	for _, o := range landing {
		refs = append(refs, ports.SCMPRRef{Repo: repo, Number: o.PR.Number, URL: o.PR.URL})
	}
	read, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	rows, err := s.reader.FetchPullRequests(read, refs)
	if err != nil {
		return
	}
	for _, o := range rows {
		if !o.Fetched || !o.PR.Merged {
			continue
		}
		for _, layer := range landing {
			if o.PR.Number == layer.PR.Number && o.PR.URL == layer.PR.URL && strings.EqualFold(o.PR.HeadSHA, layer.PR.HeadSHA) {
				if err := s.journal.CompleteAOMerge(read, o.PR.URL, o.PR.HeadSHA, int64(o.PR.Number), o.PR.MergeCommitSHA); err != nil {
					s.logger.Warn("merge commit persistence failed", "err", err)
				}
			}
		}
	}
}
