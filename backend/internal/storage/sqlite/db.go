// Package sqlite owns SQLite connection setup and goose-managed schema
// migrations. Typed CRUD lives in the store subpackage; this package keeps the
// public Open entrypoint and compatibility aliases for callers.
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/pressly/goose/v3"

	sqlitestore "github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"

	// modernc.org/sqlite is the pure-Go (CGO-free) SQLite driver — chosen so the
	// daemon cross-compiles and ships as a static binary with no libsqlite/CGO
	// toolchain dependency, at the cost of some raw throughput vs a C-backed driver.
	_ "modernc.org/sqlite"
)

// Store is the SQLite-backed persistence layer.
type Store = sqlitestore.Store

//go:embed migrations/*.sql
var migrationsFS embed.FS

// pragmas are applied on every connection open. WAL + NORMAL lets readers run
// concurrently with the writer; busy_timeout absorbs brief writer contention;
// foreign_keys enforces the cascades and the CDC triggers' lookups;
// journal_size_limit (32 MiB, per connection) makes the writer cut the -wal file
// back to that size when it resets the log, instead of leaving it at its
// high-water mark until the last connection closes.
const pragmas = "?_pragma=journal_mode(WAL)" +
	"&_pragma=busy_timeout(5000)" +
	"&_pragma=foreign_keys(ON)" +
	"&_pragma=synchronous(NORMAL)" +
	"&_pragma=journal_size_limit(33554432)"

const readOnlyPragmas = "?mode=ro" +
	"&_pragma=busy_timeout(5000)" +
	"&_pragma=foreign_keys(ON)"

// maxReaders caps the reader pool. WAL allows many concurrent readers.
const maxReaders = 8

// databaseURI preserves filesystem characters instead of interpreting them as
// SQLite URI parameters/fragments. Both pools and read-only opens must address
// the same literal file, including percent signs and Windows drive paths.
func databaseURI(dataDir string) string {
	file := url.URL{Path: filepath.Join(dataDir, "ao.db")}
	return "file:" + file.EscapedPath()
}

// An older raw file: URI may have stored this directory's data elsewhere. Do
// not silently replace that database with an empty one after fixing the URI.
func checkLegacyDatabasePath(dataDir string) error {
	intended := filepath.Join(dataDir, "ao.db")
	if _, err := os.Stat(intended); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect intended database: %w", err)
	}
	raw := intended
	if end := strings.IndexAny(raw, "?#"); end >= 0 {
		raw = raw[:end]
	}
	var decoded strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] == '%' && i+2 < len(raw) {
			if value, err := url.PathUnescape(raw[i : i+3]); err == nil {
				if value[0] == 0 {
					break
				}
				decoded.WriteString(value)
				i += 2
				continue
			}
		}
		decoded.WriteByte(raw[i])
	}
	legacy := decoded.String()
	if legacy == intended {
		return nil
	}
	info, err := os.Stat(legacy)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect legacy database path: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(legacy)
	if err != nil {
		return fmt.Errorf("inspect legacy database: %w", err)
	}
	var header [16]byte
	n, readErr := io.ReadFull(file, header[:])
	_ = file.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return fmt.Errorf("inspect legacy database: %w", readErr)
	}
	if n == len(header) && string(header[:]) == "SQLite format 3\x00" {
		return fmt.Errorf("legacy SQLite path parsing stored data at %q; refusing to create an empty database at %q: stop Orchestrator and recover the legacy database explicitly before retrying", legacy, intended)
	}
	return nil
}

// Open opens (creating if absent) the SQLite database under dataDir and returns
// a Store. It uses TWO pools against the same file:
//
//   - a single WRITER connection (writeDB, MaxOpenConns=1): every write goes
//     here, so a write and the CDC triggers' subqueries it fires always see the
//     prior writes on the same connection (read-your-writes). This is required
//     because the pr/pr_checks triggers SELECT from sessions/pr to fill in the
//     event's project_id; a pooled writer could land that read on a connection
//     that hasn't caught up to the commit and read NULL.
//   - a READER pool (readDB, MaxOpenConns=maxReaders): all reads scale across
//     it; WAL readers see the latest committed snapshot.
func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	if err := checkLegacyDatabasePath(dataDir); err != nil {
		return nil, err
	}
	dsn := databaseURI(dataDir) + pragmas

	writeDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite writer: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	if err := migrate(writeDB); err != nil {
		_ = writeDB.Close()
		return nil, err
	}
	store, err := withSearchIndex(dataDir, dsn, writeDB)
	if err != nil {
		_ = writeDB.Close()
		return nil, err
	}
	return store, nil
}

// withSearchIndex opens the reader pool beside an open, migrated writer, then
// the optional session search index (search_db.go).
//
// The index never decides whether the store opens: one that cannot be opened
// is recorded on the store (SessionSearchUnavailable) and search stays off,
// while every other read and write works as usual.
func withSearchIndex(dataDir, dsn string, writeDB *sql.DB) (*Store, error) {
	readDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite reader: %w", err)
	}
	readDB.SetMaxOpenConns(maxReaders)
	readDB.SetMaxIdleConns(maxReaders)
	store := sqlitestore.NewStore(writeDB, readDB)

	if sessionSearchSwitchedOff() {
		store.SetSearchUnavailable(errSessionSearchOff)
		return store, nil
	}
	searchDB, reset, err := openSearchWriter(dataDir, writeDB)
	if err != nil {
		store.SetSearchUnavailable(fmt.Errorf("open session search index: %w", err))
		return store, nil
	}
	searchReaders, err := openSearchReaders(dataDir, dsn)
	if err != nil {
		_ = searchDB.Close()
		store.SetSearchUnavailable(fmt.Errorf("open session search readers: %w", err))
		return store, nil
	}
	store.SetSearchIndex(searchDB, searchReaders, reset)
	return store, nil
}

// OpenReadOnly opens an existing SQLite database under dataDir without creating
// the directory, opening a writable connection, or running migrations.
func OpenReadOnly(ctx context.Context, dataDir string) (*Store, error) {
	dsn := databaseURI(dataDir) + readOnlyPragmas

	writeDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite read-only writer: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	if err := writeDB.PingContext(ctx); err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("open sqlite read-only writer: %w", err)
	}

	readDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("open sqlite read-only reader: %w", err)
	}
	readDB.SetMaxOpenConns(maxReaders)
	readDB.SetMaxIdleConns(maxReaders)
	if err := readDB.PingContext(ctx); err != nil {
		_ = readDB.Close()
		_ = writeDB.Close()
		return nil, fmt.Errorf("open sqlite read-only reader: %w", err)
	}

	return sqlitestore.NewStore(writeDB, readDB), nil
}

// gooseMu serialises calls into goose. goose v3 keeps its baseFS / logger /
// dialect as package-level globals (goose.SetBaseFS, goose.SetLogger,
// goose.SetDialect), so two concurrent Open() calls — uncommon in production
// but normal in -race test runs — race on those writes. The cost of holding the
// mutex is one process-startup migration; readers and writers afterwards never
// touch goose.
var gooseMu sync.Mutex

// cachedMigrationVersion holds the one-time computed expected migration version.
// The first call to expectedMigrationVersion populates it; subsequent calls
// return the cached value without re-scanning embedded files or touching goose
// globals.
var cachedMigrationVersion struct {
	sync.Once
	version int64
	err     error
}

// expectedMigrationVersion returns the highest version number among the
// embedded migration files. This is the version a fully-migrated database must
// have recorded as applied in goose_db_version.
//
// The result is computed once and cached for the lifetime of the process.
func expectedMigrationVersion() (int64, error) {
	cachedMigrationVersion.Do(func() {
		cachedMigrationVersion.err = computeExpectedMigrationVersion()
	})
	return cachedMigrationVersion.version, cachedMigrationVersion.err
}

func computeExpectedMigrationVersion() error {
	gooseMu.Lock()
	defer gooseMu.Unlock()
	goose.SetBaseFS(migrationsFS)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("sqlite3"); err != nil {
		return fmt.Errorf("set goose dialect: %w", err)
	}
	migrations, err := goose.CollectMigrations("migrations", 0, goose.MaxVersion)
	if err != nil {
		return fmt.Errorf("collect migrations: %w", err)
	}
	if len(migrations) == 0 {
		return fmt.Errorf("no embedded migrations found")
	}
	cachedMigrationVersion.version = migrations[len(migrations)-1].Version
	return nil
}

// OpenPreMigrated opens an already-fully-migrated SQLite database under
// dataDir, skipping all migration and repair logic. It is intended for test
// helpers that clone a known-good template database and need to open the copy
// without paying the ~55 ms migration overhead on every clone.
//
// It verifies that the database's goose_db_version records the expected
// current migration version; if the database is stale or has never been
// migrated, it returns an error so the caller can fall back to the production
// Open path rather than silently using an incompatible schema.
//
// Migration tests and any code that needs the production startup path must
// continue to call Open, not this function.
func OpenPreMigrated(dataDir string) (*Store, error) {
	want, err := expectedMigrationVersion()
	if err != nil {
		return nil, fmt.Errorf("determine expected migration version: %w", err)
	}

	dsn := databaseURI(dataDir) + pragmas

	writeDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite writer: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)

	var got int64
	if err := writeDB.QueryRow(
		`SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied = 1`,
	).Scan(&got); err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("read applied migration version: %w", err)
	}
	if got != want {
		_ = writeDB.Close()
		return nil, fmt.Errorf(
			"database schema version mismatch: database has version %d but binary expects %d; "+
				"the template is stale — rebuild it with a full sqlite.Open call",
			got, want,
		)
	}

	store, err := withSearchIndex(dataDir, dsn, writeDB)
	if err != nil {
		_ = writeDB.Close()
		return nil, err
	}
	return store, nil
}

func migrate(db *sql.DB) error {
	gooseMu.Lock()
	defer gooseMu.Unlock()
	goose.SetBaseFS(migrationsFS)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("sqlite3"); err != nil {
		return err
	}
	migrations, err := goose.CollectMigrations("migrations", 0, goose.MaxVersion)
	if err != nil {
		return err
	}
	var exists int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_schema WHERE name = 'goose_db_version'`).Scan(&exists); err != nil {
		return err
	}
	if exists != 0 {
		var version int64
		if err := db.QueryRow(`SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied = 1`).Scan(&version); err != nil {
			return err
		}
		if version > migrations[len(migrations)-1].Version {
			return fmt.Errorf("database schema %d is newer than this daemon", version)
		}
		if version < forkBaselineVersion {
			if version < forkMinimumSourceVersion {
				return fmt.Errorf("database schema %d predates the supported fork transition (%d)", version, forkMinimumSourceVersion)
			}
			if err := rebuildForkBaseline(db); err != nil {
				return fmt.Errorf("upgrade to fork baseline: %w", err)
			}
		}
	} else {
		var tables int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tables); err != nil {
			return err
		}
		if tables != 0 {
			return fmt.Errorf("database has tables but no migration version; refusing to replace it")
		}
	}
	if err := goose.Up(db, "migrations"); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}
	return verifySchema(db)
}

func verifySchema(db *sql.DB) error {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_schema WHERE type='trigger' AND name='sessions_revision_update'`).Scan(&count); err != nil {
		return err
	}
	if count != 1 {
		return fmt.Errorf("database schema is missing sessions_revision_update")
	}
	return nil
}
