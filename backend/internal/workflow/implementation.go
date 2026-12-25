package workflow

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ImplementationRoute verifies the expanded graph, including nested calls.
// The compiler already rejects competing watches and duplicate writers.
func (p Plan) ImplementationRoute() (string, error) {
	return p.ReviewRoute(nil)
}

// ReviewRoute also checks the declared readers against the approved roster
// before a caller can reserve a pass.
func (p Plan) ReviewRoute(roles []string) (string, error) {
	var route string
	var visit func(*program) error
	var walk func([]*node) error
	walk = func(nodes []*node) error {
		for _, n := range nodes {
			if n.child != nil {
				if err := visit(n.child); err != nil {
					return err
				}
			}
			if err := walk(n.body); err != nil {
				return err
			}
			if err := walk(n.other); err != nil {
				return err
			}
		}
		return nil
	}
	visit = func(fn *program) error {
		for _, h := range fn.handlers {
			switch h.event {
			case "ao.reviewBatch":
				if len(h.steps) != 1 || h.steps[0].name != "ao.requestNativeReview" {
					return fmt.Errorf("incomplete native review route")
				}
				route = h.event
			case "ao.reviewTarget":
				if err := reviewEffects(h.steps); err != nil {
					return err
				}
				if roles != nil && !slices.Equal(roles, p.panel) {
					return fmt.Errorf("incompatible review roster")
				}
				route = h.event
			}
			if err := walk(h.steps); err != nil {
				return err
			}
		}
		return walk(fn.steps)
	}
	if p.root == nil {
		return "", fmt.Errorf("missing plan")
	}
	if err := visit(p.root); err != nil {
		return "", err
	}
	if route == "" {
		return "", fmt.Errorf("missing review route")
	}
	return route, nil
}

// Pure preparation cannot reserve, vote or publish. The remaining effects
// must form one pass, one panel invocation and one guarded submission.
func reviewEffects(steps []*node) error {
	var effects []*node
	for _, step := range steps {
		if step.kind != "transform" {
			effects = append(effects, step)
		}
	}
	if len(effects) != 3 || effects[0].kind != "action" || effects[0].name != "ao.reserveReview" || effects[1].kind != "call" || effects[2].kind != "action" || effects[2].name != "ao.submitReview" {
		return fmt.Errorf("expected reserveReview, a panel call and submitReview")
	}
	if e := effects[1].inputs["pr"]; e == nil || !slices.Equal(e.path, []string{effects[0].id}) {
		return fmt.Errorf("review panel requires reserved pr")
	}
	if !slices.Equal(effects[2].inputs["pr"].path, []string{effects[0].id}) || !slices.Equal(effects[2].inputs["report"].path, []string{effects[1].id, "report"}) {
		return fmt.Errorf("submit the reserved pr and panel report")
	}
	return nil
}

var contracts = sync.OnceValue(ImplementationRegistry)

// Evidence creates an opaque reference. Only service-owned facts carry these
// identities. The payload (e.g. CI log or PR body) stays in its source store.
func Evidence(event string, check Check, occurrence string, subjects ...Subject) Fact {
	f := Fact{Name: event, Check: check, Occurrence: occurrence, Subjects: subjects}
	if check.OK() {
		f.Value = Ref{Kind: contracts().Facts[event].Result, ID: f.Key()}
	}
	return f
}

func Identity(values ...any) string { return digest(values) }

// Revision advances only when the observation changes. Replaying the same
// sample or receiving another event for this head must not invalidate work.
func Revision(prev map[string]Subject, scope, identity string) Subject {
	s := prev[scope]
	if s.Identity != identity || s.Version == 0 {
		s = Subject{scope, s.Version + 1, identity}
	}
	return s
}

func HeadSubject(prev map[string]Subject, url, sha string) Subject {
	if sha == "" {
		sha = "unknown"
	}
	return Revision(prev, "pr/"+url, sha)
}

func Opened(cycle Subject, url, head, base string) Fact {
	repository, _, _ := strings.Cut(strings.TrimPrefix(url, "https://github.com/"), "/pull/")
	return Fact{Name: "ao.prOpened", Check: Check{State: Ready, Reason: "tracked", PRURL: url, HeadSHA: head, BaseSHA: base}, Occurrence: url, Subjects: []Subject{cycle}, Value: Record{"url": url, "repository": repository, "head": head, "base": base}}
}

// Subject is the same versioned identity for delivery and operator decisions.
func (t Target) Subject(prev map[string]Subject) Subject {
	sha := t.HeadSHA
	if t.Terminal {
		sha = "closed/" + sha
	}
	return HeadSubject(prev, t.URL, sha)
}

// A complete set includes merged and closed siblings. Order and transient
// reviewer row identifiers are not part of a delivery proof.
func DeliveryEvidence(prev map[string]Subject, d Delivery) []Fact {
	var heads []Subject
	for _, t := range d.Targets {
		heads = append(heads, t.Subject(prev))
	}
	slices.SortFunc(heads, func(a, b Subject) int { return cmp.Compare(a.Scope, b.Scope) })
	consent := Revision(prev, "merge-consent", Identity(d.Policy.Owner, d.Policy.ItemID, d.Policy.Revision, d.Policy.AutoMerge))
	var out []Fact
	for _, t := range d.Targets {
		check := t.Eligibility
		if check.OK() {
			check.PRURL, check.HeadSHA = t.URL, t.HeadSHA
		}
		f := Evidence("ao.mergeEligible", check, Identity(t.URL, t.HeadSHA, d.Policy.Revision), t.Subject(prev), consent)
		f.Order = t.Order
		out = append(out, f)
	}
	if d.Policy.Owner == Queue {
		event := "ao.readyForHuman"
		if d.Policy.AutoMerge {
			event = "ao.allMerged"
		}
		scope := Revision(prev, "delivery", Identity(d.Policy.ItemID, d.Policy.Revision, heads))
		out = append(out, Evidence(event, d.Assignment, scope.Identity, append(heads, scope)...))
	}
	return out
}

func CompletionEvidence(task domain.TaskWorkflow, check Check) Fact {
	sub := Subject{"task", task.Revision, Identity(task.TaskID, task.Epoch)}
	if task.Operation == nil && task.CompletedAt != nil && (task.Lifecycle == domain.TaskCompleted || task.Lifecycle == domain.TaskArchived && task.PreviousLifecycle == domain.TaskCompleted) {
		return Evidence("ao.taskCompleted", Check{State: Ready, Reason: task.CompletionReason}, Identity(task.TaskID, task.Epoch, task.CompletedAt), sub)
	}
	if task.Operation != nil || task.Lifecycle != domain.TaskOpen {
		check = Check{State: Blocked, Reason: "task_unavailable"}
	}
	return Evidence("ao.completionCandidate", check, sub.Identity, sub)
}

// VerifyPanel recomputes all projections in the approved order. Never take a
// verdict or finding set from a caller without comparing the original reports.
func VerifyPanel(reports []any, aggregate Record) error {
	if len(reports) == 0 {
		return fmt.Errorf("empty review roster")
	}
	_, s := contracts().schemas()
	schema := s.resolve("report", "PanelReport", 0)
	if err := checked(schema, "report", aggregate); err != nil {
		return err
	}
	changes, suggestions := []any{}, []any{}
	for _, v := range reports {
		if err := checked(s.resolve("review", "ReviewResult", 0), "review", v); err != nil {
			return err
		}
		if err := validateModel(Effect{}, Response{Result: v}, true); err != nil {
			return err
		}
		report := v.(Record)
		changes = append(changes, report["requiredChanges"].([]any)...)
		suggestions = append(suggestions, report["suggestions"].([]any)...)
	}
	expected := Record{"reports": reports, "requiredChanges": changes, "suggestions": suggestions, "approved": len(changes) == 0}
	if canonical(expected) != canonical(aggregate) {
		return fmt.Errorf("report disagrees with reviewer receipts")
	}
	return nil
}

// MatchesReader binds a saved reviewer to its pinned task agent.
func (p Plan) MatchesReader(name string, member domain.TaskReviewer) bool {
	role := p.PanelRole(name)
	if role.Version != 1 || role.Session != "fresh" || !role.review || role.Harness != string(member.Harness) {
		return false
	}
	model, effort := member.AgentConfig.Model, member.AgentConfig.Effort
	if role.Agent != nil {
		modelPinned, effortPinned := role.Agent.Model, role.Agent.Effort
		return (model == "" || model == modelPinned) && (effort == "" || effort == effortPinned)
	}
	return (role.Model == "default" || model == "" || role.Model == model) && (role.Effort == "default" || effort == "" || role.Effort == effort)
}

// Parent order is a scheduling hint only. Provider stack membership and
// parent state must still be established just before the mutation.
func rankTargets(prs []domain.PRFacts, targets []Target) {
	type branch struct{ repo, name string }
	parents := map[branch]string{}
	repo := func(url string) string {
		if i := strings.LastIndexByte(url, '/'); i >= 0 {
			return url[:i]
		}
		return url
	}
	for _, p := range prs {
		if p.SourceBranch != "" && !p.Merged && !p.Closed {
			parents[branch{repo(p.URL), p.SourceBranch}] = p.TargetBranch
		}
	}
	for i, p := range prs {
		b := branch{repo(p.URL), p.TargetBranch}
		for targets[i].Order < len(prs) {
			parent, ok := parents[b]
			if !ok {
				break
			}
			targets[i].Order++
			b.name = parent
		}
	}
}

// PanelRoles excludes readers elsewhere in the graph, even those with a
// structurally identical result. Membership comes from one mandatory join.
func (p Plan) PanelRoles() []string { return slices.Clone(p.panel) }

// A saved panel may delegate aggregation. Inspect the whole expanded call
// tree so a helper cannot introduce another vote, wait or effect.
func pureAggregation(nodes []*node) bool {
	for _, n := range nodes {
		switch n.kind {
		case "transform", "end":
		case "if", "repeat", "parallel":
			if !pureAggregation(n.body) || !pureAggregation(n.other) {
				return false
			}
		case "call":
			if len(n.child.handlers) != 0 || !pureAggregation(n.child.steps) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// panelReviewers checks the compiled callee independently of any caller's bindings.
func (r Registry) panelReviewers(steps []*node, expected *schema) ([]string, bool, error) {
	var readers []string
	custom := false
	for i, step := range steps {
		if step.kind == "transform" {
			continue
		}
		if step.kind != "parallel" {
			return nil, false, fmt.Errorf("only pure transforms may prepare the mandatory review group")
		}
		if !pureAggregation(steps[i+1:]) {
			return nil, false, fmt.Errorf("only pure aggregation is allowed after the mandatory review group")
		}
		for _, branch := range step.body {
			role := r.Roles[AgentKey(branch.workflow, branch.name)]
			if branch.kind != "agent" || branch.session != "fresh" || !role.review || !expected.same(branch.result) || slices.Contains(readers, branch.name) {
				return nil, false, fmt.Errorf("each panel branch needs a distinct fresh reviewer returning the validated ReviewResult")
			}
			readers = append(readers, branch.name)
			custom = custom || role.Owner != ""
			if branch.inputs["pr"] == nil {
				return nil, false, fmt.Errorf("%s requires pr", branch.name)
			}
			// Match the same evidence ports as preset reviewers. A custom role
			// cannot smuggle additional context under a different port name.
			for _, key := range keys(branch.inputs) {
				source := map[string]string{"pr": "pr", "brief": "prompt", "files": "files", "spec": "spec"}[key]
				if source == "" || branch.inputs[key].inputPort != source {
					return nil, false, fmt.Errorf("%s requires direct panel evidence for %s", branch.name, key)
				}
			}
		}
		break
	}
	if len(readers) == 0 {
		return nil, false, fmt.Errorf("missing mandatory review group")
	}
	return readers, custom, nil
}

func (b block) checkPanel(path string, call *node, m Record) {
	readers, custom, err := b.Registry.panelReviewers(call.child.steps, b.contracts.resolve(path, "ReviewResult", 0))
	if err != nil {
		b.fail(path, err.Error())
	}
	if v, ok := m["roster"]; ok || custom {
		if !ok || !slices.Equal(b.names(path+".roster", v), readers) {
			b.fail(path+".roster", "list the reviewers in declared order: "+strings.Join(readers, ", "))
		}
	}
	b.panel = readers
	for _, step := range call.child.steps {
		if step.kind == "parallel" {
			b.panelOwner = step.body[0].workflow
			break
		}
	}
}

// A pinned caller may rename or forward inputs. Use the default port
// only when the lead has no corresponding binding.
func (b block) checkPanelInputs(path string, call *node) {
	for _, port := range []struct{ panel, lead, defaultInput string }{
		{"prompt", "brief", "prompt"}, {"files", "files", "files"}, {"spec", "plan", "plan"},
	} {
		e := call.inputs[port.panel]
		if e == nil {
			continue
		}
		source := port.defaultInput
		if lead := b.fn.leadInputs[port.lead]; lead != nil {
			source = lead.inputPort
			if source == "" {
				b.fail(path+".with."+port.panel, "cannot verify lead "+port.lead+" evidence, use the same workflow input or identity projection")
			}
		}
		if e.inputPort != source {
			b.fail(path+".with."+port.panel, "expected $in."+source)
		}
	}
}

// CheckReviewers uses the same ordered, enabled roster as the receiver.
func (p Plan) CheckReviewers(members []domain.TaskReviewer) error {
	if len(p.panel) == 0 {
		return nil
	}
	if len(members) > 0 && members[0].Disabled {
		return fmt.Errorf("reviewers: enable the primary reviewer")
	}
	i := 0
	for _, m := range members {
		if m.Disabled {
			continue
		}
		if i == len(p.panel) {
			return fmt.Errorf("reviewers: expected %d enabled reviewers, remove extra supporting reviewers", i)
		}
		name := p.panel[i]
		if !p.MatchesReader(name, m) || slices.Contains(p.panel[:i], name) {
			r := p.PanelRole(name)
			return fmt.Errorf("reviewers[%d]: %s requires %s · %s · %s", i, name, r.Harness, r.Model, r.Effort)
		}
		i++
	}
	if i < len(p.panel) {
		return fmt.Errorf("reviewers[%d]: add %s (%d enabled reviewers required, primary first)", i, p.panel[i], len(p.panel))
	}
	return nil
}

// Shared by Run and the read-only queue supervision view.
const (
	MergeIntervention       = "Automatic merge paused after provider refusal"
	MergeInterventionAction = "Check access, rate limits and branch rules. An authorised human can merge the reviewed head after resolving the refusal."
	MergeUnconfirmed        = "Merge outcome unknown"
	MergeLookupAction       = "Verify the original PR and head in Run, then Recheck receipt. Do not repeat the merge while acceptance is uncertain."
)
