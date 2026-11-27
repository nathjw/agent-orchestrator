package persistenthost

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestOwnedShutdownRefusesReplacementAndUnverifiedHosts(t *testing.T) {
	cfg := Config{SessionID: "owned-retirement", DataDir: t.TempDir(), Workdir: t.TempDir(),
		Env: append(os.Environ(), "AO_CHAT_HOST_PROVIDER_HELPER=1"), Argv: []string{os.Args[0], "-test.run=TestProviderHelper"}}
	first, err := ConnectOrStart(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Shutdown(context.Background(), cfg.DataDir, cfg.SessionID) })
	descriptor, err := readDescriptor(cfg.DataDir, cfg.SessionID)
	if err != nil || first.HostIdentity == "" || first.HostIdentity != HostIdentity(descriptor) || strings.Contains(first.HostIdentity, descriptor.Token) {
		t.Fatalf("attachment identity did not preserve a private instance fence: %v", err)
	}
	oldIdentity := first.HostIdentity
	path, err := descriptorPath(cfg.DataDir, cfg.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	savedPath := path + ".saved"
	if err := os.Rename(path, savedPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename(savedPath, path) })
	if err := ShutdownOwned(t.Context(), cfg.DataDir, cfg.SessionID, oldIdentity); !errors.Is(err, ErrOwnershipInconclusive) {
		t.Fatalf("missing ownership record established death: %v", err)
	}
	if err := os.Rename(savedPath, path); err != nil {
		t.Fatal(err)
	}
	if err := ShutdownOwned(t.Context(), cfg.DataDir, "different-owner", oldIdentity); !errors.Is(err, ErrOwnershipInconclusive) {
		t.Fatalf("shutdown accepted the wrong owner: %v", err)
	}
	if err := ShutdownOwned(t.Context(), cfg.DataDir, cfg.SessionID, "unknown"); !errors.Is(err, ErrOwnershipInconclusive) {
		t.Fatalf("shutdown accepted unknown identity: %v", err)
	}
	_ = requestProviderPID(t, first, 1, "still-running")
	_ = first.Stdin.Close()
	if err := ShutdownOwned(t.Context(), cfg.DataDir, cfg.SessionID, oldIdentity); err != nil {
		t.Fatal(err)
	}
	replacement, err := ConnectOrStart(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = replacement.Stdin.Close() }()
	if replacement.HostIdentity == oldIdentity || replacement.HostIdentity == "" {
		t.Fatal("replacement reused the old host identity")
	}
	if err := ShutdownOwned(t.Context(), cfg.DataDir, cfg.SessionID, oldIdentity); !errors.Is(err, ErrHostChanged) {
		t.Fatalf("stale retirement did not fence a replacement: %v", err)
	}
	_ = requestProviderPID(t, replacement, 1, "replacement-survived")
	_ = replacement.Stdin.Close()
	if err := ShutdownOwnedQuick(t.Context(), cfg.DataDir, cfg.SessionID, replacement.HostIdentity); err != nil {
		t.Fatal(err)
	}
}
