package claudecode

import (
	"encoding/json"
	"testing"
)

func TestReviewerSubmitCommandAllowed(t *testing.T) {
	post := func(body string) string {
		return `printf '%s' '{"event":"COMMENT","body":"` + body + `"}' | ` +
			`gh api --method POST repos/acme/app/pulls/12/reviews --input - --jq '.id'`
	}
	submit := func(session string) string {
		return `printf '%s' '{"reviews":[]}' | ao review submit --session ` + session + ` --reviews -`
	}
	tests := []struct {
		name    string
		command string
		worker  string
		want    bool
	}{
		{"review POST", post("looks good"), "w-1", true},
		{"apostrophe escaped as '\\''", post(`it'\''s fine`), "w-1", true},
		{"apostrophe escaped as '\"'\"'", post(`it'"'"'s fine`), "w-1", true},
		{"command substitution between quotes", post(`x'"$(id)"'y`), "w-1", false},
		{"unescaped apostrophe", post(`it's fine`), "w-1", false},
		{"chained command", post("ok") + "; touch pwned", "w-1", false},
		{"submit for the worker", submit("w-1"), "w-1", true},
		{"submit for another worker", submit("w-2"), "w-1", false},
		{"submit for a dotted worker id", submit("acme.dev-2"), "acme.dev-2", true},
		{"submit for a dotted prefix of the worker", submit("acme.dev"), "acme.dev-2", false},
		{"submit with a trailing dot", submit("acme."), "acme.", false},
		{"launch without a worker", post("ok"), "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ReviewerSubmitCommandAllowed(tt.command, tt.worker); got != tt.want {
				t.Fatalf("ReviewerSubmitCommandAllowed(%q) = %v, want %v", tt.command, got, tt.want)
			}
		})
	}
}

func TestReviewerReportEncodingPreservesPunctuation(t *testing.T) {
	payload := `{"reviews":[{"body":"The image\u0027s history isn\u0027t lost; \"quoted\" and \\paths stay intact. $(id); ` + "`id`" + `"}]}`
	command := "printf '%s' '" + payload + "' | ao review submit --session worker --reviews -"
	if !ReviewerCommandAllowed(command, "worker") {
		t.Fatal("safe JSON-encoded report was denied")
	}
	var decoded struct{ Reviews []struct{ Body string } }
	if err := json.Unmarshal([]byte(payload), &decoded); err != nil {
		t.Fatal(err)
	}
	if got := decoded.Reviews[0].Body; got != "The image's history isn't lost; \"quoted\" and \\paths stay intact. $(id); `id`" {
		t.Fatalf("decoded body = %q", got)
	}
	if ReviewerCommandAllowed("printf '%s' '{\"body\":\"image's history\"}' | ao review submit --session worker --reviews -", "worker") {
		t.Fatal("malformed shell payload allowed")
	}
}

func TestReviewerStatusCommandIsPinnedAndReadOnly(t *testing.T) {
	for _, command := range []string{"ao review ls worker --json", "ao review ls acme.dev-2 --json"} {
		worker := "worker"
		if command == "ao review ls acme.dev-2 --json" {
			worker = "acme.dev-2"
		}
		if !ReviewerCommandAllowed(command, worker) {
			t.Fatalf("status denied: %s", command)
		}
	}
	for _, command := range []string{"ao review ls other --json", "ao review ls worker --json > report", "ao review ls worker --json; id", "ao review trigger worker", "ao review ls worker --json && id"} {
		if ReviewerCommandAllowed(command, "worker") {
			t.Fatalf("unsafe status allowed: %s", command)
		}
	}
	if ReviewerCommandAllowed("ao review ls worker --json", "") {
		t.Fatal("missing worker admitted")
	}
}
