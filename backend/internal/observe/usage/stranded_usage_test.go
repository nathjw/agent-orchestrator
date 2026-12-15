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

type beforeSourceReactivation struct {
	*sqlite.Store
	before func() error
}

func (s beforeSourceReactivation) ReactivateUsageSource(ctx context.Context, id int64, at time.Time) (bool, error) {
	if err := s.before(); err != nil {
		return false, err
	}
	return s.Store.ReactivateUsageSource(ctx, id, at)
}

type resumeOnLateRead struct {
	*sqlite.Store
	session      domain.SessionRecord
	duringResume bool
}

func (s resumeOnLateRead) RefinalizeSettledUsageBinding(ctx context.Context, source domain.UsageSourceRecord, at time.Time) error {
	refinalize := func() error {
		return s.Store.RefinalizeSettledUsageBinding(ctx, source, at)
	}
	if s.duringResume {
		// Pause resume just before the first source write. Let the delayed
		// read commit refinalization, then finish resume before it writes its cursor.
		paused := beforeSourceReactivation{s.Store, refinalize}
		collector := usagesvc.NewCollector(paused, usagesvc.SourceRoots{}, nil)
		return collector.ReactivateSession(ctx, s.session.ID, s.session.Metadata.RuntimeLaunchID)
	}
	collector := usagesvc.NewCollector(s.Store, usagesvc.SourceRoots{}, nil)
	if err := collector.ReactivateSession(ctx, s.session.ID, s.session.Metadata.RuntimeLaunchID); err != nil {
		return err
	}
	return refinalize()
}

func TestLateSnapshotCannotFinalizeResumedBinding(t *testing.T) {
	now := time.Now().UTC()
	ctx := t.Context()
	st, session, source := newDeepSeekTestIngestion(t, &now)
	_, err := st.UpdateUsageBindingState(ctx, source.BindingID, domain.UsageBindingComplete, "", now)
	mustNoError(t, err)
	_, err = st.MarkUsageSourceState(ctx, source.ID, domain.UsageSourceComplete, "", nil, now)
	mustNoError(t, err)
	ingestor := NewIngestor(resumeOnLateRead{Store: st, session: session}, IngestorConfig{})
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

func TestLateCodexReadCannotFinalizeResumedBudgetBinding(t *testing.T) {
	t.Run("after resume", func(t *testing.T) { testLateCodexRead(t, false) })
	t.Run("before first source write", func(t *testing.T) { testLateCodexRead(t, true) })
}

func testLateCodexRead(t *testing.T, duringResume bool) {
	ctx := t.Context()
	st, src, path, now := seedCodexIngestionSource(t, t.TempDir())
	original, _, err := st.GetUsageSourceForIngestion(ctx, src.ID)
	mustNoError(t, err)
	session, _, err := st.GetSession(ctx, original.SessionID)
	mustNoError(t, err)
	_, err = st.UpdateUsageBindingState(ctx, src.BindingID, domain.UsageBindingPartial, domain.UsageErrorCodexSourceBudgetExceeded, now)
	mustNoError(t, err)
	_, err = st.MarkUsageSourceState(ctx, src.ID, domain.UsageSourceComplete, "", nil, now)
	mustNoError(t, err)
	appendJSONLRecord(t, path, []byte(`{"type":"session_meta","payload":{"id":"codex-root","model_provider":"openai"}}`))
	appendJSONLRecord(t, path, codexTokenLine("2026-07-01T10:00:00Z", 100, 60, 0, 20, 5))
	stale := NewIngestor(resumeOnLateRead{Store: st, session: session, duringResume: duringResume}, IngestorConfig{})
	_, err = stale.Ingest(ctx, src.ID)
	if !errors.Is(err, domain.ErrUsageSourceRevisionConflict) {
		t.Fatalf("stale read: %v", err)
	}
	got, _, err := st.GetUsageSourceForIngestion(ctx, src.ID)
	mustNoError(t, err)
	if got.BindingState != domain.UsageBindingPartial || !got.BudgetOpen || got.Source.State != domain.UsageSourceActive || got.Source.ByteOffset != 0 {
		t.Errorf("resume overwritten by stale read: %+v", got)
	}
	fresh := NewIngestor(st, IngestorConfig{})
	result, err := fresh.Ingest(ctx, src.ID)
	mustNoError(t, err)
	got, _, err = st.GetUsageSourceForIngestion(ctx, src.ID)
	mustNoError(t, err)
	if got.BindingState != domain.UsageBindingPartial || !got.BudgetOpen || got.Source.State != domain.UsageSourceActive || got.Source.ByteOffset == 0 || result.RetryAt != nil {
		t.Fatalf("fresh read ended live collection: %+v", got)
	}
	assertTokenAggregate(t, st, session.ID, 120)
}

func TestRecoveredClaudeSubagentWaitsForMain(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	st, session := seedUsageTestSession(t, t.TempDir(), "usage", domain.HarnessClaudeCode, domain.ActivityIdle, "main", now)
	roots := usagesvc.SourceRoots{ClaudeProjects: t.TempDir()}
	dir := filepath.Join(roots.ClaudeProjects, "project")
	sub := filepath.Join(dir, "main", "subagents", "agent-sub.jsonl")
	message := func(id string) string {
		return `{"type":"assistant","uuid":"` + id + `","message":{"id":"` + id + `","model":"claude-x","stop_reason":"end_turn","usage":{"input_tokens":8,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":2}}}` + "\n"
	}
	writeLine(t, sub, message("child"))
	collector := usagesvc.NewCollector(st, roots, nil)
	mustNoError(t, collector.RecordHook(ctx, session.ID, usagesvc.HookSignal{Harness: session.Harness, Event: "subagent-stop", NativeSessionID: "main", SubagentID: "sub", SubagentTranscriptPath: sub}))
	mustNoError(t, sqlitetest.ArchiveTask(ctx, st, session.ID))
	ingestor := NewIngestor(st, IngestorConfig{Clock: func() time.Time { return now }})
	settle := func() domain.UsageBindingRecord {
		t.Helper()
		mustNoError(t, collector.ReconcileSources(ctx, -1))
		ingestAllWatchable(ctx, t, st, ingestor)
		now = now.Add(time.Minute)
		ingestAllWatchable(ctx, t, st, ingestor)
		binding, _, err := st.GetUsageBinding(ctx, session.ID, session.Harness, "main")
		mustNoError(t, err)
		return binding
	}
	pending := settle()
	if pending.State != domain.UsageBindingFinalizing || pending.LastErrorCode != domain.UsageErrorSourceDiscoveryPending {
		t.Errorf("missing main was settled: %+v", pending)
	}
	assertTokenAggregate(t, st, session.ID, 10)
	writeLine(t, filepath.Join(dir, "main.jsonl"), message("parent"))
	if got := settle(); got.State != domain.UsageBindingComplete || got.LastErrorCode != "" {
		t.Fatalf("late main: %+v", got)
	}
	settle()
	assertTokenAggregate(t, st, session.ID, 20)
}
