package usage

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestDefaultSourceRootsResolvesOpenCodeData(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OPENCODE_DATA_DIR", "")
	got, err := DefaultSourceRoots(context.Background(), "")
	mustNoError(t, err)
	if want := filepath.Join(home, ".local", "share", "opencode"); got.OpenCodeData != want {
		t.Fatalf("OpenCode data root = %q, want %q", got.OpenCodeData, want)
	}

	dataHome := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataHome)
	got, err = DefaultSourceRoots(context.Background(), "")
	mustNoError(t, err)
	if got.OpenCodeData != filepath.Join(dataHome, "opencode") {
		t.Fatalf("root = %q, want XDG_DATA_HOME %q", got.OpenCodeData, dataHome)
	}

	openCodeDir := t.TempDir()
	t.Setenv("OPENCODE_DATA_DIR", openCodeDir)
	got, err = DefaultSourceRoots(context.Background(), "")
	mustNoError(t, err)
	if got.OpenCodeData != openCodeDir {
		t.Fatalf("root = %q, want explicit data dir", got.OpenCodeData)
	}
}

func TestCollectorRegistersOpenCodeFamilyDatabaseForNativeSession(t *testing.T) {
	const nativeID = "ses_1fd2e72e8ffeUicgn3R3RsfdYt"
	tests := []struct {
		harness domain.AgentHarness
		dbName  string
		kind    domain.UsageSourceKind
		roots   func(string) SourceRoots
	}{
		{domain.HarnessOpenCode, "opencode.db", domain.UsageSourceOpenCodeDB, func(root string) SourceRoots { return SourceRoots{OpenCodeData: root} }},
	}
	for _, tt := range tests {
		t.Run(string(tt.harness), func(t *testing.T) {
			if !SupportedHarness(tt.harness) {
				t.Fatalf("%s usage is not reported as supported", tt.harness)
			}
			store := collectorTestStore(t)
			session := collectorTestSession(t, store, tt.harness, nativeID, false)
			root := t.TempDir()
			path := filepath.Join(root, tt.dbName)
			writeOpenCodeSessionDB(t, path, nativeID)
			collector := NewCollector(store, tt.roots(root), nil)

			mustNoError(t, collector.RecordHook(context.Background(), session.ID, HookSignal{
				Harness: tt.harness, Event: "session-start", NativeSessionID: nativeID,
			}))
			bindings, err := store.ListUsageBindingsForSession(context.Background(), session.ID)
			if err != nil || len(bindings) != 1 || bindings[0].NativeRootID != nativeID {
				t.Fatalf("bindings=%+v err=%v", bindings, err)
			}
			sources, err := store.ListUsageSourcesForBinding(context.Background(), bindings[0].ID)
			if err != nil || len(sources) != 1 || sources[0].Kind != tt.kind ||
				sources[0].NativeSessionID != nativeID || sources[0].ArtifactPath != canonicalUsagePath(t, path) {
				t.Fatalf("sources=%+v err=%v", sources, err)
			}
		})
	}
}

func TestValidateOpenCodeFamilySourceRejectsOtherDatabases(t *testing.T) {
	root := t.TempDir()
	openCodeDB := filepath.Join(root, "opencode.db")
	export := filepath.Join(root, "session-export.db")
	writeUsageFixture(t, openCodeDB, "SQLite format 3\x00")
	writeUsageFixture(t, export, "SQLite format 3\x00")
	collector := NewCollector(collectorTestStore(t), SourceRoots{OpenCodeData: root}, nil)
	const nativeID = "ses_1fd2e72e8ffeUicgn3R3RsfdYt"

	resolved, _, _, err := collector.validateSourcePath(context.Background(), domain.HarnessOpenCode, "", export)
	mustNoError(t, err)
	openCode := domain.UsageBindingRecord{Harness: domain.HarnessOpenCode, NativeRootID: nativeID}
	if err := validateSourceAttribution(
		context.Background(), openCode, domain.UsageSourceOpenCodeDB, nativeID, "", resolved, "",
	); err == nil {
		t.Fatal("accepted a database other than OpenCode's opencode.db")
	}
	if _, _, _, err := collector.validateSourcePath(
		context.Background(), domain.HarnessOpenCode, "", filepath.Join(root, "opencode.jsonl"),
	); err == nil {
		t.Fatal("accepted a non-database OpenCode source")
	}
}

func writeOpenCodeSessionDB(t *testing.T, path string, ids ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	mustNoError(t, err)
	defer func() { _ = db.Close() }()
	_, err = db.Exec(`CREATE TABLE session (id TEXT PRIMARY KEY)`)
	mustNoError(t, err)
	for _, id := range ids {
		_, err = db.Exec(`INSERT INTO session (id) VALUES (?)`, id)
		mustNoError(t, err)
	}
}

func TestCollectorFindsTheReleaseChannelDatabaseHoldingTheSession(t *testing.T) {
	const nativeID = "ses_e5ae49e2cffewYM3wbJnh0EEBm"
	root := t.TempDir()
	writeOpenCodeSessionDB(t, filepath.Join(root, "opencode.db"), "ses_older")
	rc := filepath.Join(root, "opencode-rc.db")
	writeOpenCodeSessionDB(t, rc, nativeID)
	writeOpenCodeSessionDB(t, filepath.Join(root, "session-export.db"), nativeID)

	got, err := discoverOpenCodeFamilyDB(context.Background(), root, openCodeApp, nativeID)
	if err != nil || got != rc {
		t.Fatalf("discovered %q, %v; want %q", got, err, rc)
	}
	if got, err := discoverOpenCodeFamilyDB(context.Background(), root, openCodeApp, "ses_missing"); err != nil || got != "" {
		t.Fatalf("session no database lists = %q, %v; want none yet", got, err)
	}
	for name, want := range map[string]bool{
		"opencode.db": true, "opencode-rc.db": true, "opencode-dev.db": true, "opencode-1.2.db": true,
		"opencode.db-wal": false, "opencode-rc.db-shm": false, "opencode-.db": false, "session-export.db": false,
		"opencode-RC.db": false, "other.db": false,
	} {
		if got := openCodeFamilyDBName(name, openCodeApp); got != want {
			t.Errorf("openCodeFamilyDBName(%q) = %v, want %v", name, got, want)
		}
	}
}
