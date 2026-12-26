package workqueue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type fakeRuntime struct {
	store                    *sqlite.Store
	starting                 bool
	leads                    map[string]domain.SessionRecord
	work                     map[string]domain.CoordinationWork
	ready                    map[string]bool
	stops, resumes, launches int
	stopError                error
	mergeError               error
	merges                   int
	merged                   map[string]bool
	lastSettings             domain.WorkQueueSettings
	progress                 map[string]Progress
	notices                  map[string]bool
	messages                 int
	progressHook             func()
}

func (r *fakeRuntime) NotifyQueueState(context.Context, domain.WorkQueueStateNotice) error {
	return nil
}

func (r *fakeRuntime) Inspect(_ context.Context, i domain.WorkQueueItem) (Inspection, error) {
	return Inspection{Item: i, Requests: []domain.CoordinationWork{}}, nil
}
func (r *fakeRuntime) Message(_ context.Context, i domain.WorkQueueItem, id, message, delivery string) (domain.CoordinationWork, error) {
	r.messages++
	return domain.CoordinationWork{ID: id, TargetSessionID: i.LeadSessionID}, nil
}
func (r *fakeRuntime) Progress(_ context.Context, i domain.WorkQueueItem) (Progress, error) {
	if r.progressHook != nil {
		hook := r.progressHook
		r.progressHook = nil
		hook()
	}
	return r.progress[i.ID], nil
}
func (r *fakeRuntime) NotifyAttention(_ context.Context, i domain.WorkQueueItem, p Progress) error {
	if r.notices == nil {
		r.notices = map[string]bool{}
	}
	r.notices[i.ID+":"+p.Boundary] = true
	return nil
}

func (r *fakeRuntime) Orchestrator(context.Context, domain.ProjectID) (domain.SessionID, error) {
	return "orchestrator", nil
}
func (r *fakeRuntime) NotifyStarted(_ context.Context, i domain.WorkQueueItem) error {
	id := "queue-started-" + i.ID
	r.work[id] = domain.CoordinationWork{ID: id, Phase: "pending"}
	return nil
}
func (r *fakeRuntime) Launch(_ context.Context, i domain.WorkQueueItem) (domain.CoordinationWork, error) {
	id := domain.WorkQueueLeadRequestID(i.ID)
	if w, ok := r.work[id]; ok {
		return w, nil
	}
	r.launches++
	r.lastSettings = i.Settings
	lead := domain.SessionRecord{ID: domain.SessionID("lead-" + i.ID), ClientRequestCommitted: true}
	r.leads[i.ID] = lead
	w := domain.CoordinationWork{ID: id, Phase: "running", TargetSessionID: lead.ID}
	r.work[id] = w
	return w, nil
}
func (r *fakeRuntime) Work(_ context.Context, id string) (domain.CoordinationWork, bool, error) {
	w, ok := r.work[id]
	return w, ok, nil
}
func (r *fakeRuntime) Lead(_ context.Context, id string) (domain.SessionRecord, bool, error) {
	v, ok := r.leads[id]
	return v, ok, nil
}
func (r *fakeRuntime) Stop(ctx context.Context, item domain.WorkQueueItem, generation int64) error {
	r.stops++
	if r.stopError != nil {
		return r.stopError
	}
	if r.store != nil {
		pause, found, err := r.store.GetWorkQueuePause(ctx, item.ID)
		if err != nil {
			return err
		}
		if !found || pause.Generation != generation {
			if err := r.store.SaveWorkQueuePause(ctx, item.ID, generation, domain.WorkQueuePause{Generation: generation}); err != nil {
				return err
			}
		}
		return r.store.MarkWorkQueuePauseStopped(ctx, item.ID, generation)
	}
	return nil
}
func (r *fakeRuntime) Resume(_ context.Context, _ domain.WorkQueueItem, _ int64) error {
	r.resumes++
	return nil
}
func (r *fakeRuntime) Ready(_ context.Context, i domain.WorkQueueItem) (bool, error) {
	return r.ready[i.ID] && (!i.Settings.AutoMerge || r.merged[i.ID]), nil
}
func (r *fakeRuntime) Cancel(context.Context, string) error { return nil }
func (r *fakeRuntime) MergeReady(_ context.Context, i domain.WorkQueueItem) (bool, error) {
	return r.ready[i.ID], nil
}
func (r *fakeRuntime) Merge(_ context.Context, i domain.WorkQueueItem, _ int64) error {
	if !r.ready[i.ID] {
		return nil
	}
	r.merges++
	return r.mergeError
}
func settingsFixture() domain.WorkQueueSettings {
	return domain.WorkQueueSettings{TaskType: domain.TaskImplementation, Lead: domain.RoleOverride{Harness: domain.HarnessOpenCodeV2, AgentConfig: domain.AgentConfig{Model: "local/deepseek", Effort: "max", Permissions: domain.PermissionModeBypassPermissions}}, Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}}
}
func fixture(t *testing.T) (*Service, *sqlite.Store, *fakeRuntime) {
	t.Helper()
	return fixtureAt(t, t.TempDir())
}

func fixtureAt(t *testing.T, dir string) (*Service, *sqlite.Store, *fakeRuntime) {
	t.Helper()
	st := sqlitetest.MustOpenAt(t, dir)
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	rt := &fakeRuntime{store: st, leads: map[string]domain.SessionRecord{}, work: map[string]domain.CoordinationWork{}, ready: map[string]bool{}}
	svc := New(Deps{Store: st, Runtime: rt, Defaults: func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) {
		return settingsFixture(), nil
	}})
	if _, err := svc.View(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	return svc, st, rt
}
func view(t *testing.T, s *Service) domain.WorkQueueView {
	t.Helper()
	v, err := s.View(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func add(t *testing.T, s *Service, id, lane string) domain.WorkQueueItem {
	t.Helper()
	v, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: id, LaneID: lane, Prompt: "Implement " + id})
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func read(t *testing.T, s *Service, id string) domain.WorkQueueItem {
	t.Helper()
	v, err := s.Item(t.Context(), "p", id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func sweep(t *testing.T, s *Service, n int) {
	t.Helper()
	for range n {
		if _, err := s.Reconcile(t.Context(), "p"); err != nil {
			t.Fatal(err)
		}
	}
}
func start(t *testing.T, s *Service) {
	t.Helper()
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, true); err != nil {
		t.Fatal(err)
	}
}
func TestSchedulingStartsLeadsWithoutOrchestratorAction(t *testing.T) {
	s, _, rt := fixture(t)
	v := view(t, s)
	a := v.Lanes[0].ID
	b, err := s.AddLane(t.Context(), "p", "Parallel")
	if err != nil {
		t.Fatal(err)
	}
	first := add(t, s, "first", a)
	second := add(t, s, "second", a)
	parallel := add(t, s, "parallel", b.ID)
	sweep(t, s, 4)
	if read(t, s, first.ID).State != "pending" {
		t.Fatal("stopped queue admitted work")
	}
	start(t, s)
	sweep(t, s, 6)
	first = read(t, s, first.ID)
	if first.Phase != "running" || read(t, s, parallel.ID).State != "in_progress" {
		t.Fatal("daemon did not start independent lanes")
	}
	if _, err = s.Launch(t.Context(), first.ID, "wrong", "orchestrator"); err == nil {
		t.Fatal("accepted stale token")
	}
	if _, err = s.Launch(t.Context(), first.ID, first.Attempt, "stranger"); err == nil {
		t.Fatal("accepted another caller")
	}
	for range 2 {
		if _, err = s.Launch(t.Context(), first.ID, first.Attempt, "orchestrator"); err != nil {
			t.Fatal(err)
		}
	}
	if rt.launches != 1 {
		t.Fatal("duplicated lead")
	}
	sweep(t, s, 5)
	if read(t, s, parallel.ID).Phase != "running" || read(t, s, second.ID).State != "pending" {
		t.Fatal("lane order or parallelism lost")
	}
	rt.ready[first.ID] = true
	sweep(t, s, 2)
	if read(t, s, first.ID).State != "completed" {
		t.Fatal("ready task did not release lane")
	}
	if read(t, s, second.ID).State != "in_progress" {
		t.Fatal("released lane did not admit next item")
	}
}
func TestStopWinsStaleClientAndDoesNotFreeLaneUntilConfirmed(t *testing.T) {
	s, _, rt := fixture(t)
	i := add(t, s, "stop", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	if _, err := s.SetRunning(t.Context(), "p", 1, false); err != nil {
		t.Fatal("stale stop rejected", err)
	}
	rt.stopError = errors.New("controller busy")
	sweep(t, s, 1)
	i = read(t, s, i.ID)
	if i.Phase != "stopping" || i.State != "in_progress" || i.Error == "" {
		t.Fatalf("false stop confirmation: %+v", i)
	}
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err == nil {
		t.Fatal("late launch bypassed stop")
	}
	if err := s.Retry(t.Context(), "p", i.ID, i.Revision); err != nil {
		t.Fatal("stop failure could not be retried", err)
	}
	if view(t, s).Queue.Running {
		t.Fatal("retrying shutdown restarted the queue")
	}
	rt.stopError = nil
	sweep(t, s, 1)
	i = read(t, s, i.ID)
	if i.Phase != "paused" {
		t.Fatal("not paused")
	}
	stopped := rt.stops
	sweep(t, s, 3)
	if rt.stops != stopped {
		t.Fatal("repeated process shutdown on unchanged snapshot")
	}
	start(t, s)
	sweep(t, s, 2)
	if rt.resumes != 1 || read(t, s, i.ID).LeadSessionID != i.LeadSessionID {
		t.Fatal("resume replaced native task")
	}
}
func TestCancellationRetainsHistoryAndWaitsForProvisioning(t *testing.T) {
	s, _, rt := fixture(t)
	i := add(t, s, "cancel", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	rt.leads[i.ID] = domain.SessionRecord{ID: "late-lead"}
	sweep(t, s, 1)
	i = read(t, s, i.ID)
	if err := s.Cancel(t.Context(), "p", i.ID, i.Revision); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	if read(t, s, i.ID).State == "completed" {
		t.Fatal("released before startup settled")
	}
	lead := rt.leads[i.ID]
	lead.ClientRequestCommitted = true
	rt.leads[i.ID] = lead
	sweep(t, s, 1)
	done := read(t, s, i.ID)
	if done.Outcome != "cancelled" || done.CompletedAt == nil || done.Prompt == "" {
		t.Fatalf("cancelled history lost %+v", done)
	}
	if err := s.Delete(t.Context(), "p", done.ID, done.Revision); err == nil {
		t.Fatal("deleted admitted history")
	}
}
func TestCreateReplayFreezesDefaultsAndListBoundsPrompts(t *testing.T) {
	s, _, _ := fixture(t)
	v := view(t, s)
	in := ItemInput{Title: "Test work", ClientRequestID: "same", LaneID: v.Lanes[0].ID, Prompt: strings.Repeat("x", 10000)}
	first, err := s.Create(t.Context(), "p", in)
	if err != nil {
		t.Fatal(err)
	}
	s.d.Defaults = func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) {
		v := settingsFixture()
		v.Lead.AgentConfig.Model = "changed"
		return v, nil
	}
	again, err := s.Create(t.Context(), "p", in)
	if err != nil || again.Settings.Lead.AgentConfig.Model != first.Settings.Lead.AgentConfig.Model {
		t.Fatal("retry resolved newer defaults", err)
	}
	if len(view(t, s).Items[0].PromptPreview) > 600 {
		t.Fatal("unbounded list prompt")
	}
	in.Prompt = "different"
	if _, err = s.Create(t.Context(), "p", in); err == nil {
		t.Fatal("conflicting create accepted")
	}
}
func TestAutomaticStartupDoesNotWaitForOrchestratorOrSkipLaneHead(t *testing.T) {
	s, _, rt := fixture(t)
	i := add(t, s, "automatic", view(t, s).Lanes[0].ID)
	next := add(t, s, "next", i.LaneID)
	start(t, s)
	sweep(t, s, 2)
	i = read(t, s, i.ID)
	// An old orchestrator turn ending without a launch is irrelevant now.
	rt.work[i.DispatchID] = domain.CoordinationWork{ID: i.DispatchID, Phase: "finished", Outcome: "completed"}
	sweep(t, New(s.d), 8)
	started := read(t, s, i.ID)
	if started.Phase != "running" || started.Error != "" || read(t, s, next.ID).State != "pending" || rt.launches != 1 {
		t.Fatal("automatic startup waited for an agent or skipped the lane head", started)
	}
	if _, found := rt.work["queue-started-"+i.ID]; !found {
		t.Fatal("confirmed startup did not notify the orchestrator")
	}
}
func TestQueuePresetSnapshotAndLaunchSettings(t *testing.T) {
	s, st, rt := fixture(t)
	settings := settingsFixture()
	settings.AutoReview = true
	settings.Reviewer = domain.ReviewerConfig{Harness: domain.ReviewerClaudeCode, AgentConfig: domain.AgentConfig{Model: "sonnet", Permissions: domain.PermissionModeBypassPermissions}}
	settings.TaskAgents = []domain.AgentPreset{{Name: "Cross check", Harness: domain.HarnessOpenCodeV2, AgentConfig: settings.Lead.AgentConfig}}
	i, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "settings", LaneID: view(t, s).Lanes[0].ID, Prompt: "Implement", Settings: &settings})
	if err != nil {
		t.Fatal(err)
	}
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if _, err = s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	if rt.lastSettings.Reviewer.AgentConfig.Permissions != domain.PermissionModeBypassPermissions || rt.lastSettings.Lead.AgentConfig.Effort != "max" {
		t.Fatal("launch dropped saved settings")
	}
	rec, err := st.CreateSession(t.Context(), domain.SessionRecord{ID: "snapshot-lead", ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessOpenCodeV2, ClientRequestID: domain.CoordinationWorkDeliveryID(domain.WorkQueueLeadRequestID(i.ID)), CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	presets, found, err := s.Presets(t.Context(), rec.ID)
	if err != nil || !found || len(presets) != 1 || presets[0].Name != "Cross check" {
		t.Fatal(fmt.Sprint(presets, found, err))
	}
}

func (r *fakeRuntime) Starting(_ context.Context, item domain.WorkQueueItem) (bool, error) {
	rec, found := r.leads[item.ID]
	return r.starting || found && !rec.ClientRequestCommitted, nil
}

func TestCancelWaitsForSpawnBeforeItsSeedRowExists(t *testing.T) {
	s, _, rt := fixture(t)
	i := add(t, s, "pre-seed", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	rt.starting = true
	if err := s.Cancel(t.Context(), "p", i.ID, i.Revision); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	if read(t, s, i.ID).State == "completed" {
		t.Fatal("cancellation released an in-flight seedless spawn")
	}
	rt.starting = false
	sweep(t, s, 1)
	if read(t, s, i.ID).Outcome != "cancelled" {
		t.Fatal("settled cancellation did not finish")
	}
}

func (r *fakeRuntime) Capture(context.Context, domain.WorkQueueItem, int64) error { return nil }

func TestRecoveryPreservesIntentAndNativeLeadAcrossDaemonRestart(t *testing.T) {
	s, _, rt := fixture(t)
	i := add(t, s, "restart", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	before := read(t, s, i.ID)
	if err := s.PrepareShutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !view(t, s).Queue.Running || read(t, s, i.ID).Phase != "paused" {
		t.Fatal("shutdown changed desired scheduling intent")
	}
	if err := s.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	after := read(t, s, i.ID)
	if after.Phase != "running" || after.LeadSessionID != before.LeadSessionID || rt.launches != 1 || rt.resumes != 1 {
		t.Fatal("restart replaced or duplicated work", after, rt.launches, rt.resumes)
	}
	if _, err := s.SetRunning(t.Context(), "p", 1, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 1)
	if err := s.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	if view(t, s).Queue.Running || read(t, s, i.ID).Phase != "paused" {
		t.Fatal("recovery overrode explicit Stop")
	}
}

func TestAutoMergeKeepsLaneReservedUntilMergedAndPreservesChoice(t *testing.T) {
	s, _, rt := fixture(t)
	lane := view(t, s).Lanes[0].ID
	settings := settingsFixture()
	settings.AutoMerge = true
	first, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "merge-first", LaneID: lane, Prompt: "Implement", Settings: &settings})
	if err != nil {
		t.Fatal(err)
	}
	next := add(t, s, "merge-next", lane)
	if !read(t, s, first.ID).Settings.AutoMerge || !view(t, s).Items[0].AutoMerge {
		t.Fatal("lost saved automatic merge choice")
	}
	start(t, s)
	sweep(t, s, 3)
	first = read(t, s, first.ID)
	if _, err := s.Launch(t.Context(), first.ID, first.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	rt.ready[first.ID] = true
	sweep(t, s, 4)
	if read(t, s, first.ID).State != "in_progress" || read(t, s, next.ID).State != "pending" || rt.merges == 0 {
		t.Fatal("ready work released merge lane")
	}
	now := s.d.Now().Add(time.Minute)
	s.d.Now = func() time.Time { return now }
	rt.mergeError = errors.New("auto merge forbidden")
	for range runtimeRetryLimit {
		sweep(t, s, 1)
		now = now.Add(time.Minute)
	}
	blocked := read(t, s, first.ID)
	if blocked.Phase != "blocked" || !strings.Contains(blocked.Error, "forbidden") {
		t.Fatal("merge failure hidden", blocked)
	}
	rt.mergeError = nil
	if err := s.Retry(t.Context(), "p", first.ID, blocked.Revision); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	rt.merged = map[string]bool{first.ID: true}
	sweep(t, s, 3)
	if read(t, s, first.ID).State != "completed" || read(t, s, next.ID).State == "pending" {
		t.Fatal("confirmed merge did not release lane")
	}
}

func TestAutoMergeDoesNotRefetchForEveryUnrelatedChatEvent(t *testing.T) {
	s, _, rt := fixture(t)
	settings := settingsFixture()
	settings.AutoMerge = true
	i, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "throttled", LaneID: view(t, s).Lanes[0].ID, Prompt: "Implement", Settings: &settings})
	if err != nil {
		t.Fatal(err)
	}
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 10)
	if rt.merges != 0 {
		t.Fatal("merged before agents settled")
	}
	rt.ready[i.ID] = true
	sweep(t, s, 20)
	if rt.merges != 1 {
		t.Fatal("repeated merge checks for unrelated events", rt.merges)
	}
	now := s.d.Now().Add(time.Minute)
	s.d.Now = func() time.Time { return now }
	sweep(t, s, 1)
	if rt.merges != 2 {
		t.Fatal("never retried fresh provider readiness")
	}
	rt.merged = map[string]bool{i.ID: true}
	sweep(t, s, 1)
	if read(t, s, i.ID).State != "completed" {
		t.Fatal("backoff delayed confirmed completion")
	}
}

func TestTitlePersistsAcrossCreateEditAndAdmission(t *testing.T) {
	s, st, _ := fixture(t)
	in := ItemInput{ClientRequestID: "titled", LaneID: view(t, s).Lanes[0].ID, Title: "  Cancel safely  ", Prompt: "Keep the full brief independent of its title."}
	item, err := s.Create(t.Context(), "p", in)
	if err != nil || item.Title != "Cancel safely" || view(t, s).Items[0].Title != item.Title {
		t.Fatal("title lost on create/list", item, err)
	}
	if again, err := s.Create(t.Context(), "p", in); err != nil || again.ID != item.ID || again.Title != item.Title {
		t.Fatal("exact create retry changed title", again, err)
	}
	changed := in
	changed.Title = "Another title"
	if _, err := s.Create(t.Context(), "p", changed); err == nil {
		t.Fatal("changed title reused create identity")
	}
	in.Title, in.Revision = "Edited title", item.Revision
	item, err = s.Edit(t.Context(), "p", item.ID, in)
	if err != nil || item.Title != in.Title || read(t, s, item.ID).Title != in.Title {
		t.Fatal("edit did not persist title", item, err)
	}
	if _, err := s.Edit(t.Context(), "p", item.ID, in); err == nil {
		t.Fatal("stale edit accepted")
	}
	in.Title, in.Revision = "", item.Revision
	item, err = s.Edit(t.Context(), "p", item.ID, in)
	if err != nil || item.Title != "" || item.Prompt != in.Prompt {
		t.Fatal("title could not be cleared independently", item, err)
	}
	in.Title, in.Revision = "Launch title", item.Revision
	item, err = s.Edit(t.Context(), "p", item.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	start(t, s)
	claimed, ok, err := st.ClaimWorkQueueItem(t.Context(), "p", "attempt", "dispatch", time.Now())
	if err != nil || !ok || claimed.Title != "Launch title" {
		t.Fatal("admission lost title", claimed, ok, err)
	}
	in.Title, in.Revision = "Too late", claimed.Revision
	if _, err := s.Edit(t.Context(), "p", item.ID, in); err == nil || read(t, s, item.ID).Title != "Launch title" {
		t.Fatal("admitted title was mutable")
	}
}

func TestTitleValidationOnCreateAndEdit(t *testing.T) {
	s, _, _ := fixture(t)
	item := add(t, s, "valid", view(t, s).Lanes[0].ID)
	for n, title := range []string{"invalid\ntitle", strings.Repeat("x", 121)} {
		in := ItemInput{ClientRequestID: fmt.Sprintf("invalid-%d", n), LaneID: item.LaneID, Prompt: item.Prompt, Title: title, Revision: item.Revision}
		if _, err := s.Create(t.Context(), "p", in); err == nil {
			t.Fatal("invalid create title accepted")
		}
		if _, err := s.Edit(t.Context(), "p", item.ID, in); err == nil {
			t.Fatal("invalid edit title accepted")
		}
	}
}

type failedStartedNoticeRuntime struct{ *fakeRuntime }

func (r failedStartedNoticeRuntime) NotifyStarted(context.Context, domain.WorkQueueItem) error {
	return errors.New("FYI unavailable")
}

func TestStartedNoticeFailureDoesNotGateWorkOrSpendRetries(t *testing.T) {
	s, _, rt := fixture(t)
	s.d.Runtime = failedStartedNoticeRuntime{rt}
	i := add(t, s, "fyi", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 10)
	item := read(t, s, i.ID)
	if item.Phase != "running" || item.LeadSessionID == "" || item.RuntimeFailures != 0 || item.Error != "" || rt.launches != 1 {
		t.Fatal("FYI blocked automatic startup", item, rt.launches)
	}
	rt.ready[i.ID] = true
	sweep(t, New(s.d), 2)
	if item := read(t, s, i.ID); item.State != "completed" || item.Error != "" || rt.launches != 1 {
		t.Fatal("FYI gated completion", item, rt.launches)
	}
}

func TestStopBeforeAutomaticLaunchPreservesUnstartedItem(t *testing.T) {
	s, _, rt := fixture(t)
	i := add(t, s, "stop-before-launch", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 2) // Claimed with an orchestrator, before launching the lead.
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, New(s.d), 5)
	if got := read(t, s, i.ID); got.Phase != "paused" || got.LeadSessionID != "" || rt.launches != 0 {
		t.Fatal("Stop lost to automatic launch", got, rt.launches)
	}
	if _, found := rt.work["queue-started-"+i.ID]; found {
		t.Fatal("unstarted work produced a started FYI")
	}
	start(t, s)
	sweep(t, s, 8)
	if got := read(t, s, i.ID); got.Phase != "running" || rt.launches != 1 {
		t.Fatal("Start did not resume automatic admission", got, rt.launches)
	}
}

func TestNewWorkItemRequiresTitle(t *testing.T) {
	for _, draft := range []bool{false, true} {
		for _, title := range []string{"", "   ", "\t\n", "\u2003"} {
			t.Run(fmt.Sprintf("draft=%t/title=%q", draft, title), func(t *testing.T) {
				s, st, _ := fixture(t)
				in := ItemInput{ClientRequestID: "required-title", LaneID: view(t, s).Lanes[0].ID, Title: title, Prompt: "Implement this brief", Draft: &draft}
				if _, err := s.Create(t.Context(), "p", in); err == nil || !strings.Contains(err.Error(), "enter a work item title") {
					t.Fatalf("expected required title error, got %v", err)
				}
				if _, found, err := st.GetWorkQueueItem(t.Context(), "wq-required-title"); err != nil || found {
					t.Fatalf("invalid item persisted: found=%t err=%v", found, err)
				}
				in.Title = "  Named work  "
				item, err := s.Create(t.Context(), "p", in)
				if err != nil || item.Title != "Named work" || item.Draft != draft {
					t.Fatalf("corrected create failed: %+v %v", item, err)
				}
			})
		}
	}
}

func TestTaskGroupQueueDraftMoveApprovalAndAdmission(t *testing.T) {
	s, st, rt := fixture(t)
	ctx := t.Context()
	group, err := st.CreateTaskGroup(ctx, "p", "Shipment", "feature")
	if err != nil {
		t.Fatal(err)
	}
	draft := true
	in := ItemInput{Title: "API", LaneID: view(t, s).Lanes[0].ID, ClientRequestID: "api", Prompt: "Ship the API", Draft: &draft, TaskGroup: &domain.TaskGroupRef{ID: group.ID, Revision: group.Revision}}
	i, err := s.Create(ctx, "p", in)
	if err != nil || i.TaskGroupID != group.ID || view(t, s).Items[0].TaskGroupID != group.ID {
		t.Fatal(i.TaskGroupID, err)
	}
	in.TaskGroup = nil
	if _, err = s.Create(ctx, "p", in); err == nil {
		t.Fatal("changed group replay accepted")
	}
	lane, err := s.AddLane(ctx, "p", "Desktop")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Move(ctx, "p", i.ID, lane.ID, "", "", i.Revision); err != nil {
		t.Fatal(err)
	}
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if !i.Draft || i.TaskGroupID != group.ID || i.LaneID != lane.ID || rt.launches != 0 {
		t.Fatal("move approved or ungrouped draft", i)
	}
	in.Revision, in.LaneID = i.Revision, lane.ID
	draft = false
	i, err = s.Edit(ctx, "p", i.ID, in)
	if err != nil || i.TaskGroupID != group.ID {
		t.Fatal(i.TaskGroupID, err)
	}
	sweep(t, s, 6)
	i = read(t, s, i.ID)
	if i.TaskGroupID != group.ID || rt.launches != 1 {
		t.Fatal(i.TaskGroupID, rt.launches)
	}
	in.TaskGroup = &domain.TaskGroupRef{}
	in.Revision = i.Revision
	if _, err = s.Edit(ctx, "p", i.ID, in); err == nil {
		t.Fatal("changed admitted assignment")
	}
}

type delayedTeamStop struct {
	*fakeRuntime
	entered chan struct{}
	release chan struct{}
}

func (r *delayedTeamStop) Stop(ctx context.Context, item domain.WorkQueueItem, generation int64) error {
	close(r.entered)
	select {
	case <-r.release:
		return r.fakeRuntime.Stop(ctx, item, generation)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestAndroidQueueApprovalAndShutdown(t *testing.T) {
	s, _, rt := fixture(t)
	lane := view(t, s).Lanes[0].ID
	ctx := t.Context()
	draft := true
	in := ItemInput{Title: "Review", ClientRequestID: "review", LaneID: lane, Prompt: "Check records", Draft: &draft}
	first, err := s.Create(ctx, "p", in)
	if err != nil {
		t.Fatal(err)
	}
	dependent, err := s.Create(ctx, "p", ItemInput{Title: "Next", ClientRequestID: "next", LaneID: lane, Prompt: "Wait for records", DependencyIDs: []string{first.ID}})
	if err != nil {
		t.Fatal(err)
	}
	start(t, s)
	sweep(t, s, 3)
	if rt.launches != 0 {
		t.Fatal("draft started")
	}
	draft = false
	in.Revision = first.Revision
	if _, err = s.Edit(ctx, "p", first.ID, in); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Edit(ctx, "p", first.ID, in); err == nil {
		t.Fatal("duplicate approval")
	}
	sweepUntil(t, s, "approved work never ran", func() bool { return read(t, s, first.ID).Phase == "running" })
	active := read(t, s, first.ID)
	if err = s.Cancel(ctx, "p", first.ID, active.Revision); err != nil {
		t.Fatal(err)
	}
	wait := &delayedTeamStop{rt, make(chan struct{}), make(chan struct{})}
	s.d.Runtime = wait
	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := s.Reconcile(stopCtx, "p"); done <- err }()
	select {
	case <-wait.entered:
	case <-stopCtx.Done():
		t.Fatal("team stop not requested")
	}
	if got := read(t, s, first.ID); got.State != "in_progress" || !got.CancelRequested || got.Phase != "stopping" {
		t.Fatal("slot released before shutdown")
	}
	close(wait.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 5)
	if got := read(t, s, first.ID); got.Outcome != "cancelled" || got.Prompt != in.Prompt || got.LeadSessionID != active.LeadSessionID {
		t.Fatal("lost history")
	}
	if got := read(t, s, dependent.ID); got.State != "pending" || len(got.Dependencies) != 1 || got.Dependencies[0].Outcome != "cancelled" || rt.launches != 1 {
		t.Fatal("unexpected execution or lost blocker")
	}
}
