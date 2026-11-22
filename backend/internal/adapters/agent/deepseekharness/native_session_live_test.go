package deepseekharness

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// This performs only local native persistence I/O. Point the explicit opt-in
// variables at a disposable, settled DSH session; never discover a user source.
func TestLiveNativeWorkspaceForkPreservesSourceAndRetries(t *testing.T) {
	id, cwd, home := os.Getenv("AO_LIVE_DSH_NATIVE_ID"), os.Getenv("AO_LIVE_DSH_NATIVE_CWD"), os.Getenv("AO_LIVE_DSH_NATIVE_HOME")
	if id == "" || cwd == "" || home == "" {
		t.Skip("set AO_LIVE_DSH_NATIVE_ID/CWD/HOME for an isolated provider persistence test")
	}
	ctx := context.Background()
	p := New()
	env := map[string]string{"DSH_HOME": home}
	data := t.TempDir()
	source, err := p.ReadNativeSession(ctx, id, cwd, data, env)
	if err != nil {
		t.Fatal(err)
	}
	target := ports.ForkTarget{SessionID: domain.SessionID(t.Name()), WorkspacePath: t.TempDir(), DataDir: data, Env: env}
	child, err := p.ForkNativeSession(ctx, id, cwd, "", target)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := p.ReadNativeSession(ctx, child, target.WorkspacePath, data, env)
	if err != nil {
		t.Fatal(err)
	}
	if child == id || copied.Header.ID != child || copied.Header.Cwd != target.WorkspacePath || len(copied.Events) <= len(source.Events) || !reflect.DeepEqual(copied.Events[:len(source.Events)], source.Events) {
		t.Fatal("native prefix/identity/workspace mismatch")
	}
	again, err := p.ForkNativeSession(ctx, id, cwd, "", target)
	if err != nil || again != child {
		t.Fatal("native copy retry failed", again, err)
	}
	if _, err := p.ReadNativeSession(ctx, id, target.WorkspacePath, data, env); err == nil {
		t.Fatal("accepted source in another workspace")
	}
	if _, err := p.ForkNativeSession(ctx, id, cwd, "unknown-cut", target); err == nil {
		t.Fatal("silently copied beyond an unknown cut")
	}
	after, err := p.ReadNativeSession(ctx, id, cwd, data, env)
	if err != nil || !reflect.DeepEqual(source, after) {
		t.Fatal("modified source native history", err)
	}
}
