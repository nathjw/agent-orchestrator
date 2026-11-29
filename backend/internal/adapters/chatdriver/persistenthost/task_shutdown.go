package persistenthost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/processalive"
)

func parentSessionFromEnv(env []string) string {
	var parent string
	for _, item := range env {
		if value, ok := strings.CutPrefix(item, "AO_SIDE_PARENT_SESSION_ID="); ok {
			parent = value
		}
	}
	return parent
}

// ShutdownTaskHosts survives loss of the desktop's side-chat RAM snapshot.
// Parent ownership is published with the provider descriptor before attachment.
// Unknown legacy owners cannot establish that a task has no remaining execution.
func ShutdownTaskHosts(ctx context.Context, dataDir, sessionID string) error {
	if err := shutdownConfirmed(ctx, dataDir, sessionID); err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, "chat-hosts"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "btw-") {
			continue
		}
		id := entry.Name()
		descriptor, err := readShutdownDescriptor(ctx, dataDir, id)
		if errors.Is(err, os.ErrNotExist) {
			if err := confirmNoHost(dataDir, id); err != nil {
				failures = append(failures, err)
			}
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if descriptor.ParentSessionID == "" {
			if !processalive.Exited(descriptor.PID) {
				failures = append(failures, fmt.Errorf("side provider %s has unknown task ownership: %w", id, ErrOwnershipInconclusive))
			}
			continue
		}
		if descriptor.ParentSessionID != sessionID {
			continue
		}
		if err := ShutdownOwned(ctx, dataDir, id, HostIdentity(descriptor)); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func shutdownConfirmed(ctx context.Context, dataDir, sessionID string) error {
	descriptor, err := readShutdownDescriptor(ctx, dataDir, sessionID)
	if errors.Is(err, os.ErrNotExist) {
		return confirmNoHost(dataDir, sessionID)
	}
	if err != nil {
		return err
	}
	return ShutdownOwned(ctx, dataDir, sessionID, HostIdentity(descriptor))
}

func confirmNoHost(dataDir, sessionID string) error {
	path, err := lockPath(dataDir, sessionID)
	if err != nil {
		return err
	}
	owner, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		pid, parseErr := strconv.Atoi(strings.TrimSpace(string(owner)))
		if parseErr != nil || pid <= 0 || !processalive.Exited(pid) {
			return ErrOwnershipInconclusive
		}
	}
	release, err := acquireHostLock(dataDir, sessionID)
	if err != nil {
		return fmt.Errorf("confirm provider shutdown: %w", err)
	}
	release()
	return nil
}
