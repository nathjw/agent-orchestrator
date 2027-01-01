package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func encodeTrigger(t *domain.AutomationTrigger) string {
	if t == nil {
		return ""
	}
	data, _ := json.Marshal(t)
	return string(data)
}

func decodeTrigger(raw string) *domain.AutomationTrigger {
	if raw == "" {
		return nil
	}
	var t domain.AutomationTrigger
	if json.Unmarshal([]byte(raw), &t) != nil {
		return &domain.AutomationTrigger{Kind: "invalid"}
	}
	return &t
}

// AutomationSourceHealth omits the private reader position.
func (s *Store) AutomationSourceHealth(ctx context.Context, stream string) (domain.SourceHealth, error) {
	row, err := s.qr.GetAutomationSource(ctx, stream)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.SourceHealth{}, nil
	}
	return domain.SourceHealth{
		NextPollAt: nullTimeToTimePtr(row.NextPollAt), ResyncRequired: row.ResyncRequired,
		CheckedAt: nullTimeToTimePtr(row.CheckedAt), SucceededAt: nullTimeToTimePtr(row.SucceededAt),
		Failure: row.Failure, Gaps: row.Gaps, More: row.More,
	}, err
}

// AutomationSourcePosition pauses ingestion until earlier checks drain.
func (s *Store) AutomationSourcePosition(ctx context.Context, stream string) (domain.SourcePosition, bool, error) {
	row, err := s.qr.ActiveAutomationSource(ctx, stream)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.SourcePosition{}, false, nil
	}
	return domain.SourcePosition{
		NextPollAt: nullTimeToTimePtr(row.NextPollAt), ResyncRequired: row.ResyncRequired,
		Failures: row.Failures, More: row.More, Generation: row.Generation, Cursor: row.Cursor,
	}, err == nil, err
}

// Fixed-width UTC keeps SQLite text ordering exact within a second.
const releaseTimeFormat = "2006-01-02T15:04:05.000000000Z"

// CommitAutomationPage fences concurrent polls, then journals each first
// observation and its intended recipients with the new provider cursor.
func (s *Store) CommitAutomationPage(ctx context.Context, src domain.EventSource, pos domain.SourcePosition, page domain.EventPage, failure string, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "commit automation page", func(q *gen.Queries) error {
		args := gen.AdvanceAutomationSourceParams{Stream: src.Stream(), Generation: pos.Generation, Now: timePtrToNullTime(&now), Cursor: page.NextCursor, More: page.More, Failure: failure}
		args.NextPollAt = timePtrToNullTime(page.NextPollAt)
		args.ResyncRequired = page.ResyncRequired
		if failure != "" {
			args.Cursor, args.More = pos.Cursor, pos.More
		}
		if page.ResyncRequired || page.Gap {
			args.Gap = 1
		}
		n, err := q.AdvanceAutomationSource(ctx, args)
		if err != nil || n == 0 || failure != "" {
			return err
		}
		subscribe := func(eventSeq, sourceSeq int64) error {
			return q.SubscribeAutomationEvent(ctx, gen.SubscribeAutomationEventParams{
				Stream: src.Stream(), SourceSequence: sourceSeq, EventSeq: eventSeq, Now: now,
			})
		}
		// Release before inserting new attempts and finishing this baseline.
		// Subscribers joining mid-sweep still get their own baseline, just
		// as if this page had rediscovered the original completion.
		if !page.DeliverThrough.IsZero() {
			ready, err := q.ReleaseAutomationEvents(ctx, gen.ReleaseAutomationEventsParams{
				Stream: src.Stream(), Through: page.DeliverThrough.UTC().Format(releaseTimeFormat),
			})
			if err != nil {
				return err
			}
			slices.Sort(ready)
			for _, seq := range ready {
				if err := subscribe(seq, 0); err != nil {
					return err
				}
			}
		}
		for _, e := range page.Events {
			data, err := json.Marshal(domain.AutomationEvent{Source: src.ID, Scope: src.Scope, SourceEvent: e})
			if err != nil {
				return err
			}
			insert := gen.InsertAutomationEventParams{
				Stream: src.Stream(), Identity: e.ID, Payload: string(data), BranchDigest: e.BranchDigest,
			}
			if !page.DeliverThrough.IsZero() && e.OccurredAt.After(page.DeliverThrough) {
				insert.ReleaseAt = e.OccurredAt.UTC().Format(releaseTimeFormat)
			}
			seq, err := q.InsertAutomationEvent(ctx, insert)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			// Pin the revision even for deferred checks. Release updates
			// baseline coverage and adds subscribers who joined later.
			if err = subscribe(seq, e.Sequence); err != nil {
				return err
			}
		}
		if !page.RetainSince.IsZero() {
			if err := trimReaderHistory(ctx, q, src.Stream(), page.RetainSince); err != nil {
				return err
			}
		}
		if page.ResyncRequired {
			return nil
		}
		// A frozen sweep only covers subscriptions present at page one.
		// A journal that drains to its live head also covers mid-page joins.
		if page.FrozenCutoff && page.More && !pos.More {
			return q.StartAutomationBaseline(ctx, src.Stream())
		}
		if !page.More {
			return q.FinishAutomationBaseline(ctx, gen.FinishAutomationBaselineParams{
				Stream: src.Stream(), IncludeJoiners: boolInt(!page.FrozenCutoff || !pos.More),
			})
		}
		return nil
	})
}

// MatchAutomationEvents consumes a bounded FIFO batch. The decision,
// occurrence and subscription checkpoint always commit or roll back together.
func (s *Store) MatchAutomationEvents(ctx context.Context, now time.Time, limit, queueLimit int64, match domain.EventMatcher) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "match automation events", func(q *gen.Queries) error {
		// The last subscriber may have paused or moved while a completion
		// was deferred. Settle its pinned check locally, even after restart.
		if err := q.RetireUnsubscribedAutomationEvents(ctx); err != nil {
			return err
		}
		rows, err := q.PendingAutomationChecks(ctx, gen.PendingAutomationChecksParams{BatchSize: limit, QueueLimit: queueLimit})
		if err != nil {
			return err
		}
		for _, row := range rows {
			reason := "invalid"
			var runID domain.AutomationRunID
			id := domain.AutomationID(row.AutomationID)
			t := decodeTrigger(row.EventTrigger)
			var event domain.AutomationEvent
			switch {
			case row.Baseline && row.Subscribed != 0:
				reason = "baseline"
			case !row.Enabled || row.Available == 0:
				reason = "paused"
			case row.Subscribed == 0 || row.CurrentRevision != row.Revision:
				reason = "edited"
			case t != nil && json.Unmarshal([]byte(row.Payload), &event) == nil:
				event.BranchDigest = row.BranchDigest
				reason, runID = match(id, *t, event)
			}
			if runID != "" {
				n, err := q.QueueAutomationEvent(ctx, gen.QueueAutomationEventParams{RunID: runID, Now: now, AutomationID: id, Revision: row.Revision, EventInput: row.Payload, QueueLimit: queueLimit})
				if err != nil {
					return err
				}
				if n == 0 {
					if event.Source == domain.TaskCompletionSource || event.Source == domain.AOMergeSource {
						// An earlier match in this batch filled the queue. Retry after dispatch.
						continue
					}
					reason, runID = "queue_limit", ""
				}
			}
			n, err := q.DecideAutomationEvent(ctx, gen.DecideAutomationEventParams{Seq: row.Seq, Reason: reason, RunID: string(runID), CheckedAt: now})
			if err != nil {
				return err
			}
			if n != 1 {
				return domain.ErrAutomationChanged
			}
			if err = q.CheckpointAutomation(ctx, gen.CheckpointAutomationParams{AutomationID: row.AutomationID, Checkpoint: row.Seq}); err != nil {
				return err
			}
		}
		return nil
	})
}

// ListAutomationChecks excludes pending decisions and raw event data.
func (s *Store) ListAutomationChecks(ctx context.Context, id domain.AutomationID, before, limit int64) ([]domain.EventCheck, error) {
	rows, err := s.qr.ListAutomationChecks(ctx, gen.ListAutomationChecksParams{AutomationID: string(id), BeforeSeq: before, PageLimit: limit})
	out := make([]domain.EventCheck, 0, len(rows))
	for _, r := range rows {
		var event domain.AutomationEvent
		var evidence *domain.SourceEvent
		source, _, _ := strings.Cut(r.Stream, "@")
		switch source {
		case domain.AOMergeSource, domain.TaskCompletionSource, domain.WorkflowRunSource, domain.LinearLabelSource,
			domain.IssueOpenedSource, domain.PullOpenedSource:
			if json.Unmarshal([]byte(r.Payload), &event) == nil {
				evidence = &event.SourceEvent
			}
		}
		out = append(out, domain.EventCheck{Event: evidence, Sequence: r.Seq, Revision: r.Revision, Stream: r.Stream, EventID: r.Identity, Reason: r.Reason, RunID: domain.AutomationRunID(r.RunID), CheckedAt: r.CheckedAt})
	}
	return out, err
}

// AutomationRunHead provides the current baseline for the internal reader.
func (s *Store) AutomationRunHead(ctx context.Context) (int64, error) {
	return s.qr.AutomationRunHead(ctx)
}

// AutomationRunEvents reads identifiers and lineage without the session brief or result.
func (s *Store) AutomationRunEvents(ctx context.Context, after, limit int64) ([]domain.AutomationRunCreation, error) {
	rows, err := s.qr.AutomationRunEvents(ctx, gen.AutomationRunEventsParams{Sequence: after, Limit: limit})
	if err != nil {
		return nil, err
	}
	runs := make([]domain.AutomationRunCreation, 0, len(rows))
	for _, r := range rows {
		run := domain.AutomationRunCreation{
			ID: domain.AutomationRunID(r.ID), AutomationID: domain.AutomationID(r.AutomationID),
			Sequence: r.Sequence, Source: r.Source, CreatedAt: r.CreatedAt,
		}
		if err := json.Unmarshal([]byte(r.Origin), &run.Origin); err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// AutomationSourceProjects enumerates just the public IDs used by the catalog.
func (s *Store) AutomationSourceProjects(ctx context.Context) ([]domain.ProjectID, error) {
	return s.qr.AutomationSourceProjects(ctx)
}

// SubscribedAutomationStreams avoids scanning every project each tick.
func (s *Store) SubscribedAutomationStreams(ctx context.Context, includeGaps bool) ([]string, error) {
	return s.qr.SubscribedAutomationStreams(ctx, boolInt(includeGaps))
}

// TaskCompletionHead returns the latest retained journal position for a scope.
func (s *Store) TaskCompletionHead(ctx context.Context, scope string) (int64, error) {
	return s.qr.TaskCompletionHead(ctx, scope)
}

// TaskCompletionEvents never joins mutable task state or reads agent output.
func (s *Store) TaskCompletionEvents(ctx context.Context, scope string, after, limit int64) ([]domain.TaskCompletion, error) {
	rows, err := s.qr.TaskCompletionEvents(ctx, gen.TaskCompletionEventsParams{Scope: scope, Sequence: after, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]domain.TaskCompletion, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.TaskCompletion{Sequence: r.Sequence, TaskID: domain.SessionID(r.TaskID), Epoch: r.Epoch, TaskType: domain.TaskType(r.TaskType), Reason: r.Reason, AutomationOrigin: r.AutomationOrigin, CompletedAt: r.CompletedAt})
	}
	return out, nil
}

// Never evict a replayable identity and turn a duplicate into a fresh match.
// At capacity stop collection with a gap. A resync acknowledges that loss,
// and baseline membership prevents replay from dispatching historical events.
func trimReaderHistory(ctx context.Context, q *gen.Queries, stream string, since time.Time) error {
	const retain = 10000
	b, err := q.AutomationHistoryBoundary(ctx, gen.AutomationHistoryBoundaryParams{Stream: stream, Retain: retain})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !since.IsZero() {
		latest, err := time.Parse(time.RFC3339Nano, b.Latest)
		// RFC3339 strings with and without fractions sort differently
		// within a second. Conservatively retain that whole second.
		if err != nil || !latest.Before(since.Truncate(time.Second)) {
			return q.ExpireAutomationHistory(ctx, stream)
		}
	}
	if err = q.TrimAutomationChecks(ctx, gen.TrimAutomationChecksParams{Stream: stream, Seq: b.Seq}); err != nil {
		return err
	}
	return q.TrimAutomationHistory(ctx, gen.TrimAutomationHistoryParams{Stream: stream, Seq: b.Seq})
}

// ResyncAutomationSource fences stale operator actions and in-flight reads.
// Already journaled checks retain their original revision and baseline flag.
func (s *Store) ResyncAutomationSource(ctx context.Context, stream string, gaps int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "resync automation source", func(q *gen.Queries) error {
		n, err := q.ResyncAutomationSource(ctx, gen.ResyncAutomationSourceParams{Stream: stream, Gaps: gaps})
		if err != nil {
			return err
		}
		if n != 1 {
			return domain.ErrAutomationChanged
		}
		if err := q.RestartAutomationBaseline(ctx, stream); err != nil {
			return err
		}
		return trimReaderHistory(ctx, q, stream, time.Time{})
	})
}

// ProviderCooldown restores a provider deadline independently of subscriptions.
func (s *Store) ProviderCooldown(ctx context.Context, host string) (time.Time, error) {
	ms, err := s.qr.ProviderCooldown(ctx, host)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	return time.UnixMilli(ms).UTC(), err
}

// ExtendProviderCooldown never shortens a concurrent rate limit. Round up so
// a restored deadline is at least as long as the server requested.
func (s *Store) ExtendProviderCooldown(ctx context.Context, host string, until time.Time) error {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.qw.ExtendProviderCooldown(ctx, gen.ExtendProviderCooldownParams{
		Host: host, UntilMs: until.Add(time.Millisecond - time.Nanosecond).UnixMilli(),
	})
}
