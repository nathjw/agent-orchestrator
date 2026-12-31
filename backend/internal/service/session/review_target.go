package session

import (
	"context"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// RequestPRReview resolves provider evidence and saves a review-only association.
// It deliberately does not call the implementation claimer or alter any owner.
func (s *Service) RequestPRReview(ctx context.Context, id domain.SessionID, ref, key string, publish bool) (domain.ReviewRequest, error) {
	if err := s.checkOrdinaryCaller(ctx, id); err != nil {
		return domain.ReviewRequest{}, err
	}
	rec, found, err := s.store.GetSession(ctx, id)
	if err != nil {
		return domain.ReviewRequest{}, err
	}
	if !found {
		return domain.ReviewRequest{}, apierr.NotFound("SESSION_NOT_FOUND", "Unknown session")
	}
	if err := rec.TaskType.ValidateCreation(); err != nil {
		return domain.ReviewRequest{}, err
	}
	if err := rec.TaskType.Require(rec.TaskType.Eligibility().RequestedPRReview); err != nil {
		return domain.ReviewRequest{}, err
	}
	if rec.TaskParentID != "" {
		return domain.ReviewRequest{}, domain.ErrTaskTypeIneligible
	}
	store, ok := s.store.(ports.ReviewTargetStore)
	if !ok {
		return domain.ReviewRequest{}, ErrSCMUnavailable
	}
	saved, found, err := store.GetReviewRequestByKey(ctx, id, key)
	if err != nil {
		return domain.ReviewRequest{}, err
	}
	if found {
		if saved.Publish != publish {
			return domain.ReviewRequest{}, domain.ErrTaskRequestConflict
		}
		if strings.TrimSpace(ref) != "" {
			normalized, _, err := normalizePRRef(ref, fmt.Sprintf("https://%s/%s", saved.PR.Host, saved.PR.Repo))
			if err != nil || (normalized != saved.PR.URL && normalized != saved.PR.URLAlias) {
				return domain.ReviewRequest{}, domain.ErrTaskRequestConflict
			}
		}
		return saved, nil // Recovery is read-only, including after task/PR closure.
	}
	if rec.IsTerminated || rec.ExecutionBlocked() {
		return domain.ReviewRequest{}, domain.ErrTaskExecutionClosed
	}
	if s.scm == nil {
		return domain.ReviewRequest{}, ErrSCMUnavailable
	}
	project, found, err := s.store.GetProject(ctx, string(rec.ProjectID))
	if err != nil {
		return domain.ReviewRequest{}, err
	}
	if !found {
		return domain.ReviewRequest{}, ErrProjectMismatch
	}
	if strings.TrimSpace(ref) == "" {
		target, found, err := store.GetReviewTarget(ctx, id)
		if err != nil {
			return domain.ReviewRequest{}, err
		}
		if !found {
			return domain.ReviewRequest{}, ErrInvalidPRRef
		}
		ref = target.PR.URL
	}
	pr, err := s.resolveReviewPR(ctx, project, ref, publish)
	if err != nil {
		return domain.ReviewRequest{}, err
	}
	return store.SaveReviewRequest(ctx, domain.ReviewTarget{TaskID: id, ProjectID: rec.ProjectID, PR: pr}, key, publish)
}

func (s *Service) resolveReviewPR(ctx context.Context, project domain.ProjectRecord, ref string, publish bool) (domain.PullRequest, error) {
	if s.scm == nil {
		return domain.PullRequest{}, ErrSCMUnavailable
	}
	prURL, number, err := normalizePRRef(ref, firstNonEmpty(project.Config.CanonicalRepoURL, project.RepoOriginURL))
	if err != nil {
		return domain.PullRequest{}, err
	}
	if _, err := s.authorizePRRepository(ctx, project, prURL); err != nil {
		return domain.PullRequest{}, err
	}
	repo, err := scmRepoForClaim(prURL)
	if err != nil {
		return domain.PullRequest{}, err
	}
	obs, err := s.fetchClaimObservation(ctx, ports.SCMPRRef{Repo: repo, Number: number, URL: prURL})
	if err != nil {
		return domain.PullRequest{}, err
	}
	if obs.Error != nil {
		return domain.PullRequest{}, fmt.Errorf("%w: %w", ErrSCMUnavailable, obs.Error)
	}
	canonical, canonicalNumber, err := normalizePRRef(firstNonEmpty(obs.PR.HTMLURL, obs.PR.URL, prURL), "")
	if err != nil || canonicalNumber != number {
		return domain.PullRequest{}, ErrInvalidPRRef
	}
	if _, err := s.authorizePRRepository(ctx, project, canonical); err != nil {
		return domain.PullRequest{}, err
	}
	if obs.PR.Merged || obs.PR.Closed {
		return domain.PullRequest{}, ErrPRNotOpen
	}
	if strings.TrimSpace(obs.PR.HeadSHA) == "" {
		return domain.PullRequest{}, fmt.Errorf("%w: provider did not return a head SHA", ErrSCMUnavailable)
	}
	canonicalRepo, err := scmRepoForClaim(canonical)
	if err != nil {
		return domain.PullRequest{}, err
	}
	if publish && canonicalRepo.Provider != "github" {
		return domain.PullRequest{}, fmt.Errorf("%w: publication verification is supported for GitHub reviews only; use publish=false for an internal review", ErrSCMUnavailable)
	}
	obs.PR.URL, obs.PR.Number = canonical, number
	obs.Provider, obs.Host, obs.Repo = canonicalRepo.Provider, canonicalRepo.Host, canonicalRepo.Repo
	pr, _, _, _, _ := claimRowsFromSCM("", obs, ports.ReviewWritePreserve, s.clock(), domain.SessionRecord{})
	return pr, nil
}

// ValidateReviewTarget checks a draft target without creating a request or claiming ownership.
func (s *Service) ValidateReviewTarget(ctx context.Context, projectID domain.ProjectID, settings domain.ReviewLaunch) error {
	project, err := s.requireProject(ctx, projectID)
	if err != nil {
		return err
	}
	_, err = s.resolveReviewPR(ctx, project, settings.PR, settings.Publish)
	return err
}
