package taskworkflow_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

var taskStateSQL = regexp.MustCompile(`(?i)\b(?:UPDATE\s+|INSERT\s+INTO\s+|DELETE\s+FROM\s+)task_workflows\b`)

// Discover generated writer names from their SQL, so adding or renaming a
// query cannot silently bypass the architectural rule. Migrations and CDC
// triggers establish/invalidate aggregates and intentionally live elsewhere.
func TestTaskLifecycleWritesStayInsideTransitionAuthority(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate source tree")
	}
	root := filepath.Dir(filepath.Dir(file))
	writers := map[string]bool{"ProjectTaskLifecycleToSession": true}
	queries, err := filepath.Glob(filepath.Join(root, "storage/sqlite/queries/*.sql"))
	if err != nil || len(queries) == 0 {
		t.Fatalf("query inventory: %v", err)
	}
	for _, path := range queries {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, query := range strings.Split(string(data), "-- name: ")[1:] {
			if taskStateSQL.MatchString(query) {
				writers[strings.Fields(query)[0]] = true
			}
		}
	}
	if len(writers) < 2 {
		t.Fatal("task state queries were not discovered")
	}
	approved := filepath.Join(root, "storage/sqlite/store/task_workflow.go")
	var owned int
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path == filepath.Join(root, "storage/sqlite/gen") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		violations := taskStateWriteSites(t, path, data, writers)
		if path == approved {
			owned += len(violations)
		} else {
			for _, site := range violations {
				t.Errorf("task lifecycle write outside transition authority: %s", site)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if owned < 2 {
		t.Fatal("transition authority did not own the lifecycle and legacy projection writes")
	}
}

func taskStateWriteSites(t *testing.T, filename string, source []byte, writers map[string]bool) []string {
	t.Helper()
	positions := token.NewFileSet()
	file, err := parser.ParseFile(positions, filename, source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var sites []string
	ast.Inspect(file, func(node ast.Node) bool {
		switch value := node.(type) {
		case *ast.SelectorExpr:
			if writers[value.Sel.Name] {
				sites = append(sites, positions.Position(value.Pos()).String())
			}
		case *ast.BasicLit:
			if value.Kind == token.STRING {
				text, err := strconv.Unquote(value.Value)
				if err == nil && taskStateSQL.MatchString(text) {
					sites = append(sites, positions.Position(value.Pos()).String())
				}
			}
		}
		return true
	})
	return sites
}

func TestTaskLifecycleBoundaryDetectsQueriesAndRawSQL(t *testing.T) {
	for _, statement := range []string{
		`q.FutureLifecycleWriter(ctx, params)`,
		`writer := q.FutureLifecycleWriter; _ = writer`,
		"db.ExecContext(ctx, `UPDATE task_workflows SET lifecycle='completed'`)",
	} {
		sites := taskStateWriteSites(t, "bypass.go", []byte("package bypass; func mutate(){"+statement+"}"), map[string]bool{"FutureLifecycleWriter": true})
		if len(sites) == 0 {
			t.Fatalf("bypass undetected: %s", statement)
		}
	}
	if sites := taskStateWriteSites(t, "read.go", []byte(`package reader; func read(){ q.GetTaskWorkflow(ctx, id) }`), map[string]bool{"FutureLifecycleWriter": true}); len(sites) != 0 {
		t.Fatalf("read rejected: %v", sites)
	}
}
