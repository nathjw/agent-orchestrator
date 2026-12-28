package workflow

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type InputVersion struct {
	Input   string `json:"input"`
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

type StepView struct {
	ReviewRound       int                       `json:"reviewRound,omitempty"`
	Conversation      *flow.Conversation        `json:"conversation,omitempty"`
	Origins           map[string]string         `json:"origins,omitempty"`
	InputVersions     []InputVersion            `json:"inputVersions,omitempty"`
	Presented         *domain.PlanningReference `json:"presented,omitempty"`
	Deliverable       string                    `json:"deliverable,omitempty"`
	Guidance          *flow.DecisionGuidance    `json:"guidance,omitempty"`
	AgentSource       string                    `json:"agentSource,omitempty" enum:"linked,independent"`
	RequestedSettings string                    `json:"requestedSettings,omitempty"`

	Workflow       string        `json:"workflow,omitempty"`
	Template       string        `json:"template,omitempty"`
	Receipt        string        `json:"receipt,omitempty" enum:"accepted,failed,unknown,checking,unapplied"`
	ReceiptID      string        `json:"receiptId,omitempty"`
	EffectKey      string        `json:"effectKey,omitempty"`
	Kind           string        `json:"kind,omitempty"`
	Occurrence     string        `json:"occurrence,omitempty"`
	SourceEvidence string        `json:"sourceEvidence,omitempty"`
	Subjects       []RunSubject  `json:"subjects,omitempty"`
	ReviewPass     string        `json:"reviewPass,omitempty"`
	ReviewBatch    string        `json:"reviewBatch,omitempty"`
	AgentRequest   string        `json:"agentRequest,omitempty"`
	ReceivedAt     int64         `json:"receivedAt,omitempty"`
	Superseded     bool          `json:"superseded,omitempty"`
	Report         *ReviewReport `json:"report,omitempty"`
	MergeOutcome   string        `json:"mergeOutcome,omitempty"`
	Control        string        `json:"control,omitempty" enum:"decide,recheck"`

	Plan          *DocumentVersion `json:"plan,omitempty"`
	PlanApproved  bool             `json:"planApproved,omitempty"`
	Location      flow.Location    `json:"location,omitempty"`
	Candidate     *DocumentVersion `json:"candidate,omitempty"`
	Previous      *DocumentVersion `json:"previous,omitempty"`
	Decision      *DecisionView    `json:"decision,omitempty"`
	Received      bool             `json:"received,omitempty"`
	Failed        bool             `json:"failed,omitempty"`
	Request       string           `json:"request,omitempty"`
	AgentSession  string           `json:"agentSession,omitempty"`
	AgentTurn     string           `json:"agentTurn,omitempty"`
	AgentSettings string           `json:"agentSettings,omitempty"`
	Path          string           `json:"path"`
	Name          string           `json:"name"`
	Status        string           `json:"status"`
	Attempt       int              `json:"attempt"`
	Revision      int64            `json:"revision"`
	Key           string           `json:"key,omitempty"`
	Evidence      string           `json:"evidence,omitempty"`
	Choices       []string         `json:"choices,omitempty"`
	RequireNotes  []string         `json:"requireNotes,omitempty"`
	Detail        string           `json:"detail,omitempty"`
	Target        string           `json:"target,omitempty"`
}
type Inspection struct {
	TaskType              domain.TaskType    `json:"taskType,omitempty" enum:"implementation,planning,pr_review"`
	AutoReview            *bool              `json:"autoReview,omitempty"`
	AutoMerge             *bool              `json:"autoMerge,omitempty"`
	Exit                  *flow.ExitEvidence `json:"exit,omitempty"`
	DraftQuestionProvided bool               `json:"draftQuestionProvided,omitempty"`
	DraftQuestion         string             `json:"draftQuestion,omitempty"`

	OlderBefore    int64            `json:"olderBefore,omitempty"`
	Watches        []RunWatch       `json:"watches,omitempty"`
	Snapshot       string           `json:"snapshot"`
	Topology       *flow.Topology   `json:"topology,omitempty"`
	GraphAvailable bool             `json:"graphAvailable"`
	Lifecycle      string           `json:"lifecycle"`
	Epoch          int64            `json:"epoch"`
	CurrentEpoch   bool             `json:"currentEpoch"`
	Problems       []RunProblem     `json:"problems,omitempty"`
	Active         bool             `json:"active"`
	Hold           string           `json:"hold,omitempty"`
	Sequence       int64            `json:"sequence"`
	Item           string           `json:"item,omitempty"`
	Cycle          int64            `json:"cycle,omitempty"`
	Contract       string           `json:"contract,omitempty"`
	Truncated      bool             `json:"truncated,omitempty"`
	Events         []RunEvent       `json:"events,omitempty"`
	Groups         []RunGroup       `json:"groups,omitempty"`
	WaitDetails    []RunWait        `json:"waitDetails,omitempty"`
	Signals        []RunSignal      `json:"signals,omitempty"`
	Reviews        []RecordedReview `json:"reviews,omitempty"`
	PullRequests   []RunPR          `json:"pullRequests,omitempty"`

	WorkflowRef string     `json:"workflowRef,omitempty"`
	Selection   []string   `json:"selection,omitempty"`
	Waits       []string   `json:"waits,omitempty"`
	Milestones  []string   `json:"milestones,omitempty"`
	Run         string     `json:"run"`
	Revision    int64      `json:"revision"`
	Steps       []StepView `json:"steps"`
	Outcome     string     `json:"outcome,omitempty"`
	Blockers    []string   `json:"blockers,omitempty"`
}
type GateInput struct {
	Operation string `json:"operation,omitempty" enum:"recheck"`
	Run       string `json:"run"`
	Revision  int64  `json:"revision"`
	Key       string `json:"key"`
	Evidence  string `json:"evidence"`
	RequestID string `json:"requestId"`
	Choice    string `json:"choice,omitempty"`
	Notes     string `json:"notes,omitempty"`
}

func agentLabel(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

// Read the same effective roster and consent as the native services. A
// failed read must not hide the journal or imply that consent was granted.
func (c *Coordinator) selection(ctx context.Context, root domain.SessionID, settings *Inspection) []string {
	rec, ok, err := c.Store.GetSession(ctx, root)
	if err != nil || !ok {
		return []string{"Task settings unavailable"}
	}
	rows := []string{agentLabel("Lead", string(rec.Harness), rec.Metadata.Model, rec.Metadata.Effort)}
	settings.TaskType = rec.TaskType.WithDefault()
	if settings.TaskType != domain.TaskImplementation {
		return rows
	}
	toggle := func(enabled bool) string {
		if enabled {
			return "on"
		}
		return "off"
	}
	settings.AutoReview = &rec.AutoReviewEnabled
	merge := "unavailable"
	if enabled, err := c.Store.WorkflowMergeSetting(ctx, root); err == nil {
		merge = toggle(enabled)
		settings.AutoMerge = &enabled
	}
	rows = append(rows, "Auto Review "+toggle(rec.AutoReviewEnabled)+" · Auto Merge "+merge)
	// Resolve saved settings through storage only, with no live session hooks.
	reader := core.New(core.Deps{Store: c.Store, Sessions: c.Store, Projects: c.Store})
	roster, err := reader.TaskReviewerSettings(ctx, root)
	if err != nil {
		return append(rows, "Reviewer settings unavailable")
	}
	for i, member := range roster.Reviewers {
		if member.Disabled {
			continue
		}
		label := "Additional reviewer"
		if i == 0 {
			label = "Primary reviewer"
		}
		rows = append(rows, agentLabel(label, string(member.Harness), member.AgentConfig.Model, member.AgentConfig.Effort))
	}
	return rows
}

func (c *Coordinator) InspectRun(ctx context.Context, root domain.SessionID, in *GateInput) (Inspection, error) {
	return c.inspect(ctx, root, in, 0, "")
}

// InspectHistory uses the same ownership, epoch and evidence checks as Run.
// A history page is never a source of actionable gate identities.
func (c *Coordinator) InspectHistory(ctx context.Context, root domain.SessionID, before int64) (Inspection, error) {
	if before < 1 {
		return Inspection{}, ErrStale
	}
	return c.inspect(ctx, root, nil, before, "")
}

// InspectDraft returns the original question only on an explicit operator read
// for the same inactive run. Workflow file pins cannot be reused in another checkout.
func (c *Coordinator) InspectDraft(ctx context.Context, root domain.SessionID, run string) (Inspection, error) {
	if run == "" {
		return Inspection{}, ErrStale
	}
	return c.inspect(ctx, root, nil, 0, run)
}

func (c *Coordinator) inspect(ctx context.Context, root domain.SessionID, in *GateInput, before int64, draftFor string) (Inspection, error) {
	var out Inspection
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return out, ErrStale
	}
	owner, err := c.Store.WorkflowOwner(ctx, root)
	if err != nil {
		return out, err
	}
	if owner.Root != string(root) || owner.Executor != "engine" || owner.RunID == "" {
		return out, ErrStale
	}
	id := Run{Root: root, ID: owner.RunID}
	if in != nil {
		if in.Run != id.ID || len(in.Notes) > 16384 || len(in.RequestID) > 200 {
			return out, ErrStale
		}
		// The control listener authenticates the client, not a named individual.
		control := Coordinator{Store: c.Store, Clock: c.Clock, Human: func(context.Context, Run) (string, error) { return "daemon-control", nil }}
		if in.Operation == "recheck" {
			if in.Choice != "" {
				return out, ErrStale
			}
			if err = c.recheck(ctx, id, *in); err != nil {
				return out, err
			}
		} else if in.Operation != "" {
			return out, ErrStale
		} else if err = control.Decide(ctx, id, Decision{Key: in.Key, RequestID: in.RequestID, Evidence: in.Evidence, Revision: in.Revision, Choice: in.Choice, Notes: in.Notes}); err != nil {
			return out, err
		}
	}
	var settings Inspection
	selection := c.selection(ctx, root, &settings)
	// Decode the immutable graph outside the mutation transaction. Preserve
	// access to receipts even if a newer host cannot compile this snapshot.
	var graph flow.Plan
	var topology *flow.Topology
	if raw, e := c.Store.WorkflowGraph(ctx, owner.Snapshot); e == nil {
		graph = c.inspectionPlans.Load(raw, owner.Snapshot)
		topology = graph.Topology()
		if topology != nil && topology.Root != owner.WorkflowRef {
			return out, ErrStale
		}
		if roles := graph.PanelRoles(); len(roles) > 0 {
			if publisher := graph.Publisher(); publisher.Approved() {
				selection = append(selection, "Approved GitHub publisher · @"+publisher.Login)
			} else {
				selection = append(selection, "No GitHub publisher approved")
			}
			selection = append(selection, "Shared worktree · Reviewers in order · "+strings.Join(roles, " → "))
		} else if route, _ := graph.ImplementationRoute(); route == "ao.reviewBatch" {
			selection = append(selection, "Native review")
		}
	}
	err = c.Store.WorkflowRead(ctx, func(q *gen.Queries) error {
		row, latest, task, err := pinnedRun(ctx, q, root, owner)
		if err != nil {
			return err
		}
		state, err := checkpoint(row)
		if err != nil {
			return err
		}
		out = Inspection{WorkflowRef: owner.WorkflowRef, Selection: selection, Run: id.ID, Revision: row.Revision, Outcome: state.Outcome, Steps: []StepView{}}
		out.Snapshot = row.Snapshot
		out.Topology = topology
		out.GraphAvailable = out.Topology != nil
		out.Active, out.Lifecycle, out.Hold, out.Sequence = row.Active, task.Lifecycle, state.Hold, state.Sequence
		out.Epoch, out.CurrentEpoch = row.Epoch, row.Epoch == task.Epoch
		out.Item, out.Cycle, out.Contract = row.Item, row.Cycle, row.Contract
		if out.CurrentEpoch && before == 0 {
			out.TaskType = settings.TaskType
			out.AutoReview, out.AutoMerge = settings.AutoReview, settings.AutoMerge
		} else {
			out.Selection = nil
		}
		if !row.Active {
			out.Exit = state.Exit
		}
		canRecover := out.GraphAvailable && out.Exit != nil && out.CurrentEpoch && out.Lifecycle == "open" && row.Item == "" && latest.Item == "" && before == 0
		if draftFor != "" && (!canRecover || draftFor != row.ID) {
			return ErrStale
		}
		if canRecover {
			if inputs, readErr := agentInputs(ctx, q, root, state.Inputs); readErr == nil {
				question := graph.TaskPrompt(inputs)
				out.DraftQuestionProvided = strings.TrimSpace(question) != ""
				if draftFor != "" {
					out.DraftQuestion = question
				}
			}
		}

		if err := out.history(ctx, q, graph, state, before); err != nil {
			return err
		}
		if latest.Problem != "" {
			out.Blockers = append(out.Blockers, latest.Problem)
		}
		for _, path := range slices.Sorted(maps.Keys(state.Failures)) {
			problem := state.Failures[path]
			out.Problems = append(out.Problems, RunProblem{Location: graph.Location(path), Reason: problem, Exit: state.HandlerExits[path]})
			out.Blockers = append(out.Blockers, path+" "+problem)
		}
		slices.Sort(out.Blockers)
		var cmds []gen.WorkflowCommand
		// The event journal can overflow independently of the command
		// history. Only missing commands can hide earlier reservations.
		partialCommands := before > 0
		if before > 0 {
			if len(out.Events) == 0 {
				return nil
			}
			cmds, err = q.WorkflowPageCommands(ctx, gen.WorkflowPageCommandsParams{Run: id.ID, FirstRevision: out.Events[0].Revision, BeforeRevision: before})
		} else {
			cmds, err = q.WorkflowInspectionCommands(ctx, gen.WorkflowInspectionCommandsParams{Run: id.ID, WindowSize: historyWindow + 1})
			// A fan-out can fill the command window sooner than the journal.
			// Include the full boundary revision when paging backwards.
			n := len(cmds)
			historical := func(c gen.WorkflowCommand) bool { return c.Status == "settled" || c.Status == "retired" }
			cmds = recentRows(&out, cmds, historical)
			partialCommands = len(cmds) < n
			if partialCommands {
				for _, cmd := range cmds {
					if historical(cmd) {
						out.OlderBefore = max(out.OlderBefore, cmd.Revision+1)
						break
					}
				}
			}
		}
		if err != nil {
			return err
		}
		agents, err := inspectionAgents(ctx, q, row.Root, cmds)
		if err != nil {
			return err
		}
		if state.Hold != "" {
			out.Blockers = append(out.Blockers, state.Hold)
		}
		raw, err := q.WorkflowStatus(ctx, row.ID)
		if err != nil {
			return err
		}
		var waits []flow.Transition
		if err = json.Unmarshal([]byte(raw), &waits); err != nil {
			return err
		}
		for _, w := range waits {
			if w.Reason == flow.MergeIntervention {
				out.Blockers = append(out.Blockers, flow.MergeInterventionAction)
			}
			if w.Reason != "" && w.Reason != "unsettled" && w.Reason != "awaiting_response" && !slices.Contains(out.Waits, w.Reason) {
				out.Waits = append(out.Waits, w.Reason)
			}
		}
		prs, err := q.ListPRsBySession(ctx, root)
		if err != nil {
			return err
		}
		heads := prHeads(prs)
		rounds := newReviewRounds(partialCommands)
		versions := map[string]int64{}
		for _, cmd := range cmds {
			e, err := request(cmd)
			if err != nil {
				return err
			}
			step := StepView{
				ReviewRound: rounds.observe(e, state), EffectKey: e.Key, Kind: e.Kind, Occurrence: e.Occurrence, SourceEvidence: e.SourceEvidence,
				Subjects: subjects(state, e.Subjects), ReviewPass: cmd.ReviewPass, AgentRequest: cmd.AgentRequest,
				Superseded: cmd.Superseded, Location: graph.Location(e.Path), Path: e.Path, Name: e.Name,
				Attempt: e.Attempt, Revision: cmd.Revision, Status: cmd.Status,
			}
			if e.TaskAgent() || e.Name == "ao.present" || e.Session == "lead" || e.Kind == "human" && step.Status == "gate" {
				step.Origins = graph.InputOrigins(e.Path)
				for _, k := range slices.Sorted(maps.Keys(e.Inputs)) {
					if e.Kind == "human" {
						if _, pin := e.Inputs[k].(flow.Ref); !pin || k != "candidate" && k != "previous" {
							continue
						}
					}
					refs := flow.Effect{Inputs: flow.Record{k: e.Inputs[k]}}.AssignedArtifacts()
					for _, ref := range slices.Sorted(maps.Keys(refs)) {
						if _, ok := versions[ref]; !ok {
							meta, err := q.WorkflowPinMetadata(ctx, gen.WorkflowPinMetadataParams{RunID: id.ID, Ref: ref})
							if err == nil && checkPin(ref, meta) == nil {
								versions[ref] = meta.Version
							}
						}
						step.InputVersions = append(step.InputVersions, InputVersion{Input: k, ID: ref, Version: versions[ref]})
					}
				}
			}
			if e.Name == "ao.present" {
				step.Deliverable = graph.PresentationPort()
				if pin, ok := e.Inputs["file"].(flow.Ref); ok && pin.Kind == "Artifact" {
					step.Presented, _ = presentation(ctx, q, id, row.Epoch, e.Key, pin.ID)
				}
			}
			if e.TaskAgent() {
				r := graph.EffectRole(e)
				step.Conversation = inspectConversation(id, e, cmd, agents[cmd.AgentRequest])
				step.Workflow, step.Template = e.Workflow, r.Template
				if r.Owner != "" && r.Owner == e.Workflow {
					step.AgentSource = "independent"
					if r.Template != "" {
						step.AgentSource = "linked"
					}
					step.RequestedSettings = agentLabel(r.Harness, r.Model, r.Effort)
				}
				if cmd.AgentRequest != "" {
					w := agents[cmd.AgentRequest]
					step.AgentSession, step.AgentTurn = w.TargetSessionID, w.TargetTurnID
					if w.TargetSessionID != "" && r.Agent != nil {
						step.AgentSettings = agentLabel(r.Harness, r.Agent.Model, r.Agent.Effort)
					}
					if cmd.Status == "claimed" && w.Phase != "" {
						step.Status = w.Phase
					}
				}
			}
			if cmd.Superseded && cmd.Status != "inspection" && cmd.Status != "checking" {
				step.Status = "superseded"
			}
			if step.Status == "inspection" && !out.CurrentEpoch {
				step.Status = "unknown"
			}
			if step.Status == "inspection" {
				step.Control = "recheck"
				step.Key, step.Evidence = e.Key, inspectionEvidence(cmd)
				// Preserve the immutable request identity for lookup without
				// copying prompt text, input files or report payloads into diagnostics.
				original := e
				original.Prompt, original.Inputs = "", nil
				b, _ := json.MarshalIndent(original, "", "  ")
				step.Request = string(b)
				step.Detail = "Acceptance is unknown. Inspect the original request before taking action."
				// An unresolved POST has a command receipt but no reducer reply.
				// Only surface known, credential-free publisher diagnostics.
				var pending flow.Response
				if e.Name == "ao.submitReview" && decode(cmd.Receipt, &pending) == nil {
					for _, reason := range []error{domain.ErrPublisherChanged, domain.ErrPublisherMissing, domain.ErrPublisherUnavailable, domain.ErrPublisherVerification} {
						if pending.Failure == reason.Error() {
							out.Blockers = append(out.Blockers, reason.Error())
						}
					}
				}
			}
			if pin, ok := e.Inputs["plan"].(flow.Ref); e.Name == "task.lead" && ok && pin.Kind == "Artifact" {
				if content, readErr := readPin(ctx, q, id.ID, pin.ID); readErr == nil {
					step.Plan = &DocumentVersion{pin.ID, string(content)}
					decisions, err := q.WorkflowInspectionDecisions(ctx, gen.WorkflowInspectionDecisionsParams{RunID: id.ID, Revision: cmd.Revision})
					if err != nil {
						return err
					}
					step.PlanApproved, err = matchingApproval(decisions, state, pin)
					if err != nil {
						return err
					}
				} else {
					out.Blockers = append(out.Blockers, readErr.Error())
				}
			}
			if e.Kind == "human" && e.Prompt != "" {
				step.Name = e.Prompt
			}
			if f, ok := state.Facts[e.Occurrence]; ok && e.Name != "ao.merge" && (e.Kind != "human" || f.Name != "ao.prOpened") {
				step.Target = strings.TrimSpace(f.Check.PRURL + " " + f.Check.HeadSHA)
			}
			// Batches have no single check target, and later snapshots may
			// have retired the original feedback fact. Keep the command's
			// pinned heads visible instead of consulting today's PRs.
			if step.Target == "" {
				var targets []string
				for _, sub := range e.Subjects {
					if url, ok := strings.CutPrefix(sub.Scope, "pr/"); ok {
						targets = append(targets, url+" "+sub.Identity)
					}
				}
				step.Target = strings.Join(targets, ", ")
			}
			if e.Kind == "human" {
				step.Decision = decisionReceipt(cmd, e, state)
				for _, k := range []string{"candidate", "previous"} {
					dest := &step.Candidate
					if k == "previous" {
						dest = &step.Previous
					}
					if ref, ok := e.Inputs[k].(flow.Ref); ok && ref.Kind == "Artifact" {
						content, err := readPin(ctx, q, id.ID, ref.ID)
						if err != nil {
							out.Blockers = append(out.Blockers, err.Error())
							step.Status = "missing evidence"
							continue
						}
						*dest = &DocumentVersion{ref.ID, string(content)}
					}
				}
			}
			if e.Kind == "human" && (!e.MatchesEvidence() || !state.GateSourceCurrent(e) || checkHeads(heads, e.Subjects) != nil) {
				step.Superseded = true
				if step.Status == "gate" {
					step.Status = "stale"
					out.Blockers = append(out.Blockers, "Gate evidence changed. Wait for updated evidence before deciding.")
				}
			}
			if step.Status == "gate" && (!out.GraphAvailable || !out.CurrentEpoch || allowed(ctx, q, row, state, e, c.now()) != nil) {
				step.Status = "blocked"
			}
			if step.Status == "gate" {
				step.Control = "decide"
				step.Key, step.Evidence, step.Choices, step.RequireNotes = e.Key, e.Evidence, e.Choices, e.RequireNotes
				evidence := map[string]any{}
				for k, v := range e.Inputs {
					if k == "candidate" && step.Candidate != nil || k == "previous" && step.Previous != nil {
						continue
					}
					evidence[k] = v
					if ref, ok := v.(flow.Ref); ok && ref.Kind == "Artifact" {
						content, err := readPin(ctx, q, id.ID, ref.ID)
						if err != nil {
							step.Status = "missing evidence"
							step.Control, step.Key, step.Evidence = "", "", ""
							step.Choices, step.RequireNotes = nil, nil
							out.Blockers = append(out.Blockers, err.Error())
							delete(evidence, k)
							continue
						}
						evidence[k] = map[string]string{"version": ref.ID, "content": string(content)}
					}
				}
				if step.Control == "decide" {
					step.Guidance = graph.ExplainDecision(state, e)
				}
				if len(evidence) > 0 {
					b, _ := json.MarshalIndent(evidence, "", "  ")
					step.Detail = string(b)
				}
			} else if reply, ok := state.Replies[e.Key]; ok {
				value, settled := state.Results[e.Path]
				step.ReceivedAt = reply.Received
				if ref, ok := reply.Result.(flow.Ref); ok && ref.Kind == "Receipt" {
					step.ReceiptID = ref.ID
				}
				settled = settled && reflect.DeepEqual(value, reply.Result) && !state.ReaderTimeouts[e.Key]
				step.Received = settled && step.Status == "settled" && reply.Failure == ""
				step.Failed = reply.Failure != "" || state.Failures[e.Path] != ""
				if reply.Failure != "" {
					step.Detail = reply.Failure
				} else if e.TaskAgent() || e.Kind == "human" || e.Name == "ao.present" {
					value := reply.Result
					if e.Name == "ao.present" {
						value = e.Inputs["file"]
					}
					if ref, ok := value.(flow.Ref); ok && ref.Kind == "Artifact" {
						b, err := readPin(ctx, q, id.ID, ref.ID)
						if err != nil {
							out.Blockers = append(out.Blockers, err.Error())
							step.Detail = err.Error()
						} else {
							step.Detail = string(b)
						}
					} else {
						b, _ := json.MarshalIndent(value, "", "  ")
						step.Detail = string(b)
					}
				}
			}
			receipt := step.recordedReceipt(cmd)
			if e.Name == "ao.merge" {
				// Never display legacy provider error text. Only the typed
				// outcome is safe, including after positive reconciliation.
				if receipt.Merge != nil {
					step.MergeOutcome = string(receipt.Merge.Outcome)
				}
				if m := receipt.Merge; m != nil && m.Outcome != flow.MergeAccepted {
					step.Detail = m.Reason
					if m.At > 0 {
						step.Detail += " (" + time.UnixMilli(m.At).UTC().Format(time.RFC3339) + ")"
					}
				} else if receipt.Failure != "" || step.Status == "inspection" || step.Status == "checking" {
					step.Detail = "Original merge response unavailable"
				}
				if cmd.Status == "inspection" || cmd.Status == "checking" {
					step.Detail += ". No confirmed merge for this PR and head. " + flow.MergeLookupAction
					out.Blockers = append(out.Blockers, flow.MergeUnconfirmed+". "+flow.MergeLookupAction)
				} else if receipt.Merge != nil && receipt.Merge.Outcome == flow.MergeUnknown && receipt.Failure == "" && cmd.Status == "settled" {
					step.Detail += ". Merge confirmed on the original head."
				}
			}
			step.review(e, state)
			if before > 0 || latest.ObsoleteAgents {
				step.Control, step.Key, step.Evidence = "", "", ""
				step.Choices, step.RequireNotes = nil, nil
			}
			out.Steps = append(out.Steps, step)
		}
		out.currentWaits(graph, state, waits)
		if out.GraphAvailable {
			for _, path := range slices.Sorted(maps.Keys(state.Watches)) {
				w := state.Watches[path]
				out.Watches = append(out.Watches, RunWatch{Location: graph.Location(path), Baseline: w.Baseline, Cursor: w.Cursor, Exit: w.Exit})
			}
			out.groups(graph, state)
		}
		if err := out.reviewEvidence(ctx, q, root, state, prs); err != nil {
			return err
		}
		if before > 0 {
			return nil
		}
		return out.signals(ctx, q, graph, state)
	})
	return out, err
}

func (out *Inspection) signals(ctx context.Context, q *gen.Queries, graph flow.Plan, state flow.RunState) error {
	signals, err := q.WorkflowInspectionSignals(ctx, gen.WorkflowInspectionSignalsParams{Run: out.Run, WindowSize: historyWindow + 1})
	if err != nil {
		return err
	}
	signals = recentRows(out, signals, func(s gen.WorkflowSignal) bool { return !s.Offered && s.Receipt == "" })
	for _, sig := range signals {
		v := RunSignal{Key: sig.SignalKey, Name: sig.Name, Revision: sig.Revision, Offered: sig.Offered, Consumed: sig.Receipt != ""}
		var evidence flow.Signal
		if decode(sig.Evidence, &evidence) == nil && evidence.Key == sig.SignalKey {
			v.Location = graph.Location(evidence.Path)
			v.Sequence = evidence.Sequence
			v.Occurrence = evidence.Occurrence
			v.Subjects = subjects(state, evidence.Subjects)
		}
		out.Signals = append(out.Signals, v)
		if !slices.Contains(out.Milestones, sig.Name) {
			out.Milestones = append(out.Milestones, sig.Name)
		}
	}
	if out.Item != "" {
		// Only one signal per run can have a delivery receipt. Show it
		// at its emission revision, even after the offer is consumed.
		for _, sig := range signals {
			if sig.Receipt == "" {
				continue
			}
			i := sort.Search(len(out.Steps), func(i int) bool { return out.Steps[i].Revision > sig.Revision })
			out.Steps = slices.Insert(out.Steps, i, StepView{
				Path: "$/signal/" + sig.Name, Name: sig.Name, Revision: sig.Revision,
				Status: "delivered", Attempt: 1,
			})
			break
		}
	}

	return nil
}

// The queries return one extra historical row plus every open row in
// revision order. Drop only the oldest historical row on overflow.
func recentRows[T any](out *Inspection, rows []T, historical func(T) bool) []T {
	remaining := historyWindow
	for i, row := range slices.Backward(rows) {
		if historical(row) {
			remaining--
			if remaining < 0 {
				out.Truncated = true
				return slices.Delete(rows, i, i+1)
			}
		}
	}
	return rows
}

func pinnedRun(ctx context.Context, q *gen.Queries, root domain.SessionID, owner gen.WorkflowOwner) (row gen.WorkflowRun, latest gen.WorkflowOwner, task gen.TaskWorkflow, err error) {
	row, err = q.GetWorkflowRun(ctx, owner.RunID)
	if err != nil {
		return row, latest, task, err
	}
	latest, err = q.WorkflowOwner(ctx, root)
	if err != nil {
		return row, latest, task, err
	}
	task, err = q.GetTaskWorkflow(ctx, root)
	if err != nil {
		return row, latest, task, err
	}
	if latest.RunID != row.ID || latest.Root != row.Root || latest.Executor != "engine" ||
		latest.Snapshot != owner.Snapshot || latest.WorkflowRef != owner.WorkflowRef ||
		row.Executor != "engine" || row.Root != string(root) || row.Snapshot != owner.Snapshot ||
		task.TaskID != row.Root || row.Epoch > task.Epoch || row.Active && row.Epoch != task.Epoch {
		return row, latest, task, ErrStale
	}

	return row, latest, task, nil
}
