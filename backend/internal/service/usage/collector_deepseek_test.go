package usage

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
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

