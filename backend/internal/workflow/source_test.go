package workflow

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSourceScope(t *testing.T) {
	const id = "ao.implementation@1"
	compile := func(scope string) (Plan, error) {
		return Compile(id, map[string]string{id: Implementation + "\nsourceScope: " + scope + "\n"}, SimulationRegistry())
	}
	for _, invalid := range []string{
		"{}", "{review: {optional: [a]}}", "{review: {required: [a], optional: [a]}}", "{design: {repository: ../repo, required: [x]}}",
		"{review: {required: [x], shell: cat}}", "{review: {required: ['../private']}}", "{review: {required: ['**/*.go']}}",
		"{review: {required: ['.git/config']}}", "{review: {required: ['" + strings.Repeat("x", 513) + "']}}",
	} {
		_, err := compile(invalid)
		require.ErrorContains(t, err, "sourceScope", invalid)
	}
	p, err := compile("{design: {repository: agent-orchestrator, required: [a/b]}, review: {required: [x], optional: [y]}}")
	require.NoError(t, err)
	restored, err := Recompile(p.Snapshot(), p.Digest())
	require.NoError(t, err)
	require.Equal(t, p.DesignSource(), restored.DesignSource())
	require.Equal(t, p.ReviewSource(), restored.ReviewSource())
	require.False(t, p.NeedsSource())
}

func TestPlanningSourceScope(t *testing.T) {
	d := Definition{Ref: "team.report@1", Published: true, Source: `apiVersion: ao/v1
id: team.report@1
sourceScope:
  design: {repository: alpha, required: [file], optional: [policy]}
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {report: Artifact}
steps:
  - id: impact
    agent: impact-reader
    session: fresh
    prompt: Assess impact.
    with: {brief: $in.prompt, files: $in.files, source: $ctx.source}
    returns: Artifact
  - end: {report: $impact}
`}
	_, err := InspectDefinition(d, nil, "")
	require.NoError(t, err)
	for _, queued := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "queued"}[queued], func(t *testing.T) {
			l, err := (Selection{Ref: d.Ref, Task: "planning", Harness: "codex", Queued: queued}).Resolve([]Definition{d})
			require.NoError(t, err)
			p, err := PinnedImplementation(l.Graph, l.Snapshot, d.Ref, queued, false)
			require.NoError(t, err)
			require.True(t, p.Planning() && p.NeedsSource())
			require.Equal(t, SourceSelection{Repository: "alpha", Required: []string{"file"}, Optional: []string{"policy"}}, p.DesignSource())
			require.NotContains(t, p.snapshot.Sources["ao.output@1"], "sourceScope")
		})
	}
}
