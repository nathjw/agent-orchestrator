package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestLocalProfileSecuresOnlyItsOwnStateDirectory(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "ao-data")
	descriptor := func(path string) *windows.SECURITY_DESCRIPTOR {
		t.Helper()
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		return sd
	}
	before := descriptor(parent).String()
	if err := prepareLocalStateDirectory(root); err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	want := "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + user.User.Sid.String() + ")"
	if got := descriptor(root).String(); got != want {
		t.Fatalf("state ACL = %q, want %q", got, want)
	}
	link := filepath.Join(parent, "junction")
	if output, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, root).CombinedOutput(); err != nil {
		t.Fatalf("create junction: %v: %s", err, output)
	}
	file := filepath.Join(parent, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, file, "relative", filepath.VolumeName(root) + `\`} {
		if err := prepareLocalStateDirectory(path); err == nil {
			t.Fatalf("accepted invalid state root %q", path)
		}
	}
	if descriptor(parent).String() != before {
		t.Fatal("parent permissions changed")
	}
}
