package sessionmanager

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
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
		{"cancelled queue", domain.KindWorker, "p", true, "in_progress", false},
		{"completed queue", domain.KindWorker, "p", true, "completed", false},
		{"standalone", domain.KindWorker, "", true, "in_progress", false},
		{"independent extra agent", domain.KindTaskAgent, "p", true, "in_progress", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, st, _, _ := newManager()
			m.store = queuePromptStore{fakeStore: st, found: tc.found, item: domain.WorkQueueItem{ID: "wq-owned", ProjectID: "p", State: tc.state, CancelRequested: tc.name == "cancelled queue", Settings: domain.WorkQueueSettings{AutoMerge: true}}}
			prompt, err := m.queueWorkflowPrompt(t.Context(), tc.kind, tc.project, "lead")
			if err != nil || (prompt != "") != tc.want {
				t.Fatal(prompt, err)
			}
			if tc.want {
				for _, want := range []string{
					"commit, push and open/update the PR", "Auto merge is enabled", "Respect Stop and cancellation",
					"Keep the existing lead", "After merge, follow-ups keep this grant", "current default", "claim a new PR",
				} {
					if !strings.Contains(prompt, want) {
						t.Errorf("queue context missing %q", want)
					}
				}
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
	for _, want := range []string{"ao guide queue", "existing lead", "Respect Stop/cancel", "bounded retries"} {
		if !strings.Contains(prompt, want) {
			t.Fatal("missing supervision guidance", want)
		}
	}
}

func (s queuePromptStore) GetWorkQueueItem(context.Context, string) (domain.WorkQueueItem, bool, error) {
	return s.item, s.found, nil
}

func TestQueueSpawnAttachmentBytesAndLaunchFences(t *testing.T) {
	m, st, _, _ := newManager()
	m.attachments = attachmentstore.New(t.TempDir())
	name := domain.WorkQueueAttachmentPath([]byte("spec"), "spec.txt", "", ".txt")
	if err := m.attachments.ForWorkQueue().PutCanonical(t.Context(), "wq-files", name, []byte("spec")); err != nil {
		t.Fatal(err)
	}
	item := domain.WorkQueueItem{ID: "wq-files", Settings: domain.WorkQueueSettings{TaskType: domain.TaskPlanning}, ProjectID: "p", OrchestratorID: "orchestrator", State: "in_progress", Attachments: []domain.WorkQueueAttachment{{Path: name, Bytes: 4, Name: "spec.txt"}}}
	m.store = queuePromptStore{fakeStore: st, found: true, item: item}
	cfg := ports.SpawnConfig{TaskType: domain.TaskPlanning, ClientRequestID: "work:queue-lead-wq-files", ProjectID: "p", ParentSessionID: "orchestrator", Kind: domain.KindWorker}
	cfg.WorkflowRef = "team.research@1"
	files, err := m.queueSpawnAttachments(t.Context(), cfg)
	if err != nil || len(files) != 1 || string(files[0].Data) != "spec" {
		t.Fatal(files, err)
	}
	changed := domain.WorkQueueAttachmentPath([]byte("edit"), "spec.txt", "", ".txt")
	if err := m.attachments.ForWorkQueue().PutCanonical(t.Context(), "wq-files", changed, []byte("spec")); err != nil {
		t.Fatal(err)
	}
	item.Attachments[0].Path = changed
	if _, err := m.queueSpawnAttachments(t.Context(), cfg); err == nil {
		t.Fatal("accepted same-length replacement")
	}
	item.Attachments[0].Path = name
	workspace := t.TempDir()
	refs, err := m.writeSpawnAttachments(t.Context(), "lead", workspace, files)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(workspace, refs[0]))
	if err != nil || string(data) != "spec" || refs[0] != ".ao/attachments/attachment-1.txt" {
		t.Fatal(refs, string(data), err)
	}
	for _, change := range []func(*ports.SpawnConfig){
		func(c *ports.SpawnConfig) { c.ProjectID = "other" },
		func(c *ports.SpawnConfig) { c.ParentSessionID = "other" },
		func(c *ports.SpawnConfig) { c.Kind = domain.KindTaskAgent },
	} {
		bad := cfg
		change(&bad)
		if _, err := m.queueSpawnAttachments(t.Context(), bad); err == nil {
			t.Fatal("accepted foreign launch", bad)
		}
	}
	item.CancelRequested = true
	m.store = queuePromptStore{fakeStore: st, found: true, item: item}
	if _, err := m.queueSpawnAttachments(t.Context(), cfg); err == nil {
		t.Fatal("accepted cancelled item")
	}
	item.CancelRequested = false
	item.Attachments[0].Path = "../../escape.txt"
	m.store = queuePromptStore{fakeStore: st, found: true, item: item}
	if _, err := m.queueSpawnAttachments(t.Context(), cfg); err == nil {
		t.Fatal("accepted escaping path")
	}
}

func TestQueueSpawnAttachmentsDoNotStartAnEarlyChatTurn(t *testing.T) {
	for _, async := range []bool{false, true} {
		t.Run(fmt.Sprint(async), func(t *testing.T) {
			launcher := &recordingLauncher{}
			m, st, _ := newChatManager(launcher)
			m.workspace.(*fakeWorkspace).path = t.TempDir()
			m.attachments = attachmentstore.New(t.TempDir())
			const name = "attachment-saved.txt"
			if err := m.attachments.ForWorkQueue().PutCanonical(t.Context(), "wq-files", name, []byte("spec")); err != nil {
				t.Fatal(err)
			}
			item := domain.WorkQueueItem{ID: "wq-files", Settings: domain.WorkQueueSettings{TaskType: domain.TaskPlanning}, ProjectID: chatTestProject, OrchestratorID: "orchestrator", State: "in_progress", Attachments: []domain.WorkQueueAttachment{{Path: name, Bytes: 4}}}
			m.store = queuePromptStore{fakeStore: st, found: true, item: item}
			cfg := planningChatSpawnConfig("")
			cfg.Async = async
			cfg.ClientRequestID = "work:queue-lead-wq-files"
			cfg.ParentSessionID = "orchestrator"
			deferred := deferredBackground(m)
			rec, _, _, err := m.Spawn(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			for _, work := range *deferred {
				work()
			}
			if len(launcher.queued) != 0 || len(launcher.turns) != 0 {
				t.Fatal("attachments started a turn before the saved assignment", launcher.queued, launcher.turns)
			}
			// The task must remain self-contained after queue attachment cleanup.
			if err := m.attachments.ForWorkQueue().RemoveSession(t.Context(), "wq-files"); err != nil {
				t.Fatal(err)
			}
			file, _, err := m.attachments.Open(t.Context(), rec.ID, "attachment-1.txt")
			if err != nil {
				t.Fatal("task preview lost its canonical attachment", err)
			}
			canonical, err := io.ReadAll(file)
			_ = file.Close()
			if err != nil || string(canonical) != "spec" {
				t.Fatal("task copy changed", string(canonical), err)
			}
			stored := st.sessions[rec.ID]
			// Recreating the workspace projection needs only the task's copies.
			if err := os.RemoveAll(filepath.Join(stored.Metadata.WorkspacePath, attachmentsDir)); err != nil {
				t.Fatal(err)
			}
			if err := m.restoreAttachments(t.Context(), rec.ID, ports.WorkspaceInfo{Path: stored.Metadata.WorkspacePath}); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(stored.Metadata.WorkspacePath, ".ao/attachments/attachment-1.txt"))
			if err != nil || string(data) != "spec" {
				t.Fatal("attachments not ready for deferred assignment", string(data), err)
			}
		})
	}
}

func TestProjectAgentsDiscoverDraftProposalCommand(t *testing.T) {
	for _, role := range []sessionPromptRole{sessionPromptRoleWorker, sessionPromptRoleOrchestrator, sessionPromptRoleTaskAgent} {
		text := buildSystemPromptText(systemPromptConfig{Role: role, Project: promptProject{ID: "p"}})
		if !strings.Contains(text, "ao guide queue") || !strings.Contains(text, "Only mark drafts pending with explicit user authorization") || !strings.Contains(text, "Return pending work to draft before editing") {
			t.Fatal(role, "missing proposal guidance")
		}
	}
	text := buildSystemPromptText(systemPromptConfig{Role: sessionPromptRoleWorker, Standalone: true})
	if strings.Contains(text, "ao guide queue") {
		t.Fatal("standalone offered project proposals")
	}
}
