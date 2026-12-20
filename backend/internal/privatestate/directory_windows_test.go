package privatestate

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrivateDirectoryACL(t *testing.T) {
	// Use a well-known SID so Windows can render the numeric SID as an alias.
	owner, err := windows.CreateWellKnownSid(windows.WinLocalServiceSid)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		sddl string
		want bool
	}{
		{"numeric", "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;S-1-5-19)", true},
		{"alias and automatic inheritance flag", "D:PAI(A;OICI;FA;;;LS)(A;OICI;FA;;;SY)", true},
		{"unprotected", "D:(A;OICI;FA;;;SY)(A;OICI;FA;;;LS)", false},
		{"other user", "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;WD)", false},
		{"extra read grant", "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;LS)(A;;FR;;;WD)", false},
		{"no system grant", "D:P(A;OICI;FA;;;LS)(A;OICI;FA;;;LS)", false},
		{"missing file inheritance", "D:P(A;OICI;FA;;;SY)(A;CI;FA;;;LS)", false},
		{"read only", "D:P(A;OICI;FA;;;SY)(A;OICI;FR;;;LS)", false},
		{"deny", "D:P(D;OICI;FA;;;SY)(A;OICI;FA;;;LS)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sd, err := windows.SecurityDescriptorFromString(tc.sddl)
			if err != nil {
				t.Fatal(err)
			}
			if got := privateDirectoryACL(sd, owner); got != tc.want {
				t.Fatalf("privateDirectoryACL(%q) = %v, want %v", tc.sddl, got, tc.want)
			}
		})
	}
}
