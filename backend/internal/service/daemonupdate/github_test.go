package daemonupdate

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestLinuxReleaseSelection(t *testing.T) {
	for _, tc := range []struct{ arch, target, component string }{
		{"amd64", "daemon-linux-x64", "daemon"},
		{"arm64", "daemon-linux-arm64", "daemon-linux-arm64"},
		{"386", "", ""},
	} {
		gotTarget, gotComponent := linuxRelease(tc.arch)
		require.Equal(t, tc.target, gotTarget)
		require.Equal(t, tc.component, gotComponent)
	}
}

func TestStableFeedIdentity(t *testing.T) {
	for _, edit := range []func(*Feed){
		func(f *Feed) { f.Publisher = "other/repo" },
		func(f *Feed) { f.Component = "client" },
		func(f *Feed) { f.Tag = "v2.0.1" },
		func(f *Feed) { f.Version = "1" },
		func(f *Feed) { f.Channel = "prerelease" },
		func(f *Feed) { f.SourceCommit = "a" },
		func(f *Feed) { f.SchemaCompatibility = "other" },
		func(f *Feed) { f.APICompatibility.Min = 2; f.APICompatibility.Max = 3 },
		func(f *Feed) {
			if target == "daemon-linux-arm64" {
				f.Targets[0].Target = "daemon-linux-x64"
			} else {
				f.Targets[0].Target = "daemon-linux-arm64"
			}
		},
		func(f *Feed) { f.Targets[0].Archive = "../archive" },
		func(f *Feed) { f.Targets[0].Size = 0 },
		func(f *Feed) { f.Targets[0].SHA256 = "a" },
		func(f *Feed) { f.Targets = append(f.Targets, f.Targets[0]) },
	} {
		f := testFeed("v2.0.0")
		edit(&f)
		_, err := f.selectTarget("v2.0.0")
		require.Error(t, err)
	}
	for _, tag := range []string{"v1", "v2.1.0-rc.1", "v2.0.0+build", "v02.0.0"} {
		require.False(t, stable(tag))
	}
}

func TestResolveHighestCompatibleStable(t *testing.T) {
	feed := testFeed("v1.10.0")
	newer := testFeed("v2.0.0")
	newer.APICompatibility.Min = 2
	newer.APICompatibility.Max = 2
	archive := feed.Targets[0].Archive
	assets := []asset{{1, feedName, "uploaded"}, {2, archive, "uploaded"}, {3, archive + ".sha256", "uploaded"}, {4, strings.TrimSuffix(archive, ".tar.gz") + ".manifest.json", "uploaded"}}
	fetch := func(_ context.Context, path string, _ bool, w io.Writer) error {
		switch path {
		case "?per_page=100&page=1":
			_, err := io.WriteString(w, `[{"id":1,"tag_name":"v1.9.0","draft":false,"prerelease":false},{"id":2,"tag_name":"v1.10.0","draft":false,"prerelease":false},{"id":3,"tag_name":"v2.0.0","draft":false,"prerelease":false},{"id":4,"tag_name":"v4.0.0","draft":true,"prerelease":false},{"id":5,"tag_name":"v3.0.0-rc.1","draft":false,"prerelease":true}]`)
			return err
		case "/3/assets?per_page=100&page=1":
			return json.NewEncoder(w).Encode([]asset{{5, feedName, "uploaded"}})
		case "/assets/5":
			return json.NewEncoder(w).Encode(newer)
		case "/2/assets?per_page=100&page=1":
			return json.NewEncoder(w).Encode(assets)
		case "/assets/1":
			return json.NewEncoder(w).Encode(feed)
		default:
			return fmt.Errorf("unexpected path %q", path)
		}
	}
	sel, err := resolve(t.Context(), fetch)
	require.NoError(t, err)
	require.Equal(t, feed.Tag, sel.offer.Tag)
	assets = assets[:3]
	_, err = resolve(t.Context(), fetch)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestStagePublishedFixtureWithInstalledVerifier(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux daemon")
	}
	if err := exec.Command("python3", "-I", "-c", "import sys;sys.exit(sys.version_info<(3,12))").Run(); err != nil {
		t.Skip("needs installer Python")
	}
	dir := t.TempDir()
	scripts, err := filepath.Abs("../../../../scripts")
	require.NoError(t, err)
	cmd := exec.Command("python3", "-I", "-B", "-c", `
import sys
from pathlib import Path
sys.path.insert(0,sys.argv[1])
from test_release_install import package_release
package_release(Path(sys.argv[2]),"v1.10.0")
`, scripts, dir)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	o := Offer{Tag: "v1.10.0"}
	var assets []asset
	files := map[string][]byte{}
	for i, name := range []string{feedName, o.archive(), o.archive() + ".sha256", o.stem() + ".manifest.json"} {
		data, err := os.ReadFile(filepath.Join(dir, o.Tag, name))
		require.NoError(t, err)
		assets = append(assets, asset{int64(i + 1), name, "uploaded"})
		files[fmt.Sprintf("/assets/%d", i+1)] = data
	}
	fetch := func(_ context.Context, path string, _ bool, w io.Writer) error {
		switch path {
		case "?per_page=100&page=1":
			_, err := io.WriteString(w, `[{"id":1,"tag_name":"v1.10.0","draft":false,"prerelease":false}]`)
			return err
		case "/1/assets?per_page=100&page=1":
			return json.NewEncoder(w).Encode(assets)
		default:
			_, err := w.Write(files[path])
			return err
		}
	}
	b := &bare{dir, scripts, Offer{Tag: "v1.0.0"}, fetch}
	selected, err := b.Check(t.Context())
	require.NoError(t, err)
	require.NoError(t, b.Stage(t.Context(), selected, uuid.NewString()))
	for _, id := range []string{"/assets/2", "/assets/3", "/assets/4"} {
		files[id][0] ^= 1
		require.Error(t, b.Stage(t.Context(), selected, uuid.NewString()))
		files[id][0] ^= 1
	}
	selected.Commit = strings.Repeat("f", 40)
	require.ErrorIs(t, b.Stage(t.Context(), selected, uuid.NewString()), ErrConflict)
}

func TestWorkerResultRequiresTransactionAndReceipt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd user manager")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("UNIT", "active")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\necho ActiveState=$UNIT\n"), 0700))
	b := &bare{root: dir}
	o := Offer{Tag: "v2.0.0", SHA256: "expected"}
	result := func() string { return b.Result(t.Context(), o, "tx") }
	status := func(tx, phase string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "update-status.json"), fmt.Appendf(nil, `{"tag":"v2.0.0","transaction":%q,"phase":%q}`, tx, phase), 0600))
	}
	status("old", "ready")
	require.Empty(t, result())
	t.Setenv("UNIT", "inactive")
	require.Equal(t, "interrupted", result())
	status("tx", "ready")
	require.Equal(t, "recovery-required", result())
	b.current = o
	require.Equal(t, "ready", result())
	status("tx", "starting")
	require.Equal(t, "recovery-required", result())
	status("tx", "rolled-back")
	require.Equal(t, "recovery-required", result(), "candidate still running")
	b.current = Offer{Tag: "v1.0.0"}
	require.Equal(t, "rolled-back", result())
	status("tx", "stopping")
	require.Equal(t, "interrupted", result())
}

func TestManagedInstallationRequiresReleaseOwnership(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux service")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("INVOCATION_ID", "unit")
	t.Setenv("AO_DAEMON_UPDATE_MODE", "")
	root := filepath.Join(home, ".ao", "local-host")
	release := filepath.Join(root, "releases", "one")
	resources := filepath.Join(release, "resources")
	exe := filepath.Join(resources, "daemon", "ao")
	require.NoError(t, os.MkdirAll(filepath.Dir(exe), 0700))
	require.NoError(t, os.Symlink(release, filepath.Join(root, "current")))
	require.NoError(t, os.WriteFile(exe, []byte("fixture"), 0700))
	f := testFeed("v1.0.0")
	write := func(name string, value any) {
		data, err := json.Marshal(value)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(resources, name), data, 0600))
	}
	write("BUILD_INFO.json", map[string]any{"formatVersion": 1, "tag": f.Tag, "version": f.Version, "target": target, "sourceCommit": f.SourceCommit, "schemaCompatibility": f.SchemaCompatibility})
	detect := func() string {
		c := Config{Mode: Pinned}
		detectAt(t.Context(), &c, f.Version, f.SourceCommit, filepath.Join(root, "data"), filepath.Join(root, "running.json"), exe)
		if c.Mode != Bare {
			require.Nil(t, c.Installer)
		}
		return c.Mode
	}
	require.Equal(t, Pinned, detect())
	receipt := map[string]string{"managedBy": "source", "tag": f.Tag, "sourceCommit": f.SourceCommit, "compatibility": f.SchemaCompatibility, "bundleSHA256": f.Targets[0].SHA256, "daemonSHA256": fmt.Sprintf("%x", sha256.Sum256([]byte("fixture")))}
	write("local-install.json", receipt)
	require.Equal(t, Pinned, detect())
	receipt["managedBy"] = "release"
	write("local-install.json", receipt)
	t.Setenv("PATH", home)
	require.NoError(t, os.WriteFile(filepath.Join(home, "systemctl"), []byte(`#!/bin/sh
[ "$1 $2 $3" = "--user show ao-host.service" ] || exit 1
echo InvocationID=unit
echo MainPID=$SERVICE_PID
`), 0700))
	t.Setenv("SERVICE_PID", fmt.Sprint(os.Getpid()))
	require.Equal(t, Bare, detect())
	t.Setenv("INVOCATION_ID", "unrelated-supervisor")
	require.Equal(t, Pinned, detect())
	t.Setenv("INVOCATION_ID", "unit")
	t.Setenv("SERVICE_PID", "0")
	require.Equal(t, Pinned, detect())
	t.Setenv("AO_DAEMON_UPDATE_MODE", "asb")
	require.Equal(t, Pinned, detect())
	t.Setenv("AO_DAEMON_UPDATE_MODE", Pinned)
	require.Equal(t, Pinned, detect())
}
