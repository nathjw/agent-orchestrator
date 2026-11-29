package previewserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// StopTaskPreview confirms every retained preview group, including runs whose
// root exited, whose UI status expired, or which a previous daemon stopped.
// A group number is used only for observation; signaling still requires the
// original root's recorded identity. Unknown evidence never clears ownership.
func (m *Manager) StopTaskPreview(ctx context.Context, id domain.SessionID) error {
	release := m.acquireOperation(id)
	defer release()
	return m.stopTaskPreview(ctx, id)
}

// The caller holds the session operation lease, including launch rollback.
func (m *Manager) stopTaskPreview(ctx context.Context, id domain.SessionID) error {
	if _, err := m.stop(ctx, id); err != nil {
		return err
	}
	m.mu.Lock()
	pending := append([]persistedProcess(nil), m.pendingProcesses...)
	loadErr := m.registryLoadErr
	m.mu.Unlock()
	if loadErr != nil {
		return fmt.Errorf("preview ownership registry is unreadable: %w", loadErr)
	}
	for _, p := range pending {
		if p.SessionID != id {
			continue
		}
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		absent, err := previewProcessGroupAbsent(probeCtx, p)
		cancel()
		if err != nil {
			return fmt.Errorf("confirm preview shutdown: %w", err)
		}
		if !absent {
			return serviceError("PREVIEW_STOP_UNCONFIRMED", fmt.Sprintf("preview process group %d still has members; task stop requires confirmed absence", p.PID))
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	previous := m.pendingProcesses
	kept := make([]persistedProcess, 0, len(previous))
	for _, p := range m.pendingProcesses {
		if p.SessionID != id {
			kept = append(kept, p)
		}
	}
	m.pendingProcesses = kept
	if err := m.writeProcessesLocked(); err != nil {
		m.pendingProcesses = previous
		return fmt.Errorf("record confirmed preview shutdown: %w", err)
	}
	return nil
}

// Keep the previous ownership journal intact if writing its replacement fails.
func writeProcessRegistry(path string, data []byte) (err error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".preview-processes-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if _, err = file.Write(data); err != nil {
		return errors.Join(err, file.Close())
	}
	if err = file.Sync(); err != nil {
		return errors.Join(err, file.Close())
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
