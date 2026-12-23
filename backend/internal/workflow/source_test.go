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
