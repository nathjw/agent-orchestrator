package chat_test

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

type transferDriver struct {
	fakeDriver
	source                             ports.ConversationExport
	settledSource                      *ports.ConversationExport
	imported                           ports.ConversationExport
	seed                               ports.ConversationSeed
	exportErr, importErr, preflightErr error
	exports, imports                   int
	changeSource                       bool
	settledExportErr                   error
}

func (d *transferDriver) ExportConversation(context.Context, ports.ChatResumeConfig) (ports.ConversationExport, error) {
	d.exports++
	if d.exports > 1 && d.settledExportErr != nil {
		return ports.ConversationExport{}, d.settledExportErr
	}
	out := d.source
	if d.settledSource != nil && d.exports > 1 {
		out = *d.settledSource
	}
	if d.changeSource && d.exports > 1 {
		out.Digest = "changed"
	}
	return out, d.exportErr
}
func (d *transferDriver) PreflightConversationTransfer(context.Context, ports.ChatStartConfig) error {
	return d.preflightErr
}
func (d *transferDriver) ImportConversation(_ context.Context, req ports.ConversationSeedRequest) (ports.ConversationSeed, error) {
	d.imports++
	d.imported = req.Export
	want := d.source
	if d.settledSource != nil {
		want = *d.settledSource
	}
	if !reflect.DeepEqual(req.Export, want) {
		return ports.ConversationSeed{}, errors.New("wrong export")
	}
	return d.seed, d.importErr
}

func newTransferHarness(t *testing.T) (*harness, *transferDriver, *ports.ChatResumeConfig) {
	t.Helper()
	st := openStore(t)
	record, _, err := st.GetSession(t.Context(), testSession)
	if err != nil {
		t.Fatal(err)
	}
	record.Harness = domain.HarnessClaudeCode
	if err = st.UpdateSession(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	source := newFakeConversation()
	source.providerConversationID = "claude-native"
	resume := &ports.ChatResumeConfig{}
	driver := &transferDriver{fakeDriver: fakeDriver{conv: source, resumeCfg: resume}, source: ports.ConversationExport{Digest: "source-digest"}, seed: ports.ConversationSeed{NativeID: "dsh-seed", BundleDigest: strings.Repeat("a", 64), SourceDigest: "source-digest", Messages: 4, Events: 13}}
	driver.resume = func(cfg ports.ChatResumeConfig) (ports.ChatConversation, error) {
		c := newFakeConversation()
		c.setCapabilities(productionCaps())
		c.providerConversationID = cfg.ProviderConversationID
		return c, nil
	}
	svc := chatsvc.New(chatsvc.Options{NewID: uuid.NewString, Now: time.Now, Store: st, Reader: fullSnapshotReader(st), Sessions: st, Drivers: fakeRegistry{driver}, Log: slog.New(slog.DiscardHandler)})
	ctrl, err := svc.Start(t.Context(), chatsvc.StartConfig{SessionID: testSession, ProjectID: testProject, Harness: domain.HarnessClaudeCode, DataDir: t.TempDir(), WorkspacePath: t.TempDir(), Model: "claude-original", SystemPrompt: "current Orchestrator instructions"})
	if err != nil {
		t.Fatal(err)
	}
	record, _, err = st.GetSession(t.Context(), testSession)
	if err != nil {
		t.Fatal(err)
	}
	record.Metadata.ProviderConversationID = source.ProviderConversationID()
	record.Metadata.ControllerGeneration = ctrl.Generation()
	if err = st.UpdateSession(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Stop(context.Background(), testSession) })
	return &harness{st: st, svc: svc, ctrl: ctrl, conv: source}, driver, resume
}
func strictTransferRequest() domain.ProviderSwitchRequest {
	return domain.ProviderSwitchRequest{TargetHarness: domain.HarnessDeepSeek, TransferMode: "full", Model: `["local","deepseek-v4.1-flash"]`, IdempotencyKey: "transfer-one"}
}

func TestFullTransferResumesSeedAndPersistsBinding(t *testing.T) {
	h, d, resume := newTransferHarness(t)
	before, err := h.st.ConversationForSession(t.Context(), testSession)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.svc.SwitchProvider(t.Context(), testSession, strictTransferRequest()); err != nil {
		t.Fatal(err)
	}
	if resume.ProviderConversationID != "dsh-seed" || resume.Model != strictTransferRequest().Model || !resume.FullTransfer || resume.TransferDigest != d.seed.BundleDigest || resume.FreshIfMissing {
		t.Fatalf("seed resume=%+v", resume)
	}
	if strings.Contains(resume.SystemPrompt, domain.HandoffNotePrefix) {
		t.Fatal("summarized handoff contaminated full transfer")
	}
	if d.exports != 2 || d.imports != 1 {
		t.Fatalf("exports=%d imports=%d", d.exports, d.imports)
	}
	after, err := h.st.LoadConversationSnapshot(t.Context(), before.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.ActiveBranch.Strategy != domain.ConversationBranchStrategyFullTransfer || after.ActiveBranch.ReplayTruncated || after.ActiveBranch.HandoffNote != "" {
		t.Fatalf("branch=%+v", after.ActiveBranch)
	}
	if len(after.Messages) != 0 || len(after.Turns) != 0 {
		t.Fatal("historical messages were duplicated")
	}
	record, _, err := h.st.GetSession(t.Context(), testSession)
	if err != nil {
		t.Fatal(err)
	}
	if record.Harness != domain.HarnessDeepSeek || !strings.Contains(after.ActiveBranch.TransferManifest, d.seed.BundleDigest) {
		t.Fatal("manifest ownership not committed")
	}
	if after.Conversation.Settings.Model != strictTransferRequest().Model {
		t.Fatal("source model replaced selected target model")
	}
	// Stop/restart reads the binding from durable state, not the old switch pointer.
	if err = h.svc.Stop(t.Context(), testSession); err != nil {
		t.Fatal(err)
	}
	_, err = h.svc.Start(t.Context(), chatsvc.StartConfig{SessionID: testSession, ProjectID: testProject, Harness: domain.HarnessDeepSeek, ProviderConversationID: "dsh-seed", WorkspacePath: resume.WorkspacePath, DataDir: resume.DataDir})
	if err != nil {
		t.Fatal(err)
	}
	if !resume.FullTransfer || resume.TransferDigest != d.seed.BundleDigest || resume.FreshIfMissing {
		t.Fatal("restart lost strict binding")
	}
}

func TestFullTransferFailuresPreserveSource(t *testing.T) {
	for _, failure := range []string{"preflight", "export", "changed", "import", "target"} {
		t.Run(failure, func(t *testing.T) {
			h, d, _ := newTransferHarness(t)
			problem := errors.New("fixture refusal")
			switch failure {
			case "preflight":
				d.preflightErr = problem
			case "export":
				d.exportErr = problem
			case "changed":
				d.changeSource = true
			case "import":
				d.importErr = problem
			case "target":
				d.resume = func(cfg ports.ChatResumeConfig) (ports.ChatConversation, error) {
					if cfg.FullTransfer {
						return nil, problem
					}
					c := newFakeConversation()
					c.providerConversationID = cfg.ProviderConversationID
					return c, nil
				}
			}
			before, err := h.st.ConversationForSession(t.Context(), testSession)
			if err != nil {
				t.Fatal(err)
			}
			if err = h.svc.SwitchProvider(t.Context(), testSession, strictTransferRequest()); err == nil {
				t.Fatal("failure accepted")
			}
			record, _, err := h.st.GetSession(t.Context(), testSession)
			if err != nil {
				t.Fatal(err)
			}
			if record.Harness != domain.HarnessClaudeCode {
				t.Fatal("failed transfer changed ownership")
			}
			after, err := h.st.ConversationForSession(t.Context(), testSession)
			if err != nil || after.ActiveBranchID != before.ActiveBranchID {
				t.Fatal("failed transfer published branch")
			}
			if _, err = h.svc.Controller(testSession); err != nil {
				t.Fatal("source not restored", err)
			}
		})
	}
}

func TestFullTransferAdmissionGatesDoNotExport(t *testing.T) {
	for _, gate := range []string{"busy", "pending approval", "cancelled", "terminated", "missing model", "wrong target"} {
		t.Run(gate, func(t *testing.T) {
			h, d, _ := newTransferHarness(t)
			ctx := t.Context()
			request := strictTransferRequest()
			switch gate {
			case "busy":
				if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "work", Origin: domain.MessageOriginHuman}); err != nil {
					t.Fatal(err)
				}
			case "pending approval":
				completeTurn(t, h, "completed input", "provider-turn-1")
				conversation, err := h.st.ConversationForSession(ctx, testSession)
				if err != nil {
					t.Fatal(err)
				}
				snapshot, err := h.st.LoadConversationSnapshot(ctx, conversation.ID)
				if err != nil {
					t.Fatal(err)
				}
				if err = h.st.UpsertActivity(ctx, conversation.ID, snapshot.Turns[0].ID, domain.ConversationActivity{ID: "pending", ProviderItemID: "pending", Kind: domain.ActivityKindApproval, Status: domain.ActivityStatusPending, RequestID: "pending"}, time.Now()); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "terminated":
				record, _, err := h.st.GetSession(ctx, testSession)
				if err != nil {
					t.Fatal(err)
				}
				record.IsTerminated = gate == "terminated"
				if err = h.st.UpdateSession(ctx, record); err != nil {
					t.Fatal(err)
				}
			case "missing model":
				request.Model = ""
			case "wrong target":
				request.TargetHarness = domain.HarnessCodex
			}
			if err := h.svc.SwitchProvider(ctx, testSession, request); err == nil {
				t.Fatal("gate accepted")
			}
			if d.exports != 0 || d.imports != 0 {
				t.Fatalf("gate touched native data: exports=%d imports=%d", d.exports, d.imports)
			}
		})
	}
}

func TestFullTransferRejectsModelChangeBeforeSaving(t *testing.T) {
	h, driver, resume := newTransferHarness(t)
	if err := h.svc.SwitchProvider(t.Context(), testSession, strictTransferRequest()); err != nil {
		t.Fatal(err)
	}
	ctrl, err := h.svc.Controller(testSession)
	if err != nil {
		t.Fatal(err)
	}
	selected := ctrl.Settings()
	for _, model := range []string{`["local","different"]`, ""} {
		changed := selected
		changed.Model = model
		if _, err = h.svc.SetTurnSettings(t.Context(), testSession, changed); !errors.Is(err, chatsvc.ErrFullTransferModelFixed) {
			t.Fatal("incompatible model was not refused", err)
		}
		if err = ctrl.SetSettings(t.Context(), changed); !errors.Is(err, chatsvc.ErrFullTransferModelFixed) {
			t.Fatal("direct settings bypassed binding", err)
		}
		saved, readErr := h.st.ConversationForSession(t.Context(), testSession)
		if readErr != nil || saved.Settings != selected || ctrl.Settings() != selected {
			t.Fatal("refusal changed settings", readErr)
		}
	}
	selected.ReasoningEffort = "high"
	if _, err = h.svc.SetTurnSettings(t.Context(), testSession, selected); err != nil {
		t.Fatal("same-route settings refused", err)
	}
	if err = h.svc.Stop(t.Context(), testSession); err != nil {
		t.Fatal(err)
	}
	if _, err = h.svc.Start(t.Context(), chatsvc.StartConfig{SessionID: testSession, ProjectID: testProject, Harness: domain.HarnessDeepSeek, ProviderConversationID: "dsh-seed", WorkspacePath: resume.WorkspacePath, DataDir: resume.DataDir}); err != nil {
		t.Fatal("cold resume failed", err)
	}
	if resume.Model != selected.Model {
		t.Fatal("cold resume lost selected route")
	}
	replacement := newFakeConversation()
	replacement.providerConversationID = "claude-replacement"
	driver.conv = replacement
	if err = h.svc.SwitchProvider(t.Context(), testSession, domain.ProviderSwitchRequest{TargetHarness: domain.HarnessClaudeCode, IdempotencyKey: "switch-away"}); err != nil {
		t.Fatal("switch away failed", err)
	}
	if _, err = h.svc.SetTurnSettings(t.Context(), testSession, domain.ConversationSettings{Model: "claude-new"}); err != nil {
		t.Fatal("transfer binding leaked into replacement provider", err)
	}
}

func TestFullTransferFailedSwitchRestoresPolicy(t *testing.T) {
	h, driver, resume := newTransferHarness(t)
	if err := h.svc.SwitchProvider(t.Context(), testSession, strictTransferRequest()); err != nil {
		t.Fatal(err)
	}
	driver.start = func(ports.ChatStartConfig) (ports.ChatConversation, error) {
		return nil, errors.New("target startup failed")
	}
	if err := h.svc.SwitchProvider(t.Context(), testSession, domain.ProviderSwitchRequest{TargetHarness: domain.HarnessClaudeCode, IdempotencyKey: "failed-away"}); err == nil {
		t.Fatal("target failure accepted")
	}
	if !resume.FullTransfer || resume.TransferDigest != driver.seed.BundleDigest || resume.FreshIfMissing {
		t.Fatalf("recovery lost transfer policy: %+v", resume)
	}
	ctrl, err := h.svc.Controller(testSession)
	if err != nil {
		t.Fatal(err)
	}
	selected := ctrl.Settings()
	changed := selected
	changed.Model = `["local","other"]`
	if _, err = h.svc.SetTurnSettings(t.Context(), testSession, changed); !errors.Is(err, chatsvc.ErrFullTransferModelFixed) {
		t.Fatal("recovered model binding missing", err)
	}
	if err = h.svc.Stop(t.Context(), testSession); err != nil {
		t.Fatal(err)
	}
	if _, err = h.svc.Start(t.Context(), chatsvc.StartConfig{SessionID: testSession, ProjectID: testProject, Harness: domain.HarnessDeepSeek, ProviderConversationID: "dsh-seed", WorkspacePath: resume.WorkspacePath, DataDir: resume.DataDir}); err != nil {
		t.Fatal("cold resume failed", err)
	}
	if resume.Model != selected.Model || !resume.FullTransfer || resume.TransferDigest != driver.seed.BundleDigest || resume.FreshIfMissing {
		t.Fatal("cold resume lost binding")
	}
}

func TestFullTransferBranchActivationRestoresPolicy(t *testing.T) {
	h, driver, resume := newTransferHarness(t)
	ctx := t.Context()
	target := newFakeConversation()
	target.providerConversationID = "dsh-seed"
	driver.resume = func(ports.ChatResumeConfig) (ports.ChatConversation, error) { return target, nil }
	if err := h.svc.SwitchProvider(ctx, testSession, strictTransferRequest()); err != nil {
		t.Fatal(err)
	}
	h.conv = target
	replacedTurn := completeTurn(t, h, "continue on target", "target-turn")
	h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return len(s.Messages) == 2 })
	driver.resume = func(cfg ports.ChatResumeConfig) (ports.ChatConversation, error) {
		c := newFakeConversation()
		c.providerConversationID = cfg.ProviderConversationID
		return c, nil
	}
	conversation, err := h.st.ConversationForSession(ctx, testSession)
	if err != nil {
		t.Fatal(err)
	}
	original, err := h.st.ConversationBranch(ctx, conversation.ID, conversation.ActiveBranchID)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.svc.Stop(ctx, testSession); err != nil {
		t.Fatal(err)
	}
	sibling := original
	sibling.ID = "native-sibling"
	sibling.ParentBranchID = original.ID
	sibling.ReplacedTurnID = replacedTurn
	sibling.ProviderConversationID = "native-sibling-session"
	sibling.ProviderScopeID = sibling.ID
	sibling.Strategy = domain.ConversationBranchStrategyNative
	sibling.TransferManifest = ""
	if err = h.st.CreateAndActivateConversationBranch(ctx, testSession, sibling, "sibling-generation", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = h.svc.Start(ctx, chatsvc.StartConfig{SessionID: testSession, ProjectID: testProject, Harness: domain.HarnessDeepSeek, ProviderConversationID: sibling.ProviderConversationID, WorkspacePath: resume.WorkspacePath, DataDir: resume.DataDir}); err != nil {
		t.Fatal(err)
	}
	if _, err = h.svc.ActivateBranch(ctx, testSession, original.ID); err != nil {
		t.Fatal(err)
	}
	if !resume.FullTransfer || resume.TransferDigest != driver.seed.BundleDigest || resume.FreshIfMissing {
		t.Fatal("reactivation lost strict resume policy")
	}
	ctrl, err := h.svc.Controller(testSession)
	if err != nil {
		t.Fatal(err)
	}
	changed := ctrl.Settings()
	changed.Model = "different"
	if _, err = h.svc.SetTurnSettings(ctx, testSession, changed); !errors.Is(err, chatsvc.ErrFullTransferModelFixed) {
		t.Fatal("reactivation lost model policy", err)
	}
}

func TestFullTransferRetryNormalizesOperationKey(t *testing.T) {
	h, driver, _ := newTransferHarness(t)
	request := strictTransferRequest()
	request.IdempotencyKey = " \t" + request.IdempotencyKey + "\n"
	if err := h.svc.SwitchProvider(t.Context(), testSession, request); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.SwitchProvider(t.Context(), testSession, strictTransferRequest()); !errors.Is(err, domain.ErrProviderAlreadyActive) {
		t.Fatal("canonical retry did not find committed transfer", err)
	}
	if driver.imports != 1 {
		t.Fatal("retry imported twice")
	}
}

func TestFullTransferSettledBookkeeping(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		raw                               string
		capturedBoundary, settledBoundary int
		allowed                           bool
	}{
		{"append bookkeeping", "history\ncost-state\n", 8, 8, true},
		{"append history", "history\nnew-history\n", 8, 20, false},
		{"rewrite prefix", "changed\ncost-state\n", 8, 8, false},
		{"removed prefix", "history", 8, 8, false},
		{"missing proof", "history\ncost-state\n", 0, 0, false},
		{"invalid boundary", "history\ncost-state\n", 99, 99, false},
		{"different boundary", "history\ncost-state\n", 8, 7, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, d, _ := newTransferHarness(t)
			d.source.RawSource = []byte("history\n")
			d.source.HistoryBytes = tc.capturedBoundary
			settled := d.source
			settled.Digest = "settled-digest"
			settled.RawSource = []byte(tc.raw)
			settled.HistoryBytes = tc.settledBoundary
			d.settledSource = &settled
			err := h.svc.SwitchProvider(t.Context(), testSession, strictTransferRequest())
			if tc.allowed {
				if err != nil || d.imports != 1 || !reflect.DeepEqual(d.imported, settled) {
					t.Fatalf("complete settled snapshot was not imported: %v", err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), "source changed after capture") || d.imports != 0 {
					t.Fatalf("unproven source mutation accepted: %v", err)
				}
				record, _, readErr := h.st.GetSession(t.Context(), testSession)
				if readErr != nil || record.Harness != domain.HarnessClaudeCode {
					t.Fatal("source not restored", readErr)
				}
			}
		})
	}
}

func TestFullTransferLateExportRefusalPreservesDetailsAndSource(t *testing.T) {
	h, d, _ := newTransferHarness(t)
	problem := errors.New("Claude full transfer refused: unsupported record type \"future-record\"\nSource compatibility scan: fixture finding")
	d.settledExportErr = problem
	before, err := h.st.ConversationForSession(t.Context(), testSession)
	if err != nil {
		t.Fatal(err)
	}
	_, switched, err := h.svc.SwitchProviderAndSend(t.Context(), testSession, strictTransferRequest(), ports.ChatUserMessage{Text: "continue", Origin: domain.MessageOriginHuman, ClientMessageID: "late-refusal"})
	var refusal *domain.ProviderSwitchError
	if switched || !errors.As(err, &refusal) || refusal.Kind != domain.ProviderSwitchRefusalUnsupported || refusal.Detail != problem.Error() || !errors.Is(err, problem) {
		t.Fatalf("late refusal lost its classification or diagnostic: switched=%v err=%v", switched, err)
	}
	if d.exports != 2 || d.imports != 0 {
		t.Fatalf("exports=%d imports=%d", d.exports, d.imports)
	}
	record, _, err := h.st.GetSession(t.Context(), testSession)
	if err != nil || record.Harness != domain.HarnessClaudeCode {
		t.Fatal("source owner changed", err)
	}
	after, err := h.st.ConversationForSession(t.Context(), testSession)
	if err != nil || after.ActiveBranchID != before.ActiveBranchID {
		t.Fatal("failed transfer published a branch", err)
	}
	if _, err := h.svc.Controller(testSession); err != nil {
		t.Fatal("source was not restored", err)
	}
}
