package mobilebridge

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// Identity is the daemon installation's stable identity as seen by paired
// clients. It is not a secret: the client compares the HostID it paired with
// against the one /api/v1/identity reports, so a private address reused on a
// different network cannot be mistaken for this AO installation.
type Identity struct {
	HostID string `json:"hostId"`
}

// IdentityPath returns the identity file location under the data dir
// (~/.ao/mobile/identity.json).
func IdentityPath(dataDir string) string {
	return filepath.Join(dataDir, "mobile", "identity.json")
}

// EnsureIdentity loads the installation identity, retaining only its host ID.
// Identity belongs to the data directory, independently of host hardware.
func EnsureIdentity(path string) (Identity, error) {
	if b, err := os.ReadFile(path); err == nil {
		var existing Identity
		if json.Unmarshal(b, &existing) == nil && existing.HostID != "" {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(b, &fields); err != nil {
				return Identity{}, err
			}
			if len(fields) != 1 {
				if err := writeIdentity(path, existing); err != nil {
					return Identity{}, err
				}
			}
			return existing, nil
		}
	} else if !os.IsNotExist(err) {
		return Identity{}, fmt.Errorf("read host identity: %w", err)
	}
	issued := Identity{HostID: "h_" + uuid.NewString()}
	if err := writeIdentity(path, issued); err != nil {
		return Identity{}, err
	}
	return issued, nil
}

func writeIdentity(path string, id Identity) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("mkdir mobile dir: %w", err)
	}
	b, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return err
	}
	// Replace atomically so purging obsolete metadata cannot truncate the paired identity.
	file, err := os.CreateTemp(filepath.Dir(path), ".identity-*")
	if err != nil {
		return fmt.Errorf("create host identity: %w", err)
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if _, err := file.Write(append(b, '\n')); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("replace host identity: %w", err)
	}
	return nil
}

// EnsureLocalIdentity loads the stable host identity under the data directory.
func EnsureLocalIdentity(dataDir string) (Identity, error) {
	return EnsureIdentity(IdentityPath(dataDir))
}
