package artifactversions

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestCheckpointPin(t *testing.T) {
	h := newHarness(t)
	const name = "cursor.txt"
	h.write(name, "value")
	sess := h.sess
	sess.Metadata.ArtifactDir = h.dir
	_, err := h.cap.PinCheckpoint(t.Context(), sess, name)
	require.Error(t, err)
	sess.AutomationInvocation = true
	sess.AutomationRunID = new(domain.AutomationRunID("invocation"))
	for _, data := range []string{"", "binary\x00", "\xff", strings.Repeat("x", domain.MaxCheckpointBytes+1)} {
		h.write(name, data)
		_, err = h.cap.PinCheckpoint(t.Context(), sess, name)
		require.Error(t, err)
	}
	h.write(name, "approved")
	pin, err := h.cap.PinCheckpoint(t.Context(), sess, name)
	require.NoError(t, err)
	require.Equal(t, sum("approved"), pin.Ref.SHA256)
	h.write(name, "other")
	require.Equal(t, "approved", string(pin.Content))
	sess.Metadata.ArtifactDir = t.TempDir()
	_, err = h.cap.PinCheckpoint(t.Context(), sess, name)
	require.ErrorIs(t, err, domain.ErrSessionChanged)
}
