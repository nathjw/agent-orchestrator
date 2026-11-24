//go:build ao_local

package review

import (
	"strings"
	"testing"
)

func TestLocalReviewerHasExplicitResultRecipientAndSubmission(t *testing.T) {
	_, system := reviewTexts(LaunchSpec{WorkerID: "default-47"})
	for _, want := range []string{"Your lead is worker session `default-47`", "ao review submit --session default-47 --reviews -", "notify the worker automatically", "Do not use `ao report`", "sleep/poll loops", "must not create artifact files"} {
		if !strings.Contains(system, want) {
			t.Errorf("missing reviewer guidance %q", want)
		}
	}
}
