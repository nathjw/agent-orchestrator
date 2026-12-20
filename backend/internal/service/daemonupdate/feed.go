package daemonupdate

import (
	"errors"
	"regexp"
	"runtime"
	"strings"

	"golang.org/x/mod/semver"
)

const publisher = "nathjw/agent-orchestrator"

// Existing x64 hosts require a single target in ao-daemon.json.
func linuxRelease(arch string) (string, string) {
	switch arch {
	case "arm64":
		return "daemon-linux-arm64", "daemon-linux-arm64"
	case "amd64":
		return "daemon-linux-x64", "daemon"
	default:
		return "", ""
	}
}

func platformRelease(system, arch string) (string, string) {
	if system == "darwin" && (arch == "amd64" || arch == "arm64") {
		if arch == "amd64" {
			arch = "x64"
		}
		return "daemon-macos-" + arch, "daemon-macos"
	}
	if system == "windows" && arch == "amd64" {
		return "daemon-windows-x64", "daemon-windows"
	}
	if system == "linux" {
		return linuxRelease(arch)
	}
	return "", ""
}

var target, component = platformRelease(runtime.GOOS, runtime.GOARCH)
var feedName = "ao-" + component + ".json"

var (
	commitPattern = regexp.MustCompile("^[0-9a-f]{40}$")
	schemaPattern = regexp.MustCompile("^ao-sqlite-[0-9a-f]{40}$")
	digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")
	errAPI        = errors.New("incompatible daemon API")
)

type Target struct {
	Target  string `json:"target"`
	Archive string `json:"archive"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

type Feed struct {
	FormatVersion       int    `json:"formatVersion"`
	Publisher           string `json:"publisher"`
	Component           string `json:"component"`
	Tag                 string `json:"tag"`
	Version             string `json:"version"`
	Channel             string `json:"channel"`
	SourceCommit        string `json:"sourceCommit"`
	SchemaCompatibility string `json:"schemaCompatibility"`
	APICompatibility    struct {
		Min int `json:"min"`
		Max int `json:"max"`
	} `json:"apiCompatibility"`
	ReleaseNotes string   `json:"releaseNotes"`
	Targets      []Target `json:"targets"`
}

// Offer is the immutable selection. No asset URLs, file paths or access
// credentials are persisted or accepted from clients.
type Offer struct {
	Tag, Commit, Schema, SHA256 string
	Size                        int64
}

func validTag(tag string) bool { return tag != "" && len(tag) < 160 && semver.Canonical(tag) == tag }
func stable(tag string) bool   { return validTag(tag) && semver.Prerelease(tag) == "" }
func (o Offer) stem() string {
	return "ao-daemon-" + o.Tag + "-" + strings.TrimPrefix(target, "daemon-")
}
func (o Offer) archive() string { return o.stem() + ".tar.gz" }

func (f Feed) selectTarget(tag string) (Offer, error) {
	api := f.APICompatibility
	if !stable(tag) || f.Tag != tag || f.Version != tag[1:] ||
		f.FormatVersion != 1 || f.Channel != "stable" || f.Publisher != publisher || target == "" || f.Component != component ||
		!commitPattern.MatchString(f.SourceCommit) || !schemaPattern.MatchString(f.SchemaCompatibility) ||
		strings.TrimSpace(f.ReleaseNotes) == "" || api.Min < 1 || api.Max < api.Min {
		return Offer{}, ErrInvalid
	}
	if api.Min > 1 {
		return Offer{}, errAPI
	}
	if len(f.Targets) == 0 {
		return Offer{}, ErrInvalid
	}
	var t Target
	seen := make(map[string]bool)
	for _, entry := range f.Targets {
		if seen[entry.Target] {
			return Offer{}, ErrInvalid
		}
		seen[entry.Target] = true
		if entry.Target == target {
			t = entry
		} else if component != "daemon-macos" || (entry.Target != "daemon-macos-arm64" && entry.Target != "daemon-macos-x64") {
			return Offer{}, ErrInvalid
		}
	}
	if t.Target == "" {
		return Offer{}, errAPI
	}
	o := Offer{tag, f.SourceCommit, f.SchemaCompatibility, t.SHA256, t.Size}
	if t.Target != target || t.Archive != o.archive() || t.Size <= 0 || t.Size >= 1<<53 || !digestPattern.MatchString(t.SHA256) {
		return Offer{}, ErrInvalid
	}
	return o, nil
}
