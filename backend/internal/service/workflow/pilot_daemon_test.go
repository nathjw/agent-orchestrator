//go:build linux

package workflow

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/stretchr/testify/require"
)

// Both pilots use the operator API. Never inherit proxies, follow redirects,
// or use an ambient AO address, run file or agent transport.
type pilotClient struct {
	*http.Client
	base string
}

func pilotConnect(t *testing.T, port int, hostID string) pilotClient {
	t.Helper()
	require.NotEmpty(t, hostID)
	require.True(t, port > 0 && port <= 65535)
	c := pilotClient{&http.Client{
		Transport: &http.Transport{}, Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, "http://127.0.0.1:" + strconv.Itoa(port) + "/api/v1"}
	t.Cleanup(c.CloseIdleConnections)
	deadline := time.Now().Add(15 * time.Second)
	for {
		resp, err := c.Get(c.base + "/identity")
		if err == nil {
			defer resp.Body.Close()
			var id mobilebridge.Identity
			must(t, json.NewDecoder(resp.Body).Decode(&id))
			require.Equal(t, hostID, id.HostID)
			return c
		}
		if time.Now().After(deadline) {
			t.Fatal("scratch identity unavailable")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (c pilotClient) request(t *testing.T, path string, body, out any) {
	t.Helper()
	var resp *http.Response
	var err error
	if body == nil {
		resp, err = c.Get(c.base + path)
	} else {
		data, encodeErr := json.Marshal(body)
		must(t, encodeErr)
		resp, err = c.Post(c.base+path, "application/json", bytes.NewReader(data))
	}
	must(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	must(t, json.NewDecoder(resp.Body).Decode(out))
}

func (c pilotClient) task(t *testing.T, id domain.SessionID) domain.TaskWorkflow {
	t.Helper()
	var r struct {
		Task domain.TaskWorkflow `json:"task"`
	}
	c.request(t, "/sessions/"+string(id)+"/workflow", nil, &r)
	require.Equal(t, id, r.Task.TaskID)
	return r.Task
}

func (c pilotClient) run(t *testing.T, task domain.TaskWorkflow) Inspection {
	t.Helper()
	require.Equal(t, "engine", task.Executor)
	require.Equal(t, implementation, task.WorkflowRef)
	require.NotEmpty(t, task.WorkflowRun)
	var run Inspection
	c.request(t, "/sessions/"+string(task.TaskID)+"/workflow/run", nil, &run)
	require.Equal(t, task.WorkflowRun, run.Run)
	require.Zero(t, len(run.Blockers))
	return run
}

// TestImplementationPilotDaemon starts at the controlled lead's accepted
// receipt. Only the two scratch daemon processes own the subsequent lifecycle.
func TestImplementationPilotDaemon(t *testing.T) {
	binary := os.Getenv("AO_IMPLEMENTATION_PILOT_BINARY")
	if binary == "" {
		t.Skip("set AO_IMPLEMENTATION_PILOT_BINARY to the absolute path of a scratch ao build")
	}
	require.True(t, filepath.IsAbs(binary))
	h, s := previewRoot(t, true)
	host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
	lead := &leadReceiver{onInput: func() {}}
	host.Sessions = lead
	advanceLive(h, host)
	require.Equal(t, 1, lead.calls)
	originalEpoch := h.view().Epoch
	control := h.launch.Root
	for _, id := range []domain.SessionID{control, h.id.Root} {
		workspace := t.TempDir()
		_, err := h.Store.MutateSessionRecord(h.ctx, id, func(rec *domain.SessionRecord) (bool, error) {
			rec.Metadata.WorkspacePath = workspace
			rec.Activity.State = domain.ActivityExited
			return true, nil
		})
		must(t, err)
	}
	must(t, h.Store.Close())
	identity, err := mobilebridge.EnsureLocalIdentity(h.dir)
	must(t, err)
	home := t.TempDir()
	for _, stage := range []string{"hold", "reconnect"} {
		func() {
			c, stop := pilotDaemon(t, binary, home, h.dir, identity.HostID)
			defer stop()
			legacy := c.task(t, control)
			require.Equal(t, "legacy", legacy.Executor)
			require.Empty(t, legacy.WorkflowRun)
			current := c.task(t, h.id.Root)
			require.Equal(t, h.id.ID, current.WorkflowRun)
			require.Equal(t, originalEpoch, current.Epoch)
			command := func(name, reason string) {
				t.Helper()
				var result struct{}
				c.request(t, "/sessions/"+string(h.id.Root)+"/workflow", map[string]any{
					"command": name, "reason": reason, "requestId": "pilot-" + name, "expectedRevision": current.Revision,
				}, &result)
				current = c.task(t, h.id.Root)
			}
			if stage == "hold" {
				command("hold", "")
				require.Equal(t, domain.TaskOnHold, current.Lifecycle)
			} else {
				require.Equal(t, domain.TaskOnHold, current.Lifecycle)
				command("release_hold", "")
				require.Equal(t, domain.TaskOpen, current.Lifecycle)
				command("complete", "accepted")
				require.Equal(t, domain.TaskCompleted, current.Lifecycle)
			}
			run := c.run(t, current)
			if stage == "reconnect" {
				deadline := time.Now().Add(10 * time.Second)
				for run.Outcome == "" && time.Now().Before(deadline) {
					time.Sleep(100 * time.Millisecond)
					run = c.run(t, current)
				}
				require.Equal(t, "success", run.Outcome)
			}
			require.Equal(t, h.id.ID, run.Run)
			require.Len(t, run.Steps, 1)
			require.Equal(t, "task.lead", run.Steps[0].Name)
			require.Equal(t, "settled", run.Steps[0].Status)
		}()
	}
}

func pilotDaemon(t *testing.T, binary, home, data, hostID string) (pilotClient, func()) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	must(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	must(t, listener.Close())
	cmd := exec.Command(binary, "daemon")
	cmd.Dir = home
	cmd.Env = []string{
		"HOME=" + home, "PATH=" + home, "AO_DATA_DIR=" + data, "AO_RUN_FILE=" + filepath.Join(home, "run.json"),
		"AO_PORT=" + strconv.Itoa(port), "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1",
	}
	must(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stop := sync.OnceFunc(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case err := <-done:
			must(t, err)
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			t.Fatal("scratch daemon did not stop")
		}
	})
	t.Cleanup(stop)
	return pilotConnect(t, port, hostID), stop
}

// TestImplementationPilotProvider checks a single operator-run trial. No
// prompts, GitHub URLs, review bodies or raw responses belong in test logs.
func TestImplementationPilotProvider(t *testing.T) {
	mode := os.Getenv("AO_IMPLEMENTATION_PILOT_CASE")
	if mode == "" {
		t.Skip("opt in after running the disposable project in pilot.md")
	}
	require.Contains(t, []string{"manual", "auto"}, mode)
	port, err := strconv.Atoi(os.Getenv("AO_PILOT_PORT"))
	must(t, err)
	c := pilotConnect(t, port, os.Getenv("AO_PILOT_HOST"))
	id := func(key string) string {
		value := os.Getenv("AO_PILOT_" + key)
		require.Regexp(t, "^[a-zA-Z0-9_-]+$", value)
		return value
	}
	control := c.task(t, domain.SessionID(id("CONTROL")))
	require.Equal(t, "legacy", control.Executor)
	require.Empty(t, control.WorkflowRun)
	direct := c.task(t, domain.SessionID(id("DIRECT")))
	require.Equal(t, "accepted", direct.CompletionReason)
	var localPRs struct{ PRs []json.RawMessage }
	c.request(t, "/sessions/"+string(direct.TaskID)+"/pr", nil, &localPRs)
	require.Zero(t, len(localPRs.PRs))
	local := c.run(t, direct)
	require.Equal(t, "success", local.Outcome)
	require.Equal(t, 1, len(local.Steps))
	require.Equal(t, "task.lead", local.Steps[0].Name)
	require.Equal(t, "settled", local.Steps[0].Status)
	require.Equal(t, id("DIRECT_RUN"), local.Run)
	var saved struct {
		Item domain.WorkQueueItem `json:"item"`
	}
	c.request(t, "/projects/"+id("PROJECT")+"/work-queue/items/"+id("ITEM"), nil, &saved)
	item := saved.Item
	require.Equal(t, "completed", item.Outcome)
	require.Equal(t, implementation, item.Settings.WorkflowRef)
	require.True(t, item.Settings.AutoReview)
	require.Equal(t, mode == "auto", item.Settings.AutoMerge)
	require.Equal(t, id("SNAPSHOT"), item.Settings.WorkflowSnapshot)
	require.NotEmpty(t, item.LeadSessionID)
	task := c.task(t, item.LeadSessionID)
	run := c.run(t, task)
	path := "/sessions/" + string(item.LeadSessionID)
	var history struct {
		Runs []domain.ReviewRun `json:"runs"`
	}
	c.request(t, path+"/reviews", nil, &history)
	require.Equal(t, 2, len(history.Runs))
	b, a := history.Runs[0], history.Runs[1] // newest first
	for _, r := range history.Runs {
		require.Equal(t, item.LeadSessionID, r.SessionID)
		require.Equal(t, domain.ReviewTriggerAuto, r.TriggerSource)
		require.True(t, r.Status == domain.ReviewRunComplete || r.Status == domain.ReviewRunDelivered)
		require.Empty(t, r.ParentRunID)
		require.Regexp(t, "^[0-9a-f]{40}$", r.TargetSHA)
	}
	require.NotEmpty(t, a.GithubReviewID)
	require.NotEmpty(t, b.GithubReviewID)
	require.Equal(t, domain.VerdictChangesRequested, a.Verdict)
	require.Equal(t, domain.VerdictApproved, b.Verdict)
	require.True(t, a.PRURL != "" && a.PRURL == b.PRURL)
	require.NotEqual(t, a.TargetSHA, b.TargetSHA)
	var tracked struct {
		PRs []struct {
			URL, State, HeadSHA string
			CI                  struct{ State string }
		}
	}
	c.request(t, path+"/pr", nil, &tracked)
	require.Equal(t, 1, len(tracked.PRs))
	pr := tracked.PRs[0]
	require.True(t, pr.URL == b.PRURL)
	require.Equal(t, b.TargetSHA, pr.HeadSHA)
	require.Equal(t, "passing", pr.CI.State)
	verifyPilotSteps(t, run, a.PRURL, a.TargetSHA, b.TargetSHA, mode)
	if mode == "manual" {
		require.Equal(t, "open", pr.State)
		require.Equal(t, domain.TaskOpen, task.Lifecycle)
		require.Empty(t, run.Outcome)
	} else {
		require.Equal(t, "merged", pr.State)
		require.Equal(t, "success", run.Outcome)
	}
	t.Logf("%s %s %s -> %s, 1 lead, 2 reviews, 1 feedback, 1 delivery", implementation, mode, a.TargetSHA[:12], b.TargetSHA[:12])
}
