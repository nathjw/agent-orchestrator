package agentcli

import "testing"

func TestGuideAuthorizationIsReadOnlyAndRequiresActor(t *testing.T) {
	b, _ := testBroker(t)
	b.store = workflowPolicyStore{}
	for _, tc := range []struct {
		method, path, actor string
		allowed             bool
	}{
		{"GET", "/api/v1/guides", "lead", true},
		{"GET", "/api/v1/guides/review", "lead", true},
		{"GET", "/api/v1/guides/review", "missing", false},
		{"POST", "/api/v1/guides/review", "lead", false},
		{"DELETE", "/api/v1/guides", "lead", false},
		{"GET", "/api/v1/guides/review/extra", "lead", false},
	} {
		err := b.authorize(t.Context(), Principal{SessionID: tc.actor, ProjectID: "p"}, request{Method: tc.method, Path: tc.path})
		if (err == nil) != tc.allowed {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}
