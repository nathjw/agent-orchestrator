// Package daemonupdate owns release selection, requests and idle coordination.
// Only the installed helper can activate a release.
package daemonupdate

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/mod/semver"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

const (
	Bare          = "systemd"
	Pinned        = "pinned"
	checkInterval = 30 * time.Minute
	retryInterval = 15 * time.Minute
)

var (
	ErrConflict    = errors.New("daemon update request conflicts with current host state")
	ErrInvalid     = errors.New("invalid daemon update request")
	requestPattern = regexp.MustCompile("^[a-zA-Z0-9_.:-]{1,128}$")
)

type Store interface {
	LoadDaemonUpdate(context.Context, string) (string, error)
	SaveDaemonUpdate(context.Context, string, string, string, string) error
	DaemonUpdateRequest(context.Context, string, string) (string, error)
}

type Installer interface {
	Check(context.Context) (Offer, error)
	Stage(context.Context, Offer, string) error
	Submit(context.Context, Offer, string) error
	Result(context.Context, Offer, string) string
	Clean(string)
}

type Config struct {
	HostID, Mode string
	Installed    Offer
	Store        Store
	Gate         *dispatch.Gate
	// Report each finding synchronously as soon as it is known.
	Blockers  func(ctx context.Context, report func(domain.UpdateBlocker))
	Installer Installer
	Now       func() time.Time
}

type State struct {
	HostTime                 int64 `json:"-"`
	Mode, Current            string
	Offered, Previous        Offer
	Staged, SubmitFailed     bool
	CheckedAt, CheckFailedAt int64
	CheckQueued              bool
	Checking                 bool `json:"-"`
	CheckError               string
	Auto                     bool
	Phase, Reason            string
	RequestID, Transaction   string
	Automatic, Forced        bool
	ForceToken               string
	LastFailure              string
	LastResult, LastTag      string
	FinishedAt               int64
	WaitingSince, DecisionAt int64
	// Live diagnostics are deliberately absent from the durable policy blob.
	// A restart retains the last installer decision, never a stale live inventory.
	Observation *Observation `json:"-"`

	// A failed preparation can outlive a failed status write. Retain only
	// the outcome so a retry uses the latest policy for this transaction.
	preparationResult, preparationFailure string
}

const idleRetry = time.Minute

func (st State) NextIdleRetryAt() int64 {
	if st.Mode == Bare && st.Phase == "deferred" && st.DecisionAt != 0 {
		return st.DecisionAt + idleRetry.Milliseconds()
	}
	return 0
}

func (st State) NextCheckAt() int64 {
	if st.Mode == Pinned || st.pending() || st.CheckQueued || st.Checking {
		return 0
	}
	if st.CheckFailedAt != 0 {
		return st.CheckFailedAt + retryInterval.Milliseconds()
	}
	if st.CheckedAt != 0 && st.CheckError == "" {
		return st.CheckedAt + checkInterval.Milliseconds()
	}
	return 0
}

func (st State) pending() bool {
	return st.Phase == "pending" || st.Phase == "deferred" || st.Phase == "preparing" || st.Phase == "switching"
}
func (st *State) finish(result string, now time.Time) {
	st.Staged = false
	st.preparationResult, st.preparationFailure = "", ""
	st.LastResult, st.LastTag, st.FinishedAt = result, st.Offered.Tag, now.UnixMilli()
	st.Phase, st.Reason, st.Forced, st.LastFailure = "idle", "", false, ""
	st.WaitingSince, st.DecisionAt, st.Observation = 0, 0, nil
	if result == "ready" || semver.Compare(st.Offered.Tag, st.Current) <= 0 {
		st.Offered = Offer{}
	}
}

type Observation struct {
	sequence      uint64
	IdleCheckedAt int64
	Blockers      []domain.UpdateBlocker
}

type Service struct {
	probing                         chan struct{}
	stopProbe, stopStage, stopCheck context.CancelFunc
	probeSequence                   uint64 // protected by the probing slot, independent of the wall clock
	cfg                             Config
	mu                              sync.Mutex
	state                           State
	wake                            chan struct{}
}

func New(ctx context.Context, c Config) (*Service, error) {
	if c.HostID == "" || c.Gate == nil || c.Store == nil {
		return nil, ErrInvalid
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if !validTag(c.Installed.Tag) || c.Mode != Bare || c.Installer == nil {
		c.Mode = Pinned
	}
	s := &Service{cfg: c, wake: make(chan struct{}, 1), probing: make(chan struct{}, 1)}
	raw, err := c.Store.LoadDaemonUpdate(ctx, c.HostID)
	if err != nil {
		return nil, err
	}
	var st State
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return nil, err
		}
	}
	// Older systemd daemons recorded the failed attempt in CheckedAt.
	if st.Mode == Bare && st.CheckError != "" && st.CheckFailedAt == 0 {
		st.CheckFailedAt, st.CheckedAt = st.CheckedAt, 0
	}
	// Restore the fence before starting any schedulers. A restarted daemon is
	// not evidence that the external worker verified the new installation.
	if st.Phase == "switching" {
		if c.Mode != st.Mode || c.Mode == Pinned {
			return nil, errors.New("cannot verify update ownership during a daemon switch")
		}
		if _, err := uuid.Parse(st.Transaction); err != nil || !c.Gate.Pause() {
			return nil, ErrConflict
		}
	} else {
		if st.pending() && (st.Mode != c.Mode || st.Current != c.Installed.Tag || st.Phase == "preparing") {
			st.finish("interrupted", c.Now())
			if c.Installer != nil && uuid.Validate(st.Transaction) == nil {
				c.Installer.Clean(st.Transaction)
			}
		}
		if st.Mode != c.Mode || st.Current != c.Installed.Tag || c.Mode == Pinned {
			st.Offered, st.CheckedAt, st.CheckError = Offer{}, 0, ""
			st.CheckFailedAt, st.CheckQueued = 0, false
			if st.Mode != c.Mode && !(st.Mode == "asb" && c.Mode == Bare) {
				st.Auto = false
			}
		}
		if !st.pending() {
			st.Phase = "idle"
		}
	}
	// A legacy pending transaction has no trustworthy start time. Record
	// when we first observed it as a lower bound, never use discovery time.
	if st.pending() && st.WaitingSince == 0 {
		st.WaitingSince = c.Now().UnixMilli()
	}
	st.Mode, st.Current = c.Mode, c.Installed.Tag
	if err := s.save(ctx, st, "", ""); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Service) save(ctx context.Context, st State, id, fp string) error {
	// Consent belongs to one exact selection and waiting transaction. Rotate
	// even when a failed or cancelled attempt leaves the same tag available.
	switch {
	case st.Forced || st.Mode == Pinned || st.Offered.Tag == "" ||
		st.Phase == "switching":
		st.ForceToken = ""
	case st.ForceToken == "" || st.Offered != s.state.Offered ||
		st.Transaction != s.state.Transaction || st.pending() != s.state.pending():
		st.ForceToken = uuid.NewString()
	}
	buf, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err = s.cfg.Store.SaveDaemonUpdate(ctx, s.cfg.HostID, string(buf), id, fp); err == nil {
		s.state = st
	}
	return err
}

func (s *Service) Status() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state
	st.HostTime = s.cfg.Now().UnixMilli()
	return st
}
func (s *Service) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Request accepts either a manual update (nil policy) or a policy change.
// Retries return current state, even if the original offer has since gone.
func (s *Service) Request(ctx context.Context, host, id, tag string, policy *bool) error {
	action := "apply"
	if policy != nil {
		action = "disable"
		if *policy {
			action = "enable"
		}
	}
	return s.request(ctx, host, id, tag, action, "")
}

// Force consumes the paired user's confirmation for this selection once.
func (s *Service) Force(ctx context.Context, host, id, tag, token string) error {
	if token == "" {
		return ErrInvalid
	}
	return s.request(ctx, host, id, tag, "force", token)
}

// Cancel withdraws the displayed waiting request, even during its download.
func (s *Service) Cancel(ctx context.Context, host, id, tag, token string) error {
	if token == "" {
		return ErrInvalid
	}
	return s.request(ctx, host, id, tag, "cancel", token)
}

// CheckNow queues discovery on the responsible machine. It never creates
// an installation transaction or changes the idle policy.
func (s *Service) CheckNow(ctx context.Context, host, id string) error {
	return s.request(ctx, host, id, "", "check", "")
}

func (s *Service) request(ctx context.Context, host, id, tag, action, token string) error {
	if !requestPattern.MatchString(id) {
		return ErrInvalid
	}
	if host != s.cfg.HostID {
		return ErrConflict
	}
	fp := action + "/" + tag
	if action == "force" || action == "cancel" {
		fp += "/" + token
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	seen, err := s.cfg.Store.DaemonUpdateRequest(ctx, host, id)
	if err != nil {
		return err
	}
	if seen != "" {
		if seen == fp {
			return nil
		}
		return ErrConflict
	}
	st := s.state
	if st.Mode == Pinned || st.Phase == "switching" || (action != "check" && st.Offered.Tag != tag) {
		return ErrConflict
	}
	switch action {
	case "check":
		if st.pending() {
			return ErrConflict
		}
		st.CheckQueued = true
	case "apply", "force":
		if !stable(tag) || semver.Compare(tag, st.Current) <= 0 {
			return ErrConflict
		}
		if action == "force" && (token != st.ForceToken || id == st.RequestID || id == st.Transaction) {
			return ErrConflict
		}
		if !st.pending() {
			st.begin(id, false, s.cfg.Now())
		} else if action == "force" {
			// Escalation owns the same download, independent of future policy changes.
			st.RequestID, st.Automatic = id, false
			if st.Phase != "preparing" {
				st.Phase = "pending"
			}
			st.Reason, st.DecisionAt, st.Observation = "", 0, nil
		} else {
			return ErrConflict
		}
		st.Forced = action == "force"
	case "cancel":
		if !st.pending() || st.Forced || token != st.ForceToken {
			return ErrConflict
		}
		st.finish("cancelled", s.cfg.Now())
	case "enable", "disable":
		st.Auto = action == "enable"
		if !st.Auto && st.pending() && st.Automatic {
			st.finish("cancelled", s.cfg.Now())
		}
	}
	cancelled := s.state.pending() && !st.pending()
	if err := s.save(ctx, st, id, fp); err != nil {
		return err
	}
	if st.pending() && s.stopCheck != nil {
		s.stopCheck()
	}
	if (cancelled || st.Forced) && s.stopProbe != nil {
		s.stopProbe()
	}
	if cancelled {
		if s.stopStage != nil {
			s.stopStage()
		} else {
			s.cfg.Installer.Clean(st.Transaction)
		}
	}
	s.notify()
	return nil
}

func (st *State) begin(id string, auto bool, now time.Time) {
	st.WaitingSince, st.DecisionAt, st.Observation = now.UnixMilli(), 0, nil
	st.CheckQueued = false
	st.Phase, st.Reason, st.Automatic = "pending", "", auto
	st.Transaction = uuid.NewString()
	st.RequestID = id
	if auto {
		st.RequestID = st.Transaction
	}
}

func (s *Service) Run(ctx context.Context) {
	if s.cfg.Mode == Pinned {
		return
	}
	for ctx.Err() == nil {
		s.Step(ctx)
		delay := idleRetry
		if s.Status().Phase == "switching" {
			delay = 3 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(delay):
		}
	}
}

// Step runs one scheduler pass. Only the scheduler may call it, serially.
func (s *Service) Step(ctx context.Context) {
	st := s.Status()
	if st.Mode == Pinned {
		return
	}
	if st.Phase == "preparing" {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.state.Transaction == st.Transaction && s.state.preparationResult != "" {
			_ = s.finishWithFailureLocked(ctx, s.state.preparationResult, s.state.preparationFailure)
		}
		return
	}
	if st.Phase == "switching" {
		s.reconcile(ctx, st)
		return
	}
	if !st.pending() {
		if err := s.check(ctx); err != nil {
			return
		}
	}
	st, err := s.schedule(ctx)
	if err == nil && st.pending() {
		s.apply(ctx, st)
	}
}

func (s *Service) reconcile(ctx context.Context, st State) {
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	result := s.cfg.Installer.Result(probe, st.Offered, st.Transaction)
	if result == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Only the verified candidate or the original installation may
	// accept work. Keep probing after an interrupted switch.
	if result == "recovery-required" || (result != "ready" && st.Previous != s.cfg.Installed) {
		_ = s.requireRecoveryLocked(ctx)
		return
	}
	if result == "interrupted" && st.SubmitFailed {
		result = "submission-failed"
	}
	_ = s.finishLocked(ctx, result)
}

// Resolve without holding the policy lock. A manual request accepted while
// GitHub is answering freezes the previous selection until the attempt ends.
func (s *Service) check(ctx context.Context) error {
	s.mu.Lock()
	st := s.state
	now := s.cfg.Now().UnixMilli()
	last := st.CheckFailedAt
	if last == 0 {
		last = st.CheckedAt
	}
	if st.Checking || st.pending() || (!st.CheckQueued && now >= last && now < st.NextCheckAt()) {
		s.mu.Unlock()
		return nil
	}
	check, cancel := context.WithTimeout(ctx, 2*time.Minute)
	s.state.Checking, s.stopCheck = true, cancel
	s.mu.Unlock()

	defer cancel()
	offer, err := s.cfg.Installer.Check(check)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Checking, s.stopCheck = false, nil
	st = s.state
	if st.pending() || check.Err() == context.Canceled {
		return nil
	}
	st.CheckQueued = false
	if err != nil {
		st.CheckFailedAt = s.cfg.Now().UnixMilli()
		st.CheckError = "Release check failed. Check GitHub access and release metadata on the daemon host."
	} else {
		st.CheckedAt, st.CheckFailedAt, st.CheckError = s.cfg.Now().UnixMilli(), 0, ""
		if semver.Compare(offer.Tag, st.Current) <= 0 {
			offer = Offer{}
		}
		st.Offered = offer
	}
	return s.save(ctx, st, "", "")
}

func (s *Service) schedule(ctx context.Context) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state
	// A failed, cancelled or rolled-back version needs a new manual decision.
	tried := st.LastTag == st.Offered.Tag && st.LastTag != ""
	if st.pending() || st.CheckQueued || st.Checking || !st.Auto || st.CheckError != "" || st.Offered.Tag == "" || tried {
		return st, nil
	}
	st.begin("", true, s.cfg.Now())
	return st, s.save(ctx, st, "", "")
}

func (s *Service) apply(ctx context.Context, st State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.state.pending() || s.state.Transaction != st.Transaction {
		return
	}
	st = s.state
	if !stable(st.Offered.Tag) || semver.Compare(st.Offered.Tag, st.Current) <= 0 || uuid.Validate(st.Transaction) != nil {
		_ = s.finishLocked(ctx, "rejected")
		return
	}
	if !st.Staged {
		st.Phase = "preparing"
		if err := s.save(ctx, st, "", ""); err != nil {
			return
		}
		stage, cancel := context.WithTimeout(ctx, 15*time.Minute)
		s.stopStage = cancel
		s.mu.Unlock()
		err := s.cfg.Installer.Stage(stage, st.Offered, st.Transaction)
		cancel()
		s.mu.Lock()
		s.stopStage = nil
		if !s.state.pending() || s.state.Transaction != st.Transaction {
			s.cfg.Installer.Clean(st.Transaction)
			return
		}
		if err != nil {
			_ = s.finishWithFailureLocked(ctx, "verification-failed", stageFailure(err))
			return
		}
		s.state.Staged = true
	}

	// A force or cancel can interrupt even the final idle probe. A clear
	// observation owns the paused dispatch gate until we switch or release it.
	if !s.state.Forced {
		probe, cancel := context.WithCancel(ctx)
		s.stopProbe = cancel
		s.mu.Unlock()
		obs := s.evaluate(probe, true)
		cancel()
		s.mu.Lock()
		s.stopProbe = nil
		replaced := !s.state.pending() || s.state.Transaction != st.Transaction
		if replaced || s.state.Forced {
			if len(obs.Blockers) == 0 {
				s.cfg.Gate.Resume()
			}
			if replaced {
				return
			}
		} else {
			next := s.state
			next.record(obs)
			if next.Reason != "" {
				if err := s.save(ctx, next, "", ""); err != nil {
					_ = s.finishWithFailureLocked(ctx, "failed", "Cannot save the idle decision.")
				}
				return
			}
		}
	}
	if err := s.claimLocked(ctx); err != nil {
		_ = s.finishWithFailureLocked(ctx, "failed", "Cannot claim maintenance. Check dispatch and daemon storage before retrying.")
		return
	}
	// Submission and completion are separate. Even a lost reply may mean
	// systemd accepted the job. Reconcile the named unit before reopening.
	submit, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	if err := s.cfg.Installer.Submit(submit, st.Offered, st.Transaction); err != nil {
		st = s.state
		st.SubmitFailed = true
		st.Reason = "Submission unconfirmed. Waiting for the systemd worker result."
		_ = s.save(ctx, st, "", "")
	}
}

// Inspect refreshes only the observation. It cannot admit a switch, modify
// the installer's last decision or wake the scheduler.
func (s *Service) Inspect(ctx context.Context) {
	st := s.Status()
	if st.Forced || (st.Phase != "pending" && st.Phase != "deferred") {
		return
	}
	probe, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	obs := s.evaluate(probe, false)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.state.Forced || s.state.Transaction != st.Transaction || s.state.Phase != st.Phase || s.state.DecisionAt != st.DecisionAt {
		return
	}
	// Probes run serially but can publish in either order after releasing
	// the slot. A request that timed out in the queue has no observation.
	if obs.sequence != 0 && (s.state.Observation == nil || obs.sequence > s.state.Observation.sequence) {
		s.state.Observation = obs
	}
}

// A clear claim transfers the paused gate to the installer. Once any source
// blocks the switch, remaining diagnostics can safely run with dispatch open.
func (s *Service) evaluate(ctx context.Context, claim bool) *Observation {
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var obs Observation
	var found domain.UpdateFindings
	paused := false
	report := func(b domain.UpdateBlocker) {
		if paused {
			s.cfg.Gate.Resume()
			paused = false
		}
		if b.EvaluatedAt == 0 {
			b.EvaluatedAt = s.cfg.Now().UnixMilli()
		}
		found.Add(b)
	}
	select {
	case s.probing <- struct{}{}:
		defer func() { <-s.probing }()
		if probe.Err() != nil {
			break
		}
		s.probeSequence++
		obs.sequence = s.probeSequence
		if claim {
			paused = s.cfg.Gate.Pause()
		}
		if (claim && !paused) || (!claim && s.cfg.Gate.Active()) {
			report(domain.UpdateBlocker{Kind: "dispatch"})
		}
		if s.cfg.Blockers != nil && probe.Err() == nil {
			s.cfg.Blockers(probe, report)
		}
	case <-probe.Done():
	}
	if s.cfg.Blockers == nil || probe.Err() != nil {
		report(domain.UpdateBlocker{Kind: "unknown", State: "incomplete"})
	}
	obs.IdleCheckedAt, obs.Blockers = s.cfg.Now().UnixMilli(), found.Rows
	return &obs
}

func (st *State) record(obs *Observation) {
	st.Observation, st.DecisionAt = obs, obs.IdleCheckedAt
	st.Reason = domain.UpdateReason(obs.Blockers)
	if st.Reason != "" {
		st.Phase = "deferred"
	}
}

func (s *Service) claimLocked(ctx context.Context) error {
	st := s.state
	if st.Forced {
		drain, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if !s.cfg.Gate.Takeover(drain) {
			return ErrConflict
		}
	}
	st.Previous, st.SubmitFailed = s.cfg.Installed, false
	st.Phase, st.Reason = "switching", "Waiting for the update helper to confirm the result"
	if err := s.save(ctx, st, "", ""); err != nil {
		s.cfg.Gate.Resume()
		return err
	}
	return nil
}

// Recovery is an intermediate state. Keep the claim and gate until the
// installer confirms the candidate or the original installation.
func (s *Service) requireRecoveryLocked(ctx context.Context) error {
	const reason = "Recovery required. Dispatch paused until the host verifies or restores the installation."
	st := s.state
	if st.Reason == reason {
		return nil
	}
	st.Reason = reason
	return s.save(ctx, st, "", "")
}

func (s *Service) finishLocked(ctx context.Context, result string) error {
	return s.finishWithFailureLocked(ctx, result, "")
}

func (s *Service) finishWithFailureLocked(ctx context.Context, result, failure string) error {
	st := s.state
	switching := st.Phase == "switching"
	preparing := st.Phase == "preparing"
	if preparing && st.preparationResult == "" {
		// No worker owns these files. Free space before attempting the
		// status write, including when staging filled the disk.
		s.cfg.Installer.Clean(st.Transaction)
	}
	st.finish(result, s.cfg.Now())
	st.LastFailure = failure
	if err := s.save(ctx, st, "", ""); err != nil {
		if preparing {
			s.state.preparationResult, s.state.preparationFailure = result, failure
		}
		return err
	}
	if switching {
		s.cfg.Gate.Resume()
	}
	if !preparing && s.cfg.Installer != nil {
		s.cfg.Installer.Clean(st.Transaction)
	}
	return nil
}
