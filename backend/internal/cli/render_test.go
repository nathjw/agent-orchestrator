package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func renderServer(t *testing.T, status int, respBody string) (*httptest.Server, *renderCapture) {
	t.Helper()
	capture := &renderCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The root command pings /internal/telemetry/cli-invoked before every
		// run; only the render routes count as the CLI calling the daemon.
		if !strings.HasSuffix(r.URL.Path, "/renders") {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		capture.called, capture.body, capture.path, capture.method = true, string(body), r.URL.Path, r.Method
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, respBody)
	}))
	t.Cleanup(srv.Close)
	return srv, capture
}

func writePage(t *testing.T, body []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "chart.html")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRenderPostsThePageToTheSession(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "aa-47")
	cfg := setConfigEnv(t)
	srv, capture := renderServer(t, http.StatusCreated,
		`{"renderId":"r1","activityId":"a1","path":"/api/v1/sessions/aa-47/renders/r1"}`)
	writeRunFileFor(t, cfg, srv)
	shot := writeImage(t, t.TempDir(), "shot.png", pngSignature)
	page := writePage(t, []byte(`<!doctype html><img src="`+shot+`">`))

	out, errOut, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }},
		"render", page, "--title", "Turns by day", "--height", "420")
	if err != nil {
		t.Fatalf("render: %v\nstderr=%s", err, errOut)
	}
	if capture.method != http.MethodPost || capture.path != "/api/v1/sessions/aa-47/renders" {
		t.Fatalf("hit %s %s", capture.method, capture.path)
	}
	var req struct {
		HTML   string `json:"html"`
		Title  string `json:"title"`
		Height int    `json:"height"`
	}
	if err := json.Unmarshal([]byte(capture.body), &req); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	// The CLI reads local images with the agent's own access and inlines them.
	if req.HTML != `<!doctype html><img src="data:image/png;base64,iVBORw0KGgo=">` || req.Title != "Turns by day" || req.Height != 420 {
		t.Fatalf("request = %+v", req)
	}
	if !strings.Contains(out, "r1") || strings.Contains(capture.body, "artifact") || strings.Contains(out, "artifact") {
		t.Fatalf("stdout = %q body = %.80q, want the render id and no artifact", out, capture.body)
	}
}

func TestRenderArtifactKeepsThePageOrWarns(t *testing.T) {
	for _, tc := range []struct {
		name, resp, stdout, stderr string
	}{
		{"kept", `{"renderId":"r1","artifactPath":"/ao/artifacts/aa-47/Turns by day.html"}`, "saved as artifact: /ao/artifacts/aa-47/Turns by day.html\nto list it as an artifact, run: ao artifact add '/ao/artifacts/aa-47/Turns by day.html'\n", ""},
		{"kept with shell characters", `{"renderId":"r1","artifactPath":"/ao/artifacts/aa-47/Ada's $1M.html"}`, "saved as artifact: /ao/artifacts/aa-47/Ada's $1M.html\nto list it as an artifact, run: ao artifact add '/ao/artifacts/aa-47/Ada'\\''s $1M.html'\n", ""},
		// The page is in the thread either way, so the command still succeeds.
		{"not kept", `{"renderId":"r1","artifactError":"save render artifact: disk full"}`, "", "warning: not saved as artifact: save render artifact: disk full\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AO_SESSION_ID", "aa-47")
			cfg := setConfigEnv(t)
			srv, capture := renderServer(t, http.StatusCreated, tc.resp)
			writeRunFileFor(t, cfg, srv)

			out, errOut, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }},
				"render", writePage(t, []byte("<p>x</p>")), "--title", "Turns by day", "--artifact")
			if err != nil {
				t.Fatalf("render --artifact: %v\nstderr=%s", err, errOut)
			}
			if !strings.Contains(capture.body, `"artifact":true`) {
				t.Fatalf("request = %s, want artifact", capture.body)
			}
			if !strings.HasPrefix(out, renderShownText("r1")+"\n") || !strings.HasSuffix(out, tc.stdout) || !strings.HasSuffix(errOut, tc.stderr) {
				t.Fatalf("stdout = %q, stderr = %q", out, errOut)
			}
		})
	}
}

func TestRenderOutsideASessionDoesNotCallTheDaemon(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "")
	cfg := setConfigEnv(t)
	srv, capture := renderServer(t, http.StatusCreated, `{}`)
	writeRunFileFor(t, cfg, srv)

	_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }},
		"render", writePage(t, []byte("<p>x</p>")), "--title", "x")
	if err == nil || capture.called {
		t.Fatalf("err=%v called=%v; want a usage error and no request", err, capture.called)
	}
}

func TestRenderRefusesOversizedFilesBeforeSending(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "aa-47")
	cfg := setConfigEnv(t)
	srv, capture := renderServer(t, http.StatusCreated, `{}`)
	writeRunFileFor(t, cfg, srv)

	_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }},
		"render", writePage(t, []byte(sizedRenderHTML(maxRenderFileBytes+1, "x"))), "--title", "x")
	if err == nil || capture.called {
		t.Fatalf("err=%v called=%v; want a size error and no request", err, capture.called)
	}
}

func TestRenderWithoutTitleDoesNotCallTheDaemon(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "aa-47")
	cfg := setConfigEnv(t)
	srv, capture := renderServer(t, http.StatusCreated, `{}`)
	writeRunFileFor(t, cfg, srv)

	_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }},
		"render", writePage(t, []byte("<p>x</p>")))
	if err == nil || !strings.Contains(err.Error(), "--title") || capture.called {
		t.Fatalf("err=%v called=%v; want a --title usage error and no request", err, capture.called)
	}
}

func TestRenderWithAMissingLocalImagePublishesNothing(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "aa-47")
	cfg := setConfigEnv(t)
	srv, capture := renderServer(t, http.StatusCreated, `{}`)
	writeRunFileFor(t, cfg, srv)
	gone := filepath.Join(t.TempDir(), "shot.png")

	_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }},
		"render", writePage(t, []byte(`<img src="`+gone+`">`)), "--title", "x")
	want := "These local images could not be read: " + gone + ". Use absolute paths to existing image files, or remove them."
	if err == nil || err.Error() != want || capture.called {
		t.Fatalf("err=%v called=%v; want %q and no request", err, capture.called, want)
	}
}

// The agent runs the command this line gives it, and the path holds the page
// title, so a real shell must read the path back unchanged and run nothing.
func TestRenderArtifactLineCommandIsSafeInAShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell")
	}
	canary := filepath.Join(t.TempDir(), "ran")
	for _, name := range []string{
		"Revenue over $1M.html",
		"Ada's report.html",
		"$(touch " + canary + ").html",
		"`touch " + canary + "`.html",
		"a; touch " + canary + ".html",
		"$HOME and 'quotes' \\ here.html",
	} {
		artifactPath := "/ao/artifacts/aa-47/" + name
		line := renderArtifactLine(renderAPIResponse{ArtifactPath: artifactPath})
		_, command, ok := strings.Cut(line, "run: ao artifact add ")
		if !ok {
			t.Fatalf("no command in %q", line)
		}
		out, err := exec.Command(sh, "-c", "printf %s "+command).CombinedOutput()
		if err != nil {
			t.Fatalf("%q: %v: %s", name, err, out)
		}
		if string(out) != artifactPath {
			t.Errorf("shell read %q, want %q", out, artifactPath)
		}
	}
	if _, err := os.Stat(canary); err == nil {
		t.Fatal("a page title ran as a command")
	}
}

type renderCapture struct {
	body   string
	path   string
	method string
	called bool
}

// sizedRenderHTML generates valid HTML with an exact UTF-8 byte count.
func sizedRenderHTML(size int, fill string) string {
	const prefix, suffix = "<!doctype html><html><body><!--", "--></body></html>"
	n := size - len(prefix) - len(suffix)
	return prefix + strings.Repeat(fill, n/len(fill)) + strings.Repeat("x", n%len(fill)) + suffix
}

func TestRenderSourceLimitsAgreeAcrossCLIAndMCP(t *testing.T) {
	for _, fill := range []string{"x", "界", "<&>"} {
		for _, size := range []int{1_702_477, maxRenderFileBytes - 1, maxRenderFileBytes, maxRenderFileBytes + 1} {
			t.Run(fmt.Sprintf("%s/%d", fill, size), func(t *testing.T) {
				t.Setenv("AO_SESSION_ID", "aa-47")
				cfg := setConfigEnv(t)
				srv, capture := renderServer(t, http.StatusCreated, `{"renderId":"r1"}`)
				writeRunFileFor(t, cfg, srv)
				page := sizedRenderHTML(size, fill)
				if fill == "x" && size == 1_702_477 {
					page = comparisonRenderHTML(size)
				}
				if len(page) != size {
					t.Fatal("fixture byte count")
				}
				for _, native := range []bool{false, true} {
					capture.called = false
					if native {
						reply := runMCP(t, mcpCall("html_render", map[string]any{"html": page, "title": "Boundary"}))[0]
						if reply.Error != nil || reply.Result.IsError != (size > maxRenderFileBytes) {
							t.Fatalf("native result: error=%v isError=%v", reply.Error, reply.Result.IsError)
						}
					} else {
						_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }},
							"render", writePage(t, []byte(page)), "--title", "Boundary")
						wantExit := 0
						if size > maxRenderFileBytes {
							wantExit = 2
						}
						if ExitCode(err) != wantExit {
							t.Fatalf("exit=%d err=%v", ExitCode(err), err)
						}
					}
					if capture.called != (size <= maxRenderFileBytes) {
						t.Fatalf("native=%v called=%v", native, capture.called)
					}
					if capture.called {
						var req renderAPIRequest
						if err := json.Unmarshal([]byte(capture.body), &req); err != nil {
							t.Fatal(err)
						}
						if req.HTML != page {
							t.Fatalf("native=%v changed HTML bytes", native)
						}
						if fill == "<&>" && len(capture.body) < 5*len(page) {
							t.Fatal("fixture did not exercise JSON escaping")
						}
					}
				}
			})
		}
	}
}

func TestRenderFileGrowthIsBounded(t *testing.T) {
	path := writePage(t, []byte("<p>small</p>"))
	original := openRenderFile
	t.Cleanup(func() { openRenderFile = original })
	openRenderFile = func(name string) (*os.File, error) {
		// Growth occurs after the path's stat and before the bounded read.
		if err := os.WriteFile(name, []byte(sizedRenderHTML(maxRenderFileBytes+1, "x")), 0o600); err != nil {
			return nil, err
		}
		return original(name)
	}
	_, err := readRenderFile(path)
	if ExitCode(err) != 2 || !strings.Contains(err.Error(), "5242880 bytes") {
		t.Fatalf("err=%v", err)
	}
}

func TestRenderFileAndAPIFailureExitCodes(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "aa-47")
	cfg := setConfigEnv(t)
	srv, capture := renderServer(t, http.StatusInternalServerError, `{"code":"RENDER_FAILED","message":"store failed","requestId":"q1"}`)
	writeRunFileFor(t, cfg, srv)
	for _, tc := range []struct {
		name, path string
		exit       int
		called     bool
	}{
		{"missing", filepath.Join(t.TempDir(), "missing.html"), 2, false},
		{"directory", t.TempDir(), 2, false},
		{"API failure", writePage(t, []byte("<p>page</p>")), 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture.called = false
			_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "render", tc.path, "--title", "Page")
			if ExitCode(err) != tc.exit || capture.called != tc.called {
				t.Fatalf("err=%v called=%v", err, capture.called)
			}
			if tc.called && !strings.Contains(err.Error(), "RENDER_FAILED) [request q1]") {
				t.Fatalf("lost API error: %v", err)
			}
		})
	}
}

// A self-contained comparison like a screenshot-heavy report, without using
// another session's data or checking a multi-megabyte fixture into Git.
func comparisonRenderHTML(size int) string {
	page := "<!doctype html><html><body><h1>Synthetic comparison</h1>"
	for _, label := range []string{"Before", "After"} {
		svg := `<svg xmlns="http://www.w3.org/2000/svg" width="640" height="180"><text x="10" y="90">` + label + "</text><!--" + strings.Repeat("x", size/3) + "--></svg>"
		page += "<figure><figcaption>" + label + `</figcaption><img src="data:image/svg+xml;base64,` + base64.StdEncoding.EncodeToString([]byte(svg)) + `"></figure>`
	}
	page += "</body></html>"
	return page + "<!--" + strings.Repeat("x", size-len(page)-7) + "-->"
}
