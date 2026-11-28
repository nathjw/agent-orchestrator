package systeminstall

import (
	"context"
	"errors"
	"testing"
)

func TestLocalProfileRejectsExcludedInstallers(t *testing.T) {
	s := &Service{}
	if _, err := s.Start(context.Background(), TargetCloudflared); !errors.Is(err, ErrInstallMethod) {
		t.Fatalf("cloudflared install: %v", err)
	}
	if _, err := s.Start(context.Background(), TargetCuaDriver); !errors.Is(err, ErrInstallMethod) {
		t.Fatalf("computer-use install: %v", err)
	}
	s.DownloadCloudflaredInBackground(func() { t.Error("excluded connector download completed") })
	if s.cloudflaredAutoStarted {
		t.Fatal("excluded background download started")
	}
}
