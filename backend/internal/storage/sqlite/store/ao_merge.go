package store

import (
	"context"
	"slices"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func (s *Store) AutomationRepositories(ctx context.Context) ([]string, error) {
	urls, err := s.qr.AutomationRepositoryURLs(ctx)
	if err != nil {
		return nil, err
	}
	var scopes []string
	for _, remote := range urls {
		if scope := domain.MergeRepository(remote); scope != "" {
			scopes = append(scopes, scope)
		}
	}
	slices.Sort(scopes)
	return slices.Compact(scopes), nil
}

func (s *Store) StartAOMerge(ctx context.Context, attempt string, owner domain.SessionID, layers []domain.AOMergeLayer, at time.Time) error {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "record AO merge intent", func(q *gen.Queries) error {
		for _, l := range layers {
			if err := q.StartAOMerge(ctx, gen.StartAOMergeParams{Attempt: attempt, Owner: string(owner), LayerURL: l.URL,
				Repository: l.Repository, Number: l.Number, PRURL: l.URL, Head: l.Head, TargetBranch: l.Branch, BranchDigest: l.BranchDigest,
				Title: l.Title, Action: l.Action, Layer: l.Layer, StartedAt: at}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) FinishAOMerge(ctx context.Context, attempt string, target int64, response, commit string, received time.Time) error {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.qw.FinishAOMerge(ctx, gen.FinishAOMergeParams{
		Attempt: attempt, TargetNumber: target, Outcome: response,
		ReceiptCommit: commit, ReceiptAt: timeToNullTime(received.UTC()),
	})
}

// A lost reply remains uncertain, even if the local PR now appears merged.
func (s *Store) ReconcileAOMerges(ctx context.Context) error {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.qw.InterruptAOMerges(ctx)
}

func (s *Store) ClaimAOMergeReads(ctx context.Context, attempt string, now time.Time) ([]domain.AOMergeRead, error) {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return nil, err
	}
	defer s.writeMu.Unlock()
	rows, err := s.qw.ClaimAOMergeReads(ctx, gen.ClaimAOMergeReadsParams{AttemptID: attempt, NowSec: now.Unix()})
	if err != nil {
		return nil, err
	}
	out := make([]domain.AOMergeRead, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.AOMergeRead{ID: r.ID, Repository: r.Repository, URL: r.PRURL, Head: r.Head, Number: r.Number, Retry: r.Reads > 1})
	}
	return out, nil
}

func (s *Store) CompleteAOMerge(ctx context.Context, id int64, commit, branch, digest string, mergedAt time.Time) error {
	if !domain.ValidMergeCommit(commit) || branch == "" {
		return nil
	}
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.qw.CompleteAOMerge(ctx, gen.CompleteAOMergeParams{
		ID: id, MergeCommit: commit, TargetBranch: branch, BranchDigest: digest,
		MergedAtProvider: timeToNullTime(mergedAt.UTC()),
	})
}

func (s *Store) AOMergeHead(ctx context.Context, scope string) (int64, error) {
	return s.qr.AOMergeHead(ctx, scope)
}

func (s *Store) AOMergeEvents(ctx context.Context, scope string, after, limit int64) ([]domain.AOMergeEvent, error) {
	rows, err := s.qr.AOMergeEvents(ctx, gen.AOMergeEventsParams{Repository: scope, Sequence: after, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]domain.AOMergeEvent, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.AOMergeEvent{Sequence: r.Sequence, Confirmation: r.Confirmation, ActionID: r.ID, Commit: r.MergeCommit, AutomationOrigin: r.AutomationOrigin, OccurredAt: r.OccurredAt,
			AOMergeLayer: domain.AOMergeLayer{Repository: scope, URL: r.PRURL, Number: r.Number, Branch: r.TargetBranch, BranchDigest: r.BranchDigest, Title: r.Title, Action: r.Action, Layer: r.Layer}})
	}
	return out, nil
}
