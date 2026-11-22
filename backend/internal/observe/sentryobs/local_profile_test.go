//go:build ao_local

package sentryobs

import "testing"

func TestLocalProfileRejectsSentryInitialization(t *testing.T) {
	if err := Init(Config{DSN: "https://key@example.com/1"}); err != nil {
		t.Fatal(err)
	}
	if enabled.Load() {
		t.Fatal("Sentry was enabled by a legacy credential")
	}
}
