import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useContext } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { chatFixtureLongHistory } from "../../lib/chat-fixture";
import { renderChat } from "../../test/render-chat";
import { ChatWorkspace } from "./ChatWorkspace";
import { ChatCostProvider, ChatCosts, CostDisplayToggle, type TurnCost } from "./ChatCosts";
import { TimelineClockScope, TimelineRow } from "./TimelineTimestamp";

const { get, host } = vi.hoisted(() => ({ get: vi.fn(), host: vi.fn() }));
vi.mock("../../lib/host-clients", async original => ({
	...await original<typeof import("../../lib/host-clients")>(),
	clientForSessionHost: host,
}));

const snapshot = { ...chatFixtureLongHistory(2), harness: "claude-code" };
const [first, second] = snapshot.turns;
const middle = snapshot.items[4].createdAt;
const cost: TurnCost = { turnId: first.id, amount: 0.62, intervals: [
	{ from: first.startedAt!, at: middle, before: 0, after: 0.5, amount: 0.5 },
	{ from: middle, at: first.completedAt!, before: 0.5, after: 0.62, amount: 0.12 },
] };
const cheap: TurnCost = { turnId: second.id, amount: 0.08, intervals: [
	{ from: second.startedAt!, at: second.completedAt!, before: 0.62, after: 0.7, amount: 0.08 },
] };
function load() {
	host.mockReturnValue({ GET: get });
	get.mockImplementation((path: string) => Promise.resolve({
		response: { status: 200 }, data: path.endsWith("/chat-costs") ? { turns: [cheap, cost], truncated: false }
			: path.endsWith("/cost") ? { supported: true, amount: 0.7, source: "claude" } : {},
	}));
}
afterEach(() => { vi.clearAllMocks(); localStorage.removeItem("ao.chat.costDisplay"); });

it("shows a single total on Worked, reveals small costs, and navigates from the host session meter", async () => {
	load();
	const user = userEvent.setup();
	renderChat(<ChatWorkspace snapshot={snapshot} remoteHostId="test-host" />);
	const total = await screen.findByRole("button", { name: "Turn $0.62" });
	expect(total.closest("[data-turn-worked]")).toBeTruthy();
	expect(total).toHaveAttribute("data-visible", "true");
	const small = screen.getByRole("button", { name: "Turn $0.08" });
	expect(small).toHaveAttribute("data-visible", "false");
	const prompt = document.querySelectorAll("[data-cost-prompt]")[1];
	fireEvent.pointerEnter(prompt);
	expect(small.closest(".chat-timed-row")).toHaveAttribute("data-cost-reveal");
	fireEvent.pointerLeave(prompt);
	expect(small.closest(".chat-timed-row")).not.toHaveAttribute("data-cost-reveal");
	const meter = await screen.findByLabelText("Session cost: $0.70 USD estimated");
	await user.click(meter);
	const menu = await screen.findByRole("dialog", { name: "Chat costs" });
	await user.click(within(menu).getByRole("button", { name: "All" }));
	expect(small).toHaveAttribute("data-visible", "true");
	await user.click(within(menu).getByRole("button", { name: /round 1/ }));
	const increase = await screen.findByRole("button", { name: "Reported increase +$0.50" });
	const subtotal = screen.getByRole("button", { name: "Turn $0.62" });
	expect(subtotal).toHaveClass("chat-cost-inline");
	await user.click(subtotal);
	expect(await screen.findByRole("dialog", { name: "Turn" })).toHaveTextContent("$0.00 → $0.62");
	await user.keyboard("{Escape}");
	expect(screen.getByRole("button", { name: "Reported increase +$0.12" })).toHaveAttribute("data-visible", "true");
	await user.click(increase);
	expect(await screen.findByRole("dialog", { name: "Reported increase" })).toHaveTextContent("$0.00 → $0.50");
	await user.keyboard("{Escape}");
	await user.click(document.querySelector(".chat-worked-trigger")!);
	await waitFor(() => expect(screen.getByRole("button", { name: "Turn $0.62" })).toHaveClass("chat-cost"));
	expect(host).toHaveBeenCalledWith("test-host");
});

it("shows the Show all costs toggle only where the harness reports costs and persists the choice", async () => {
	load();
	const user = userEvent.setup();
	const view = renderChat(<ChatWorkspace snapshot={snapshot} remoteHostId="test-host" />);
	const toggle = await screen.findByRole("checkbox", { name: "Show all costs" });
	expect(toggle).not.toBeChecked();
	const small = await screen.findByRole("button", { name: "Turn $0.08" });
	expect(small).toHaveAttribute("data-visible", "false");
	await user.click(toggle);
	expect(toggle).toBeChecked();
	expect(small).toHaveAttribute("data-visible", "true");
	expect(localStorage.getItem("ao.chat.costDisplay")).toBe("all");
	await user.click(toggle);
	expect(toggle).not.toBeChecked();
	expect(small).toHaveAttribute("data-visible", "false");
	expect(localStorage.getItem("ao.chat.costDisplay")).toBe("high");
	view.rerender(<ChatWorkspace snapshot={{ ...snapshot, harness: "codex" }} remoteHostId="test-host" />);
	expect(screen.queryByRole("checkbox", { name: "Show all costs" })).not.toBeInTheDocument();
});

it("places one Show all costs toggle beside the thinking preference in the composer settings", async () => {
	load();
	renderChat(<ChatWorkspace snapshot={snapshot} remoteHostId="test-host" onChooseSettings={vi.fn()} />);
	expect(await screen.findByRole("checkbox", { name: "Keep thinking collapsed" })).toBeInTheDocument();
	expect(await screen.findByRole("checkbox", { name: "Show all costs" })).toBeInTheDocument();
	expect(screen.getAllByRole("checkbox", { name: "Show all costs" })).toHaveLength(1);
});

function CostSupportProbe() {
	const costs = useContext(ChatCosts);
	return <span data-testid="cost-support">{costs?.supported === undefined ? "loading" : costs.supported ? "supported" : "unsupported"}</span>;
}

it.each([404, 501])("hides the Show all costs toggle when the host does not support chat costs (%s)", async (status) => {
	const pending = Promise.withResolvers<{ response: { status: number } }>();
	host.mockReturnValue({ GET: get });
	get.mockImplementation((path: string) => path.endsWith("/chat-costs")
		? pending.promise
		: Promise.resolve({ response: { status: 200 }, data: { supported: true, amount: 0.7, source: "claude" } }));
	renderChat(<ChatCostProvider snapshot={snapshot} hostId="old" running={false}>
		<CostSupportProbe />
		<CostDisplayToggle />
	</ChatCostProvider>);
	await waitFor(() => expect(get).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/chat-costs", expect.anything()));
	expect(screen.getByTestId("cost-support")).toHaveTextContent("loading");
	expect(screen.queryByRole("checkbox", { name: "Show all costs" })).not.toBeInTheDocument();
	pending.resolve({ response: { status } });
	await waitFor(() => expect(screen.getByTestId("cost-support")).toHaveTextContent("unsupported"));
	expect(screen.queryByRole("checkbox", { name: "Show all costs" })).not.toBeInTheDocument();
});

it("keeps shared intervals together and never attributes lead prices to a nested transcript or reviewer", async () => {
	load();
	const view = renderChat(<ChatCostProvider snapshot={snapshot} hostId="review-host" reviewId="review" running={false}>
		<TimelineClockScope costs><div data-cost-turn={first.id}>
			<TimelineRow at={snapshot.items[1].createdAt}>Read files</TimelineRow>
			<TimelineRow at={middle}>Edit file</TimelineRow>
			<TimelineClockScope><TimelineRow at={middle}>Child</TimelineRow></TimelineClockScope>
			<TimelineRow at={first.completedAt}>Answer</TimelineRow>
		</div></TimelineClockScope>
	</ChatCostProvider>);
	await waitFor(() => expect(view.container.querySelectorAll("[data-cost-range]")).toHaveLength(2));
	expect(screen.getAllByText("+$0.50")).toHaveLength(1);
	expect(screen.getByText("Child").closest(".chat-timed-row")).not.toHaveAttribute("data-cost-range");
	expect(get).toHaveBeenCalledTimes(1);
	expect(get).toHaveBeenCalledWith("/api/v1/reviews/{reviewId}/chat-costs", expect.objectContaining({ params: { path: { reviewId: "review" } } }));
});

it("does no cost IO for other harnesses and leaves older hosts unchanged", async () => {
	load();
	const provider = (harness: string) => <ChatCostProvider snapshot={{ ...snapshot, harness }} hostId="old" running={false}>
		<TimelineClockScope costs><div data-cost-turn={first.id}><TimelineRow at={middle}>Message</TimelineRow></div></TimelineClockScope>
	</ChatCostProvider>;
	const view = renderChat(provider("codex"));
	expect(get).not.toHaveBeenCalled();
	get.mockResolvedValue({ response: { status: 404 } });
	view.rerender(provider("claude-code"));
	await waitFor(() => expect(get).toHaveBeenCalledOnce());
	expect(view.container.querySelector(".chat-cost")).toBeNull();
});
