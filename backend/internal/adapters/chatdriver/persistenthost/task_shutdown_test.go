package persistenthost

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestTaskShutdownFindsSideOwnersAcrossDesktopRuns(t *testing.T) {
	dataDir := t.TempDir()
	start := func(id, parent string) <-chan error {
		done := make(chan error, 1)
		cfg := Config{SessionID: id, DataDir: dataDir, Workdir: t.TempDir(), Env: append(os.Environ(), "AO_CHAT_HOST_PROVIDER_HELPER=1", "AO_SIDE_PARENT_SESSION_ID="+parent), Argv: []string{os.Args[0], "-test.run=TestProviderHelper"}}
		go func() { done <- Run(context.Background(), cfg) }()
		descriptor := awaitDescriptor(t, dataDir, id)
		if descriptor.ParentSessionID != parent {
			t.Fatalf("parent ownership was not persisted: %q", descriptor.ParentSessionID)
		}
		t.Cleanup(func() { _ = Shutdown(context.Background(), dataDir, id) })
		return done
	}
	old := start("btw-old-owned", "task-one")
	current := start("btw-current-owned", "task-one")
	other := start("btw-current-other", "task-two")
	if err := ShutdownTaskHosts(t.Context(), dataDir, "task-one"); err != nil {
		t.Fatal(err)
	}
	for _, done := range []<-chan error{old, current} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("owned provider survived task stop")
		}
	}
	select {
	case <-other:
		t.Fatal("another task's provider was stopped")
	default:
	}
	if err := ShutdownTaskHosts(t.Context(), dataDir, "task-one"); err != nil {
		t.Fatalf("repeat stop: %v", err)
	}
}

func TestTaskShutdownDoesNotInferMissingDescriptorOrUnknownSideOwnerStopped(t *testing.T) {
	dataDir := t.TempDir()
	release, err := acquireHostLock(dataDir, "task-one")
	if err != nil {
		t.Fatal(err)
	}
	if err := ShutdownTaskHosts(t.Context(), dataDir, "task-one"); !errors.Is(err, ErrOwnershipInconclusive) {
		t.Fatalf("unpublished host accepted: %v", err)
	}
	release()
	if err := writeDescriptor(dataDir, Descriptor{Version: ProtocolVersion, SessionID: "btw-legacy-side", PID: os.Getpid(), Token: "test-token", Address: "127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	if err := ShutdownTaskHosts(t.Context(), dataDir, "task-one"); !errors.Is(err, ErrOwnershipInconclusive) {
		t.Fatalf("unknown side owner accepted: %v", err)
	}
}
