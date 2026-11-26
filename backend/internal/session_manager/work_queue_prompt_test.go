package sessionmanager

import (
	"context"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type queuePromptStore struct {
	*fakeStore
	item  domain.WorkQueueItem
	found bool
}

func (s queuePromptStore) WorkQueueItemForSession(context.Context, domain.SessionID) (domain.WorkQueueItem, bool, error) {
	return s.item, s.found, nil
}

func TestQueuePublishingContextRequiresCurrentLeadProvenance(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    domain.SessionKind
		project domain.ProjectID
		found   bool
		state   string
		want    bool
	}{
		{"queue lead", domain.KindWorker, "p", true, "in_progress", true},
		{"freeform", domain.KindWorker, "p", false, "", false},
		{"foreign project", domain.KindWorker, "other", true, "in_progress", false},
		{"completed queue", domain.KindWorker, "p", true, "completed", false},
		{"standalone", domain.KindWorker, "", true, "in_progress", false},
		{"independent extra agent", domain.KindTaskAgent, "p", true, "in_progress", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, st, _, _ := newManager()
			m.store = queuePromptStore{fakeStore: st, found: tc.found, item: domain.WorkQueueItem{ID: "wq-owned", ProjectID: "p", State: tc.state, Settings: domain.WorkQueueSettings{AutoMerge: true}}}
			prompt, err := m.queueWorkflowPrompt(t.Context(), tc.kind, tc.project, "lead")
			if err != nil || (prompt != "") != tc.want {
				t.Fatal(prompt, err)
			}
			if tc.want && (!strings.Contains(prompt, "push it") || !strings.Contains(prompt, "Auto merge is enabled") || !strings.Contains(prompt, "Direct human read-only, local-only")) {
				t.Fatal("queue context lost scope/restrictions", prompt)
			}
		})
	}
}

func TestQueueSupervisorGetsActionableToolGuidance(t *testing.T) {
	m, _, _, _ := newManager()
	prompt, err := m.queueWorkflowPrompt(t.Context(), domain.KindOrchestrator, "p", "orchestrator")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"work_queue_inspect", "work_queue_read_artifact", "work_queue_message", "Every message subscribes", "Do not poll"} {
		if !strings.Contains(prompt, want) {
			t.Fatal("missing supervision guidance", want)
		}
	}
}
