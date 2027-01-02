package activity

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/claudecode"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/codex"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type fakeSessions struct {
	rows []domain.SessionRecord
	err  error
}

func (f fakeSessions) ListRuntimeObserverSessions(context.Context) ([]domain.SessionRecord, error) {
	return f.rows, f.err
}

type fakeSink struct {
	id      domain.SessionID
	signals []ports.ActivitySignal
	applied func()
	err     error
}

func (f *fakeSink) ApplyActivitySignal(_ context.Context, id domain.SessionID, signal ports.ActivitySignal) error {
	f.id = id
	f.signals = append(f.signals, signal)
	if f.err != nil {
		return f.err
	}
	if f.applied != nil {
		f.applied()
	}
	return nil
}

type pollingAgent struct {
	ports.Agent
	state domain.ActivityState
}

func (a *pollingAgent) DetectTerminalActivity(string) (domain.ActivityState, bool) {
	return a.state, true
}
func (*pollingAgent) ContinuouslyDetectTerminalActivity() bool { return true }

func TestPollEmitsOnlyOnStateChange(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	session := activeSession(now, domain.AgentHarness("test-agent"))
	agent := &pollingAgent{state: domain.ActivityActive}
	sink := &fakeSink{}
	observer := New(fakeSessions{rows: []domain.SessionRecord{session}}, sink, &fakeRuntime{}, fakeAgents{session.Harness: agent}, Config{Clock: func() time.Time { return now }, Logger: testLogger()})
	if err := observer.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(sink.signals) != 0 {
		t.Fatalf("unchanged state emitted activity: signals=%+v", sink.signals)
	}
	agent.state = domain.ActivityIdle
	if err := observer.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(sink.signals) != 1 || sink.signals[0].State != domain.ActivityIdle {
		t.Fatalf("state change missed: signals=%+v", sink.signals)
	}
}

type renderedAgent struct{ *pollingAgent }

func (renderedAgent) RequiresRenderedActivity() bool { return true }

func TestPollReconcilesRenderedActivity(t *testing.T) {
	for _, tt := range []struct {
		name          string
		current, next domain.ActivityState
		event         string
	}{
		{"active to idle", domain.ActivityActive, domain.ActivityIdle, "terminal-idle"},
		{"blocked to idle", domain.ActivityBlocked, domain.ActivityIdle, "permission-resolved"},
		{"blocked to active", domain.ActivityBlocked, domain.ActivityActive, "permission-resolved"},
		{"blocked to waiting", domain.ActivityBlocked, domain.ActivityWaitingInput, "permission-resolved"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Unix(500, 0).UTC()
			session := activeSession(now, domain.AgentHarness("test-agent"))
			session.Activity.State = tt.current
			session.Metadata.AgentSessionID = "previous-native-id"
			agent := &pollingAgent{
				state: tt.next,
			}
			sink := &fakeSink{}
			observer := New(fakeSessions{rows: []domain.SessionRecord{session}}, sink, &renderedRuntime{}, fakeAgents{session.Harness: renderedAgent{agent}}, Config{Clock: func() time.Time { return now }, Logger: testLogger()})
			for range 2 {
				if err := observer.Poll(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if len(sink.signals) != 2 {
				t.Fatalf("rendered activity was dropped: signals=%+v", sink.signals)
			}
			for _, signal := range sink.signals {
				if !signal.Valid || signal.State != tt.next || signal.Event != tt.event || signal.AgentSessionID != "" {
					t.Fatalf("activity or unconfirmed identity was projected incorrectly: %+v", signal)
				}
				if signal.ExpectedRevision == nil || *signal.ExpectedRevision != session.Revision || signal.LaunchID != session.Metadata.RuntimeLaunchID {
					t.Fatalf("activity reconciliation lost its fences: %+v", signal)
				}
			}
		})
	}
}

type fakeRuntime struct {
	output string
	err    error
	calls  int
}

func (f *fakeRuntime) GetOutput(context.Context, ports.RuntimeHandle, int) (string, error) {
	f.calls++
	return f.output, f.err
}

type fakeAgents map[domain.AgentHarness]ports.Agent

func (f fakeAgents) Agent(harness domain.AgentHarness) (ports.Agent, bool) {
	agent, ok := f[harness]
	return agent, ok
}

func activeSession(now time.Time, harness domain.AgentHarness) domain.SessionRecord {
	return domain.SessionRecord{
		ID:        "ao-1",
		Harness:   harness,
		Activity:  domain.Activity{State: domain.ActivityActive, LastActivityAt: now.Add(-3 * time.Minute)},
		UpdatedAt: now.Add(-3 * time.Minute),
		Metadata: domain.SessionMetadata{
			RuntimeHandleID: "ao-1",
			RuntimeLaunchID: "launch-1",
		},
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestPollReconcilesStaleCodexAtComposer(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	session := activeSession(now, domain.HarnessCodex)
	sink := &fakeSink{}
	runtime := &fakeRuntime{output: "› Write tests for @filename\n\ngpt-5.6-sol low · ~/project\n"}
	observer := New(
		fakeSessions{rows: []domain.SessionRecord{session}},
		sink,
		runtime,
		fakeAgents{domain.HarnessCodex: codex.New()},
		Config{Clock: func() time.Time { return now }, Logger: testLogger()},
	)

	if err := observer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.signals) != 1 {
		t.Fatalf("signals = %d, want 1", len(sink.signals))
	}
	signal := sink.signals[0]
	if sink.id != session.ID || signal.State != domain.ActivityIdle || signal.Event != "terminal-idle" {
		t.Fatalf("unexpected reconciliation: id=%q signal=%+v", sink.id, signal)
	}
	if signal.ExpectedRevision == nil || *signal.ExpectedRevision != session.Revision || signal.LaunchID != "launch-1" {
		t.Fatalf("reconciliation fence = %+v, want revision=%d launch=launch-1", signal, session.Revision)
	}
}

func TestPollKeepsGenuineLongCodexTurnActive(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	sink := &fakeSink{}
	runtime := &fakeRuntime{output: "• Working (3m 10s • esc to interrupt)\n› Add tests\n\ngpt-5.6-sol low · ~/project\n"}
	observer := New(
		fakeSessions{rows: []domain.SessionRecord{activeSession(now, domain.HarnessCodex)}},
		sink,
		runtime,
		fakeAgents{domain.HarnessCodex: codex.New()},
		Config{Clock: func() time.Time { return now }, Logger: testLogger()},
	)

	if err := observer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.signals) != 0 {
		t.Fatalf("long active turn emitted reconciliation: %+v", sink.signals)
	}
}

func TestPollPreservesHookBlockedContinuousDetectors(t *testing.T) {
	for _, tt := range []struct {
		harness domain.AgentHarness
		agent   ports.Agent
	}{
		{domain.AgentHarness("test-agent"), unrenderedWaitingAgent{}},
	} {
		t.Run(string(tt.harness), func(t *testing.T) {
			now := time.Unix(500, 0).UTC()
			session := activeSession(now, tt.harness)
			session.Activity.State = domain.ActivityBlocked
			sink := &fakeSink{}
			runtime := &fakeRuntime{output: "◇ Finishing up (25s · esc to interrupt)\n"}
			observer := New(fakeSessions{rows: []domain.SessionRecord{session}}, sink, runtime, fakeAgents{tt.harness: tt.agent}, Config{Clock: func() time.Time { return now }, Logger: testLogger()})
			if err := observer.Poll(t.Context()); err != nil {
				t.Fatal(err)
			}
			if runtime.calls != 0 || len(sink.signals) != 0 {
				t.Fatalf("hook-owned block was sampled or reconciled: output calls=%d signals=%+v", runtime.calls, sink.signals)
			}
		})
	}
}

func TestPollPreservesClaudeWaitingInputWithoutContinuousCapability(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	session := activeSession(now, domain.HarnessClaudeCode)
	session.Activity = domain.Activity{State: domain.ActivityWaitingInput, LastActivityAt: now.Add(-time.Second)}
	session.UpdatedAt = now.Add(-time.Second)
	sink := &fakeSink{}
	runtime := &fakeRuntime{output: claudeStuckActiveScreen}
	observer := New(
		fakeSessions{rows: []domain.SessionRecord{session}},
		sink,
		runtime,
		fakeAgents{domain.HarnessClaudeCode: claudecode.New()},
		Config{Clock: func() time.Time { return now }, Logger: testLogger()},
	)

	if err := observer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runtime.calls != 0 || len(sink.signals) != 0 {
		t.Fatalf("sticky Claude waiting state was sampled: output calls=%d signals=%+v", runtime.calls, sink.signals)
	}
}

func TestPollLeavesOtherHarnessesUntouched(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	sink := &fakeSink{}
	runtime := &fakeRuntime{output: "› prompt\nmodel · ~/project\n"}
	observer := New(
		fakeSessions{rows: []domain.SessionRecord{activeSession(now, domain.AgentHarness("test-agent"))}},
		sink,
		runtime,
		fakeAgents{domain.AgentHarness("test-agent"): struct{ ports.Agent }{}},
		Config{Clock: func() time.Time { return now }, Logger: testLogger()},
	)

	if err := observer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runtime.calls != 0 || len(sink.signals) != 0 {
		t.Fatalf("unaffected harness: output calls=%d signals=%+v", runtime.calls, sink.signals)
	}
}

// claudeStuckActiveScreen is the rendered Claude Code surface after a turn
// aborted without its Stop hook (expired login): idle composer holding an
// unsent draft, provider footer below, no active chrome. This is the screen a
// session stranded in durable "active" actually shows.
const claudeStuckActiveScreen = "⏺ Login expired · Please run /login\n" +
	"\n" +
	"✻ Worked for 0s\n" +
	"\n" +
	"────────────────────────────────────────────────\n" +
	"❯ so btw, the status isn't permanently stuck\n" +
	"────────────────────────────────────────────────\n" +
	"\n" +
	"  ⏵⏵ bypass permissions on (shift+tab to cycle) · PR #4090\n"

func TestPollReconcilesStaleClaudeCodeAfterAbortedTurn(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	session := activeSession(now, domain.HarnessClaudeCode)
	sink := &fakeSink{}
	runtime := &fakeRuntime{output: claudeStuckActiveScreen}
	observer := New(
		fakeSessions{rows: []domain.SessionRecord{session}},
		sink,
		runtime,
		fakeAgents{domain.HarnessClaudeCode: claudecode.New()},
		Config{Clock: func() time.Time { return now }, Logger: testLogger()},
	)

	if err := observer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.signals) != 1 {
		t.Fatalf("signals = %d, want 1", len(sink.signals))
	}
	signal := sink.signals[0]
	if sink.id != session.ID || signal.State != domain.ActivityWaitingInput || signal.Event != "terminal-waiting-input" {
		t.Fatalf("unexpected reconciliation: id=%q signal=%+v", sink.id, signal)
	}
	if signal.ExpectedRevision == nil || *signal.ExpectedRevision != session.Revision || signal.LaunchID != "launch-1" {
		t.Fatalf("reconciliation fence = %+v, want revision=%d launch=launch-1", signal, session.Revision)
	}
}

func TestPollKeepsGenuineLongClaudeTurnActive(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	sink := &fakeSink{}
	runtime := &fakeRuntime{output: "✻ Computing… (3m 10s · ↓ 114 tokens)\n" +
		"────────────────────────────────────────────────\n" +
		"❯\n" +
		"────────────────────────────────────────────────\n" +
		"⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt · ← for agents\n"}
	observer := New(
		fakeSessions{rows: []domain.SessionRecord{activeSession(now, domain.HarnessClaudeCode)}},
		sink,
		runtime,
		fakeAgents{domain.HarnessClaudeCode: claudecode.New()},
		Config{Clock: func() time.Time { return now }, Logger: testLogger()},
	)

	if err := observer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.signals) != 0 {
		t.Fatalf("long active turn emitted reconciliation: %+v", sink.signals)
	}
}

func TestPollSkipsFreshActiveAndOutputFailures(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	fresh := activeSession(now, domain.HarnessCodex)
	fresh.Activity.LastActivityAt = now.Add(-time.Minute)
	runtime := &fakeRuntime{err: errors.New("capture failed")}
	observer := New(
		fakeSessions{rows: []domain.SessionRecord{fresh}},
		&fakeSink{},
		runtime,
		fakeAgents{domain.HarnessCodex: codex.New()},
		Config{Clock: func() time.Time { return now }, Logger: testLogger()},
	)
	if err := observer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runtime.calls != 0 {
		t.Fatalf("fresh session output calls = %d, want 0", runtime.calls)
	}

	stale := activeSession(now, domain.HarnessCodex)
	observer.sessions = fakeSessions{rows: []domain.SessionRecord{stale}}
	if err := observer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestPollReturnsSessionListFailure(t *testing.T) {
	want := errors.New("list failed")
	observer := New(fakeSessions{err: want}, &fakeSink{}, &fakeRuntime{}, nil, Config{Logger: testLogger()})
	if err := observer.Poll(context.Background()); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

type renderedRuntime struct {
	fakeRuntime
	rendered    string
	renderedErr error
}

type renderedWaitingAgent struct{ ports.Agent }

type unrenderedWaitingAgent struct{ renderedWaitingAgent }

func (unrenderedWaitingAgent) RequiresRenderedActivity() bool { return false }

func (renderedWaitingAgent) DetectTerminalActivity(string) (domain.ActivityState, bool) {
	return domain.ActivityWaitingInput, true
}
func (renderedWaitingAgent) ContinuouslyDetectTerminalActivity() bool { return true }
func (renderedWaitingAgent) RequiresRenderedActivity() bool           { return true }

func TestRenderedModalResolutionKeepsBoundaryEvent(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	rec := activeSession(now, domain.AgentHarness("test-agent"))
	rec.Activity.State = domain.ActivityBlocked
	sink := &fakeSink{}
	observer := New(fakeSessions{rows: []domain.SessionRecord{rec}}, sink, &renderedRuntime{}, fakeAgents{domain.AgentHarness("test-agent"): renderedWaitingAgent{}}, Config{Clock: func() time.Time { return now }, Logger: testLogger()})
	if err := observer.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(sink.signals) != 1 || sink.signals[0].Event != "permission-resolved" || sink.signals[0].State != domain.ActivityWaitingInput {
		t.Fatalf("blocked to waiting lost modal boundary: %+v", sink.signals)
	}
}

func (r *renderedRuntime) GetStyledOutput(context.Context, ports.RuntimeHandle, int) (string, error) {
	return r.rendered, r.renderedErr
}
func TestRenderedAdapterNeverUsesOldRingComposer(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	rec := activeSession(now, domain.AgentHarness("test-agent"))
	sink := &fakeSink{}
	runtime := &renderedRuntime{fakeRuntime: fakeRuntime{output: "❯ \n"}, renderedErr: errors.New("surface unavailable")}
	observer := New(fakeSessions{rows: []domain.SessionRecord{rec}}, sink, runtime, fakeAgents{domain.AgentHarness("test-agent"): renderedWaitingAgent{}}, Config{Clock: func() time.Time { return now }, Logger: testLogger()})
	if err := observer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.signals) != 0 || runtime.calls != 0 {
		t.Fatal("fell back to stale output ring")
	}
	runtime.renderedErr = nil
	if err := observer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.signals) != 1 || sink.signals[0].State != domain.ActivityWaitingInput {
		t.Fatalf("rendered activity was not observed: %+v", sink.signals)
	}
}

// The rendered snapshot contains only the current composer, including text
// without a trailing newline.
type styledRuntime struct {
	fakeRuntime
	surface      string
	surfaceErr   error
	surfaceCalls int
}

func (f *styledRuntime) GetStyledOutput(context.Context, ports.RuntimeHandle, int) (string, error) {
	f.surfaceCalls++
	return f.surface, f.surfaceErr
}

func TestPollRetainsClaudeAndCodexReconciliationOnOlderHosts(t *testing.T) {
	for _, tc := range []struct {
		harness domain.AgentHarness
		agent   ports.Agent
		output  string
		want    domain.ActivityState
	}{
		{domain.HarnessClaudeCode, claudecode.New(), claudeStuckActiveScreen, domain.ActivityWaitingInput},
		{domain.HarnessCodex, codex.New(), "› Write tests for @filename\n\ngpt-5.6-sol low · ~/project\n", domain.ActivityIdle},
	} {
		t.Run(string(tc.harness), func(t *testing.T) {
			now := time.Unix(500, 0).UTC()
			sink := &fakeSink{}
			runtime := &styledRuntime{
				fakeRuntime: fakeRuntime{output: tc.output},
				surfaceErr:  ports.ErrStyledTerminalOutputUnavailable,
			}
			observer := New(
				fakeSessions{rows: []domain.SessionRecord{activeSession(now, tc.harness)}},
				sink, runtime, fakeAgents{tc.harness: tc.agent},
				Config{Clock: func() time.Time { return now }, Logger: testLogger()},
			)
			if err := observer.Poll(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(sink.signals) != 1 || sink.signals[0].State != tc.want {
				t.Fatalf("reconciliation = %+v, want %s", sink.signals, tc.want)
			}
			if runtime.calls != 1 || runtime.surfaceCalls != 0 {
				t.Fatalf("raw calls=%d surface calls=%d", runtime.calls, runtime.surfaceCalls)
			}
		})
	}
}

func TestStartPollsAtOnce(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	session := activeSession(now, domain.AgentHarness("test-agent"))
	agent := &pollingAgent{state: domain.ActivityIdle}
	applied := make(chan struct{}, 1)
	sink := &fakeSink{applied: func() {
		select {
		case applied <- struct{}{}:
		default:
		}
	}}
	observer := New(fakeSessions{rows: []domain.SessionRecord{session}}, sink, &fakeRuntime{}, fakeAgents{session.Harness: agent},
		Config{Tick: time.Hour, Clock: func() time.Time { return now }, Logger: testLogger()})
	ctx, cancel := context.WithCancel(t.Context())
	done := observer.Start(ctx)
	defer func() { cancel(); <-done }()
	select {
	case <-applied:
	case <-time.After(5 * time.Second):
		t.Fatal("the observer never polled")
	}
}
