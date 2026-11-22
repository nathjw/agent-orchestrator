//go:build windows

package daemon

import (
	"errors"
	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

func prepareLocalStateDirectory(string) error {
	if localprofile.Enabled {
		return errors.New("the private local daemon bundle currently supports Unix hosts")
	}
	return nil
}
