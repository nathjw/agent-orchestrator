package cli

import (
	"net/http"
	"strings"
	"testing"
)

func TestGuideUsesDaemonAndPreservesRevision(t *testing.T) {
	for _, tc := range []struct {
		name             string
		args             []string
		path, body, want string
	}{
		{"catalog", []string{"guide"}, "/api/v1/guides", `{"guides":[{"topic":"review","title":"Code review","when":"Before reviewing","revision":"abc"}]}`, "review — Code review"},
		{"text", []string{"guide", "review"}, "/api/v1/guides/review", `{"topic":"review","title":"Code review","revision":"abc","content":"Read this procedure."}`, "Revision: abc\n\nRead this procedure."},
		{"json", []string{"guide", "review", "--json"}, "/api/v1/guides/review", `{"topic":"review","title":"Code review","revision":"abc","content":"Read this procedure."}`, `"revision": "abc"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setConfigEnv(t)
			srv, capture := reviewServer(t, 200, tc.body)
			writeRunFileFor(t, cfg, srv)
			out, _, err := executeCLI(t, aliveDeps(), tc.args...)
			if err != nil || capture.method != http.MethodGet || capture.path != tc.path || !strings.Contains(out, tc.want) {
				t.Fatal(out, err, capture)
			}
		})
	}
}

func TestGuideErrors(t *testing.T) {
	for _, args := range [][]string{{"guide", "../review"}, {"guide", "review.md"}, {"guide", "review", "extra"}} {
		_, _, err := executeCLI(t, Deps{}, args...)
		if ExitCode(err) != 2 {
			t.Fatalf("%v: %v", args, err)
		}
	}
	for _, tc := range []struct {
		status, exit int
		code         string
	}{{404, 2, "GUIDE_NOT_FOUND"}, {500, 1, "INTERNAL"}} {
		t.Run(tc.code, func(t *testing.T) {
			cfg := setConfigEnv(t)
			srv, _ := reviewServer(t, tc.status, `{"error":"error","code":"`+tc.code+`","message":"guide unavailable","requestId":"req-guide"}`)
			writeRunFileFor(t, cfg, srv)
			_, _, err := executeCLI(t, aliveDeps(), "guide", "unknown")
			if ExitCode(err) != tc.exit || !strings.Contains(err.Error(), "req-guide") {
				t.Fatal(err)
			}
		})
	}
}
