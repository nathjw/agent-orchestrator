package workflow

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Subject.Version is a monotonic revision in one adapter-owned scope. One
// occurrence can depend on multiple subjects (for example a batch of heads).
type Subject struct {
	Scope    string
	Version  int64
	Identity string
}
type Fact struct {
	// Set only by the event owner. Absence isolates each occurrence.
	ConversationSubject string `json:",omitempty"`
	Name, Occurrence    string
	Subjects            []Subject
	Value               any
	Check               Check
	Order               int // dependency rank before canonical subject order
}

func (f Fact) Key() string {
	subjects := slices.Clone(f.Subjects)
	slices.SortFunc(subjects, func(a, b Subject) int { return cmp.Compare(a.Scope, b.Scope) })
	return digest([]any{f.Name, subjects, f.Occurrence})
}

// Conversation describes a single assignment. Previous is a request link,
// never an instruction to load another result or grant access to its inputs.
type Conversation struct {
	Policy   string `json:"policy"`
	Basis    string `json:"basis"`
	Scope    string `json:"scope"`
	State    string `json:"state"`
	Previous string `json:"previous,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

type Effect struct {
	ConversationBasis string `json:",omitempty"`
	Workflow          string `json:",omitempty"`
	// SourceEvidence pins the originating record for receipt inspection.
	// Generated storage IDs are not part of the semantic effect key.
	SourceEvidence                                   string `json:",omitempty"`
	Key, Path, Kind, Name, Session, Prompt, Resource string
	Final, Guarded                                   bool
	Occurrence                                       string
	Attempt                                          int
	Evidence                                         string
	Gates                                            []string
	Inputs                                           Record
	Choices, RequireNotes                            []string
	Subjects                                         []Subject
	Deadline                                         int64
}

// MergeAttempt records the original outcome independently of a later lookup.
// The immutable command retains the pinned PR and head, including after retirement.
type MergeAttempt struct {
	Occurrence string
	At         int64
	Reason     string
	Outcome    MergeOutcome
}

type MergeOutcome string

const (
	MergeUnsent   MergeOutcome = "unsent"
	MergeRefused  MergeOutcome = "refused"
	MergeDenied   MergeOutcome = "denied"
	MergeAccepted MergeOutcome = "accepted"
	MergeUnknown  MergeOutcome = "unknown"
)

type Response struct {
	ConversationBlocked bool          `json:",omitempty"`
	Merge               *MergeAttempt `json:",omitempty"`
	Key                 string
	Received            int64
	Result              any
	// Issued is populated by the trusted output service, never by model JSON.
	Issued    *Ref
	Retryable bool // proven refusal or a completed read-only assignment missing its result
	Failure   string
}

type RecordedInput struct {
	UnsentReaders map[string]bool
	Sequence, Now int64
	Stop, Hold    string
	// A policy or admission change requires newly observed settlement evidence.
	RefreshSettlement bool
	// A closed invocation can only recheck a previously emitted proof.
	RecheckOffer bool
	Subjects     []Subject
	Facts        []Fact
	Responses    []Response
}
type observation struct {
	Fact
	Sequence int64
	HasValue bool
}

// Subscription is scoped to one invocation and handler. Exit freezes
// admission while previously observed occurrences finish.
type Subscription struct {
	Baseline, Cursor, Exit int64
	ParentWaits            []Subject
}

// WaitSubjects carries the comparison for waits. A watch pins the pair
// only for unfinished work, keeping completed cycle signals single-shot.
type openedBinding struct {
	BoundWait bool
	Draining  bool
	WatchHead Subject
	WatchBase Subject
}

type RunState struct {
	Preparation            Record `json:",omitempty"`
	Watches                map[string]Subscription
	Frames                 map[string]Record
	Run, Plan, Hold        string
	Inputs, Context        Record
	Timeout                int64
	Sequence, Now, Barrier int64
	// A final receipt fences new guarded actions but does not revoke an
	// already emitted offer whose underlying evidence remains current.
	OfferBarrier int64
	Subjects     map[string]Subject
	Facts        map[string]observation
	Pending      map[string]Effect
	Replies      map[string]Response
	Attempts     map[string]int
	Results      Record
	WaitSubjects map[string][]Subject
	// Only waits reconstructed from a selected opened fact can attest to
	// its head. A different wait can contribute an unrelated PR subject.
	OpenedBindings map[string]openedBinding `json:",omitempty"`
	// An abandoned reader can time out without a response. Keep its key
	// fenced if a later decision returns to the same inputs.
	ReaderTimeouts map[string]bool `json:",omitempty"`
	RetiredReaders map[string]bool `json:",omitempty"`
	Failures       map[string]string
	HandlerExits   map[string]*ExitEvidence `json:",omitempty"`
	Exit           *ExitEvidence            `json:",omitempty"`
	Outcome        string
	Outputs        Record
}
type Transition struct {
	Path, Reason, Key string
	Exit              *ExitEvidence `json:",omitempty"`
}
type Signal struct {
	Path, Name, Key string
	Value           any
	Occurrence      string
	Subjects        []Subject
	Sequence        int64
}

// HandlerFailure attributes a newly blocked step, including local work
// without an effect key, to the observation that invoked it.
type HandlerFailure struct{ Path, Occurrence string }

type Decision struct {
	HandlerFailures []HandlerFailure
	State           RunState
	Transitions     []Transition
	Effects         []Effect
	Signals         []Signal
	Late            []Response
	Waits           []Transition
	Yield           bool
	Obligations     bool
}

func Start(p Plan, run string, inputs, context Record, timeout int64) (RunState, error) {
	if run == "" || p.root == nil || timeout < 0 {
		return RunState{}, fmt.Errorf("invalid run, plan or timeout")
	}
	if err := p.root.checkInputs("$.inputs", inputs, context["assign"] == true); err != nil {
		return RunState{}, err
	}
	if err := checked(record(scope{"assign": boolType}), "ctx", context); err != nil {
		return RunState{}, err
	}
	return RunState{
		Watches: map[string]Subscription{}, Frames: map[string]Record{}, Run: run, Plan: p.hash, Inputs: inputs, Context: context, Timeout: timeout,
		Subjects: map[string]Subject{}, Facts: map[string]observation{},
		Pending: map[string]Effect{}, Replies: map[string]Response{}, Attempts: map[string]int{},
		Results: Record{}, WaitSubjects: map[string][]Subject{}, Failures: map[string]string{},
	}, nil
}

func (s RunState) clone() RunState {
	s.Watches = maps.Clone(s.Watches)
	s.Frames = maps.Clone(s.Frames)
	s.Subjects = maps.Clone(s.Subjects)
	s.Facts = maps.Clone(s.Facts)
	s.Pending = maps.Clone(s.Pending)
	s.Replies = maps.Clone(s.Replies)
	s.Attempts = maps.Clone(s.Attempts)
	s.Results = maps.Clone(s.Results)
	s.WaitSubjects = maps.Clone(s.WaitSubjects)
	s.OpenedBindings = maps.Clone(s.OpenedBindings)
	s.ReaderTimeouts = maps.Clone(s.ReaderTimeouts)
	s.RetiredReaders = maps.Clone(s.RetiredReaders)
	s.Failures = maps.Clone(s.Failures)
	s.HandlerExits = maps.Clone(s.HandlerExits)
	return s
}

type candidate struct {
	effect   Effect
	gated    bool
	sequence int64
	signal   *Signal
	waits    []Subject
}
type round struct {
	preview              *decisionPreview
	unassignedInputError error
	traceBranches        bool
	Decision
	plan            Plan
	queue           []candidate
	reserved        map[string]bool
	failed          map[string]bool
	guardedSequence int64
	observations    []observation
	waitFacts       map[string]observation
	independent     int
	obligations     bool
	budget          int
}

func (r *round) changeExit(path, reason string, exit *ExitEvidence) {
	r.Transitions = append(r.Transitions, Transition{Path: path, Reason: reason, Exit: exit})
}
func (r *round) change(path, reason, key string) {
	r.Transitions = append(r.Transitions, Transition{Path: path, Reason: reason, Key: key})
}
func (r *round) wait(path, reason, key string) {
	r.Waits = append(r.Waits, Transition{Path: path, Reason: reason, Key: key})
}
func (r *round) current(subjects []Subject) bool {
	for _, s := range subjects {
		if s.Scope == "" || s.Version < 1 || r.State.Subjects[s.Scope] != s {
			return false
		}
	}
	return true
}

func pathAncestors[T any](paths map[string]T) map[string]bool {
	index := make(map[string]bool)
	for path := range paths {
		for path != "" && !index[path] {
			index[path] = true
			i := strings.LastIndexByte(path, '/')
			if i < 0 {
				break
			}
			path = path[:i]
		}
	}
	return index
}

// Decide consumes recorded evidence only, including during replay.
func Decide(p Plan, state RunState, in RecordedInput) Decision {
	return decide(p, state, in, false)
}

// Authoring replay can observe the chosen arm even when it ends the
// invocation immediately. Keep production journal transitions unchanged.
func decide(p Plan, state RunState, in RecordedInput, traceBranches bool) Decision {
	r := round{
		traceBranches: traceBranches,
		Decision:      Decision{State: state}, plan: p, budget: 64,
	}
	if in.RecheckOffer {
		if state.Outcome != "success" || len(in.Facts) != 1 || len(in.Responses) != 0 ||
			in.Hold != "" || in.Stop != "" || !r.current(in.Subjects) || !state.Facts[in.Facts[0].Key()].HasValue {
			r.wait("$", "invalid_offer_recheck", "")
			return r.Decision
		}
	} else if state.Outcome != "" {
		r.Late = slices.Clone(in.Responses)
		return r.Decision
	}
	if state.Plan != p.hash || p.root == nil || state.Run == "" {
		r.wait("$", "plan_mismatch", "")
		return r.Decision
	}
	s := &r.State
	*s = state.clone()
	if in.Stop != "" {
		for _, path := range keys(s.Pending) {
			r.change(path, "cancelled", s.Pending[path].Key)
		}
		r.Late = slices.Clone(in.Responses)
		clear(s.Pending)
		s.Outcome = "stopped"
		r.change("$", in.Stop, "")
		return r.Decision
	}
	if in.Sequence < s.Sequence || in.Now < s.Now || in.Sequence < 1 {
		r.wait("$", "stale_input", "")
		return r.Decision
	}
	if in.Sequence > s.Sequence {
		s.Sequence = in.Sequence
		s.Now = in.Now
		s.Hold = in.Hold
		if in.RefreshSettlement {
			s.Barrier = in.Sequence - 1
			s.OfferBarrier = s.Barrier
		}
		if err := r.observe(in); err != nil {
			return Decision{State: state, Waits: []Transition{{Path: "$", Reason: err.Error()}}}
		}
	}
	if in.RecheckOffer {
		// observe checked the immutable occurrence and its typed payload.
		// Never run steps or reopen subscriptions after the return.
		r.change("$", "offer_rechecked", in.Facts[0].Key())
		return r.Decision
	}
	if s.Hold != "" {
		r.wait("$", s.Hold, "")
		return r.Decision
	}
	r.drainOpenedReaders(in.UnsentReaders)
	out := r.evaluate()
	r.dispatch()
	r.Obligations = r.obligations || r.Yield
	if out.end != "" && len(s.Pending) == 0 && len(r.queue) == 0 && !r.Yield {
		s.Outcome, s.Exit = out.end, out.exit
		if out.end == "success" {
			s.Outputs = out.value.(Record)
		}
		r.changeExit("$", out.end, out.exit)
	}
	return r.Decision
}

// Rebuild the current invocation up to the next effect boundary. Only
// Decide dispatches the resulting queue and finalizes the run.
func (r *round) evaluate() result {
	s, p := &r.State, r.plan
	// A failure can outlive its reservation. Index both after invalidation
	// so only the current occurrence can block its enclosing invocation.
	r.reserved = pathAncestors(s.Pending)
	r.failed = pathAncestors(s.Failures)
	for _, f := range s.Facts {
		r.observations = append(r.observations, f)
	}
	slices.SortFunc(r.observations, func(a, b observation) int {
		return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(canonical(a.Subjects), canonical(b.Subjects)), cmp.Compare(a.Key(), b.Key()))
	})
	// A handler can call a finite workflow containing waits. Index each
	// wait once instead of scanning all observations per invocation.
	r.waitFacts = map[string]observation{}
	for _, obs := range r.observations {
		// Closed heads leave a cycle fact behind. Keep scanning until
		// a current sibling can satisfy the wait.
		if _, current := obs.openedHead(r.State.Subjects); !current {
			continue
		}
		if !r.waitFacts[obs.Name].Check.OK() {
			r.waitFacts[obs.Name] = obs
		}
	}
	// An interactive opening may just wait for task events. It can also
	// reach work without a lead assignment, including through a nested call.
	if s.Context["assign"] == false {
		r.unassignedInputError = p.root.checkConstraints("$.inputs", s.Inputs)
	}
	frame := invocation{round: r, path: "$", root: true, passive: true}
	return frame.run(p.root, s.Inputs)
}

// A new decision may skip the branch that issued a reader, or pause
// before reaching it. Settle the old reservation independently. The reply
// stays keyed by its original inputs and is validated only if used.
func (r *round) drainOpenedReaders(unsent map[string]bool) {
	s := &r.State
	for _, path := range keys(s.Pending) {
		e := s.Pending[path]
		if !e.TaskAgent() {
			continue
		}
		if s.ReaderCurrent(e) {
			continue
		}
		reply, received := s.Replies[e.Key]
		if !received && unsent[e.Key] {
			if s.RetiredReaders == nil {
				s.RetiredReaders = map[string]bool{}
			}
			s.RetiredReaders[e.Key] = true
			r.change(path, "retired_unsent", e.Key)
		} else if e.timedOut(s.Now, reply, received) {
			if received {
				r.Late = append(r.Late, reply)
			}
			s.recordReaderTimeout(e.Key)
			r.change(path, "timeout", e.Key)
		} else if received {
			r.change(path, "drained", e.Key)
			if reply.Failure == "" {
				s.Barrier = s.Sequence - 1
				s.OfferBarrier = s.Barrier
			}
		} else {
			binding := s.OpenedBindings[path]
			binding.Draining = true
			s.bindOpened(path, binding)
			continue
		}
		delete(s.Pending, path)
	}
}

func (s *RunState) recordReaderTimeout(key string) {
	if s.ReaderTimeouts == nil {
		s.ReaderTimeouts = map[string]bool{}
	}
	s.ReaderTimeouts[key] = true
}

// ReaderCurrent controls new dispatch only. An exchange that may have
// started can still deliver its receipt after the watch or wait moves on.
func (s RunState) ReaderCurrent(e Effect) bool {
	if !e.TaskAgent() {
		return true
	}
	b := s.OpenedBindings[e.Path]
	if b.Draining || !b.BoundWait && (hasCycle(s.WaitSubjects[e.Path]) || e.Occurrence == "" && hasCycle(e.Subjects)) {
		return false
	}
	obs := s.Facts[e.Occurrence]
	if obs.Name != "ao.prOpened" || obs.Check.PRURL == "" {
		return true
	}
	head := s.Subjects["pr/"+obs.Check.PRURL]
	return head.Version > 0 && head.Identity == obs.Check.HeadSHA && b.WatchHead == head && b.WatchBase == s.openedBase(head)
}

func (e Effect) timedOut(now int64, reply Response, received bool) bool {
	return e.Deadline != 0 && now >= e.Deadline && (!received || reply.Received >= e.Deadline)
}

// Cycle signals do not need a head. Waits and decisions do, and an
// explicitly retired head must never start another handler.
func (obs observation) openedHead(subjects map[string]Subject) (Subject, bool) {
	if obs.Name != "ao.prOpened" || obs.Check.PRURL == "" {
		return Subject{}, true
	}
	head := subjects["pr/"+obs.Check.PRURL]
	return head, head.Version > 0 && head.Identity == obs.Check.HeadSHA
}

// OpenedHeadRetired distinguishes a known change or closure from a
// missing head. The opened fact itself can survive for the entire cycle.
func (obs observation) OpenedHeadRetired(subjects map[string]Subject) bool {
	head, current := obs.openedHead(subjects)
	return !current && head.Version > 0
}

// The opened fact lives for the entire cycle. Pin its two revisions
// only on work that is still deciding what to do with the comparison.
func (s RunState) openedBase(head Subject) Subject {
	if head.Version == 0 {
		return Subject{}
	}
	return s.Subjects["pr-base/"+strings.TrimPrefix(head.Scope, "pr/")]
}

func (s RunState) comparison(head Subject) []Subject {
	if base := s.openedBase(head); base.Version > 0 {
		return []Subject{head, base}
	}
	return []Subject{head}
}

func hasCycle(subjects []Subject) bool {
	return slices.ContainsFunc(subjects, func(s Subject) bool { return s.Scope == "cycle" })
}

func (s RunState) hasOpenedHead(e Effect) bool {
	obs := s.Facts[e.Occurrence]
	if obs.Name != "ao.prOpened" || obs.Check.PRURL == "" {
		return true
	}
	head := s.Subjects["pr/"+obs.Check.PRURL]
	return head.Version > 0 && head.Identity == obs.Check.HeadSHA && slices.Contains(e.Subjects, head) &&
		s.OpenedBindings[e.Path].WatchHead == head && s.OpenedBindings[e.Path].WatchBase == s.openedBase(head)
}

func (s RunState) GateSourceCurrent(e Effect) bool {
	for _, sub := range e.Subjects {
		if s.Subjects[sub.Scope] != sub {
			return false
		}
	}
	if e.Occurrence != "" {
		obs, exists := s.Facts[e.Occurrence]
		if !exists || obs.Check.Evidence != e.SourceEvidence {
			return false
		}
	}
	return s.hasOpenedHead(e)
}

func (r *round) observe(in RecordedInput) error {
	s := &r.State
	for _, sub := range in.Subjects {
		prev := s.Subjects[sub.Scope]
		if sub.Scope == "" || sub.Version < 1 || sub.Identity == "" || prev.Version == sub.Version && prev != sub {
			return fmt.Errorf("subjects: invalid or ambiguous revision")
		}
		if sub.Version > prev.Version {
			s.Subjects[sub.Scope] = sub
		}
	}
	// Invalidate dependent waits and votes before matching replies, even
	// when a retarget and an answer arrive in the same recorded input.
	for _, f := range in.Facts {
		if f.Name == "ao.prOpened" && f.Check.OK() && f.Check.BaseSHA != "" && r.current(f.Subjects) {
			base := Revision(s.Subjects, "pr-base/"+f.Check.PRURL, f.Check.BaseSHA)
			s.Subjects[base.Scope] = base
		}
	}
	for _, k := range keys(s.Facts) {
		if !r.current(s.Facts[k].Subjects) {
			delete(s.Facts, k)
			r.change("$", "superseded", k)
		}
	}
	// Invalidate the entire cached continuation, including enclosing
	// calls and joins, before matching any reply on this wake.
	for _, path := range keys(s.WaitSubjects) {
		if !r.current(s.WaitSubjects[path]) {
			delete(s.WaitSubjects, path)
			delete(s.OpenedBindings, path)
			delete(s.Results, path)
			delete(s.Attempts, path)
			delete(s.Failures, path)
			delete(s.HandlerExits, path)
			r.change(path, "wait_superseded", "")
		}
	}
	// A retarget can retire a rejection while its waits are still current.
	// Drop those dependencies with the rejection so the next branch cannot
	// inherit them. Superseded waits have already been journaled above.
	for path, exit := range s.HandlerExits {
		obs, ok := s.Facts[exit.Location.Occurrence]
		binding := s.OpenedBindings[path]
		head := binding.WatchHead
		changed := head.Version > 0 && (s.Subjects[head.Scope] != head || s.openedBase(head) != binding.WatchBase)
		if !ok || changed || obs.OpenedHeadRetired(s.Subjects) {
			delete(s.WaitSubjects, path)
			delete(s.OpenedBindings, path)
			delete(s.HandlerExits, path)
			delete(s.Failures, path)
		}
	}
	for _, path := range keys(s.Pending) {
		e := s.Pending[path]
		if !r.current(e.Subjects) || e.Kind == "human" && !s.hasOpenedHead(e) {
			delete(s.Pending, path)
			if e.Kind == "human" {
				delete(s.WaitSubjects, path)
				delete(s.OpenedBindings, path)
			}
			r.change(path, "invalidated", e.Key)
		}
	}
	for _, f := range in.Facts {
		spec, ok := r.plan.snapshot.Registry.Facts[f.Name]
		if !ok || spec.Version != 1 || len(f.Subjects) == 0 || strings.TrimSpace(f.Occurrence) == "" {
			return fmt.Errorf("facts.%s: missing subject, occurrence or version", f.Name)
		}
		f.Subjects = slices.Clone(f.Subjects)
		slices.SortFunc(f.Subjects, func(a, b Subject) int { return cmp.Compare(a.Scope, b.Scope) })
		for i := 1; i < len(f.Subjects); i++ {
			if f.Subjects[i].Scope == f.Subjects[i-1].Scope {
				return fmt.Errorf("facts.%s: duplicate subject", f.Name)
			}
		}
		if !r.current(f.Subjects) {
			continue
		}
		if f.Check.OK() {
			if err := checked(r.plan.facts[f.Name], f.Name, f.Value); err != nil {
				return err
			}
		}
		k := f.Key()
		prev := s.Facts[k]
		// Availability may fluctuate. An occurrence's evidence is immutable,
		// even across an unavailable observation with no payload.
		if !f.Check.OK() {
			f.Value = prev.Value
		}
		// An opened handler is keyed by URL for its entire cycle. Its
		// comparison advances with the tracked subject until the handler settles.
		if prev.HasValue && f.Check.OK() && canonical(prev.Value) != canonical(f.Value) && f.Name != "ao.prOpened" {
			return fmt.Errorf("facts.%s: conflicting occurrence", f.Name)
		}
		s.Facts[k] = observation{Fact: f, Sequence: in.Sequence, HasValue: prev.HasValue || f.Check.OK()}
	}
	for _, reply := range in.Responses {
		if reply.Key == "" || reply.Received > in.Now || reply.Received < 0 {
			return fmt.Errorf("responses: invalid key or timestamp")
		}
		if _, ok := s.Replies[reply.Key]; ok {
			continue
		}
		matched := false
		for _, e := range s.Pending {
			if e.Key != reply.Key {
				continue
			}
			s.Replies[reply.Key] = reply
			matched = true
			break
		}
		if !matched {
			r.Late = append(r.Late, reply)
		}
	}
	return nil
}

func (r *round) dispatch() {
	s := &r.State
	busy := map[string]bool{}
	for _, e := range s.Pending {
		busy[e.Resource] = true
	}
	for _, c := range r.queue {
		if !c.gated && c.signal == nil {
			r.obligations = true
		}
	}
	for _, c := range r.queue {
		e := c.effect
		if c.gated && (r.obligations || len(s.Pending) > 0 || r.Yield || c.sequence <= s.Barrier) {
			r.wait(e.Path, "requires_fresh_settlement", e.Key)
			continue
		}
		if r.budget <= 0 {
			r.Yield = true
			continue
		}
		if c.signal != nil {
			r.budget--
			r.Signals = append(r.Signals, *c.signal)
			s.Results[e.Path] = true
			if len(c.waits) > 0 {
				s.WaitSubjects[e.Path] = c.waits
			}
			r.change(e.Path, "emitted", e.Key)
			r.Yield = true
			continue
		}
		if e.Resource != "" && busy[e.Resource] {
			r.wait(e.Path, "resource_busy", e.Key)
			continue
		}
		if e.Kind != "human" && s.Timeout > 0 {
			e.Deadline = s.Now + s.Timeout
		}
		r.budget--
		busy[e.Resource] = true
		s.Pending[e.Path] = e
		r.Effects = append(r.Effects, e)
		r.change(e.Path, "requested", e.Key)
	}
}
