package workflow

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/github"
	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func TestWorkflowPublishedThreads(t *testing.T) {
	var submission PanelSubmission
	submission.RunID = "pass"
	submission.Body = "report"
	submission.Verdict = domain.VerdictChangesRequested
	submission.Required = []RequiredComment{{File: "main.go", Line: 7, Body: "fix"}}
	run := domain.ReviewRun{ID: "pass", PRURL: "https://github.com/o/r/pull/1", TargetSHA: "head"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"data":{"repo":{"pullRequest":{
 "reviewSummaries":{"nodes":[{"id":"PRR_node","state":"COMMENTED","url":"https://github.com/o/r/pull/1#pullrequestreview-42","body":%q,"author":{"login":"owner"},"commit":{"oid":"head"}}]},
 "reviewThreads":{"pageInfo":{"hasPreviousPage":false},"nodes":[{"id":"PRRT_thread","path":"main.go","line":7,"isResolved":false,
 "comments":{"pageInfo":{"hasNextPage":false},"nodes":[
 {"id":"PRRC_1","pullRequestReview":{"databaseId":42},"author":{"login":"owner"},"body":":robot: fix"},
 {"id":"PRRC_2","pullRequestReview":{"databaseId":43},"author":{"login":"owner"},"body":":robot: unrelated"}]}}]}
 }}}}`, reviewBody(run, submission))
	}))
	defer srv.Close()
	provider, err := github.NewProvider(github.ProviderOptions{GraphQLURL: srv.URL})
	must(t, err)
	pub := publicationTarget{provider: provider, login: "owner"}
	receipt, err := pub.receipt(t.Context(), ports.SCMPRRef{Repo: ports.SCMRepo{Owner: "o", Name: "r"}, Number: 1}, run, submission)
	must(t, err)
	if receipt.ID != "42" || receipt.Summary.ID != "PRR_node" || len(receipt.Comments) != 1 || receipt.Comments[0].ID != "PRRC_1" {
		t.Fatalf("wrong review %+v", receipt)
	}
}

type deferredLead struct {
	Sessions
	attempts, accepted int
}

func (l *deferredLead) SendWorkflowBrief(context.Context, domain.SessionID, string, string) error {
	l.attempts++
	if l.attempts == 1 {
		return ports.ErrWorkflowOpeningDeferred
	}
	l.accepted++
	return nil
}
func TestWorkflowDeferredPlanning(t *testing.T) {
	h := fixture(t, implementation, false)
	host := livePlanning(h, domain.PlanningWorkflow)
	lead := &deferredLead{}
	host.Sessions = lead
	for range 4 {
		advanceLive(h, host)
	}
	if lead.attempts != 2 || lead.accepted != 1 {
		t.Fatalf("attempts %d accepted %d", lead.attempts, lead.accepted)
	}
}
func TestWorkflowTruncatedReader(t *testing.T) {
	h := fixture(t, implementation, false)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Length", "100")
		fmt.Fprint(w, `{"choices":[`)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	t.Setenv("AO_WORKFLOW_DEEPSEEK_HARNESS_PORT", u.Port())
	host := livePlanning(h, "team.specification@1")
	advanceLive(h, host)
	h.now = h.now.Add(2 * lease)
	for range 2 {
		advanceLive(h, host)
	}
	view := h.view()
	if calls.Load() != 1 || len(view.Commands) != 1 || view.Commands[0].Status != "inspection" {
		t.Fatalf("calls %d, open commands %d", calls.Load(), len(view.Commands))
	}
}

func TestWorkflowAsyncReaderGate(t *testing.T) {
	h := fixture(t, implementation, false)
	gate := &dispatch.Gate{}
	testReaders(t, func(_ string, _ assignment) string {
		if gate.Pause() {
			gate.Resume()
			t.Error("update admitted during inference")
		}
		return `{"content":"draft"}`
	})
	host := livePlanning(h, "team.specification@1")
	host.Merge.DispatchGate = gate
	var scheduled func() error
	host.scheduleReader = func(work func() error) { scheduled = work }
	advanceLive(h, host)
	if scheduled == nil {
		t.Fatal("no asynchronous work")
	}
	if gate.Pause() {
		gate.Resume()
		t.Error("update admitted before scheduled reader started")
	}
	must(t, scheduled())
	h.gate("approve")
	if !gate.Pause() {
		t.Fatal("gate leaked after receipt")
	}
	gate.Resume()
}

func TestWorkflowQueueDocument(t *testing.T) {
	for _, outcome := range []string{"approve", "rejected", "exhausted", "insufficient"} {
		t.Run(outcome, func(t *testing.T) {
			testReaders(t, func(_ string, _ assignment) string { return `{"content":"draft"}` })
			ref := "team.specification@1"
			if outcome == "insufficient" {
				ref = "team.research@1"
			}
			l := launchQueueDefinition(t, false, beforeTick, ref, domain.TaskPlanning)
			h := l.h
			l.host.Versions = artifactversions.New(h.Store, h.dir, nil)
			advanceLive(h, l.host)
			switch outcome {
			case "approve", "rejected":
				choice := "approve"
				if outcome == "rejected" {
					choice = "reject"
				}
				must(t, h.Decide(h.ctx, h.id, h.gate(choice)))
			case "exhausted":
				for range 3 {
					must(t, h.Decide(h.ctx, h.id, h.gate("revise")))
					advanceLive(h, l.host)
				}
			}
			for range 2 {
				advanceLive(h, l.host)
			}
			_, pending, err := h.Store.WorkflowChatOpening(h.ctx, h.id.Root)
			must(t, err)
			request, found, err := h.Store.GetCoordinationWork(h.ctx, domain.WorkQueueLeadRequestID(l.item.ID))
			must(t, err)
			if !found || pending || request.Phase != "finished" || request.AcceptedAt != nil || request.DispatchStartedAt != nil || l.lead.sends != 0 {
				t.Fatalf("opening pending %v, request %s/%s, sends %d", pending, request.Phase, request.Outcome, l.lead.sends)
			}
			if outcome != "approve" {
				if request.Outcome != "failed" || h.view().State.Outcome != outcome {
					t.Fatalf("request %s, run %s", request.Outcome, h.view().State.Outcome)
				}
				return
			}
			task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			if request.Outcome != "completed" || !task.OutputReady || len(h.view().Signals) != 0 {
				t.Fatal("expected presentation awaiting acceptance")
			}
			_, err = taskworkflow.New(h.Store, stopEffects{h: h}).Run(h.ctx, taskworkflow.Request{TaskID: h.id.Root, Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision, RequestID: "accept-document"})
			must(t, err)
			for range 3 {
				advanceLive(h, l.host)
			}
			saved, _, err := h.Store.GetWorkQueueItem(h.ctx, l.item.ID)
			must(t, err)
			if saved.Outcome != "completed" || len(h.view().Signals) != 1 || h.view().Signals[0].Receipt == "" || l.lead.sends != 0 {
				t.Fatalf("lane outcome %q signals %+v", saved.Outcome, h.view().Signals)
			}
		})
	}
}

func TestWorkflowDocumentDrainsQueuedFollowup(t *testing.T) {
	for _, launch := range []string{"direct", "tracked"} {
		for _, choice := range []string{"approve", "reject"} {
			t.Run(launch+"/"+choice, func(t *testing.T) {
				testReaders(t, func(_ string, _ assignment) string { return `{"content":"draft"}` })
				var h *harness
				var host *Host
				if launch == "direct" {
					h = fixture(t, implementation, false)
					host = livePlanning(h, "team.specification@1")
				} else {
					l := launchQueueDefinition(t, false, beforeTick, "team.specification@1", domain.TaskPlanning)
					h, host = l.h, l.host
					host.Versions = artifactversions.New(h.Store, h.dir, nil)
				}
				rec, _, err := h.Store.GetSession(h.ctx, h.id.Root)
				must(t, err)
				_, chat := openingController(t, h, rec)
				host.DrainChatQueue = chat.chat.DrainQueued
				advanceLive(h, host)
				turn, err := chat.chat.Send(h.ctx, rec.ID, ports.ChatUserMessage{Text: "follow-up", Origin: domain.MessageOriginHuman, ClientMessageID: "second"})
				must(t, err)
				if turn.State != domain.TurnStateQueued {
					t.Fatal(turn.State)
				}
				must(t, h.Decide(h.ctx, h.id, h.gate(choice)))
				for range 3 {
					owners, err := h.Store.LiveWorkflows(h.ctx)
					must(t, err)
					for _, o := range owners {
						if o.Root == string(rec.ID) {
							must(t, host.advance(h.ctx, o))
						}
					}
				}
				if len(chat.sends) != 1 || <-chat.sends != "follow-up" {
					t.Fatal("expected only the queued follow-up")
				}
				task, _, err := h.Store.GetTaskWorkflow(h.ctx, rec.ID)
				must(t, err)
				if task.OutputReady != (choice == "approve") || task.CompletedAt != nil {
					t.Fatal("unexpected acceptance state")
				}
			})
		}
	}
}

func TestWorkflowUnassignedDocument(t *testing.T) {
	for _, tc := range []struct{ ref, brief string }{{"team.specification@1", ""}, {"team.research@1", "retained brief"}} {
		t.Run(tc.ref, func(t *testing.T) {
			h := fixture(t, implementation, false)
			var calls atomic.Int32
			testReaders(t, func(string, assignment) string { calls.Add(1); return `{"content":"draft"}` })
			host := provisionPlanning(h, tc.ref, tc.brief, false)
			for range 3 {
				advanceLive(h, host)
			}
			v := h.view()
			if calls.Load() != 0 || len(v.Commands) != 0 || len(v.State.Replies) != 0 || v.State.Outcome != "" || len(v.State.Failures) != 0 {
				t.Fatalf("unassigned launch made %d requests, %d commands, %d replies, outcome %q", calls.Load(), len(v.Commands), len(v.State.Replies), v.State.Outcome)
			}
		})
	}
}
