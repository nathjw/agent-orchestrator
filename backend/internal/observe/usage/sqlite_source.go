package usage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

const defaultSQLiteChunkRows = 1000

type snapshotUsageReader func(ctx context.Context, path, nativeSessionID string, after int64, limit int) ([]jsonlRecord, error)

var snapshotUsageReaders = map[domain.UsageSourceKind]snapshotUsageReader{
	domain.UsageSourceDeepSeekSession: readDeepSeekReplies,
	domain.UsageSourceGrokUsage:       readGrokTurns,
}

func sqliteUsageSource(kind domain.UsageSourceKind) bool {
	_, ok := snapshotUsageReaders[kind]
	return ok
}

func (i *Ingestor) ingestSQLite(
	ctx context.Context,
	source domain.UsageSourceContext,
	parserState *parserStateEnvelope,
	now time.Time,
) (IngestResult, error) {
	result := IngestResult{
		SyncWatch: source.Source.State == domain.UsageSourceError &&
			source.Source.LastErrorCode == domain.UsageErrorArtifactMissing,
	}
	path := source.Source.ArtifactPath
	limit := i.sqliteChunkRows
	var records []jsonlRecord
	if readSnapshot, snapshot := snapshotUsageReaders[source.Source.Kind]; snapshot {
		var err error
		records, err = readSnapshot(ctx, path, source.Source.NativeSessionID, source.Source.ByteOffset, limit)
		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			if errors.Is(err, os.ErrNotExist) {
				return i.retrySource(ctx, source.Source, domain.UsageErrorArtifactMissing, now, nil)
			}
			return i.retrySource(ctx, source.Source, domain.UsageErrorSourceReadFailed, now, fmt.Errorf("read usage snapshot: %w", err))
		}
	}
	nextOffset := source.Source.ByteOffset
	for _, record := range records {
		if record.Offset < nextOffset || record.Offset == source.Source.ByteOffset {
			return i.retrySource(ctx, source.Source, domain.UsageErrorSourceReadFailed, now, errors.New("usage rows are not ordered by row id"))
		}
		nextOffset = record.Offset
	}
	progressed := nextOffset > source.Source.ByteOffset
	atEnd := len(records) < limit
	if source.Source.State == domain.UsageSourceComplete &&
		source.BindingState != domain.UsageBindingFinalizing && !progressed {
		return result, nil
	}
	if source.Settled() && progressed {
		if err := i.store.RefinalizeSettledUsageBinding(ctx, source.Source, now); err != nil {
			return result, err
		}
		source.BindingState = domain.UsageBindingFinalizing
	}
	parserState.Integrity.Checkpoint = nil
	parserState.Integrity.StableTail = nil
	parserState.Integrity.DiscardingOversizedRecord = false
	parsed := parseRecordsWithState(source, records, nextOffset, now, parserState)
	if parsed.err != nil {
		return i.retrySource(ctx, source.Source, domain.UsageErrorInvalidParserState, now, parsed.err)
	}
	if source.BindingState == domain.UsageBindingFinalizing && atEnd {
		finalizationSettled := source.Source.NextRetryAt != nil && !source.Source.NextRetryAt.After(now)
		if finalizationSettled && !progressed {
			parsed.Cursor.State = domain.UsageSourceComplete
		} else {
			settleAt := nextFinalizationRetry(now, i.finalizationWait, source.Source.NextRetryAt, progressed)
			parsed.Cursor.NextRetryAt = &settleAt
			result.RetryAt = &settleAt
		}
	}
	unchanged := !progressed && len(parsed.Events) == 0 &&
		parsed.Cursor.State == source.Source.State &&
		parsed.Cursor.ParserStateJSON == source.Source.ParserStateJSON &&
		parsed.Cursor.AnomalyCount == source.Source.AnomalyCount &&
		source.Source.FailureCount == 0 && source.Source.LastErrorCode == "" &&
		sameRetryTime(parsed.Cursor.NextRetryAt, source.Source.NextRetryAt)
	if !unchanged {
		if done, err := i.applyParsedChunk(ctx, source, &parsed, nil, &result, now); err != nil || done {
			return result, err
		}
	}
	if parsed.Cursor.State == domain.UsageSourceComplete {
		return result, i.completeBinding(ctx, source.Source.BindingID, now)
	}
	result.More = progressed && !atEnd
	return result, nil
}

func sameRetryTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}
