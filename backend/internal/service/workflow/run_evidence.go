package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

const historyWindow = 128

// Only immutable plans are shared between polls. Re-read storage even on a
// hit so removal or corruption cannot be masked by an earlier compilation.
type inspectionCache struct {
	sync.Mutex
	entries []inspectionPlan
}
type inspectionPlan struct {
	digest, checksum string
	plan             flow.Plan
}

func (cache *inspectionCache) load(raw, digest string) flow.Plan {
	checksum := hash([]byte(raw))
	cache.Lock()
	defer cache.Unlock()
	for _, entry := range cache.entries {
		if entry.digest == digest && entry.checksum == checksum {
			return entry.plan
		}
	}
	plan, err := flow.Recompile(raw, digest)
	if err != nil {
		plan = flow.Plan{}
	}
	if len(cache.entries) == 8 {
		cache.entries = slices.Delete(cache.entries, 0, 1)
	}
	cache.entries = append(cache.entries, inspectionPlan{digest, checksum, plan})
	return plan
}

// A revision is the durable journal order. Multiple continuation revisions
// can share a recorded input sequence and time.
type RunEvent struct {
	Revision     int64            `json:"revision"`
	Sequence     int64            `json:"sequence,omitempty"`
	Recorded     int64            `json:"recorded,omitempty"`
	Observations []RunObservation `json:"observations,omitempty"`
	Changes      []RunChange      `json:"changes,omitempty"`
}
type RunWatch struct {
	Location flow.Location `json:"location"`
	Baseline int64         `json:"baseline"`
	Cursor   int64         `json:"cursor"`
	Exit     int64         `json:"exit,omitempty"`
}
type RunProblem struct {
	Location flow.Location `json:"location,omitempty"`
	Reason   string        `json:"reason"`
}
type RunObservation struct {
	Key      string       `json:"key"`
	Event    string       `json:"event"`
	State    string       `json:"state" enum:"ready,blocked,failed,unknown"`
	Evidence string       `json:"evidence,omitempty"`
	PR       string       `json:"pr,omitempty"`
	Head     string       `json:"head,omitempty"`
	Base     string       `json:"base,omitempty"`
	Subjects []RunSubject `json:"subjects,omitempty"`
}
type RunChange struct {
	Location flow.Location `json:"location,omitempty"`
	Kind     string        `json:"kind"`
	Key      string        `json:"key,omitempty"`
}
type RunWait struct {
	Location flow.Location `json:"location,omitempty"`
	Key      string        `json:"key,omitempty"`
	State    string        `json:"state" enum:"waiting,blocked,failed,unknown,response,decision,receipt,hold"`
	Reason   string        `json:"reason,omitempty"`
	Evidence string        `json:"evidence,omitempty"`
	Sequence int64         `json:"sequence,omitempty"`
	Subjects []RunSubject  `json:"subjects,omitempty"`
}
type RunSubject struct {
	Scope      string `json:"scope"`
	Version    int64  `json:"version"`
	Identity   string `json:"identity"`
	PR         string `json:"pr,omitempty"`
	Head       string `json:"head,omitempty"`
	Base       string `json:"base,omitempty"`
	Superseded bool   `json:"superseded,omitempty"`
}
type RunSignal struct {
	Key        string        `json:"key"`
	Name       string        `json:"name"`
	Revision   int64         `json:"revision"`
	Sequence   int64         `json:"sequence,omitempty"`
	Location   flow.Location `json:"location,omitempty"`
	Occurrence string        `json:"occurrence,omitempty"`
	Subjects   []RunSubject  `json:"subjects,omitempty"`
	Offered    bool          `json:"offered"`
	Consumed   bool          `json:"consumed"`
}
type RunGroup struct {
	ID          string        `json:"id"`
	Location    flow.Location `json:"location"`
	Members     []string      `json:"members"`
	Completed   []string      `json:"completed,omitempty"`
	Outstanding []string      `json:"outstanding,omitempty"`
	Superseded  bool          `json:"superseded,omitempty"`
	Joined      bool          `json:"joined"`
}

func subjects(s flow.RunState, list []flow.Subject) []RunSubject {
	var out []RunSubject
	for _, sub := range list {
		v := RunSubject{Scope: sub.Scope, Version: sub.Version, Identity: sub.Identity}
		if now, ok := s.Subjects[sub.Scope]; ok && now != sub {
			v.Superseded = true
		}
		if url, ok := strings.CutPrefix(sub.Scope, "pr/"); ok {
			v.PR = url
			if sub.Identity != "unknown" && sub.Identity != "removed" {
				v.Head = strings.TrimPrefix(sub.Identity, "closed/")
			}
		} else if url, ok := strings.CutPrefix(sub.Scope, "pr-base/"); ok {
			v.PR = url
			v.Base = sub.Identity
		}
		out = append(out, v)
	}
	return out
}

func (out *Inspection) history(ctx context.Context, q *gen.Queries, p flow.Plan, s flow.RunState, before int64) error {
	if before == 0 {
		before = out.Revision + 1
	}
	rows, err := q.WorkflowInspectionHistory(ctx, gen.WorkflowInspectionHistoryParams{RunID: out.Run, BeforeRevision: before, WindowSize: historyWindow + 1})
	if err != nil {
		return err
	}
	if len(rows) > historyWindow {
		out.Truncated = true
		rows = rows[:historyWindow]
		out.OlderBefore = rows[len(rows)-1].Revision
	}
	for _, row := range slices.Backward(rows) {
		event := RunEvent{Revision: row.Revision, Recorded: row.Recorded}
		// Gob skips the unselected payload fields. Rebuild only the
		// occurrence identity from the recorded name and subjects.
		var in struct {
			Sequence int64
			Facts    []struct {
				Name, Occurrence string
				Check            flow.Check
				Subjects         []flow.Subject
			}
		}
		if decode(row.Evidence, &in) == nil {
			event.Sequence = in.Sequence
			for _, f := range in.Facts {
				fact := flow.Fact{Name: f.Name, Occurrence: f.Occurrence, Subjects: f.Subjects}
				event.Observations = append(event.Observations, RunObservation{
					Key: fact.Key(), Event: f.Name, State: string(f.Check.State), Evidence: f.Check.Evidence,
					PR: link(f.Check.PRURL), Head: f.Check.HeadSHA, Base: f.Check.BaseSHA, Subjects: subjects(s, f.Subjects),
				})
			}
		}
		var changes []flow.Transition
		if err = json.Unmarshal([]byte(row.Transitions), &changes); err != nil {
			return err
		}
		for _, t := range changes {
			kind := t.Reason
			switch kind {
			case "requested", "accepted", "settled", "retry", "not_accepted", "reused", "emitted", "handled", "wait_superseded", "superseded", "invalidated", "timeout", "drained", "retired_unsent", "cancelled", "offer_rechecked", "success", "rejected", "insufficient", "exhausted":
			default:
				kind = "blocked"
				if t.Path == "$" && out.Outcome == "stopped" {
					kind = "stopped"
				}
			}
			event.Changes = append(event.Changes, RunChange{Location: p.Location(t.Path), Kind: kind, Key: t.Key})
		}
		out.Events = append(out.Events, event)
	}
	return nil
}

func (out *Inspection) currentWaits(p flow.Plan, s flow.RunState, waits []flow.Transition) {
	commands := map[string]string{}
	for _, step := range out.Steps {
		commands[step.EffectKey] = step.Status
	}
	for _, w := range waits {
		v := RunWait{Location: p.Location(w.Path), Key: w.Key, Reason: w.Reason, State: "waiting"}
		occurrence := v.Location.Occurrence
		if occurrence == "" {
			occurrence = w.Key
		}
		if f, ok := s.Facts[occurrence]; ok {
			v.Evidence = f.Check.Evidence
			v.Sequence = f.Sequence
			v.Subjects = subjects(s, f.Subjects)
			if !f.Check.OK() && f.Check.State != "" && w.Reason != "unsettled" {
				v.State = string(f.Check.State)
			}
		}
		switch {
		case w.Path == "$" && s.Hold != "":
			v.State = "hold"
		case s.Failures[w.Path] != "":
			v.State = "failed"
		case w.Reason == "awaiting_response":
			v.State = "response"
			switch commands[w.Key] {
			case "gate":
				v.State = "decision"
			case "inspection", "checking", "unknown":
				v.State = "receipt"
			case "stale", "blocked", "missing evidence":
				v.State = "blocked"
			}
		}
		out.WaitDetails = append(out.WaitDetails, v)
	}
}

// Frames are created on entry to a split. Results are recorded only after
// validation, independently of turn completion or the recent history window.
func (out *Inspection) groups(p flow.Plan, s flow.RunState) {
	members := map[string][]string{}
	for _, node := range out.Topology.Nodes {
		if node.Arm == "branch" {
			members[node.Parent] = append(members[node.Parent], node.Binding)
		}
	}
	visible := map[string]bool{}
	for _, step := range out.Steps {
		visible[step.Location.Group] = true
	}
	for _, wait := range out.WaitDetails {
		visible[wait.Location.Group] = true
	}
	for _, path := range slices.Sorted(maps.Keys(s.Frames)) {
		loc := p.Location(path)
		names := members[loc.Node]
		if len(names) == 0 {
			continue
		}
		if len(out.Groups) >= historyWindow && !visible[path] {
			out.Truncated = true
			continue
		}
		g := RunGroup{ID: path, Location: loc, Members: names}
		_, g.Joined = s.Results[path]
		if loc.Occurrence != "" {
			obs, recorded := s.Facts[loc.Occurrence]
			g.Superseded = !recorded || (!g.Joined && obs.OpenedHeadRetired(s.Subjects))
		}
		for _, name := range names {
			if _, ok := s.Results[path+"/"+name]; ok {
				g.Completed = append(g.Completed, name)
			} else if !g.Superseded && out.Active {
				g.Outstanding = append(g.Outstanding, name)
			}
		}
		out.Groups = append(out.Groups, g)
	}
}

func inspectionAgents(ctx context.Context, q *gen.Queries, root string, cmds []gen.WorkflowCommand) (map[string]gen.WorkflowInspectionAgentsRow, error) {
	ids := []string{}
	for _, cmd := range cmds {
		if cmd.AgentRequest != "" {
			ids = append(ids, cmd.AgentRequest)
		}
	}
	out := map[string]gen.WorkflowInspectionAgentsRow{}
	if len(ids) == 0 {
		return out, nil
	}
	raw, _ := json.Marshal(ids)
	rows, err := q.WorkflowInspectionAgents(ctx, gen.WorkflowInspectionAgentsParams{Root: sql.NullString{String: root, Valid: true}, Requests: string(raw)})
	for _, row := range rows {
		out[row.ID] = row
	}
	return out, err
}

// A receiver may report after a stop, timeout or superseding observation.
// A command receipt alone cannot establish a successful reducer result.
func (step *StepView) recordedReceipt(cmd gen.WorkflowCommand) flow.Response {
	var receipt flow.Response
	valid := len(cmd.Receipt) > 0 && decode(cmd.Receipt, &receipt) == nil && receipt.Key == cmd.EffectKey
	if valid {
		step.ReceivedAt = receipt.Received
	} else {
		receipt = flow.Response{}
	}
	switch {
	case cmd.Status == "checking":
		step.Receipt = "checking"
	case cmd.Status == "inspection" || cmd.Status == "claimed" && valid:
		step.Receipt = "unknown"
	case valid && receipt.Failure != "":
		step.Receipt = "failed"
	case step.Received:
		step.Receipt = "accepted"
	case valid:
		step.Receipt = "unapplied"
	}
	return receipt
}
