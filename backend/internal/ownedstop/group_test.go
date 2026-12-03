package ownedstop

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeadlineDoesNotDuplicateAnUnconfirmedStop(t *testing.T) {
	var g Group
	var calls atomic.Int32
	release := make(chan struct{})
	ended := make(chan struct{})
	stop := func(context.Context) error { calls.Add(1); <-release; close(ended); return nil }
	defer func() { close(release); <-ended }()
	for range 2 {
		if err := g.Do(t.Context(), "blocked", 10*time.Millisecond, stop); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("stop=%v", err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("duplicate calls: %d", calls.Load())
	}
	if err := g.Do(t.Context(), "healthy", time.Second, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := g.Do(ctx, "blocked", time.Second, stop); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
