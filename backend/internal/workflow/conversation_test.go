package workflow

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConversationPolicy(t *testing.T) {
	src := catalogue(t)
	p := compileFixture(t, design, src)
	original := p.Digest()
	src[design] = strings.Replace(src[design], "agent: test-reader", "agent: impact-reader", 1)
	p = compileFixture(t, design, src)
	src[design] = strings.Replace(src[design], "session: fresh", "session: reuse", 1)
	q := compileFixture(t, design, src)
	require.NotEqual(t, original, q.Digest())
	require.NotEqual(t, p.Digest(), q.Digest())
	v := q.describe()
	require.Equal(t, "reuse", v.Assignments[0].Session)
	require.Equal(t, "fresh", v.Assignments[1].Session)
	require.Equal(t, v.Assignments[0].Agent, v.Assignments[1].Agent)
	require.Equal(t, p.Readers(), q.Readers())
	require.NotEqual(t, p.describe().Bindings, v.Bindings)
	restored, err := Recompile(q.Snapshot(), q.Digest())
	require.NoError(t, err)
	require.Equal(t, v, restored.describe())
	for _, session := range []string{"", "session: lead", "session: other", "session: {reuse: true}"} {
		_, err = Compile(spec, map[string]string{spec: strings.Replace(src[spec], "session: fresh", session, 1)}, SimulationRegistry())
		require.ErrorContains(t, err, ".session")
	}
	_, err = Compile(implementation, map[string]string{implementation: strings.Replace(src[implementation], "session: lead", "session: reuse", 1)}, SimulationRegistry())
	require.Error(t, err)
}

func TestConversationSimulation(t *testing.T) {
	docs := sampleDefinitions(t)
	for i, d := range docs {
		if d.Ref == panel {
			docs[i].Source = strings.Replace(d.Source, "session: fresh", "session: reuse", 2)
		}
	}
	src := catalogue(t)
	in := SimulationRequest{Source: src[custom], Scenario: correctionsExample, Prompt: "Check this change", Files: []string{"spec.md"}}
	v := simulateExample(t, docs, in, "waiting")
	in.Answers, in.Snapshot = answersOf(v), v.Snapshot
	require.Equal(t, v, simulateExample(t, docs, in, "waiting"))
	var reviews []*SampleRequest
	for _, step := range v.Steps {
		if r := step.Request; r != nil && r.Kind == "review" {
			reviews = append(reviews, r)
		}
	}
	exportSample(t, "corrections", v)
	require.Len(t, reviews, 8)
	for i, a := range reviews[:4] {
		b := reviews[i+4]
		require.Contains(t, a.Inputs["pr"], "sample-A")
		require.Contains(t, b.Inputs["pr"], "corrected-B")
		require.NotEqual(t, a.Key, b.Key)
		require.NotEqual(t, a.Key, a.Conversation.Scope)
		require.Equal(t, i < 2, a.Conversation.Scope == b.Conversation.Scope)
		require.Equal(t, i < 2, a.Key == b.Conversation.Previous)
		t.Logf("Try %s %s -> %s (%s)", a.Name, a.Conversation.Scope, b.Conversation.Scope, b.Conversation.State)
	}
}

func TestConversationStructuralScope(t *testing.T) {
	src := catalogue(t)
	src[spec] = strings.Replace(src[spec], "session: fresh", "session: reuse", 1)
	const parent = "team.rounds@1"
	src[parent] = `apiVersion: ao/v1
id: team.rounds@1
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {draft: Artifact}
steps:
  - repeat: 2
    initial: {prompt: $in.prompt}
    steps:
      - id: left
        call: team.specification@1
        with: {prompt: $state.prompt, files: $in.files}
      - id: right
        call: team.specification@1
        with: {prompt: $state.prompt, files: $in.files}
    next: {prompt: $state.prompt}
  - end: exhausted`
	p := compileFixture(t, parent, src)
	scope := func(path string) string {
		e := Effect{Path: path, Workflow: spec}
		require.NotEmpty(t, p.Location(path).Node)
		key, _ := p.conversationScope(RunState{Run: "first", Plan: p.Digest()}, e)
		return key
	}
	a := scope("$/0/round/1/0/call/0/round/1/0")
	require.Equal(t, a, scope("$/0/round/1/0/call/0/round/2/0"))
	require.NotEqual(t, a, scope("$/0/round/2/0/call/0/round/1/0"))
	require.NotEqual(t, a, scope("$/0/round/1/1/call/0/round/1/0"))
	p = compileFixture(t, custom, src)
	scopeFor := func(occurrence, subject string) string {
		path := "$/watch/review/" + occurrence + "/1/call/0/general"
		require.NotEmpty(t, p.Location(path).Node)
		s := RunState{Run: "first", Plan: p.Digest(), Facts: map[string]observation{occurrence: {Fact: Fact{ConversationSubject: subject}}}}
		key, _ := p.conversationScope(s, Effect{Path: path, Workflow: panel})
		return key
	}
	require.Equal(t, scopeFor("A", "repo/1"), scopeFor("B", "repo/1"))
	require.NotEqual(t, scopeFor("A", "repo/1"), scopeFor("A", "sibling/1"))
	require.NotEqual(t, scopeFor("A", ""), scopeFor("B", ""))
}
