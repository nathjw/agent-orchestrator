package mobilebridge

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

// The host key is an Ed25519 key held by this machine.

var hostKeyMu sync.Mutex

// HostKey returns the machine's host key, kept in host.key beside the Connect
// Mobile config at statePath, and makes it on first use.
func HostKey(statePath string) (ed25519.PrivateKey, error) {
	if statePath == "" {
		return nil, errors.New("no Connect Mobile config path for the host key")
	}
	hostKeyMu.Lock()
	defer hostKeyMu.Unlock()
	path := filepath.Join(filepath.Dir(statePath), "host.key")
	seed, err := os.ReadFile(path)
	switch {
	case err == nil && len(seed) == ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(seed), nil
	case err == nil:
		// Preserve the damaged file for inspection before generating a new key.
		slog.Warn("the host key file is damaged; making a new host key", "path", path, "bytes", len(seed))
		_ = os.Rename(path, path+".bad")
	case !errors.Is(err, fs.ErrNotExist):
		slog.Warn("could not read the host key", "path", path, "error", err)
		return nil, err
	}
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(path, key.Seed()); err != nil {
		slog.Warn("could not save a new host key", "path", path, "error", err)
		return nil, err
	}
	return key, nil
}

// HostPublicKey returns the public key as unpadded base64url.
func HostPublicKey(statePath string) (string, error) {
	key, err := HostKey(statePath)
	if err != nil {
		return "", err
	}
	// A private key is its seed followed by its public key.
	return base64.RawURLEncoding.EncodeToString(key[ed25519.SeedSize:]), nil
}
