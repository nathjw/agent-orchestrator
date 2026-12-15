package usage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	usagesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/usage"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestStrandedDeepSeekUsageAcrossRestart(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	dir := t.TempDir()
	store, session := seedUsageTestSession(t, dir, "usage", domain.HarnessDeepSeek, domain.ActivityIdle, deepseekTestSessionID, now)
	roots := usagesvc.SourceRoots{DeepSeekSessions: t.TempDir()}
	path := filepath.Join(roots.DeepSeekSessions, "repo", deepseekTestSessionID, "session.v4.jsonl.zstd")
	writeDeepSeekTestLog(t, path, deepseekTestFrames[:2])
	mustNoError(t, usagesvc.NewCollector(store, roots, nil).BackfillActive(ctx))
	sources, err := store.ListWatchableUsageSources(ctx)
	mustNoError(t, err)
	if len(sources) != 1 {
		t.Fatalf("sources: %+v", sources)
	}
	source := sources[0]
	// Persist a priced event and the actual snapshot sequence cursor before
	// simulating an archive that skipped the optional accounting callback.
	original, _, err := store.GetUsageSourceForIngestion(ctx, source.ID)
	mustNoError(t, err)
	replies, err := readDeepSeekReplies(ctx, path, deepseekTestSessionID, 0, 10)
	mustNoError(t, err)
	parsed := parseRecords(original, replies, 16, now)
	mustNoError(t, parsed.err)
	price := int64(12345)
	parsed.Events[0].Costs = domain.UsageEventCosts{EstimatedCostNanos: &price, PricingVersion: "test"}
	mustNoError(t, store.ApplyUsageChunk(ctx, source.ID, 0, source.UpdatedAt, parsed.Cursor, parsed.Events))
	mustNoError(t, sqlitetest.ArchiveTask(ctx, store, session.ID))
	mustNoError(t, store.Close())
	store, err = sqlite.OpenPreMigrated(dir)
	mustNoError(t, err)
	defer store.Close()
	collector := usagesvc.NewCollector(store, roots, nil)
	mustNoError(t, collector.BackfillActive(ctx))
	mustNoError(t, collector.ReconcileSources(ctx, 0))
	got, _, err := store.GetUsageSourceForIngestion(ctx, source.ID)
	mustNoError(t, err)
	if got.BindingState != domain.UsageBindingFinalizing || got.Source.ByteOffset != 16 || got.Source.ParserStateJSON != parsed.Cursor.ParserStateJSON || got.Source.Generation != source.Generation {
		t.Fatalf("recovered source: %+v", got)
	}
	assertTokenAggregate(t, store, session.ID, 15556+137)
	ingestor := NewIngestor(store, IngestorConfig{Clock: func() time.Time { return now }})
	ingestAllWatchable(ctx, t, store, ingestor)
	// A late reply resets the quiet period. A malformed usage payload must
	// leave partial evidence without losing either valid reply.
	now = now.Add(time.Minute)
	frames := append([]string{}, deepseekTestFrames[:2]...)
	lastReply, _, _ := strings.Cut(deepseekTestFrames[2], "\n")
	frames = append(frames, lastReply+"\n", `{"type":"assistant/message","seq":35,"data":{"usage":{}}}`+"\n")
	writeDeepSeekTestLog(t, path, frames)
	ingestAllWatchable(ctx, t, store, ingestor)
	got, _, err = store.GetUsageSourceForIngestion(ctx, source.ID)
	mustNoError(t, err)
	if got.BindingState != domain.UsageBindingFinalizing || got.Source.ByteOffset != 35 || got.Source.NextRetryAt == nil {
		t.Fatalf("late reply: %+v", got)
	}
	now = now.Add(time.Minute)
	ingestAllWatchable(ctx, t, store, ingestor)
	settled, _, err := store.GetUsageSourceForIngestion(ctx, source.ID)
	mustNoError(t, err)
	if settled.BindingState != domain.UsageBindingPartial || settled.Source.State != domain.UsageSourceComplete || settled.Source.AnomalyCount != 1 {
		t.Fatalf("settled: %+v", settled)
	}
	for range 3 {
		mustNoError(t, collector.ReconcileSources(ctx, -1))
		mustNoError(t, collector.ReconcilePath(ctx, path))
		ingestAllWatchable(ctx, t, store, ingestor)
		got, _, err = store.GetUsageSourceForIngestion(ctx, source.ID)
		mustNoError(t, err)
		if !reflect.DeepEqual(got, settled) {
			t.Fatalf("reopened settled source: %+v", got)
		}
		assertTokenAggregate(t, store, session.ID, 15556+137+15807+90)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "ao.db")+"?mode=ro")
	mustNoError(t, err)
	defer db.Close()
	var events, observed, total int64
	mustNoError(t, db.QueryRowContext(ctx, `SELECT count(*),sum(billing_provider_id='deepseek' AND billing_provider_source='observed'),sum(estimated_cost_nanos)
 FROM model_usage_events WHERE binding_id=?`, source.BindingID).Scan(&events, &observed, &total))
	if events != 2 || observed != 2 || total != price {
		t.Fatalf("events=%d observed=%d amount=%d", events, observed, total)
	}
}

type resumeBeforeLateRead struct {
	*sqlite.Store
	collector *usagesvc.Collector
	session   domain.SessionRecord
}

func (s resumeBeforeLateRead) RefinalizeSettledUsageBinding(ctx context.Context, id int64, at time.Time) error {
	if err := s.collector.ReactivateSession(ctx, s.session.ID, s.session.Metadata.RuntimeLaunchID); err != nil {
		return err
	}
	return s.Store.RefinalizeSettledUsageBinding(ctx, id, at)
}

func TestLateSnapshotCannotFinalizeResumedBinding(t *testing.T) {
	now := time.Now().UTC()
	ctx := t.Context()
	st, session, source := newDeepSeekTestIngestion(t, &now)
	_, err := st.UpdateUsageBindingState(ctx, source.BindingID, domain.UsageBindingComplete, "", now)
	mustNoError(t, err)
	_, err = st.MarkUsageSourceState(ctx, source.ID, domain.UsageSourceComplete, "", nil, now)
	mustNoError(t, err)
	collector := usagesvc.NewCollector(st, usagesvc.SourceRoots{}, nil)
	ingestor := NewIngestor(resumeBeforeLateRead{st, collector, session}, IngestorConfig{})
	_, err = ingestor.Ingest(ctx, source.ID)
	if !errors.Is(err, domain.ErrUsageSourceRevisionConflict) {
		t.Fatalf("stale read: %v", err)
	}
	got, _, err := st.GetUsageSourceForIngestion(ctx, source.ID)
	mustNoError(t, err)
	if got.BindingState != domain.UsageBindingActive || got.Source.ByteOffset != 0 {
		t.Fatalf("stale read changed resume: %+v", got)
	}
	ingestAllWatchable(ctx, t, st, ingestor)
	assertTokenAggregate(t, st, session.ID, 15556+137+15807+90)
}
