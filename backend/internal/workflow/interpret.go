package workflow

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Reconstruct local bindings from immutable results. A settled call, branch or
// iteration never re-enters a child subscription or requests a second effect.
type invocation struct {
	*round
	path          string
	root, passive bool
	forward       []string
	event         *observation
	waits         []Subject
}
type result struct {
	value   any
	end     string
	exit    *ExitEvidence
	pending bool
	waits   []Subject
}

var waiting = result{pending: true}

// Wait dependencies flow down a sequence and back out of calls, conditional
// branches, rounds and joins. Never extend a slice shared with prior state.
func unionSubjects(left, right []Subject) []Subject {
	if len(right) == 0 {
		return left
	}
	if len(left) == 0 {
		return right
	}
	out := slices.Clone(left)
	for _, s := range right {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func (f invocation) run(fn *program, inputs Record) result {
	f.State.Frames[f.path] = inputs
	env := Record{"in": inputs, "ctx": f.State.Context}
	out := f.sequence(fn.steps, f.path, maps.Clone(env))
	active := false
	for _, h := range fn.handlers {
		prefix := f.path + "/watch/" + h.id
		watch, armed := f.State.Watches[prefix]
		if !armed || !f.current(watch.ParentWaits) {
			watch = Subscription{Baseline: f.State.Sequence, ParentWaits: f.waits}
		}
		// A superseded exit wait reopens the invocation.
		if out.pending && !f.Yield {
			watch.Exit = 0
		}
		if watch.Exit == 0 {
			watch.Cursor = f.State.Sequence
			if out.end != "" {
				watch.Exit = f.State.Sequence
			}
			f.State.Watches[prefix] = watch
		}
		for i := range f.observations {
			obs := &f.observations[i]
			if obs.Name != h.event {
				continue
			}
			path := prefix + "/" + obs.Key()
			if watch.Exit != 0 && obs.Sequence > watch.Exit && !f.reserved[path] && !f.failed[path] {
				continue
			}
			if _, done := f.State.Results[path]; done {
				continue
			}
			retired := obs.OpenedHeadRetired(f.State.Subjects)
			if retired {
				if !f.reserved[path] {
					continue
				}
				// Drain any already issued work, but do not issue a new
				// operation or signal for an obsolete occurrence.
				draining := *obs
				draining.Check.State = Blocked
				obs = &draining
			}
			if reason := f.State.Failures[path]; reason != "" {
				f.wait(path, reason, obs.Key())
				active = true
				f.obligations = true
				continue
			}
			if !obs.Check.OK() {
				f.wait(path, obs.Check.Reason, obs.Key())
				if obs.Check.State == Failed || obs.Check.State == Unknown || f.failed[path] {
					active = true
					f.obligations = true
				}
				if !f.reserved[path] && !f.failed[path] {
					continue
				}
			}
			local := maps.Clone(env)
			local["event"] = obs.Value
			handler := f
			handler.event = obs
			res := handler.sequence(h.steps, path, local)
			if retired {
				continue
			}
			if res.pending {
				active = true
				continue
			}
			// The occurrence marker bypasses every step on replay. It must
			// expire with the evidence that settled or rejected the handler.
			if res.end != "" {
				// The opened occurrence spans a cycle, but a rejection belongs
				// to one comparison even when the child had no explicit wait.
				head, _ := obs.openedHead(f.State.Subjects)
				handler.remember(path, res.waits, head)
				if f.State.HandlerExits == nil {
					f.State.HandlerExits = map[string]*ExitEvidence{}
				}
				f.State.HandlerExits[path] = res.exit
				handler.recordFailure(path, res.end)
				active = true
				continue
			}
			if len(res.waits) > 0 {
				f.State.WaitSubjects[path] = res.waits
			}
			f.State.Results[path] = true
			f.change(path, "handled", obs.Key())
		}
	}
	if active {
		return waiting
	}
	return out
}

func (f invocation) sequence(steps []*node, path string, env Record) result {
	for i, n := range steps {
		local := f
		if n.kind == "call" || n.kind == "if" || n.kind == "repeat" || n.kind == "wait" || n.final {
			for _, after := range steps[i+1:] {
				if after.kind != "end" && after.kind != "transform" {
					local.passive = false
				}
			}
		}
		r := local.step(n, fmt.Sprintf("%s/%d", path, i), env)
		if r.pending || r.end != "" {
			return r
		}
		f.waits = r.waits
		if n.id != "" {
			env[n.id] = r.value
		}
	}
	return result{waits: f.waits}
}

func (f invocation) openedReader(n *node) bool {
	return taskAgentSession(n.session) &&
		(hasCycle(f.waits) || f.event != nil && f.event.Name == "ao.prOpened" && f.event.Check.PRURL != "")
}

// Rebuild control flow on head changes. Readers can recover an earlier
// receipt only after evaluating the inputs chosen by the new decisions.
func (f invocation) watchHead(n *node) Subject {
	if f.event == nil {
		return Subject{}
	}
	switch n.kind {
	case "human", "call", "if", "repeat", "parallel", "transform":
	default:
		if !f.openedReader(n) {
			return Subject{}
		}
	}
	head, _ := f.event.openedHead(f.State.Subjects)
	return head
}

func (f invocation) remember(path string, waits []Subject, watchHead Subject) {
	if len(waits) > 0 {
		f.State.WaitSubjects[path] = waits
	}

	binding := openedBinding{BoundWait: hasCycle(waits), WatchHead: watchHead, WatchBase: f.State.openedBase(watchHead)}
	if binding != (openedBinding{}) {
		f.State.bindOpened(path, binding)
	}
}

func (s *RunState) bindOpened(path string, binding openedBinding) {
	if s.OpenedBindings == nil {
		s.OpenedBindings = map[string]openedBinding{}
	}
	s.OpenedBindings[path] = binding
}

func (f invocation) step(n *node, path string, env Record) (out result) {
	defer func() {
		if v := recover(); v != nil {
			if msg, ok := v.(expansionError); ok {
				out = f.block(path, string(msg))
				return
			}
			panic(v)
		}
	}()
	s := &f.State
	if v, done := s.Results[path]; done {
		waits := s.WaitSubjects[path]
		head, binding := f.watchHead(n), s.OpenedBindings[path]
		stale := head != binding.WatchHead || s.openedBase(head) != binding.WatchBase
		if !stale {
			// A restored call can feed nested projections without entering
			// the child again. Validate its complete record before projecting.
			if n.kind == "call" || n.kind == "parallel" || n.kind == "transform" || f.preview != nil && n.result != nil {
				if err := checked(n.result, path, v); err != nil {
					return f.block(path, err.Error())
				}
			}
			return result{value: v, waits: waits}
		}
		// Rebuild the old wait and its cached projections, including calls
		// and joins. A settled effect must never run again after a head change.
		if n.kind == "action" || n.kind == "emit" || n.kind == "agent" && !f.openedReader(n) {
			return result{value: v, waits: unionSubjects(f.waits, waits)}
		}
		delete(s.Results, path)
		delete(s.WaitSubjects, path)
		delete(s.OpenedBindings, path)
		f.change(path, "wait_superseded", "")
	}
	if f.event != nil && !f.event.Check.OK() && !f.reserved[path] && !f.failed[path] {
		return waiting
	}
	if reason := s.Failures[path]; reason != "" {
		f.wait(path, reason, "")
		f.obligations = true
		return waiting
	}
	// Independent candidates are guaranteed a dispatch slot. Bound their
	// expansion before constructing more frames, input records and keys.
	if f.budget <= 0 || f.budget <= f.independent && !f.reserved[path] {
		f.Yield = true
		return waiting
	}
	res := f.execute(n, path, env)
	if f.openedReader(n) && s.Failures[path] != "" {
		// The failure displayed at this path belongs to the current
		// decision. Its receipt or timeout stays fenced by request key.
		waits := f.waits
		if head := f.watchHead(n); head.Version > 0 {
			waits = unionSubjects(waits, f.State.comparison(head))
		}
		s.WaitSubjects[path] = unionSubjects(s.WaitSubjects[path], waits)
	}
	if res.pending {
		return res
	}
	res.waits = unionSubjects(f.waits, res.waits)
	if res.end != "" {
		return res
	}
	f.remember(path, res.waits, f.watchHead(n))
	if n.result != nil {
		if err := checked(n.result, path, res.value); err != nil {
			return f.block(path, err.Error())
		}
	}
	f.budget--
	s.Results[path] = res.value
	f.change(path, "settled", "")
	return res
}
func (f invocation) block(path, reason string) result {
	// Drop a failed handler step with the evidence that made it live.
	if f.event != nil {
		f.State.WaitSubjects[path] = unionSubjects(f.State.WaitSubjects[path], f.event.Subjects)
	}
	return f.recordFailure(path, reason)
}

func (f invocation) recordFailure(path, reason string) result {
	if f.event != nil {
		f.HandlerFailures = append(f.HandlerFailures, HandlerFailure{Path: path, Occurrence: f.event.Key()})
	}
	f.State.Failures[path] = reason
	f.changeExit(path, reason, f.State.HandlerExits[path])
	f.obligations = true
	return waiting
}

func (f invocation) execute(n *node, path string, env Record) result {
	switch n.kind {
	case "if":
		taken := n.expr.eval(env) == true
		if f.traceBranches {
			f.change(path, fmt.Sprint(taken), "")
		}
		if taken {
			return f.sequence(n.body, path+"/then", maps.Clone(env))
		}
		return f.sequence(n.other, path+"/else", maps.Clone(env))
	case "repeat":
		state := n.inputs.eval(env)
		if err := checked(record(n.inputs.shape()), path+".initial", state); err != nil {
			return f.block(path, err.Error())
		}
		for i := 1; i <= n.count; i++ {
			local := maps.Clone(env)
			local["state"] = state
			f.State.Frames[fmt.Sprintf("%s/round/%d", path, i)] = state
			out := f.sequence(n.body, fmt.Sprintf("%s/round/%d", path, i), local)
			if out.end != "" || out.pending {
				return out
			}
			f.waits = out.waits
			state = n.next.eval(local)
			if f.preview != nil && path == f.preview.repeat && i == n.count {
				f.preview.feedsWriter = f.preview.revisionInputs(state, n.inputs)
			}
			if err := checked(record(n.inputs.shape()), path+".next", state); err != nil {
				return f.block(path, err.Error())
			}
		}
		return result{waits: f.waits}
	case "transform":
		return result{value: n.inputs.eval(env)}
	case "call":
		inputs := n.inputs.eval(env)
		if err := n.child.checkInputs(path+".with", inputs, true); err != nil {
			return f.block(path, err.Error())
		}
		child := f
		child.root = false
		child.path = path + "/call"
		child.forward = nil
		for _, name := range n.forward {
			if f.root || slices.Contains(f.forward, name) {
				child.forward = append(child.forward, name)
			}
		}
		res := child.run(n.child, inputs)
		if res.end == "success" {
			res.end = ""
		}
		return res
	case "parallel":
		values := []any{}
		pending := false
		var outcome string
		var exit *ExitEvidence
		var waits []Subject
		members := Record{}
		f.State.Frames[path] = members
		for i, branch := range n.body {
			members[branch.id] = i
			child := f
			child.passive = false
			r := child.step(branch, path+"/"+branch.id, maps.Clone(env))
			waits = unionSubjects(waits, r.waits)
			pending = pending || r.pending
			if outcome == "" {
				outcome, exit = r.end, r.exit
			}
			values = append(values, r.value)
		}
		if pending {
			return waiting
		}
		return result{value: values, end: outcome, exit: exit, waits: waits}
	case "wait":
		reason := "awaiting " + n.name
		if obs, ok := f.waitFacts[n.name]; ok {
			if obs.Check.OK() {
				waits := obs.Subjects
				if head, _ := obs.openedHead(f.State.Subjects); head.Version > 0 {
					waits = unionSubjects(waits, f.State.comparison(head))
				}
				return result{value: obs.Value, waits: waits}
			}
			reason = obs.Check.Reason
		}
		if !f.passive || !f.plan.snapshot.Registry.Facts[n.name].Passive {
			f.obligations = true
		}
		f.wait(path, reason, "")
		return waiting
	case "end":
		if n.ending.Outcome != "" {
			exit := n.ending
			exit.Location = f.plan.Location(path)
			return result{end: exit.Outcome, exit: &exit}
		}
		outputs := n.inputs.eval(env)
		if err := checked(n.result, path, outputs); err != nil {
			return f.block(path, err.Error())
		}
		return result{value: outputs, end: "success"}
	case "emit":
		forwarded := f.root || slices.Contains(f.forward, n.name)
		if forwarded && n.steady && !f.canQueueGuardedSignal(f.observed()) {
			f.wait(path, "requires_fresh_settlement", "")
			return waiting
		}
		v := n.expr.eval(env)
		if err := checked(n.expr.typ, path+".value", v); err != nil {
			return f.block(path, err.Error())
		}
		if !forwarded {
			return result{}
		}
		key := digest([]any{f.State.Run, path, n.name, v})
		if len(f.waits) > 0 {
			key = digest([]any{key, f.waits})
		}
		if n.steady {
			f.guardedSequence = f.observed()
		} else {
			f.independent++
		}
		signal := &Signal{Path: path, Name: n.name, Key: key, Value: v, Subjects: f.waits, Sequence: f.observed()}
		if f.event != nil {
			signal.Occurrence = f.event.Key()
			signal.Subjects = unionSubjects(signal.Subjects, f.event.Subjects)
		}
		f.queue = append(f.queue, candidate{waits: f.waits, effect: Effect{Path: path, Key: key}, signal: signal, gated: n.steady, sequence: f.observed()})
		return waiting
	default:
		return f.external(n, path, env)
	}
}

// Dispatch uses the first eligible offer. A later receipt can advance
// the barrier to Sequence-1, so retain at most one fallback from the
// current sequence when the first candidate is older.
func (r *round) canQueueGuardedSignal(sequence int64) bool {
	if sequence <= r.State.Barrier {
		return false
	}
	if r.guardedSequence == 0 {
		return true
	}
	return sequence == r.State.Sequence && r.guardedSequence < sequence
}

func (f invocation) observed() int64 {
	if f.event != nil {
		return f.event.Sequence
	}
	return f.State.Sequence
}
func (f invocation) external(n *node, path string, env Record) result {
	s := &f.State
	if n.final && !f.passive {
		f.obligations = true
		f.wait(path, "active_caller", "")
		return waiting
	}
	if e, ok := s.Pending[path]; ok {
		if f.preview != nil && path == f.preview.gate.Path {
			if digest(n.inputs.eval(env)) != e.Evidence {
				return waiting
			}
			delete(s.Pending, path)
			return result{value: f.preview.decision()}
		}
		reply, received := s.Replies[e.Key]
		timedOut := e.timedOut(s.Now, reply, received)
		if !received && !timedOut {
			f.wait(path, "awaiting_response", e.Key)
			return waiting
		}
		delete(s.Pending, path)
		if timedOut {
			if f.openedReader(n) {
				s.recordReaderTimeout(e.Key)
			}
			if received {
				f.Late = append(f.Late, reply)
			}
			return f.block(path, "timeout")
		}
		if reply.Failure != "" {
			if reply.Retryable && n.kind == "agent" && n.session == "lead" {
				// Keep the assignment outstanding until the next observation.
				// A deferred delivery has no external receipt to inspect.
				s.Attempts[path] = e.Attempt
				f.obligations = true
				f.change(path, "not_accepted", e.Key)
				f.wait(path, reply.Failure, e.Key)
				return waiting
			}
			if reply.Retryable && n.kind == "action" && f.event != nil {
				// A definitive refusal consumes this attempt, not the event.
				// Only a fresh authoritative observation may make it ready.
				s.Attempts[path] = e.Attempt
				obs := s.Facts[e.Occurrence]
				obs.Check.State, obs.Check.Reason = Blocked, reply.Failure
				s.Facts[e.Occurrence] = obs
				f.change(path, "not_accepted", e.Key)
				f.wait(path, reply.Failure, e.Occurrence)
				return waiting
			}
			if !reply.Retryable || e.Attempt >= 2 || n.kind != "agent" || !taskAgentSession(n.session) {
				return f.block(path, reply.Failure)
			}
			s.Attempts[path] = e.Attempt
			f.change(path, "retry", e.Key)
		} else {
			if err := validateReply(n, e, reply); err != nil {
				if n.kind == "human" {
					delete(s.Replies, e.Key)
					s.Pending[path] = e
					f.change(path, err.Error(), e.Key)
					return waiting
				}
				return f.block(path, err.Error())
			}
			f.change(path, "accepted", e.Key)
			if n.kind != "human" {
				s.Barrier = s.Sequence - 1
				if !e.Final {
					s.OfferBarrier = s.Barrier
				}
			}
			return result{value: reply.Result}
		}
	}
	if f.event != nil && !f.event.Check.OK() {
		return waiting
	}
	// Drain any prior reservations above, but never request new work on
	// incomplete root inputs. Passive waits and subscriptions stay armed.
	if f.unassignedInputError != nil {
		return f.block(path, f.unassignedInputError.Error())
	}
	inputs := n.inputs.eval(env)
	if err := checked(record(n.inputs.shape()), path+".with", inputs); err != nil {
		return f.block(path, err.Error())
	}
	e := Effect{Workflow: n.workflow, Final: n.final, Guarded: n.steady, Path: path, Kind: n.kind, Name: n.name, Session: n.session, Prompt: n.prompt, Resource: n.resource, Attempt: s.Attempts[path] + 1, Inputs: inputs, Choices: n.choices, RequireNotes: n.notes, Evidence: digest(inputs)}
	if f.event != nil {
		e.Occurrence = f.event.Key()
		e.SourceEvidence = f.event.Check.Evidence
		e.Subjects = f.event.Subjects
		if n.kind == "action" {
			for _, k := range keys(env) {
				if v, ok := env[k].(Ref); ok && v.Kind == "Decision" {
					e.Gates = append(e.Gates, v.ID)
				}
			}
		}
	}
	var gateHead Subject
	if f.event != nil && (n.kind == "human" || f.openedReader(n)) {
		head, current := f.event.openedHead(f.State.Subjects)
		if !current {
			f.wait(path, "awaiting ao.prOpened", f.event.Key())
			return waiting
		}
		if n.kind == "human" && head.Version > 0 {
			gateHead = head
			e.Subjects = unionSubjects(e.Subjects, f.State.comparison(head))
		}
	}
	e.Subjects = unionSubjects(e.Subjects, f.waits)
	if e.Session == "reuse" {
		e.Resource, e.ConversationBasis = f.plan.conversationScope(*s, e, f.waits)
	}
	if f.openedReader(n) {
		if cached, found := f.readerReceipt(n, &e); found {
			return cached
		}
	} else {
		e.Key = f.requestKey(e, gateHead)
	}
	f.remember(path, f.waits, f.watchHead(n))
	if e.Kind == "human" && hasCycle(e.Subjects) {
		e.Key = digest([]any{e.Key, "opened-decision"})
	}
	if !n.steady && e.Resource == "" {
		f.independent++
	}
	f.queue = append(f.queue, candidate{effect: e, gated: n.steady, sequence: f.observed()})
	return waiting
}

func (f invocation) requestKey(e Effect, gateHead Subject) string {
	key := digest([]any{f.State.Run, e.Path, e.Kind, e.Name, e.Attempt, e.Evidence})
	if gateHead.Version > 0 {
		key = digest([]any{key, f.State.comparison(gateHead)})
	}
	if len(f.waits) > 0 {
		key = digest([]any{key, f.waits})
	}
	return key
}

func (f invocation) readerKey(e Effect) string {
	key := f.requestKey(e, Subject{})
	s := &f.State
	// Retired unsent commands remain in the journal. A fresh reservation
	// needs a distinct key without consuming a retry.
	for s.RetiredReaders[key] {
		key = digest([]any{key, "reselected"})
	}
	return key
}

// Reconstruct the attempt for these inputs from the receipt history.
// Only a confirmed refusal permits the second attempt. A cache miss
// leaves the exact request to be considered by ordinary dispatch.
func (f invocation) readerReceipt(n *node, e *Effect) (result, bool) {
	s := &f.State
	delete(s.Attempts, e.Path)
	for e.Attempt = 1; ; e.Attempt++ {
		e.Key = f.readerKey(*e)
		if s.ReaderTimeouts[e.Key] {
			return f.block(e.Path, "timeout"), true
		}
		reply, ok := s.Replies[e.Key]
		if !ok {
			return result{}, false
		}
		if reply.Failure != "" {
			if !reply.Retryable || e.Attempt >= 2 {
				return f.block(e.Path, reply.Failure), true
			}
			s.Attempts[e.Path] = e.Attempt
			continue
		}
		if err := validateReply(n, *e, reply); err != nil {
			return f.block(e.Path, err.Error()), true
		}
		f.change(e.Path, "reused", e.Key)
		return result{value: reply.Result}, true
	}
}

func validateReply(n *node, e Effect, r Response) error {
	if err := checked(n.result, e.Path+".result", r.Result); err != nil {
		return err
	}
	if n.kind == "human" {
		fields := r.Result.(Ref).Fields
		choice := fields["choice"].(string)
		if r.Result.(Ref).ID != e.Key || fields["evidence"] != e.Evidence || strings.TrimSpace(fields["actor"].(string)) == "" || !slices.Contains(n.choices, choice) {
			return fmt.Errorf("decision.choice: stale or unauthorised decision")
		}
		if slices.Contains(n.notes, choice) && strings.TrimSpace(fields["notes"].(string)) == "" {
			return fmt.Errorf("decision.notes: required for %s", choice)
		}
	}
	if taskAgentSession(n.session) {
		return validateModel(e, r, n.review)
	}
	return nil
}
