//go:build linux

package workflow

import (
	"bytes"
	"context"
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
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

// The daemon test uses the operator API. Never inherit proxies, follow redirects,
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
			require.Equal(t, http.StatusOK, resp.StatusCode)
			require.True(t, hostID == id.HostID, "unexpected host identity")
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

func (c pilotClient) requireDirect(t *testing.T, id domain.SessionID) {
	t.Helper()
	var policy domain.TaskAutoMerge
	c.request(t, "/sessions/"+string(id)+"/auto-merge", nil, &policy)
	require.True(t, pilotDirectOwner(id, policy), "expected a task-owned direct session")
}

func (c pilotClient) run(t *testing.T, task domain.TaskWorkflow) Inspection {
	t.Helper()
	require.Equal(t, "engine", task.Executor)
	require.NotEmpty(t, task.WorkflowRef)
	require.NotEmpty(t, task.WorkflowRun)
	var run Inspection
	c.request(t, "/sessions/"+string(task.TaskID)+"/workflow/run", nil, &run)
	require.Equal(t, task.WorkflowRun, run.Run)
	require.Equal(t, task.WorkflowRef, run.WorkflowRef)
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
	t.Run("fresh install", func(t *testing.T) {
		dir := t.TempDir()
		identity, err := mobilebridge.EnsureLocalIdentity(dir)
		must(t, err)
		client, stop := pilotDaemon(t, binary, t.TempDir(), dir, identity.HostID)
		defer stop()
		var result struct{ Types []domain.TaskTypeOption }
		client.request(t, "/task-types", nil, &result)
		for _, option := range result.Types {
			if option.Type == domain.TaskImplementation {
				require.Equal(t, []string{implementation}, option.WorkflowRefs)
				return
			}
		}
		t.Fatal("fresh host did not advertise Implementation")
	})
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
			if id == control {
				rec.Activity.State = domain.ActivityIdle
			} else {
				rec.Activity.State = domain.ActivityExited
			}
			return true, nil
		})
		must(t, err)
	}
	rows, err := h.Store.ImplementationInventory(h.ctx)
	must(t, err)
	for _, c := range rows {
		if c.Root == control {
			require.Equal(t, "ready", string(c.State), c.Reason)
		}
	}
	must(t, h.Store.Close())
	identity, err := mobilebridge.EnsureLocalIdentity(h.dir)
	must(t, err)
	home := t.TempDir()
	for _, stage := range []string{"hold", "reconnect"} {
		func() {
			c, stop := pilotDaemon(t, binary, home, h.dir, identity.HostID)
			defer stop()
			// Exercise the candidate command parser and HTTP transport with
			// only the disposable daemon's run file and home.
			cli := func(stdin string, out any, args ...string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, binary, append([]string{"workflows"}, args...)...)
				cmd.Dir = home
				cmd.Env = []string{"HOME=" + home, "PATH=" + home, "AO_DATA_DIR=" + h.dir, "AO_RUN_FILE=" + filepath.Join(home, "run.json")}
				cmd.Stdin = bytes.NewBufferString(stdin)
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				data, err := cmd.Output()
				require.NoError(t, err, stderr.String())
				must(t, json.Unmarshal(data, out))
			}
			if stage == "hold" {
				var v flow.Preview
				cli("", &v, "copy", "--project", "project", "--base", implementation, "--ref", pilotCopy)
				require.Equal(t, int64(1), v.Definition.Revision)
				src := v.Definition.Source
				for _, op := range []string{"validate", "preview", "publish"} {
					v = flow.Preview{}
					cli(src, &v, op, "--project", "project", "--revision", "1", "--file", "-")
					require.Empty(t, v.Issues)
					require.Equal(t, pilotCopy, v.Definition.Ref)
				}
				require.True(t, v.Definition.Published)
			} else {
				var catalogue struct{ Definitions []flow.Definition }
				c.request(t, "/projects/project/workflows", nil, &catalogue)
				var copies int
				for _, d := range catalogue.Definitions {
					if d.Ref == pilotCopy && d.Published && d.Revision == 2 {
						copies++
					}
				}
				require.Equal(t, 1, copies)
			}
			adopted := c.task(t, control)
			require.Equal(t, "engine", adopted.Executor, adopted.NextAction)
			require.Equal(t, implementation, adopted.WorkflowRef)
			current := c.task(t, h.id.Root)
			c.requireDirect(t, current.TaskID)
			require.Equal(t, h.id.ID, current.WorkflowRun)
			require.Equal(t, implementation, current.WorkflowRef)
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
			var fromCLI Inspection
			cli("", &fromCLI, "run", string(h.id.Root))
			require.Equal(t, run.Run, fromCLI.Run)
			require.Equal(t, run.Steps, fromCLI.Steps)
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
