package usage

import (
	"context"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestCollectorBindsDeepSeekSessionLogs(t *testing.T) {
	const nativeID = "bbeef2fa-f748-4ed4-bd69-73f91f71f8dc"
	ctx := context.Background()
	started := time.Now().UTC().Add(-time.Minute)
	header := func(cwd string) string {
		return `{"type":"session","version":4,"id":"` + nativeID + `","createdAt":` +
			strconv.FormatInt(started.Add(2*time.Second).UnixMilli(), 10) + `,"cwd":"` + cwd + `"}` + "\n"
	}
	writeLog := func(t *testing.T, path, content string) {
		t.Helper()
		encoder, err := zstd.NewWriter(nil)
		mustNoError(t, err)
		writeUsageFixture(t, path, string(encoder.EncodeAll([]byte(content), nil)))
	}
	for _, mode := range []domain.SessionMode{domain.SessionModeTUI, domain.SessionModeChat} {
		t.Run(string(mode), func(t *testing.T) {
			store := collectorTestStore(t)
			workspace := t.TempDir()
			metadata := domain.SessionMetadata{WorkspacePath: workspace}
			if mode == domain.SessionModeChat {
				metadata = domain.SessionMetadata{ProviderConversationID: nativeID}
			}
			session, err := store.CreateSession(ctx, domain.SessionRecord{
				ProjectID: "usage-test", Kind: domain.KindWorker, Harness: domain.HarnessDeepSeek, Mode: mode,
				Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: started},
				Metadata: metadata, CreatedAt: started, UpdatedAt: started,
			})
			mustNoError(t, err)
			root := t.TempDir()
			dir := filepath.Join(root, "--repo--", nativeID)
			path := filepath.Join(dir, "session.v4.jsonl.zstd")
			writeLog(t, path, header(workspace))
			writeLog(t, filepath.Join(dir, "session.jsonl.zstd"), header(workspace))
			collector := NewCollector(store, SourceRoots{DeepSeekSessions: root}, nil)

			mustNoError(t, collector.BackfillActive(ctx))
			bindings, err := store.ListUsageBindingsForSession(ctx, session.ID)
			if err != nil || len(bindings) != 1 || bindings[0].NativeRootID != nativeID {
				t.Fatalf("bindings = %+v, err=%v", bindings, err)
			}
			sources, err := store.ListUsageSourcesForBinding(ctx, bindings[0].ID)
			if err != nil || len(sources) != 1 || sources[0].Kind != domain.UsageSourceDeepSeekSession ||
				sources[0].ArtifactPath != canonicalUsagePath(t, path) {
				t.Fatalf("sources = %+v, err=%v", sources, err)
			}
		})
	}
}

func TestCollectorRepairsOnlyStrandedOpenBindings(t *testing.T) {
	ctx := t.Context()
	st := collectorTestStore(t)
	now := time.Now().UTC()
	archived := collectorTestChatSession(t, st, domain.HarnessDeepSeek, "missing", false)
	live := collectorTestChatSession(t, st, domain.HarnessDeepSeek, "live", false)
	current := seedCollectorUsageBinding(t, st, live, "live", domain.UsageBindingActive, now, "")
	missing := seedCollectorUsageBinding(t, st, archived, "missing", domain.UsageBindingDiscovering, now, domain.UsageErrorSourceDiscoveryPending)
	broken := seedCollectorUsageBinding(t, st, archived, "broken", domain.UsageBindingActive, now, "")
	complete := seedCollectorUsageBinding(t, st, archived, "older", domain.UsageBindingComplete, now, "")
	partial := seedCollectorUsageBinding(t, st, archived, "old-partial", domain.UsageBindingPartial, now, domain.UsageErrorMalformedJSONL)
	root := t.TempDir()
	retry := now.Add(time.Minute)
	source, err := st.InsertUsageSource(ctx, domain.UsageSourceRecord{
		BindingID: broken.ID, Kind: domain.UsageSourceDeepSeekSession, NativeSessionID: broken.NativeRootID,
		ArtifactPath: filepath.Join(root, "repo", "broken", deepseekSessionLogName), FileIdentity: deepseekSnapshotIdentity,
		ByteOffset: 42, State: domain.UsageSourceError, FailureCount: 3, LastErrorCode: domain.UsageErrorArtifactMissing,
		NextRetryAt: &retry, UpdatedAt: now,
	})
	mustNoError(t, err)
	mustNoError(t, sqlitetest.ArchiveTask(ctx, st, archived.ID))
	collector := NewCollector(st, SourceRoots{DeepSeekSessions: root}, nil)
	for range 4 {
		mustNoError(t, collector.ReconcileSources(ctx, 1))
	}
	for _, original := range []domain.UsageBindingRecord{current, complete, partial, missing, broken} {
		got, ok, err := st.GetUsageBinding(ctx, original.SessionID, original.Harness, original.NativeRootID)
		mustNoError(t, err)
		if !ok {
			t.Fatal("lost binding")
		}
		if original.ID == missing.ID || original.ID == broken.ID {
			if got.ID != original.ID || got.State != domain.UsageBindingFinalizing || got.LastErrorCode != domain.UsageErrorSourceDiscoveryPending {
				t.Fatalf("missing evidence: %+v", got)
			}
			if changed, err := st.CompleteUsageBindingIfSettled(ctx, got.ID, now); err != nil || changed {
				t.Fatalf("settled missing data: %v %v", changed, err)
			}
		} else if got != original {
			t.Fatalf("changed unrelated row: %+v -> %+v", original, got)
		}
	}
	got, _, err := st.GetUsageSourceForIngestion(ctx, source.ID)
	mustNoError(t, err)
	if !reflect.DeepEqual(got.Source, source) {
		t.Fatalf("lost source diagnostics: %+v -> %+v", source, got.Source)
	}
}
