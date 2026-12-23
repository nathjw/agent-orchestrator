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
	Name, Occurrence string
	Subjects         []Subject
	Value            any
	Check            Check
	Order            int // dependency rank before canonical subject order
}

func (f Fact) Key() string {
	subjects := slices.Clone(f.Subjects)
	slices.SortFunc(subjects, func(a, b Subject) int { return cmp.Compare(a.Scope, b.Scope) })
	return digest([]any{f.Name, subjects, f.Occurrence})
}

type Effect struct {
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
type Response struct {
	Key      string
	Received int64
	Result   any
	// Issued is populated by the trusted output service, never by model JSON.
	Issued    *Ref
	Retryable bool // previous attempt conclusively failed before acceptance
	Failure   string
}

// Journals with BindOpenedReaders alone tracked readers in watches.
// Version 2 also covers opened waits and records dispatch evidence.
const readerWaitVersion = 2

type RecordedInput struct {
	// Absent in the original v1 journal. Replay must preserve cycle-only
	// opened waits and decision keys until the first upgraded observation.
	PinOpenedHeads      bool
	BindOpenedDecisions bool
	BindOpenedReaders   bool
	ReaderVersion       int
	UnsentReaders       map[string]bool
	Sequence, Now       int64
	Stop, Hold          string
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

// The wait head is carried in WaitSubjects. The watch head is local to
// unfinished work and must not change a completed cycle signal's identity.
type openedBinding struct {
	BoundWait bool
	Draining  bool
	WatchHead Subject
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
	Outcome        string
	Outputs        Record
}
type Transition struct{ Path, Reason, Key string }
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
	if err := checked(record(p.root.inputs), "inputs", inputs); err != nil {
		return RunState{}, err
	}
	source := &schema{kind: "Snapshot", optional: !p.needsSource}
	if err := checked(record(scope{"assign": boolType, "source": source}), "ctx", context); err != nil {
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
	Decision
	pinOpenedHeads      bool
	bindOpenedDecisions bool
	bindOpenedReaders   bool
	readerVersion       int
	plan                Plan
	queue               []candidate
	reserved            map[string]bool
	failed              map[string]bool
	guardedSequence     int64
	observations        []observation
	waitFacts           map[string]observation
	independent         int
	obligations         bool
	budget              int
}

func (r *round) change(path, reason, key string) {
	r.Transitions = append(r.Transitions, Transition{path, reason, key})
}
func (r *round) wait(path, reason, key string) {
	r.Waits = append(r.Waits, Transition{path, reason, key})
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

// WithCurrentSemantics marks new observations and continuations before
// journaling. Replay must retain the flags stored with each input.
func (in RecordedInput) WithCurrentSemantics() RecordedInput {
	in.PinOpenedHeads = true
	in.BindOpenedDecisions = true
	in.BindOpenedReaders = true
	in.ReaderVersion = readerWaitVersion
	return in
}

// Decide consumes recorded evidence only. Values reachable through input and
// state are immutable. A yielded continuation uses the same sequence and clock.
func Decide(p Plan, state RunState, in RecordedInput) Decision {
	return DecideRecorded(p, state, in.WithCurrentSemantics())
}

// DecideRecorded applies the semantics recorded for this journal entry.
func DecideRecorded(p Plan, state RunState, in RecordedInput) Decision {
	r := round{
		Decision: Decision{State: state}, plan: p, budget: 64,
		pinOpenedHeads: in.PinOpenedHeads, bindOpenedDecisions: in.BindOpenedDecisions,
		bindOpenedReaders: in.BindOpenedReaders, readerVersion: in.ReaderVersion,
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
	if r.bindOpenedReaders {
		r.drainOpenedReaders(in.UnsentReaders)
	}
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
		if _, current := r.openedHead(obs); !current {
			continue
		}
		if !r.waitFacts[obs.Name].Check.OK() {
			r.waitFacts[obs.Name] = obs
		}
	}
	frame := invocation{round: &r, path: "$", root: true, passive: true}
	out := frame.run(p.root, s.Inputs)
	r.dispatch()
	r.Obligations = r.obligations || r.Yield
	if out.end != "" && len(s.Pending) == 0 && len(r.queue) == 0 && !r.Yield {
		s.Outcome = out.end
		if out.end == "success" {
			s.Outputs = out.value.(Record)
		}
		r.change("$", out.end, "")
	}
	return r.Decision
}

// A new decision may skip the branch that issued a reader, or pause
// before reaching it. Settle the old reservation independently. The reply
// stays keyed by its original inputs and is validated only if used.
func (r *round) drainOpenedReaders(unsent map[string]bool) {
	s := &r.State
	for _, path := range keys(s.Pending) {
		e := s.Pending[path]
		if e.Session != "fresh" {
			continue
		}
		if r.readerVersion >= readerWaitVersion {
			if s.ReaderCurrent(e) {
				continue
			}
		} else {
			head, current := r.openedHead(s.Facts[e.Occurrence])
			if head.Version == 0 || current && s.OpenedBindings[path].WatchHead == head {
				continue
			}
		}
		reply, received := s.Replies[e.Key]
		if r.readerVersion >= readerWaitVersion && !received && unsent[e.Key] {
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
			if r.readerVersion >= readerWaitVersion {
				binding := s.OpenedBindings[path]
				binding.Draining = true
				s.bindOpened(path, binding)
			}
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
	if e.Session != "fresh" {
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
	return head.Version > 0 && head.Identity == obs.Check.HeadSHA && b.WatchHead == head
}

func (e Effect) timedOut(now int64, reply Response, received bool) bool {
	return e.Deadline != 0 && now >= e.Deadline && (!received || reply.Received >= e.Deadline)
}

// Cycle signals do not need a head. Waits and decisions do, and an
// explicitly retired head must never start another handler.
func (r *round) openedHead(obs observation) (Subject, bool) {
	if !r.pinOpenedHeads || obs.Name != "ao.prOpened" || obs.Check.PRURL == "" {
		return Subject{}, true
	}
	head := r.State.Subjects["pr/"+obs.Check.PRURL]
	return head, head.Version > 0 && head.Identity == obs.Check.HeadSHA
}

func hasCycle(subjects []Subject) bool {
	return slices.ContainsFunc(subjects, func(s Subject) bool { return s.Scope == "cycle" })
}

// Original pinned journals inferred the binding from any PR subject.
// Preserve that rule only for replay of those entries.
func unpinnedCycle(subjects []Subject) bool {
	return hasCycle(subjects) && !slices.ContainsFunc(subjects, func(s Subject) bool {
		return strings.HasPrefix(s.Scope, "pr/")
	})
}

func (s RunState) hasOpenedHead(e Effect, bound bool) bool {
	if bound {
		if (hasCycle(s.WaitSubjects[e.Path]) || e.Occurrence == "" && hasCycle(e.Subjects)) && !s.OpenedBindings[e.Path].BoundWait {
			return false
		}
	} else if unpinnedCycle(e.Subjects) || unpinnedCycle(s.WaitSubjects[e.Path]) {
		return false
	}
	obs := s.Facts[e.Occurrence]
	if obs.Name != "ao.prOpened" || obs.Check.PRURL == "" {
		return true
	}
	head := s.Subjects["pr/"+obs.Check.PRURL]
	return head.Version > 0 && head.Identity == obs.Check.HeadSHA && slices.Contains(e.Subjects, head) &&
		(!bound || s.OpenedBindings[e.Path].WatchHead == head)
}

// NeedsGateRefresh wakes an otherwise idle run once after upgrade.
func (s RunState) NeedsGateRefresh() bool {
	for _, e := range s.Pending {
		if e.Kind == "human" && !s.hasOpenedHead(e, true) {
			return true
		}
		if !s.OpenedBindings[e.Path].Draining && !s.ReaderCurrent(e) {
			return true
		}
	}
	return false
}

func (s RunState) GateSourceCurrent(e Effect) bool {
	if e.Occurrence != "" {
		obs, exists := s.Facts[e.Occurrence]
		if !exists || obs.Check.Evidence != e.SourceEvidence {
			return false
		}
	}
	return s.hasOpenedHead(e, true)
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
			r.change(path, "wait_superseded", "")
		}
	}
	for _, path := range keys(s.Pending) {
		e := s.Pending[path]
		if !r.current(e.Subjects) || r.pinOpenedHeads && e.Kind == "human" && !s.hasOpenedHead(e, r.bindOpenedDecisions) {
			delete(s.Pending, path)
			if r.pinOpenedHeads && e.Kind == "human" {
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
		if prev.HasValue && f.Check.OK() && canonical(prev.Value) != canonical(f.Value) {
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
