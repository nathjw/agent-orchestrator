package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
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

func (s *Store) FinishAOMerge(ctx context.Context, attempt, response, commit string) error {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.qw.FinishAOMerge(ctx, gen.FinishAOMergeParams{Attempt: attempt, Response: response, MergeCommit: commit})
}

// Only fill an already successful action's commit. An intent, enqueued
// request or lost reply never becomes evidence of who performed the merge.
func completeMerge(ctx context.Context, q *gen.Queries, url, head string, number int64, sha string) error {
	sha = strings.ToLower(sha)
	if !domain.ValidMergeCommit(sha) {
		return nil
	}
	return q.CompleteAOMergeCommit(ctx, gen.CompleteAOMergeCommitParams{PRURL: url, Head: strings.ToLower(head), Number: number, MergeCommit: sha})
}

func (s *Store) CompleteAOMerge(ctx context.Context, url, head string, number int64, sha string) error {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return completeMerge(ctx, s.qw, url, head, number, sha)
}

// ReconcileAOMerges runs before accepting new actions. A previous process
// may have died between the provider response and the per-layer refresh.
func (s *Store) ReconcileAOMerges(ctx context.Context) ([]string, error) {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return nil, err
	}
	defer s.writeMu.Unlock()
	var refresh []string
	err := s.inTx(ctx, "reconcile AO merges", func(q *gen.Queries) error {
		if err := q.InterruptAOMerges(ctx); err != nil {
			return err
		}
		rows, err := q.MissingAOMergeCommits(ctx)
		if err != nil {
			return err
		}
		for _, r := range rows {
			pr, err := q.GetPR(ctx, r.PRURL)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if pr.PRState == domain.PRStateMerged && pr.Number == r.Number && strings.EqualFold(pr.HeadSha, r.Head) && domain.ValidMergeCommit(strings.ToLower(pr.MergeCommitSha)) {
				if err := completeMerge(ctx, q, r.PRURL, r.Head, r.Number, pr.MergeCommitSha); err != nil {
					return err
				}
			} else {
				refresh = append(refresh, r.PRURL)
			}
		}
		return nil
	})
	return refresh, err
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
		out = append(out, domain.AOMergeEvent{Sequence: r.Sequence, ActionID: r.ID, Commit: r.MergeCommit, AutomationOrigin: r.AutomationOrigin, OccurredAt: r.OccurredAt,
			AOMergeLayer: domain.AOMergeLayer{Repository: scope, URL: r.PRURL, Number: r.Number, Branch: r.TargetBranch, BranchDigest: r.BranchDigest, Title: r.Title, Action: r.Action, Layer: r.Layer}})
	}
	return out, nil
}
