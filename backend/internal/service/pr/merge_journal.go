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
	FinishAOMerge(context.Context, string, int64, string, string, time.Time) error
	ClaimAOMergeReads(context.Context, string, time.Time) ([]domain.AOMergeRead, error)
	CompleteAOMerge(context.Context, int64, string, string, string, time.Time) error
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
func (s *ActionService) beginMerge(ctx context.Context, tracked domain.PullRequest, repo ports.SCMRepo, action string, stack ports.SCMStack, landing []ports.SCMObservation) (string, error) {
	if s.journal == nil {
		return "", nil
	}
	scope := domain.MergeRepository("https://" + repo.Host + "/" + repo.Repo)
	layers := make([]domain.AOMergeLayer, 0, len(landing))
	positions := make(map[int]int64, len(stack.Layers))
	for i, layer := range stack.Layers {
		positions[layer.Number] = int64(i + 1)
	}
	for _, o := range landing {
		pr := o.PR
		branch := pr.TargetBranch
		if stack.BaseBranch != "" {
			branch = stack.BaseBranch
		}
		if scope == "" || !strings.EqualFold(pr.URL, domain.MergePRLink(scope, int64(pr.Number))) || branch == "" {
			return "", fmt.Errorf("%w: cannot verify merge repository or target", ErrPRPreconditions)
		}
		layers = append(layers, domain.AOMergeLayer{
			Repository: scope, Number: int64(pr.Number), URL: pr.URL, Head: strings.ToLower(pr.HeadSHA),
			Branch: mergeText(branch), BranchDigest: domain.WorkflowBranchDigest(branch),
			Title: mergeText(pr.Title), Action: action, Layer: positions[pr.Number],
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

func (s *ActionService) finishMerge(ctx context.Context, attempt string, target int, response, sha string) {
	if attempt == "" {
		return
	}
	sha = strings.ToLower(sha)
	if response != "merged" || !domain.ValidMergeCommit(sha) {
		sha = ""
	}
	received := s.clock().UTC()
	record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// Retrying the idempotent receipt write is safe. Never retry the merge.
	if err := s.journal.FinishAOMerge(record, attempt, int64(target), response, sha, received); err != nil {
		if err := s.journal.FinishAOMerge(record, attempt, int64(target), response, sha, received); err != nil {
			s.logger.Error("merge response persistence failed", "attempt", attempt, "err", err)
		}
	}
}

// A successful response pins a head, but the PR could have been retargeted
// since readiness. Only an authoritative post-merge read can supply the branch.
func (s *ActionService) verifyMerge(ctx context.Context, attempt string) {
	if attempt != "" {
		s.readMergeResults(context.WithoutCancel(ctx), attempt)
	}
}

// RecoverAOMerges reads one batch independently of live sessions and PR
// discovery. The journal reserves each batch with durable backoff.
func (s *ActionService) RecoverAOMerges(ctx context.Context) {
	if s.journal != nil && s.reader != nil {
		s.readMergeResults(ctx, "")
	}
}

func (s *ActionService) readMergeResults(ctx context.Context, attempt string) {
	claim, cancel := context.WithTimeout(ctx, 5*time.Second)
	pending, err := s.journal.ClaimAOMergeReads(claim, attempt, s.clock())
	cancel()
	if err != nil {
		s.logger.Warn("claim merge verification reads", "err", err)
		return
	}
	// A single inaccessible ref can fail every row in a provider batch. Keep
	// batching first reads, but give each retry its own request and timeout.
	// The claim caps the number of requests and persists backoff per receipt.
	var first []domain.AOMergeRead
	for _, r := range pending {
		if !r.Retry {
			first = append(first, r)
		}
	}
	if len(first) > 0 {
		s.fetchMergeResults(ctx, first)
	}
	for _, r := range pending {
		if ctx.Err() != nil {
			return
		}
		if r.Retry {
			s.fetchMergeResults(ctx, []domain.AOMergeRead{r})
		}
	}
}

func (s *ActionService) fetchMergeResults(ctx context.Context, pending []domain.AOMergeRead) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	refs := make([]ports.SCMPRRef, 0, len(pending))
	for _, r := range pending {
		host, path, _ := strings.Cut(r.Repository, "/")
		repo, ok := scmRepoForPR(domain.PullRequest{Host: host, Repo: path, Provider: domain.RepositoryProvider(host)})
		if ok {
			refs = append(refs, ports.SCMPRRef{Repo: repo, Number: int(r.Number), URL: r.URL})
		}
	}
	if len(refs) == 0 {
		return
	}
	rows, err := s.reader.FetchPullRequests(ctx, refs)
	if err != nil {
		return
	}
	for _, o := range rows {
		pr := o.PR
		if !o.Fetched || !pr.Merged || pr.TargetBranch == "" || !gitSHAPattern.MatchString(pr.MergeCommitSHA) {
			continue
		}
		for _, r := range pending {
			if int64(pr.Number) != r.Number || pr.URL != r.URL || !strings.EqualFold(pr.HeadSHA, r.Head) {
				continue
			}
			if err := s.journal.CompleteAOMerge(ctx, r.ID, strings.ToLower(pr.MergeCommitSHA),
				mergeText(pr.TargetBranch), domain.WorkflowBranchDigest(pr.TargetBranch), pr.MergedAtProvider); err != nil {
				s.logger.Warn("merge verification persistence failed", "err", err)
			}
		}
	}
}
