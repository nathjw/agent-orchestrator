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
				if len(h.steps) != 3 || h.steps[0].name != "ao.reserveReview" || h.steps[1].kind != "call" || h.steps[2].name != "ao.submitReview" {
					return fmt.Errorf("incomplete callable review route")
				}
				if roles != nil {
					steps := h.steps[1].child.steps
					if len(steps) == 0 || steps[0].kind != "parallel" || len(steps[0].body) != len(roles) {
						return fmt.Errorf("incompatible review roster")
					}
					for i, n := range steps[0].body {
						if n.kind != "agent" || n.session != "fresh" || n.name != roles[i] {
							return fmt.Errorf("unexpected reviewer %d", i)
						}
					}
				}
				pass := h.steps[0].id
				for _, k := range []string{"head", "diff", "source"} {
					if e := h.steps[1].inputs[k]; e == nil || !slices.Equal(e.path, []string{pass, k}) {
						return fmt.Errorf("review panel requires reserved %s", k)
					}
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

func Opened(cycle Subject, url, sha string) Fact {
	return Evidence("ao.prOpened", Check{State: Ready, Reason: "tracked", PRURL: url, HeadSHA: sha}, url, cycle)
}

func (t Target) subject(prev map[string]Subject) Subject {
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
		heads = append(heads, t.subject(prev))
	}
	slices.SortFunc(heads, func(a, b Subject) int { return cmp.Compare(a.Scope, b.Scope) })
	consent := Revision(prev, "merge-consent", Identity(d.Policy.Owner, d.Policy.ItemID, d.Policy.Revision, d.Policy.AutoMerge))
	var out []Fact
	for _, t := range d.Targets {
		check := t.Eligibility
		if check.OK() {
			check.PRURL, check.HeadSHA = t.URL, t.HeadSHA
		}
		f := Evidence("ao.mergeEligible", check, Identity(t.URL, t.HeadSHA, d.Policy.Revision), t.subject(prev), consent)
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
		if err := validateModel(Effect{}, Response{Result: v}); err != nil {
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

// MatchesReader binds a saved reviewer to its isolated, pinned role.
func (p Plan) MatchesReader(name string, member domain.TaskReviewer) bool {
	role := p.snapshot.Registry.Roles[name]
	return role.Version == 1 && role.Isolated && role.Session == "fresh" && role.Tools == "read-only" && role.Context == "selected" && role.Result == "ReviewResult" && role.Harness == string(member.Harness) && (member.AgentConfig.Model == "" || role.Model == member.AgentConfig.Model) && (member.AgentConfig.Effort == "" || role.Effort == member.AgentConfig.Effort)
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
