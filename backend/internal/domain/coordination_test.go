package domain

import "testing"

func TestCoordinationIDsCannotEscapePromptEnvelopes(t *testing.T) {
	for _, id := range []string{"request-1", "review_A_42"} {
		if got, ok := CoordinationWorkID(CoordinationWorkDeliveryID(id)); !ok || got != id {
			t.Fatalf("work identity lost: %q %v", got, ok)
		}
		if got, ok := CoordinationWakeID(CoordinationWakeDeliveryID(id)); !ok || got != id {
			t.Fatalf("wake identity lost: %q %v", got, ok)
		}
	}
	for _, id := range []string{"", "work:other", `bad\"id`, "bad id", "../other", "bad\ncommand"} {
		if ValidCoordinationRequestID(id) {
			t.Fatalf("unsafe request identity accepted: %q", id)
		}
	}
}
