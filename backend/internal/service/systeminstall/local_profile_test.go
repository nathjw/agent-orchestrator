package systeminstall

import (
	"context"
	"errors"
	"testing"
)

func TestLocalProfileRejectsExcludedInstallers(t *testing.T) {
	s := &Service{}
	if _, err := s.Start(context.Background(), TargetCuaDriver); !errors.Is(err, ErrInstallMethod) {
		t.Fatalf("computer-use install: %v", err)
	}
}
