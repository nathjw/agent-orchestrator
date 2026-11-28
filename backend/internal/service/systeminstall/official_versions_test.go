package systeminstall

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
)

func TestParseOfficialVersionReadsEachVendorFormat(t *testing.T) {
	for _, tt := range []struct {
		name   string
		target Target
		body   string
		want   string
	}{
		{name: "plain text", target: TargetClaudeCode, body: "2.1.291\n", want: "2.1.291"},

		{name: "prefixed json tag", target: TargetCodex, body: `{"assets":[],"tag_name":"rust-v0.160.1"}`, want: "0.160.1"},

		{name: "opencode 2 release document", target: TargetOpencodeV2, body: `{"channel":"latest","name":"cli","distribution":"npm","version":"2.1.4","metadata":{"package":"@opencode/cli"}}`, want: "2.1.4"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source, ok := officialSourceFor(tt.target, "darwin", "arm64")
			if !ok {
				t.Fatalf("no official source for %s", tt.target)
			}
			got, err := parseOfficialVersion(source, []byte(tt.body))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("version = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseOfficialVersionRejectsMetadataWithoutVersion(t *testing.T) {
	source, _ := officialSourceFor(TargetCodex, "linux", "amd64")
	if _, err := parseOfficialVersion(source, []byte(`{"packages":[]}`)); err == nil {
		t.Fatal("expected an error for a manifest without a version")
	}
	source, _ = officialSourceFor(TargetGrok, "linux", "amd64")
	if _, err := parseOfficialVersion(source, []byte("<html>maintenance</html>")); err == nil {
		t.Fatal("expected an error for a non-version body")
	}
}

// Every harness AO updates with its official installer into a release of its
// own needs the release that installer would pick, or the notice never
// offers the update.
func TestOfficialManagedRecipesHaveAReleaseSource(t *testing.T) {
	for target := range officialManagedRecipes {
		for _, goarch := range []string{"amd64", "arm64"} {
			for _, goos := range []string{"darwin", "linux"} {
				if _, ok := officialSourceFor(target, goos, goarch); !ok {
					t.Errorf("%s has no release source on %s/%s", target, goos, goarch)
				}
			}
		}
	}
}

func TestUpdateAdvisoryFallsBackToOfficialReleaseForUnownedBinary(t *testing.T) {
	s := newTestService("darwin", "npm", "brew")
	s.verifier = harnessVerifierFunc(func(context.Context, Target) (VerifyResult, error) {
		return VerifyResult{ResolvedPath: "/Users/test/.local/bin/claude", Output: "2.1.200 (Claude Code)\n"}, nil
	})
	s.ownsInstallation = func(context.Context, string, string, string, bool) (bool, error) { return false, nil }
	var packageLookup atomic.Bool
	s.managedVersion = func(context.Context, Plan) (string, error) {
		packageLookup.Store(true)
		return "9.9.9", nil
	}
	s.officialVersion = func(_ context.Context, target Target) (string, error) {
		if target != TargetClaudeCode {
			t.Fatalf("official lookup for %s", target)
		}
		return "2.1.291", nil
	}
	advisory, err := s.UpdateAdvisory(context.Background(), TargetClaudeCode, false)
	if err != nil {
		t.Fatal(err)
	}
	if advisory.Status != UpdateStatusBehindLatest || advisory.Source != officialReleaseSource || advisory.CurrentVersion != "2.1.200" || advisory.LatestVersion != "2.1.291" {
		t.Fatalf("advisory = %+v", advisory)
	}
	if packageLookup.Load() {
		t.Fatal("package registry was queried for a binary no package manager owns")
	}
}

func TestUpdateAdvisoryPrefersOwningPackageOverOfficialRelease(t *testing.T) {
	s := newTestService("darwin", "npm")
	s.verifier = harnessVerifierFunc(func(context.Context, Target) (VerifyResult, error) {
		return VerifyResult{Output: "codex-cli 1.3.0"}, nil
	})
	s.ownsInstallation = func(_ context.Context, _ string, method, _ string, _ bool) (bool, error) { return method == "npm", nil }
	s.managedVersion = fixedManagedVersion("1.3.0", nil)
	s.officialVersion = func(context.Context, Target) (string, error) {
		t.Fatal("official release queried for a package-owned binary")
		return "", nil
	}
	advisory, err := s.UpdateAdvisory(context.Background(), TargetCodex, false)
	if err != nil {
		t.Fatal(err)
	}
	if advisory.Status != UpdateStatusCurrent || advisory.Source != "npm" {
		t.Fatalf("advisory = %+v", advisory)
	}
}

func TestUpdateAdvisoryUnknownWithoutOfficialSource(t *testing.T) {
	s := newTestService("darwin")
	s.verifier = harnessVerifierFunc(func(context.Context, Target) (VerifyResult, error) { return VerifyResult{Output: "gemini 0.1.0"}, nil })
	s.officialVersion = func(context.Context, Target) (string, error) { return "", errNoOfficialSource }
	advisory, err := s.UpdateAdvisory(context.Background(), TargetGemini, false)
	if err != nil {
		t.Fatal(err)
	}
	if advisory.Status != UpdateStatusUnknown || advisory.LatestVersion != "" || advisory.Reason != "unsupported_source" {
		t.Fatalf("advisory = %+v", advisory)
	}
}

func TestUpdateAdvisoryComparesOfficialPrereleaseWithLatest(t *testing.T) {
	for _, tt := range []struct {
		installed string
		want      UpdateStatus
	}{
		{installed: "2.0.0-beta.1", want: UpdateStatusBehindLatest},
		{installed: "2.1.0-beta.1", want: UpdateStatusAheadOfLatest},
	} {
		t.Run(tt.installed, func(t *testing.T) {
			s := newTestService("darwin")
			s.verifier = harnessVerifierFunc(func(context.Context, Target) (VerifyResult, error) {
				return VerifyResult{ResolvedPath: "/Users/test/.local/bin/claude", Output: "claude " + tt.installed}, nil
			})
			s.officialVersion = func(context.Context, Target) (string, error) { return "2.0.0", nil }
			advisory, err := s.UpdateAdvisory(context.Background(), TargetClaudeCode, false)
			if err != nil {
				t.Fatal(err)
			}
			if advisory.Status != tt.want || advisory.LatestVersion != "2.0.0" || advisory.Reason != "" {
				t.Fatalf("advisory = %+v", advisory)
			}
		})
	}
}

// opencode.ai/install refuses OpenCode 2, so OpenCode 1 never pins it, from
// GitHub's Latest release or from npm.
func TestOpencodeOneNeverPinsAnOpencodeTwoRelease(t *testing.T) {
	client := &http.Client{Transport: managerRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "registry.npmjs.org" {
			t.Fatalf("OpenCode 1 release read from %s", request.URL)
		}
		return managerHTTPResponse(http.StatusOK, `{"latest":"2.0.0"}`), nil
	})}
	if got, err := officialReleaseVersionWith(client, "darwin", "arm64")(context.Background(), TargetOpencode); err == nil {
		t.Fatalf("version = %q, want an error for an OpenCode 2 release", got)
	}
}

// Qwen's repository also publishes SDK and desktop releases, and GitHub's
// Latest can be one of them: sdk-typescript-v0.1.23 while the CLI is at
// v0.26.1. Read as the CLI's release, it hid the update as ahead of latest.
func TestQwenAdvisoryReadsTheCLIRelease(t *testing.T) {
	for _, tt := range []struct {
		name, npmLatest string
		wantStatus      UpdateStatus
		wantLatest      string
	}{
		{name: "cli release", npmLatest: "0.26.1", wantStatus: UpdateStatusBehindLatest, wantLatest: "0.26.1"},
		{name: "preview is never offered", npmLatest: "0.26.2-preview.0", wantStatus: UpdateStatusUnknown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &http.Client{Transport: managerRoundTripFunc(func(request *http.Request) (*http.Response, error) {
				if request.URL.Host != "registry.npmjs.org" {
					response := managerHTTPResponse(http.StatusFound, "")
					response.Header.Set("Location", "https://github.com/QwenLM/qwen-code/releases/tag/sdk-typescript-v0.1.23")
					return response, nil
				}
				return managerHTTPResponse(http.StatusOK, `{"latest":"`+tt.npmLatest+`","preview":"0.26.2-preview.0"}`), nil
			})}
			s := newTestService("linux", "bash")
			s.verifier = harnessVerifierFunc(func(context.Context, Target) (VerifyResult, error) {
				return VerifyResult{ResolvedPath: "/Users/me/.local/bin/qwen", Output: "0.26.0"}, nil
			})
			s.ownsInstallation = func(context.Context, string, string, string, bool) (bool, error) { return false, nil }
			s.managedVersion = fixedManagedVersion("9.9.9", nil)
			s.officialVersion = officialReleaseVersionWith(client, "linux", "amd64")
			advisory, err := s.UpdateAdvisory(context.Background(), TargetQwen, false)
			if err != nil || advisory.Status != tt.wantStatus || advisory.LatestVersion != tt.wantLatest {
				t.Fatalf("advisory = %+v, %v; want %s at %q", advisory, err, tt.wantStatus, tt.wantLatest)
			}
		})
	}
}

func TestOfficialRegistrySourcesShareThePackageLookups(t *testing.T) {
	for _, tt := range []struct {
		target Target
		url    string
		body   string
		want   string
	}{

		{target: TargetOpencode, url: "https://registry.npmjs.org/-/package/opencode-ai/dist-tags", body: `{"latest":"1.19.4","latest-1":"1.1.4"}`, want: "1.19.4"},
	} {
		t.Run(string(tt.target), func(t *testing.T) {
			client := &http.Client{Transport: managerRoundTripFunc(func(request *http.Request) (*http.Response, error) {
				if request.URL.String() != tt.url {
					t.Fatalf("URL = %s, want %s", request.URL, tt.url)
				}
				return managerHTTPResponse(http.StatusOK, tt.body), nil
			})}
			got, err := officialReleaseVersionWith(client, "darwin", "arm64")(context.Background(), tt.target)
			if err != nil || got != tt.want {
				t.Fatalf("version=%q err=%v, want %q", got, err, tt.want)
			}
		})
	}
}
