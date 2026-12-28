package session

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/stretchr/testify/require"
)

func TestAndroidStandaloneReceipt(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := &Service{store: store}
	row := domain.SessionRecord{ID: "chat-1", Kind: domain.KindWorker, ClientRequestMode: domain.SessionModeChat, ClientRequestID: "exact", ClientRequestHash: "original"}
	for _, project := range []domain.ProjectID{"", " ", "__standalone__"} {
		_, err := svc.TaskLaunchDefaults(ctx, project, "")
		require.Error(t, err)
		_, err = svc.TaskReceipt(ctx, project, "exact")
		require.Error(t, err)
	}
	// Scope checks precede even the incomplete-receipt signal.
	for _, change := range []func(*domain.SessionRecord){
		func(r *domain.SessionRecord) { r.ProjectID = "project" },
		func(r *domain.SessionRecord) { r.Kind = domain.KindOrchestrator },
		func(r *domain.SessionRecord) { r.TaskParentID = "other" },
		func(r *domain.SessionRecord) { r.ClientRequestMode = domain.SessionModeTUI },
		func(r *domain.SessionRecord) { r.IsTaskPreparation = true },
	} {
		other := row
		change(&other)
		for _, committed := range []bool{false, true} {
			other.ClientRequestCommitted = committed
			store.sessions[row.ID] = other
			id, err := svc.StandaloneReceipt(ctx, "exact")
			require.NoError(t, err)
			require.Empty(t, id)
		}
	}
	store.sessions[row.ID] = row
	id, err := svc.StandaloneReceipt(ctx, "exact")
	var failure *apierr.Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, "CLIENT_REQUEST_INCOMPLETE", failure.Code)
	require.Empty(t, id)
	row.ClientRequestCommitted = true
	store.sessions[row.ID] = row
	id, err = svc.StandaloneReceipt(ctx, "different")
	require.NoError(t, err)
	require.Empty(t, id)
	id, err = svc.StandaloneReceipt(ctx, "exact")
	require.NoError(t, err)
	require.Equal(t, row.ID, id)
}
