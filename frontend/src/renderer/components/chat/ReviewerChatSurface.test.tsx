import { TurnChangedFiles } from "./ChatTimelineItems";
import { TooltipProvider } from "../ui/tooltip";
import type { WorkspaceSession } from "../../types/workspace";
import { sessionUiKey } from "../../lib/hosts";
import { ContextMeter } from "./ContextMeter";
import { useSessionInsightsStore } from "../../stores/session-insights-store";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ChatModel, TurnSettings } from "../../types/conversation";
import { useUiStore } from "../../stores/ui-store";
import { ReviewerChatSurface } from "./ReviewerChatSurface";

const mocks = vi.hoisted(() => ({ openSessionLink: vi.fn(), chooseSettings: vi.fn(), resumeAgent: vi.fn(), compact: vi.fn() }));

vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: (key: string) => key }) }));
vi.mock("../../hooks/useReviewerConversation", () => ({
	useReviewerConversation: () => ({
		snapshot: { sessionId: "review-session", controller: { state: "ready" } },
		isLoading: false,
		error: undefined,
		hasOlder: false,
		isLoadingOlder: false,
		loadOlder: vi.fn(),
	}),
	useReviewerConversationModels: () => ({ models: [{ id: "review-model", displayName: "Review model", efforts: ["high"] }], error: undefined }),
	useReviewerConversationCommands: () => ({
		chooseSettings: mocks.chooseSettings,
		resumeAgent: mocks.resumeAgent,
		compact: mocks.compact,
		compacting: true,
		compactUnavailable: "Stop the current turn before compacting",
		busy: false,
		error: undefined,
		send: vi.fn(),
		resolve: vi.fn(),
		resolveInput: vi.fn(),
		interrupt: vi.fn(),
	}),
}));
vi.mock("../../lib/use-session-link-navigation", () => ({
	useSessionLinkNavigation: () => mocks.openSessionLink,
}));
vi.mock("./ChatWorkspace", () => ({
	ChatWorkspace: ({ onCompact, compacting, compactUnavailable, onOpenFile, inspectionSessionId, inspectionReviewId, remoteHostId, sessionTitle, onOpenShell, openingShell, shellError, onResumeAgent, onSessionLinkOpen, draftOwner, models, onChooseSettings, approvalModes, annotationNavigationRequest, onAnnotationNavigationHandled }: { onCompact?: () => void; compacting?: boolean; compactUnavailable?: string; onOpenFile?: (path: string, line?: number) => void; inspectionSessionId?: string | null; inspectionReviewId?: string; remoteHostId?: string; sessionTitle?: string; onOpenShell?: () => void; openingShell?: boolean; shellError?: string; onResumeAgent?: () => void; onSessionLinkOpen?: (url: string) => void; draftOwner?: { sessionId: string }; models?: ChatModel[]; onChooseSettings?: (settings: TurnSettings) => void; approvalModes?: string[]; annotationNavigationRequest?: { id: string; messageId?: string }; onAnnotationNavigationHandled?: (id: string) => void }) => (
		<>
		<button type="button" onClick={onCompact} data-compacting={String(compacting)} data-unavailable={compactUnavailable}>Compact review</button>
		<TooltipProvider><TurnChangedFiles diff={{ files: [{ path: "Dockerfile", status: "modified", additions: 1, deletions: 0 }] }} onOpenFile={onOpenFile} /></TooltipProvider>
		<ContextMeter sessionId={inspectionSessionId ?? undefined} reviewId={inspectionReviewId} hostId={remoteHostId} sessionTitle={sessionTitle} />
		<button type="button" data-message-id={annotationNavigationRequest?.messageId} onClick={() => annotationNavigationRequest && onAnnotationNavigationHandled?.(annotationNavigationRequest.id)}>Navigation request</button>
		{onResumeAgent ? <button onClick={onResumeAgent}>Resume agent</button> : null}
		{onOpenShell ? <button type="button" data-opening={String(Boolean(openingShell))} data-error={shellError} onClick={onOpenShell}>Open shell</button> : null}
		<button type="button" data-draft-owner={draftOwner?.sessionId} onClick={() => onSessionLinkOpen?.("ao://sessions/project/session")}>
			Open session
		</button>
		<button type="button" data-approval-modes={approvalModes?.join(",")} onClick={() => onChooseSettings?.({ model: models?.[0]?.id, reasoningEffort: "high", approvalMode: "auto" })}>Choose reviewer settings</button>
		</>
	),
}));

describe("ReviewerChatSurface", () => {
	it("exposes review compaction and its status to the shared slash command", () => {
		render(<ReviewerChatSurface workerSessionId="worker-1" reviewId="review-1" />);
		const compact = screen.getByRole("button", { name: "Compact review" });
		expect(compact).toHaveAttribute("data-compacting", "true");
		expect(compact).toHaveAttribute("data-unavailable", "Stop the current turn before compacting");
		fireEvent.click(compact);
		expect(mocks.compact).toHaveBeenCalledOnce();
	});

	it("opens a reviewer diff's extensionless file without cwd or catalog hints", async () => {
		useUiStore.setState({ inspectorSessions: {} });
		const workerSession = { id: "worker-files", hostId: "review-host" } as WorkspaceSession;
		render(<ReviewerChatSurface workerSessionId={workerSession.id} workerSession={workerSession} reviewId="review-files" hostId="review-host" />);
		fireEvent.click(screen.getByRole("button", { name: "Open Dockerfile in Files" }));
		await waitFor(() => expect(useUiStore.getState().inspectorSessions[sessionUiKey(workerSession.id, "review-host")]).toMatchObject({ view: "files", fileLinkRequest: { path: "Dockerfile" } }));
	});

	beforeEach(() => { mocks.openSessionLink.mockReset(); mocks.chooseSettings.mockReset(); });

	it("opens inspection for the selected reviewer on its host before usage is reported", () => {

		try {
			const { rerender } = render(<ReviewerChatSurface workerSessionId="worker-1" reviewId="primary" hostId="asb" />);
			fireEvent.click(screen.getByRole("button", { name: "Inspect context" }));
			expect(useSessionInsightsStore.getState().target).toEqual({
				hostId: "asb", sessionId: "worker-1", reviewId: "primary", title: "terminal.reviewer", view: "context",
			});
			rerender(<ReviewerChatSurface workerSessionId="worker-1" reviewId="supporting" hostId="other-host" allowResume={false} />);
			fireEvent.click(screen.getByRole("button", { name: "Inspect context" }));
			expect(useSessionInsightsStore.getState().target).toMatchObject({ hostId: "other-host", reviewId: "supporting", sessionId: "worker-1" });
		} finally {
			vi.unstubAllEnvs();
			useSessionInsightsStore.getState().close();
		}
	});

	it("connects the shared Resume control to reviewer recovery for its worker owner", () => {
		render(<ReviewerChatSurface workerSessionId="worker-1" reviewId="review-1" />);
		fireEvent.click(screen.getByRole("button", { name: "Resume agent" }));
		expect(mocks.resumeAgent).toHaveBeenCalledWith("worker-1");
	});

	// #6064: the stopped banner promises a shell, so the reviewer pane must offer one.
	it("forwards the worker's Open shell lever to the stopped reviewer banner", () => {
		const openShell = vi.fn();
		const { rerender } = render(<ReviewerChatSurface workerSessionId="worker-1" reviewId="review-1" onOpenShell={openShell} openingShell shellError="no shell" />);
		const button = screen.getByRole("button", { name: "Open shell" });
		expect(openShell).not.toHaveBeenCalled();
		expect(button).toHaveAttribute("data-opening", "true");
		expect(button).toHaveAttribute("data-error", "no shell");
		fireEvent.click(button);
		expect(openShell).toHaveBeenCalledOnce();
		// An unreachable host cannot open a shell either.
		rerender(<ReviewerChatSurface workerSessionId="worker-1" reviewId="review-1" hostUnreachable onOpenShell={openShell} />);
		expect(screen.queryByRole("button", { name: "Open shell" })).not.toBeInTheDocument();
	});

	it("routes session links through in-app navigation", () => {
		render(<ReviewerChatSurface workerSessionId="worker-1" reviewId="review-1" />);
		fireEvent.click(screen.getByRole("button", { name: "Open session" }));
		expect(mocks.openSessionLink).toHaveBeenCalledWith("ao://sessions/project/session");
	});

	it("exposes reviewer models and effort while keeping unattended permissions fixed", () => {
		render(<ReviewerChatSurface workerSessionId="worker-1" reviewId="review-1" />);
		const choose = screen.getByRole("button", { name: "Choose reviewer settings" });
		expect(choose).toHaveAttribute("data-approval-modes", "auto");
		fireEvent.click(choose);
		expect(mocks.chooseSettings).toHaveBeenCalledWith({ model: "review-model", reasoningEffort: "high", approvalMode: "auto" });
	});

	it("applies a palette hit once, to the reviewer chat it names", () => {
		useUiStore.setState({ chatMessageFocusRequest: null });
		const { rerender } = render(<ReviewerChatSurface workerSessionId="worker-1" reviewId="review-1" />);
		act(() => useUiStore.getState().requestChatMessageFocus("worker-1", "m1", "flaky login", "review-1"));
		const request = () => screen.getByRole("button", { name: "Navigation request" });
		expect(request()).toHaveAttribute("data-message-id", "m1");
		// Another review's chat in the same surface must not get review 1's target.
		rerender(<ReviewerChatSurface workerSessionId="worker-1" reviewId="review-2" />);
		expect(request()).not.toHaveAttribute("data-message-id");
		rerender(<ReviewerChatSurface workerSessionId="worker-1" reviewId="review-1" />);
		expect(request()).toHaveAttribute("data-message-id", "m1");
		// Once the chat applied it, a later mount never replays it.
		fireEvent.click(request());
		expect(request()).not.toHaveAttribute("data-message-id");
	});

	it("keeps reviewer drafts isolated across remote hosts", () => {
		render(<ReviewerChatSurface workerSessionId="worker-1" reviewId="review-1" hostId="https://remote.example" />);
		expect(screen.getByRole("button", { name: "Open session" })).toHaveAttribute(
		"data-draft-owner",
		"remote:https%3A%2F%2Fremote.example:review%3Areview-1",
	);
	});
});

it("keeps supporting history readable without offering the primary restore action", () => {
 render(<ReviewerChatSurface workerSessionId="worker-1" reviewId="supporting-review" allowResume={false} />);
 expect(screen.queryByRole("button", {name:"Resume agent"})).not.toBeInTheDocument();
 expect(screen.getByRole("button", {name:"Open session"})).toBeInTheDocument();
});
