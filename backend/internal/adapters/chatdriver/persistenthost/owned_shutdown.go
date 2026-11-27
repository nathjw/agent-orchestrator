package persistenthost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/processalive"
)

// ErrHostChanged refuses a delayed shutdown of a replacement host instance.
var ErrHostChanged = errors.New("persistent provider host instance changed")

// HostIdentity binds an authenticated attachment to its host instance without
// persisting the descriptor's bearer credential in a cleanup journal.
func HostIdentity(d Descriptor) string {
	if d.PID <= 0 || d.Token == "" || d.SessionID == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(d.SessionID + "\x00" + d.Token))
	return strconv.Itoa(d.PID) + ":" + hex.EncodeToString(digest[:])
}

// ShutdownOwned confirms shutdown only for the captured host instance.
func ShutdownOwned(ctx context.Context, dataDir, sessionID, identity string) error {
	return shutdownOwned(ctx, dataDir, sessionID, identity, false)
}

// ShutdownOwnedQuick applies the same fence with the provider's quick-stop policy.
func ShutdownOwnedQuick(ctx context.Context, dataDir, sessionID, identity string) error {
	return shutdownOwned(ctx, dataDir, sessionID, identity, true)
}

func shutdownOwned(ctx context.Context, dataDir, sessionID, identity string, quick bool) error {
	pidText, digest, found := strings.Cut(identity, ":")
	pid, parseErr := strconv.Atoi(pidText)
	decoded, hashErr := hex.DecodeString(digest)
	if !found || parseErr != nil || pid <= 0 || hashErr != nil || len(decoded) != sha256.Size {
		return ErrOwnershipInconclusive
	}
	d, err := readShutdownDescriptor(ctx, dataDir, sessionID)
	if errors.Is(err, os.ErrNotExist) {
		if processalive.Exited(pid) {
			return nil
		}
		return ErrOwnershipInconclusive
	}
	if err != nil {
		return err
	}
	if HostIdentity(d) != identity {
		return ErrHostChanged
	}
	return shutdownDescriptor(ctx, dataDir, sessionID, d, quick, true)
}
