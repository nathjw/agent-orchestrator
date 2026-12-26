package workflow

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	manualExample        = "Supply each answer"
	filesExample         = "Sample file results"
	approveExample       = "Approve immediately"
	reviseExample        = "Revise once, then approve"
	rejectExample        = "Reject the draft"
	exhaustExample       = "Revise every draft"
	reviewsExample       = "Approve in reverse order"
	missingExample       = "Last reviewer missing"
	changesExample       = "Request changes"
	correctionsExample   = "Request changes, then approve corrections"
	researchExample      = "Compare two sources"
	emptyExample         = "No source files"
	noClaimsExample      = "No qualifying claims"
	questionExample      = "Question only"
	conflictExample      = "Contradictory sources"
	limitedExample       = "One result with gaps"
	noAccessExample      = "Sources unavailable"
	noFindingsExample    = "No usable sources"
	missingSourceExample = "Missing researcher response"
	invalidSourceExample = "Malformed researcher response"
	openExample          = "PR open · manual completion"
	checkExample         = "Failed check, correction and confirmed merge"
	unknownExample       = "Failed check · merge unconfirmed"
	cancelExample        = "Cancel after starting"
)

var sourceScenarios = []string{questionExample, conflictExample, limitedExample, noAccessExample, noFindingsExample, missingSourceExample, invalidSourceExample}

func (x *replay) scenarios() []string {
	p := x.plan
	var names []string
	var decisions, reviews, files, findings, claims bool
	for _, n := range x.trace.Graph.Nodes {
		if n.Kind == "human" && slices.Contains(n.Choices, "approve") && slices.Contains(n.Choices, "reject") && slices.Contains(n.Choices, "revise") {
			decisions = true
		}
		if n.Kind == "agent" {
			r := p.Role(AgentKey(n.Workflow, n.Name))
			reviews = reviews || r.review
			files = files || r.Result == "Artifact"
			if r.output != nil {
				findings = findings || sourceNotes(r.output)
				claims = claims || r.output.fields["claims"] != nil
			}
		}
	}
	if decisions {
		names = append(names, approveExample, reviseExample, rejectExample, exhaustExample)
	}
	if reviews {
		names = append(names, reviewsExample, missingExample, changesExample)
		if p.Observes("ao.reviewTarget") {
			names = append(names, correctionsExample)
		}
	}
	minimum := p.root.requirements[x.trace.FilesPort].MinItems
	if claims {
		names = append(names, researchExample, noClaimsExample)
	} else if findings {
		for _, scenario := range sourceScenarios {
			if scenario != questionExample || minimum != nil && *minimum == 0 {
				names = append(names, scenario)
			}
		}
	}
	if p.Observes("ao.prOpened") {
		names = append(names, openExample)
	}
	if p.Observes("ao.mergeEligible") && p.Observes("ao.ciFailure") && p.Observes("ao.allMerged") {
		names = append(names, checkExample, unknownExample)
	}
	if len(names) == 0 && files {
		names = append(names, filesExample)
	}
	if minimum != nil && *minimum > 0 {
		if len(names) == 0 {
			names = append(names, manualExample)
		}
		names = append(names, emptyExample)
	}
	if !slices.Contains(names, manualExample) {
		names = append(names, manualExample)
	}
	return append(names, cancelExample)
}

var sampleFile = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_. -]{0,79}$`)

func mockPR(head string) Record {
	return Record{"head": head, "base": "sample-base", "repository": "sample", "url": "sample PR"}
}

func (x *replay) inputs() (Record, error) {
	in := Record{}
	if x.sample.Inputs != "" {
		doc, err := Import(x.sample.Inputs)
		if err != nil {
			return nil, fmt.Errorf("sample inputs: %w", err)
		}
		in = doc.Fields
	}

	for _, name := range keys(x.plan.root.inputs) {
		t := x.plan.root.inputs[name]
		if name == x.trace.PromptPort {
			in[name] = x.sample.Prompt
			continue
		}
		if name == x.trace.FilesPort {
			files := []any{}
			for _, file := range x.sample.Files {
				if !sampleFile.MatchString(file) {
					return nil, errors.New("files: use short sample names without paths")
				}
				if x.sample.Scenario != emptyExample {
					files = append(files, Ref{Kind: "Artifact", ID: "sample:" + file})
				}
			}
			in[name] = files
			continue
		}
		if v, ok := in[name]; ok {
			v = t.bindArtifacts(v)
			if err := sampleInput(t, name, v); err != nil {
				return nil, err
			}
			in[name] = v
		} else if !t.optional {
			switch {
			case t.kind == "Artifact":
				in[name] = Ref{Kind: "Artifact", ID: "sample:" + name + ".md"}
			case name == "pr" && t.kind == "record":
				in[name] = mockPR("sample-head")
			}
		}
	}
	return in, nil
}

// Only synthetic names can produce file references. Even correctly shaped
// records cannot stand in for authority owned by a service.
func sampleInput(t *schema, path string, v any) error {
	switch t.kind {
	case "Text", "Int", "Bool":
	case "record":
		m, _ := v.(Record)
		for _, k := range keys(m) {
			if f := t.fields[k]; f != nil {
				if err := sampleInput(f, path+"."+k, m[k]); err != nil {
					return err
				}
			}
		}
	case "list":
		a, _ := v.([]any)
		for i, item := range a {
			if err := sampleInput(t.elem, fmt.Sprintf("%s.%d", path, i), item); err != nil {
				return err
			}
		}
	case "Artifact":
		r, _ := v.(Ref)
		if strings.HasPrefix(r.ID, "sample:") && sampleFile.MatchString(strings.TrimPrefix(r.ID, "sample:")) {
			return nil
		}
		return fmt.Errorf("%s: use a mock reference like sample:design.md", path)
	default:
		return fmt.Errorf("%s: cannot supply %s evidence", path, t.kind)
	}
	return nil
}

// Give authors an editable shape. Only an explicit submission can use
// this suggestion, and BindSubmission still enforces the complete contract.
func sampleField(t *schema) any {
	switch t.kind {
	case "record":
		fields := Record{}
		for k, v := range t.fields {
			if !v.optional {
				fields[k] = sampleField(v)
			}
		}
		return fields
	case "list":
		return []any{}
	case "Bool":
		return false
	case "Int":
		return 1
	case "Artifact":
		return "sample:brief.md"
	default:
		if len(t.enum) > 0 {
			return t.enum[0]
		}
		return "Sample text"
	}
}

func sampleReview(name string, approved bool) Record {
	changes := []any{}
	summary := "No issues found"
	if !approved {
		summary = "Check the boundary"
		changes = append(changes, Record{"file": "upload", "severity": "high", "description": "Size limit missing", "recommendation": "Check before accepting the upload"})
	}
	return Record{"summary": name + " · " + summary, "approved": approved, "requiredChanges": changes, "suggestions": []any{}}
}

func sourceSample(scenario string, loc Location) string {
	index := max(0, slices.Index(loc.Members, loc.Branch))
	last := len(loc.Members) == 0 || index == len(loc.Members)-1
	gaps, findings := []any{}, []any{}
	switch {
	case last && scenario == missingSourceExample:
		return ""
	case last && scenario == invalidSourceExample:
		return `{"findings":[{"statement":"Unsupported sample"}],"gaps":[]}`
	case scenario == noAccessExample:
		gaps = append(gaps, "Authorised tools could not reach the platform documentation.")
	case scenario == noFindingsExample:
		gaps = append(gaps, "The available studies did not test foldable devices.")
	default:
		item := Record{"statement": "The sample desktop can reconnect after resizing.", "stance": "supports", "kind": "web", "title": "Fictional platform study", "reference": "https://example.org/platform", "locator": "Section 2"}
		if index == 1 {
			item = Record{"statement": "A browser client could reuse this sample transport.", "stance": "supports", "kind": "repository", "title": "Sample client", "reference": "abc1234", "locator": "src/client.ts:42"}
		}
		if last {
			item = Record{"statement": "Offline use remains untested.", "stance": "uncertain", "kind": "web", "title": "Fictional design study", "reference": "https://example.org/design-study", "locator": "Section 3"}
			if scenario == conflictExample {
				item["statement"], item["stance"] = "Resizing disconnected every test device.", "challenges"
			}
			if scenario == limitedExample {
				gaps = append(gaps, "No measurements during a posture change.")
			}
		}
		findings = append(findings, item)
	}
	return canonical(Record{"findings": findings, "gaps": gaps})
}

func (x *replay) example(e Effect, req *SampleRequest, loc Location) SampleAnswer {
	a := SampleAnswer{Key: req.Key}
	scenario := x.sample.Scenario
	if scenario == manualExample {
		return a
	}
	switch req.Kind {
	case "decision":
		choice := "approve"
		switch scenario {
		case rejectExample:
			choice = "reject"
		case reviseExample, exhaustExample:
			if scenario == exhaustExample || loc.Round <= 1 {
				choice = "revise"
				a.Notes = "Explain what happens at exactly 20 MB."
			}
		}
		if slices.Contains(req.Choices, choice) {
			a.Value = choice
		}
	case "file":
		a.Value = req.Suggestion
	case "review":
		last := loc.Branch == "" || loc.Branch == loc.Members[len(loc.Members)-1]
		if scenario != missingExample || !last {
			changes := scenario == changesExample || scenario == correctionsExample && x.reviewPasses == 1
			a.Value = canonical(sampleReview(e.Name, !changes || !last))
		}
	case "record":
		output := x.plan.EffectRole(e).output
		if sourceNotes(output) && slices.Contains(sourceScenarios, scenario) {
			a.Value = sourceSample(scenario, loc)
		}
		if scenario == noClaimsExample && output.fields["claims"] != nil {
			a.Value = canonical(Record{"claims": []any{}, "gaps": []any{"The supplied documents do not address the question."}})
		}
		if scenario == researchExample && output.fields["claims"] != nil {
			sources := keys(e.AssignedArtifacts())
			if len(sources) > 0 {
				index := slices.Index(loc.Members, loc.Branch)
				stance := "supports"
				if index > 0 {
					stance = "challenges"
				}
				a.Value = canonical(Record{"claims": []any{Record{"statement": "Sample observation", "source": sources[max(index, 0)%len(sources)], "locator": "page 1", "stance": stance}}, "gaps": []any{}})
			}
		}
	case "confirmation":
		panel := slices.Contains([]string{reviewsExample, missingExample, changesExample, correctionsExample}, scenario)
		checks := scenario == checkExample || scenario == unknownExample
		if !x.manualEvents && (e.Session == "lead" || panel && e.Name == "ao.reserveReview" ||
			scenario == correctionsExample && (e.Name == "ao.submitReview" || e.Name == "ao.sendFeedback") ||
			checks && (e.Name == "ao.sendCI" || e.Name == "ao.requestCompletion") ||
			scenario == checkExample && e.Name == "ao.merge") {
			a.Value = "confirm"
		}
	case "event":
		if x.manualEvents {
			return a
		}
		events := []string{"ao.prOpened"}
		switch scenario {
		case correctionsExample:
			if x.reviewPasses == 1 {
				events = append(events, "ao.feedbackReady")
			}
			if x.reviewPasses < 2 {
				events = append(events, "ao.reviewTarget")
			}
		case reviewsExample, changesExample, missingExample:
			events = append(events, "ao.reviewTarget")
		case checkExample, unknownExample:
			events = append(events, "ao.ciFailure", "ao.mergeEligible", "ao.allMerged", "ao.completionCandidate", "ao.taskCompleted")
		}
		for _, event := range events {
			if slices.Contains(req.Choices, event) {
				a.Value = event
				break
			}
		}
	}
	return a
}

func (x *replay) record(e Effect, req *SampleRequest, a SampleAnswer) (RecordedInput, string, error) {
	var in RecordedInput
	if len(a.Value) > 64<<10 || len(a.Notes) > 4096 || req.Kind != "decision" && a.Notes != "" {
		return in, "", errors.New("invalid or oversized sample answer")
	}
	if len(req.Choices) > 0 && !slices.Contains(req.Choices, a.Value) {
		return in, "", errors.New("choose an offered sample option")
	}
	head := "sample-A"
	version := int64(1)
	if req.Kind == "event" && a.Value == "ao.reviewTarget" {
		x.reviewPasses++
	}
	if x.reviewPasses > 1 || !x.manualEvents && slices.Contains(x.events, "ao.ciFailure") {
		head = "corrected-B"
		version = 2
	}
	response := Response{Key: e.Key}
	switch req.Kind {
	case "event":
		spec, ok := x.plan.snapshot.Registry.Facts[a.Value]
		if !ok {
			return in, "", errors.New("unsupported event")
		}
		in.Subjects = []Subject{{Scope: "sample", Version: version, Identity: head}}
		var v any = Ref{Kind: spec.Result, ID: "sample:" + a.Value}
		if spec.Result == "PullRequest" {
			v = mockPR(head)
		}
		in.Facts = []Fact{{Name: a.Value, Occurrence: "sample", Subjects: in.Subjects, Value: v, Check: Check{State: Ready, Reason: "sample"}}}
		if a.Value == "ao.reviewTarget" {
			in.Facts[0].ConversationSubject = "sample PR"
		}
		x.events = append(x.events, a.Value)
		return in, a.Value + " · " + head, nil
	case "confirmation":
		if a.Value != "confirm" {
			return in, "", errors.New("only a synthetic confirmation is supported")
		}
		response.Result = Ref{Kind: "Receipt", ID: e.Key}
		if e.Name == "ao.reserveReview" {
			response.Result = mockPR(head)
		}
	case "decision":
		if slices.Contains(req.Required, a.Value) && strings.TrimSpace(a.Notes) == "" {
			return in, "", fmt.Errorf("notes required for %s", a.Value)
		}
		response.Result = Ref{Kind: "Decision", ID: e.Key, Fields: Record{"choice": a.Value, "notes": a.Notes, "actor": "sample", "evidence": e.Evidence}}
	case "file":
		if !sampleFile.MatchString(a.Value) {
			return in, "", errors.New("result: use a sample filename without a path")
		}
		file := Ref{Kind: "Artifact", ID: fmt.Sprintf("sample:output-%d:%s", len(x.trace.Steps)+1, a.Value)}
		response.Result, response.Issued = file, &file
	case "record", "review":
		doc, err := Import(a.Value)
		if err != nil {
			return in, "", err
		}
		result, err := x.plan.EffectRole(e).BindSubmission(e, doc.Fields)
		if err != nil {
			return in, "", err
		}
		response.Result = result
	default:
		return in, "", errors.New("unsupported sample result")
	}
	in.Responses = []Response{response}
	return in, sampleJSON(response.Result), nil
}

func sampleJSON(v any) string {
	if v == nil {
		return ""
	}
	return canonical(sampleValue(v))
}

func sampleValue(v any) any {
	switch t := v.(type) {
	case Ref:
		switch t.Kind {
		case "Artifact":
			return t.ID
		case "Decision":
			return Record{"choice": t.Fields["choice"], "notes": t.Fields["notes"]}
		}
		return "Sample " + t.Kind
	case Record:
		out := Record{}
		for k, item := range t {
			out[k] = sampleValue(item)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = sampleValue(item)
		}
		return out
	}
	return v
}

// Only select fictional Try responses compatible with this sample contract.
func sourceNotes(t *schema) bool {
	if t == nil || !list(textType).same(t.fields["gaps"]) {
		return false
	}
	items := t.fields["findings"]
	if items == nil || items.elem == nil {
		return false
	}
	for _, field := range []string{"statement", "stance", "kind", "title", "reference", "locator"} {
		if v := items.elem.fields[field]; v == nil || v.kind != "Text" {
			return false
		}
	}
	return true
}
