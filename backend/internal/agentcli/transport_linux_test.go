package agentcli

import (
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/unix"
)

// Reproduce max_user_instances exhaustion without consuming the host's watches
// or changing its limits. The broker keeps its existing watcher in the parent;
// only the CLI subprocess is denied new inotify instances.
func TestFilesystemLaunchWithoutInotify(t *testing.T) {
	const childEnv = "AO_AGENTCLI_TEST_NO_INOTIFY"
	if os.Getenv(childEnv) == "1" {
		// Synchronize the filter across Go's threads so scheduling cannot bypass
		// the injected failure. No subprocesses are started after this point.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		filter := []unix.SockFilter{
			{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0}, // seccomp_data.nr
			{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_INOTIFY_INIT1, Jf: 1},
			{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EMFILE)},
			{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
		}
		program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
		if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&program))); errno != 0 {
			t.Fatal(errno)
		}
		watcher, err := fsnotify.NewWatcher()
		if watcher != nil {
			_ = watcher.Close()
		}
		if !errors.Is(err, unix.EMFILE) {
			t.Fatalf("inotify fault injection failed: %v", err)
		}
		client, active, err := Client(os.Getenv)
		if err != nil || !active {
			t.Fatal(active, err)
		}
		status, body := doCall(t, client, http.MethodPost, "/api/v1/work-queue/items/item/launch", `{"attemptId":"saved-attempt"}`)
		if status != http.StatusAccepted || body != `{"launched":true}` {
			t.Fatal(status, body)
		}
		return
	}

	b, _ := testBroker(t)
	_, env := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, true)
	// Force the real socket-to-filesystem fallback in the child.
	env[EnvSocket] = b.root + "/missing.sock"
	var calls atomic.Int32
	startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/work-queue/items/item/launch" {
			t.Errorf("unexpected dispatch: %s %s", r.Method, r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != `{"attemptId":"saved-attempt"}` {
			t.Errorf("saved attempt changed: %s, %v", body, err)
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"launched":true}`))
	}))
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestFilesystemLaunchWithoutInotify$", "-test.timeout=15s")
	cmd.Env = append(os.Environ(), childEnv+"=1")
	for key, value := range env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("CLI failed with inotify unavailable: %v\n%s", err, output)
	}
	if calls.Load() != 1 {
		t.Fatalf("launch dispatched %d times, want once", calls.Load())
	}
	entries, err := os.ReadDir(env[EnvMailbox])
	if err != nil || len(entries) != 0 {
		t.Fatalf("request/response files not cleaned up: %v, %v", entries, err)
	}
}
