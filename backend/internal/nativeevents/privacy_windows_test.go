package nativeevents

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestDrainRejectsReceiptGrantedToEveryone(t *testing.T) {
	data := t.TempDir()
	if err := Append(data, testReceipt("stop", time.Now())); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(data, "native-events", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one receipt, got %v: %v", files, err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FR;;;WD)(A;;FA;;;OW)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(files[0], windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	if err := Drain(context.Background(), data, func(context.Context, Receipt) error {
		t.Fatal("read a public receipt")
		return nil
	}); err == nil {
		t.Fatal("accepted a public receipt")
	}
}
