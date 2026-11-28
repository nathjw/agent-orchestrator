package mobilebridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureIdentityCreatesAndPersistsAHostID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mobile", "identity.json")

	got, err := EnsureIdentity(path)
	if err != nil {
		t.Fatalf("EnsureIdentity: %v", err)
	}
	if got.HostID == "" {
		t.Fatal("no host id generated")
	}
	if !strings.HasPrefix(got.HostID, "h_") {
		t.Fatalf("host id %q lacks the h_ prefix", got.HostID)
	}

	// It must survive a daemon restart, or every restart would invalidate every
	// paired client's stored host identity.
	again, err := EnsureIdentity(path)
	if err != nil {
		t.Fatalf("second EnsureIdentity: %v", err)
	}
	if again.HostID != got.HostID {
		t.Fatalf("host id changed across restart: %q then %q", got.HostID, again.HostID)
	}
}

func TestEnsureIdentityWritesOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mobile", "identity.json")
	if _, err := EnsureIdentity(path); err != nil {
		t.Fatalf("EnsureIdentity: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("identity file mode %o, want 600", perm)
	}
}

func TestEnsureIdentityPurgesMetadataWithoutChangingHostID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.json")
	if err := os.WriteFile(path, []byte(`{"hostId":"h_paired","fingerprint":"old-hardware","fingerprints":["old-interface"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := EnsureIdentity(path)
		if err != nil || got.HostID != "h_paired" {
			t.Fatalf("identity=%+v err=%v", got, err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(b, &fields); err != nil {
			t.Fatal(err)
		}
		if len(fields) != 1 || fields["hostId"] != "h_paired" {
			t.Fatalf("retired metadata survived: %s", b)
		}
	}
}

func TestEnsureIdentityReportsReadFailure(t *testing.T) {
	if _, err := EnsureIdentity(t.TempDir()); err == nil {
		t.Fatal("directory read accepted as an identity")
	}
}
