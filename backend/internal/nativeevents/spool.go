// Package nativeevents retains native coordination receipts across daemon outages.
// It holds no agent executable or database; accepted lifecycle projections own
// the durable work outcome. Files are removed only after that acknowledgement.
package nativeevents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/datadirlock"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

const maxReceiptBytes = 256 << 10
const maxPending = 4096

// Receipt keeps both the thin hook's HTTP body and its bounded lifecycle facts.
type Receipt struct {
	SessionID domain.SessionID     `json:"sessionId"`
	Signal    ports.ActivitySignal `json:"signal"`
	Body      json.RawMessage      `json:"body"`
}

// Supports identifies adapters whose managed native events use this protocol.
func Supports(harness domain.AgentHarness) bool {
	return harness == domain.HarnessDeepSeek || harness == domain.HarnessOpenCodeV2
}

func (r Receipt) valid() bool {
	return r.SessionID != "" && r.Signal.LaunchID != "" && Supports(r.Signal.ExpectedHarness) &&
		r.Signal.CoordinationProtocol == 1 && !r.Signal.Timestamp.IsZero() && r.Signal.ControllerGeneration == "" &&
		r.Signal.ExpectedRevision == nil && r.Signal.SubagentID == "" &&
		(r.Signal.AgentSessionID != "" || r.Signal.Event == "ready") && json.Valid(r.Body)
}

func open(dataDir string) (*os.Root, error) {
	base, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = base.Close() }()
	if err := base.Mkdir("native-events", 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := base.Lstat("native-events")
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("native event spool must be a private directory")
	}
	if err := secureSpool(dataDir, info); err != nil {
		return nil, err
	}
	return base.OpenRoot("native-events")
}

// Append fsyncs a private receipt before the hook attempts HTTP delivery.
func Append(dataDir string, receipt Receipt) error {
	if !receipt.valid() {
		return errors.New("invalid native coordination receipt")
	}
	body, err := json.Marshal(receipt)
	if err != nil || len(body) > maxReceiptBytes {
		return errors.New("native coordination receipt exceeds its bounded size")
	}
	root, err := open(dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(-1)
	if err != nil || len(entries) >= maxPending {
		return errors.New("native coordination spool is full or unreadable")
	}
	name := receipt.Signal.Timestamp.UTC().Format("20060102T150405.000000000") + "-" + uuid.NewString()
	temp := name + ".tmp"
	file, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(temp) }()
	_, err = file.Write(body)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(temp, name+".json")
}

// Drain serializes consumers across hook processes and the daemon. An error
// leaves the current and later files pending in observed order. ErrLocked means
// another consumer owns recovery; the coordinator must defer that sweep.
func Drain(ctx context.Context, dataDir string, apply func(context.Context, Receipt) error) error {
	root, err := open(dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	lock, err := datadirlock.Acquire(ctx, filepath.Join(dataDir, "native-events"), 0)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, err := dir.ReadDir(-1)
	_ = dir.Close()
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := root.Lstat(entry.Name())
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxReceiptBytes {
			return fmt.Errorf("unsafe native event receipt %s", entry.Name())
		}
		file, err := root.Open(entry.Name())
		if err != nil {
			return err
		}
		opened, statErr := file.Stat()
		if statErr != nil || !os.SameFile(info, opened) || !privateReceipt(file, opened) {
			_ = file.Close()
			return errors.New("unsafe or replaced native event receipt")
		}
		body, err := io.ReadAll(io.LimitReader(file, maxReceiptBytes+1))
		_ = file.Close()
		var receipt Receipt
		if err != nil || len(body) > maxReceiptBytes || json.Unmarshal(body, &receipt) != nil || !receipt.valid() {
			return fmt.Errorf("invalid native event receipt %s", entry.Name())
		}
		if err := apply(ctx, receipt); err != nil {
			return err
		}
		if err := root.Remove(entry.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
