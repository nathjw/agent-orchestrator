package daemonupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/process"
)

func launchService(label string) string {
	return fmt.Sprintf("gui/%d/%s", os.Getuid(), label)
}

// Only read top-level fields. launchctl also prints nested resource and
// environment dictionaries with their own state.
func launchFields(out []byte) map[string]string {
	fields := make(map[string]string)
	for line := range strings.SplitSeq(string(out), "\n") {
		if !strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "\t\t") {
			continue
		}
		if k, v, ok := strings.Cut(line[1:], " = "); ok {
			fields[k] = v
		}
	}
	return fields
}

func ownedByLaunchAgent(ctx context.Context, home, root string) bool {
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	const label = "io.nathanw.ao-host"
	out, err := process.CommandContext(probe, "launchctl", "print", launchService(label)).Output()
	fields := launchFields(out)
	return err == nil && fields["pid"] == fmt.Sprint(os.Getpid()) &&
		fields["program"] == filepath.Join(root, "ao") &&
		fields["path"] == filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

func launchWorkerExited(ctx context.Context, tx string) bool {
	service := launchService("io.nathanw.ao-update-" + tx)
	out, err := process.CommandContext(ctx, "launchctl", "print", service).Output()
	if err != nil {
		var exit *exec.ExitError
		// launchctl's service-not-found response. A timeout or an unavailable
		// GUI domain cannot establish that a submitted worker has exited.
		return errors.As(err, &exit) && exit.ExitCode() == 113
	}
	fields := launchFields(out)
	if fields["pid"] != "" || fields["state"] != "not running" || fields["last exit code"] == "" {
		return false
	}
	// RunAtLoad jobs remain registered after exit until unloaded.
	return process.CommandContext(ctx, "launchctl", "bootout", service).Run() == nil
}
