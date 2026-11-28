package systeminstall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// officialReleaseSource marks an advisory compared against the vendor's own
// release channel. It is deliberately not an install method ID: a matching
// version does not prove which installer produced the binary, so clients must
// not pick an update method from it.
const officialReleaseSource = "official-release"

// errNoOfficialSource means AO knows no vendor release channel for a harness.
var errNoOfficialSource = errors.New("systeminstall: no official release source")

type officialSourceKind int

const (
	// officialText is a plain-text body holding only the version.
	officialText officialSourceKind = iota
	// officialJSON is a JSON object with the version in one string field.
	officialJSON
	// officialNPM is an npm package whose release matches the native build.
	officialNPM
)

// officialSource is where a vendor's installer resolves its latest release,
// which AO pins its managed update to. Each entry follows the lookup the
// vendor's own install script performs; for an npm source, match, when set,
// must match the release, so a release the installer refuses is never offered.
type officialSource struct {
	kind  officialSourceKind
	ref   string
	field string
	match *regexp.Regexp
}

// opencodeV1Release matches an OpenCode 1 release, the only kind
// opencode.ai/install installs: it exits for any 2.x.
var opencodeV1Release = regexp.MustCompile(`^1\.`)

// stableRelease matches a plain release, without a prerelease or build suffix.
var stableRelease = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

func officialSourceFor(target Target, goos, goarch string) (officialSource, bool) {
	switch target {
	case TargetClaudeCode:
		return officialSource{kind: officialText, ref: "https://downloads.claude.ai/claude-code-releases/latest"}, true
	case TargetCodex:
		return officialSource{kind: officialJSON, ref: "https://releases.openai.com/codex/channels/latest", field: "tag_name"}, true
	case TargetGrok:
		return officialSource{kind: officialText, ref: "https://x.ai/cli/stable"}, true
	case TargetKimi:
		return officialSource{kind: officialText, ref: "https://code.kimi.com/kimi-code/latest"}, true

	case TargetOpencode:
		// GitHub's Latest release may be OpenCode 2, which opencode.ai/install
		// refuses; it resolves the opencode-ai npm package, OpenCode 1 only.
		return officialSource{kind: officialNPM, ref: "opencode-ai", match: opencodeV1Release}, true
	case TargetOpencodeV2:
		// opencode.ai/v2/install reads the same release document.
		return officialSource{kind: officialJSON, ref: "https://opencode.ai/update/api/latest/cli/npm", field: "version"}, true

	case TargetQwen:
		// The standalone installer installs the CLI's vN tags. GitHub's Latest
		// release of the repository can be another product's (an SDK, the
		// desktop app), and the Aliyun VERSION pointer the installer reads is
		// unreachable from some networks. The CLI's npm package is published
		// minutes after each release's standalone assets, at the same version.
		return officialSource{kind: officialNPM, ref: "@qwen-code/qwen-code", match: stableRelease}, true

	default:
		return officialSource{}, false
	}
}

// officialReleaseVersion fetches the vendor release channel for a harness and
// returns a bare version such as 1.2.3 or 1.4.3-R5018.1.
func officialReleaseVersion(goos, goarch string) func(context.Context, Target) (string, error) {
	return officialReleaseVersionWith(&http.Client{Timeout: 6 * time.Second}, goos, goarch)
}

func officialReleaseVersionWith(client *http.Client, goos, goarch string) func(context.Context, Target) (string, error) {
	return func(ctx context.Context, target Target) (string, error) {
		source, ok := officialSourceFor(target, goos, goarch)
		if !ok {
			return "", errNoOfficialSource
		}
		var raw string
		var err error
		switch source.kind {
		case officialNPM:
			raw, err = npmLatestTag(ctx, client, source.ref)
			if err == nil && source.match != nil && !source.match.MatchString(strings.TrimPrefix(strings.TrimSpace(raw), "v")) {
				return "", fmt.Errorf("%s latest %q is not a release its installer installs", source.ref, raw)
			}
		default:
			body, fetchErr := fetchRegistry(ctx, client, source.ref, "")
			if fetchErr != nil {
				return "", fetchErr
			}
			return parseOfficialVersion(source, body)
		}
		if err != nil {
			return "", err
		}
		return parseOfficialVersion(officialSource{kind: officialText}, []byte(raw))
	}
}

// parseOfficialVersion reads the version from a release document. PyPI and
// npm sources are read through the registry lookups shared with package
// updates, so their raw version is parsed as officialText.
func parseOfficialVersion(source officialSource, body []byte) (string, error) {
	var raw string
	switch source.kind {
	case officialText:
		raw = strings.TrimSpace(string(body))
	case officialJSON:
		field := source.field
		var document map[string]any
		if err := json.Unmarshal(body, &document); err != nil {
			return "", err
		}
		raw, _ = document[field].(string)
	}
	// Tags such as v1.2.3 and rust-v0.160.1 carry the version after a prefix.
	version, ok := versionSemver.find(raw)
	if !ok {
		return "", fmt.Errorf("no version in official release metadata %q", raw)
	}
	return version.display, nil
}

// githubLatestReleaseTag reads the tag that github.com/<repo>/releases/latest
// redirects to. Like the REST endpoint it skips drafts and prereleases, but it
// is not subject to the REST API's 60 requests per hour unauthenticated limit
// and returns no body.
