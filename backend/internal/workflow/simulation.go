package workflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Deliberately no session, execution settings, trusted inputs or registry.
// Source is the current editor buffer, including unparsed YAML.
type SimulationRequest struct {
	Source    string         `json:"source"`
	Published string         `json:"published,omitempty"`
	Snapshot  string         `json:"snapshot,omitempty"`
	Scenario  string         `json:"scenario,omitempty"`
	Prompt    string         `json:"prompt"`
	Files     []string       `json:"files,omitempty"`
	Inputs    string         `json:"inputs,omitempty"`
	Answers   []SampleAnswer `json:"answers,omitempty"`
}

type SampleAnswer struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Notes string `json:"notes,omitempty"`
}

type SimulationTrace struct {
	Deliverable      string `json:"deliverable,omitempty"`
	NeedsDeliverable bool   `json:"needsDeliverable,omitempty"`

	Exit         *ExitEvidence               `json:"exit,omitempty"`
	PromptPort   string                      `json:"promptPort,omitempty"`
	FilesPort    string                      `json:"filesPort,omitempty"`
	InputIssues  []InputIssue                `json:"inputIssues,omitempty"`
	Requirements map[string]InputRequirement `json:"requirements"`
	Pending      string                      `json:"pending,omitempty"`
	Snapshot     string                      `json:"snapshot"`
	Graph        *Topology                   `json:"graph"`
	Scenarios    []string                    `json:"scenarios"`
	Scenario     string                      `json:"scenario"`
	Ports        map[string]string           `json:"ports"`
	Steps        []SimulationStep            `json:"steps"`
	Status       string                      `json:"status"`
	Reason       string                      `json:"reason"`
}

type SimulationStep struct {
	Exit     *ExitEvidence  `json:"exit,omitempty"`
	Location Location       `json:"location"`
	Title    string         `json:"title"`
	Detail   string         `json:"detail,omitempty"`
	Output   string         `json:"output,omitempty"`
	Request  *SampleRequest `json:"request,omitempty"`
	Answer   *SampleAnswer  `json:"answer,omitempty"`
}

type SampleRequest struct {
	Attempt      int               `json:"attempt,omitempty"`
	ReviewRound  int               `json:"reviewRound,omitempty"`
	Conversation *Conversation     `json:"conversation,omitempty"`
	Key          string            `json:"key"`
	Kind         string            `json:"kind"`
	Name         string            `json:"name"`
	Prompt       string            `json:"prompt,omitempty"`
	Reader       *Reader           `json:"reader,omitempty"`
	Inputs       map[string]string `json:"inputs,omitempty"`
	Origins      map[string]string `json:"origins,omitempty"`
	Result       string            `json:"result"`
	Contract     string            `json:"contract,omitempty"`
	Choices      []string          `json:"choices,omitempty"`
	Required     []string          `json:"required,omitempty"`
	Guidance     *DecisionGuidance `json:"guidance,omitempty"`
	Suggestion   string            `json:"suggestion,omitempty"`
}

func DecodeSimulation(body []byte, in *SimulationRequest) bool {
	return len(body) <= 768<<10 && strictAuthorInput(body, in)
}

const (
	maxSimulationTurns = 64
	maxSimulationSteps = 320
	maxSimulationBytes = 2 << 20
)

type replay struct {
	reviewPasses  int
	conversations map[string]*SampleRequest
	plan          Plan
	trace         SimulationTrace
	sample        SimulationRequest
	chain         string
	pending       []Effect
	requests      map[string]*SampleRequest
	seen          map[string]bool
	events        []string
	manualEvents  bool
	remaining     int
}

func Simulate(ctx context.Context, project string, docs []Definition, in SimulationRequest) (SimulationTrace, error) {
	if err := ctx.Err(); err != nil {
		return SimulationTrace{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if len(in.Answers) > maxSimulationTurns || len(in.Files) > 32 || len(in.Prompt) > 16384 || len(canonical(in)) > 768<<10 {
		return SimulationTrace{}, errors.New("sample exceeds simulation limits")
	}
	source, err := Import(in.Source)
	if err != nil {
		return SimulationTrace{}, err
	}
	ref, _ := source.Fields["id"].(string)
	if ref == "" {
		return SimulationTrace{}, errors.New("set the workflow ID in the editor")
	}
	// The catalogue renders YAML for both embedded and canonical stored
	// sources. Compare documents, then replay the exact publication. Keep
	// the raw editor buffer in the pin for unpublished drafts.
	if in.Published != "" {
		i := slices.IndexFunc(docs, func(d Definition) bool {
			return d.Published && d.Ref == in.Published && ref == d.Ref
		})
		if i < 0 {
			return SimulationTrace{}, errors.New("published source unavailable – reopen the selected version")
		}
		published, err := Import(docs[i].Source)
		if err != nil || published.Canonical() != source.Canonical() {
			return SimulationTrace{}, errors.New("published source changed – reopen the selected version")
		}
		in.Source = docs[i].Source
	}
	p, err := build(Definition{Ref: ref, Source: in.Source}, docs, Role{Harness: "task", Model: "saved"}, false, false, "")
	if err != nil {
		return SimulationTrace{}, err
	}
	pin := digest([]any{project, p.Digest(), in.Source, in.Published})
	if in.Snapshot != "" && in.Snapshot != pin || len(in.Answers) > 0 && in.Snapshot == "" {
		return SimulationTrace{}, errors.New("simulation out of date – restart with the current definition")
	}
	x := replay{requests: map[string]*SampleRequest{}, plan: p, sample: in, remaining: maxSimulationBytes, seen: map[string]bool{}, trace: SimulationTrace{Snapshot: pin, Graph: p.Topology(), Ports: map[string]string{}, Steps: []SimulationStep{}}}
	for k, t := range p.root.inputs {
		x.trace.Ports[k] = t.displayType()
	}
	x.trace.Deliverable, x.trace.NeedsDeliverable = p.root.deliverable, p.root.needsDeliverable
	x.trace.Requirements = p.root.requirements
	x.trace.PromptPort, x.trace.FilesPort, _ = p.root.taskPorts()
	x.trace.Scenarios = x.scenarios()
	if in.Scenario == "" {
		x.sample.Scenario = x.trace.Scenarios[0]
	}
	x.trace.Scenario = x.sample.Scenario
	if !slices.Contains(x.trace.Scenarios, x.trace.Scenario) {
		return SimulationTrace{}, errors.New("example unavailable for this definition")
	}
	x.remaining -= len(canonical(x.trace))
	if x.remaining <= 0 {
		x.trace.Graph = nil
		return x.stop("limit", "The graph exceeds the simulation output limit"), nil
	}
	for _, name := range keys(p.root.inputs) {
		t := p.root.inputs[name]
		if !t.optional && !modelSafe(t) {
			return x.stop("unsupported", fmt.Sprintf("%s requires %s evidence. A sample cannot supply this type.", name, t.displayType())), nil
		}
	}
	inputs, err := x.inputs()
	if err != nil {
		return x.stop("invalid", err.Error()), nil
	}
	x.chain = digest([]any{pin, x.trace.Scenario, inputs})
	state, err := Start(p, "simulation-"+x.chain, inputs, Record{"assign": true}, 0)
	if err != nil {
		var issues InputIssues
		if errors.As(err, &issues) {
			x.trace.InputIssues = issues
		}
		return x.stop("invalid", err.Error()), nil
	}
	return x.run(ctx, state)
}

func (x *replay) stop(status, reason string) SimulationTrace {
	if len(reason) > 4096 {
		reason = reason[:4096] + "…"
	}
	x.trace.Status, x.trace.Reason = status, reason
	return x.trace
}

func (x *replay) add(step SimulationStep) {
	if x.remaining <= 0 || len(x.trace.Steps) >= maxSimulationSteps {
		x.remaining = 0
		return
	}
	x.remaining -= len(canonical(step))
	if x.remaining > 0 {
		x.trace.Steps = append(x.trace.Steps, step)
	}
}

func (x *replay) run(ctx context.Context, state RunState) (SimulationTrace, error) {
	var in RecordedInput
	count := 0
	for turn := 1; turn <= maxSimulationTurns; turn++ {
		if err := ctx.Err(); err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return x.stop("limit", "Simulation time limit reached"), nil
			}
			return SimulationTrace{}, err
		}
		in.Sequence, in.Now = int64(turn), int64(turn)
		d := decide(x.plan, state, in, true)
		state = d.State
		x.project(d)
		if x.remaining <= 0 {
			break
		}
		if len(state.Failures) > 0 {
			path := keys(state.Failures)[0]
			if exit := state.HandlerExits[path]; exit != nil {
				x.add(SimulationStep{Title: "Handler stopped · " + exit.Outcome, Location: exit.Location, Exit: exit})
			}
			return x.stop("invalid", state.Failures[path]), nil
		}
		if state.Outcome != "" {
			if count < len(x.sample.Answers) {
				return SimulationTrace{}, errors.New("extra answers after the end of this example")
			}
			status := state.Outcome
			reason := "Workflow ended · " + status
			switch status {
			case "success":
				reason = "Completed this example"
			case "stopped":
				status, reason = "cancelled", "Simulation cancelled"
			}
			step := SimulationStep{Title: reason, Output: sampleJSON(state.Outputs)}
			if exit := state.Exit; exit != nil {
				x.trace.Exit = exit
				step.Location, step.Exit, step.Output = exit.Location, exit, ""
				if exit.Reason != "" {
					reason = exit.Reason
				}
			}
			x.add(step)
			if x.remaining <= 0 {
				break
			}
			return x.stop(status, reason), nil
		}
		in = RecordedInput{}
		if x.sample.Scenario == cancelExample {
			in.Stop = "cancelled"
			continue
		}
		if d.Yield && len(state.Pending) == 0 {
			continue
		}
		e, req, locations := x.next(state, d.Waits)
		loc := x.plan.Location(e.Path)
		if req == nil {
			reason := "No sample can advance this step"
			if len(d.Waits) > 0 {
				reason += " · " + d.Waits[0].Reason
			}
			return x.stop("unsupported", reason), nil
		}
		if req.Kind == "unsupported" {
			return x.stop("unsupported", "Unsupported sample result · "+req.Result), nil
		}
		a := x.example(e, req, loc)
		if count < len(x.sample.Answers) {
			if req.Kind == "event" && a.Value != x.sample.Answers[count].Value {
				// A changed event sequence no longer has the example's
				// assumptions about later service observations.
				x.manualEvents = true
			}
			a = x.sample.Answers[count]
			if a.Key != req.Key {
				return SimulationTrace{}, errors.New("stale sample answer – replay from the changed step")
			}
		}
		count++
		if a.Value == "" {
			x.trace.Pending = req.Key
			if count < len(x.sample.Answers) {
				return SimulationTrace{}, errors.New("answers after a missing result")
			}
			if req.Kind == "event" {
				return x.stop("waiting", "Waiting for a sample event"), nil
			}
			reason := "Missing sample result · " + req.Name
			if loc.Group != "" {
				reason += " · all branches must reply before joining"
			}
			if e.Name == "ao.merge" {
				reason = "Merge outcome unknown · waiting for sample confirmation"
			}
			return x.stop("unanswered", reason), nil
		}
		next, output, err := x.record(e, req, a)
		if err != nil {
			x.trace.Pending = req.Key
			return x.stop("invalid", "Invalid sample · "+err.Error()), nil
		}
		in = next
		x.chain = digest([]any{x.chain, a})
		title := "Sample reply"
		if req.Kind == "event" {
			title = "Sample event"
			loc = locations[a.Value]
			if a.Value == "ao.mergeEligible" && !x.manualEvents && slices.Contains(x.events, "ao.ciFailure") {
				x.add(SimulationStep{Title: "Sample correction", Detail: "New head · corrected-B"})
			}
		}
		if req.Kind == "confirmation" {
			title = "Sample confirmation"
		}
		x.add(SimulationStep{Location: loc, Title: title, Detail: req.Name, Answer: &a, Output: output})
		if x.remaining <= 0 {
			break
		}
	}
	return x.stop("limit", "Simulation limit reached · shorten the example or reduce repetitions"), nil
}

func (x *replay) project(d Decision) {
	for _, t := range d.Transitions {
		if x.remaining <= 0 {
			return
		}
		loc := x.plan.Location(t.Path)
		switch t.Reason {
		case "true", "false":
			if !x.seen[t.Path] {
				x.add(SimulationStep{Location: loc, Title: "Condition · " + t.Reason})
				x.seen[t.Path] = true
			}
		case "settled":
			for _, n := range x.trace.Graph.Nodes {
				if n.ID == loc.Node && slices.Contains([]string{"parallel", "transform", "wait", "call", "repeat"}, n.Kind) {
					title := "Result"
					if n.Kind == "parallel" {
						title = "All branches joined in declared order"
					}
					x.add(SimulationStep{Location: loc, Title: title, Output: sampleJSON(d.State.Results[t.Path])})
				}
			}
		}
	}
	for _, s := range d.Signals {
		x.add(SimulationStep{Location: x.plan.Location(s.Path), Title: "Would signal", Detail: s.Name, Output: sampleJSON(s.Value)})
	}
	x.pending = slices.DeleteFunc(x.pending, func(e Effect) bool { return d.State.Pending[e.Path].Key != e.Key })
	for _, e := range d.Effects {
		if x.remaining <= 0 {
			return
		}
		x.pending = append(x.pending, e)
		req, loc := x.request(d.State, e)
		x.requests[e.Key] = req
		title := "Would ask"
		if e.Kind == "action" {
			title = "Would request"
		}
		if e.Name == "ao.merge" {
			title = "Would merge"
		}
		x.add(SimulationStep{Location: loc, Title: title, Detail: e.Name, Request: req})
	}
}

func (x *replay) request(state RunState, e Effect) (*SampleRequest, Location) {
	loc := x.plan.Location(e.Path)
	r := x.plan.EffectRole(e)
	req := &SampleRequest{Key: digest([]any{x.chain, e.Workflow, e.Path, e.Key, e.Evidence}), Kind: "confirmation", Name: e.Name, Result: "Receipt", Prompt: e.Prompt, Inputs: map[string]string{}, Origins: x.plan.InputOrigins(e.Path)}
	for k, v := range e.Inputs {
		req.Inputs[k] = sampleJSON(v)
	}
	switch {
	case e.Kind == "human":
		req.Kind, req.Result, req.Choices, req.Required = "decision", "Decision", e.Choices, e.RequireNotes
		req.Guidance = x.plan.ExplainDecision(state, e)
	case e.TaskAgent():
		if x.conversations == nil {
			x.conversations = map[string]*SampleRequest{}
		}
		scope, basis := e.Resource, e.ConversationBasis
		if e.Session == "fresh" {
			scope, basis = e.Key, "assignment"
		}
		conv := &Conversation{Policy: e.Session, Basis: basis, Scope: fmt.Sprintf("Conversation %d", len(x.conversations)+1), State: "new"}
		if prior := x.conversations[scope]; prior != nil {
			conv.Scope, conv.State, conv.Previous = prior.Conversation.Scope, "continued", prior.Key
		}
		req.Attempt = e.Attempt
		if x.plan.PanelMember(e) {
			req.ReviewRound = x.reviewPasses
		}
		req.Conversation = conv
		x.conversations[scope] = req
		req.Result, req.Contract = r.Result, r.OutputContract()
		req.Reader = &Reader{Workflow: e.Workflow, Role: e.Name, Template: r.Template, Harness: r.Harness, Model: r.Model, Effort: r.Effort, Instructions: r.Instructions}
		req.Kind = "record"
		if r.output.kind != "record" {
			req.Suggestion = canonical(Record{"value": sampleField(r.output)})
		} else {
			req.Suggestion = canonical(sampleField(r.output))
		}
		if r.review {
			req.Kind = "review"
			req.Suggestion = canonical(sampleReview(e.Name, true))
		}
		if r.Result == "Artifact" {
			req.Kind = "file"
			req.Suggestion = fmt.Sprintf("report-%d.md", len(x.trace.Steps)+1)
		}
	case e.Kind == "action":
		req.Result = x.plan.snapshot.Registry.Actions[e.Name].Result
		if req.Result != "Receipt" && e.Name != "ao.reserveReview" {
			req.Kind = "unsupported"
		}
	case e.Session != "lead":
		req.Kind = "unsupported"
	}
	return req, loc
}

func (x *replay) next(state RunState, waits []Transition) (Effect, *SampleRequest, map[string]Location) {
	// Answer siblings in reverse order. A missing last member stays pending
	// while every other branch finishes, irrespective of the alias used.
	if len(x.pending) > 0 {
		i := len(x.pending) - 1
		if (x.sample.Scenario == missingExample || x.sample.Scenario == missingSourceExample) && len(x.pending) > 1 {
			i--
		}
		e := x.pending[i]
		return e, x.requests[e.Key], nil
	}
	// A chooser may combine a passive wait and multiple active watches.
	// Only bind it to a node if there is one unambiguous destination.
	locations := map[string]Location{}
	offer := func(name string, loc Location) {
		repeatReview := name == "ao.reviewTarget" && x.sample.Scenario == correctionsExample && x.reviewPasses == 1
		if name == "" || slices.Contains(x.events, name) && !repeatReview {
			return
		}
		if _, shared := locations[name]; shared {
			loc = Location{}
		}
		locations[name] = loc
	}
	for _, w := range waits {
		name, ok := strings.CutPrefix(w.Reason, "awaiting ")
		if ok && x.plan.Observes(name) {
			offer(name, x.plan.Location(w.Path))
		}
	}
	for path, w := range state.Watches {
		if w.Exit == 0 {
			loc := x.plan.Location(path)
			offer(loc.Event, loc)
		}
	}
	choices := keys(locations)
	if len(choices) == 0 {
		return Effect{}, nil, nil
	}
	var loc Location
	if len(choices) == 1 {
		loc = locations[choices[0]]
	}
	req := &SampleRequest{Key: digest([]any{x.chain, state.Sequence, choices}), Kind: "event", Result: "Event", Name: "Workflow event", Choices: choices}
	x.add(SimulationStep{Title: "Waiting for event", Location: loc, Request: req})
	return Effect{}, req, locations
}
