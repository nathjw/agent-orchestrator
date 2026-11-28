package systeminstall

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// UpdateStatus describes observed version availability, not whether AO knows
// an update command. Unknown is deliberately distinct from current.
type UpdateStatus string

const (
	// UpdateStatusUnknown means AO could not establish update availability.
	UpdateStatusUnknown UpdateStatus = "unknown"
	// UpdateStatusCurrent means the installed release matches the package source.
	UpdateStatusCurrent UpdateStatus = "current"
	// UpdateStatusBehindLatest means a newer package release is available.
	UpdateStatusBehindLatest UpdateStatus = "behind_latest"
	// UpdateStatusAheadOfLatest means the installed release is newer than the
	// published latest, e.g. a prerelease. Updates install latest, so none is
	// offered: it would be a downgrade.
	UpdateStatusAheadOfLatest UpdateStatus = "ahead_of_latest"
)

// UpdateUnknownReason gives a stable diagnostic category when Status is unknown.
type UpdateUnknownReason string

const (
	// UpdateReasonOwnershipUnconfirmed means AO could not prove which installer owns the binary.
	UpdateReasonOwnershipUnconfirmed UpdateUnknownReason = "ownership_unconfirmed"
	// UpdateReasonUnsupportedSource means the harness has no supported release source.
	UpdateReasonUnsupportedSource UpdateUnknownReason = "unsupported_source"
	// UpdateReasonVersionUnparseable means a reported version could not be compared safely.
	UpdateReasonVersionUnparseable UpdateUnknownReason = "version_unparseable"
	// UpdateReasonChannelUnconfirmed means the installed and latest releases
	// are prereleases of different channels, which have no order.
	UpdateReasonChannelUnconfirmed UpdateUnknownReason = "channel_unconfirmed"
	// UpdateReasonLookupFailed means the latest-version lookup failed.
	UpdateReasonLookupFailed UpdateUnknownReason = "lookup_failed"
	// UpdateReasonDisabled means release checks are unavailable.
	UpdateReasonDisabled UpdateUnknownReason = "disabled"
	// UpdateReasonBuildUnordered means both releases share a version but
	// carry different build identifiers that have no defined order.
	UpdateReasonBuildUnordered UpdateUnknownReason = "build_unordered"
)

// UpdateAdvisory is the daemon's non-mutating comparison for one harness.
type UpdateAdvisory struct {
	AgentID           string              `json:"agentId"`
	Status            UpdateStatus        `json:"status" enum:"unknown,current,behind_latest,ahead_of_latest"`
	BinaryPath        string              `json:"binaryPath,omitempty"`
	CurrentVersion    string              `json:"currentVersion,omitempty"`
	LatestVersion     string              `json:"latestVersion,omitempty"`
	Source            string              `json:"source,omitempty"`
	MaintenanceMethod string              `json:"maintenanceMethod,omitempty"`
	Reason            UpdateUnknownReason `json:"reason,omitempty" enum:"ownership_unconfirmed,unsupported_source,version_unparseable,channel_unconfirmed,lookup_failed,disabled,build_unordered"`
	CheckedAt         time.Time           `json:"checkedAt"`
	// InUse is computed on every read, so it reflects sessions opened or ended
	// since the release check ran.
	InUse *UpdateInUse `json:"inUse,omitempty"`

	// maintenanceCask records that MaintenanceMethod upgrades a Homebrew cask,
	// which replaces the running release instead of keeping it like a formula.
	maintenanceCask bool
	// maintenancePackage is the package MaintenanceMethod upgrades, as the
	// binary's installation receipt names it.
	maintenancePackage string
}

// UpdateAdvisory exposes local installation details while release checks are absent.
func (s *Service) UpdateAdvisory(ctx context.Context, target Target, _ bool) (UpdateAdvisory, error) {
	if !IsAgentTarget(target) {
		return UpdateAdvisory{}, fmt.Errorf("systeminstall: unknown harness %q", target)
	}
	if err := ctx.Err(); err != nil {
		return UpdateAdvisory{}, err
	}
	advisory := UpdateAdvisory{AgentID: string(target), Status: UpdateStatusUnknown, Reason: UpdateReasonDisabled, CheckedAt: time.Now().UTC(), BinaryPath: s.advisoryBinaryPath(ctx, target)}
	advisory.InUse = s.updateInUse(ctx, target, advisory)
	return advisory, nil
}

// advisoryBinaryPath preserves local Health details when release checks are
// disabled or unsupported, without invoking a binary or querying a feed.
func (s *Service) advisoryBinaryPath(ctx context.Context, target Target) string {
	resolver, ok := s.verifier.(interface {
		Resolve(context.Context, Target) (string, error)
	})
	if !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, defaultVerifyTimeout)
	defer cancel()
	path, err := resolver.Resolve(ctx, target)
	if err != nil {
		return ""
	}
	return displayBinaryPath(path)
}

func displayBinaryPath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && path != "" {
		if rel, err := filepath.Rel(home, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.Join("~", rel)
		}
	}
	return path
}
