import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { WorkflowRun } from "./WorkflowRun";

const host = vi.hoisted(() => ({ GET: vi.fn(), POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(cleanup);

it("retains notes and the decision receipt on reconnect and requires feedback to revise", async () => {
	const user = userEvent.setup();
	const step = {
		path: "$/0",
		key: "decision",
		name: "Ready?",
		revision: 3,
		status: "gate",
		attempt: 1,
		evidence: "version-a",
		detail: "Pinned proposal",
		choices: ["approve", "revise"],
		requireNotes: ["revise"],
	};
	host.GET.mockResolvedValue({ data: { run: "run", revision: 5, steps: [step] } });
	host.POST.mockRejectedValueOnce(new Error("Lost response")).mockResolvedValueOnce({ data: {} });
	const cache = new QueryClient();
	render(
		<QueryClientProvider client={cache}>
			<WorkflowRun hostId="h" id="lead" />
		</QueryClientProvider>,
	);
	await screen.findByText("Pinned proposal");
	const revise = screen.getByRole("button", { name: "revise" });
	expect(revise).toBeDisabled();
	await user.type(screen.getByLabelText("Decision notes"), "Update tests");
	await user.click(revise);
	await screen.findByText("Lost response");
	await cache.invalidateQueries({ queryKey: ["workflow-run", "h", "lead"] });
	expect(screen.getByLabelText("Decision notes")).toHaveValue("Update tests");
	await user.click(revise);
	await waitFor(() => expect(host.POST).toHaveBeenCalledTimes(2));
	const first = host.POST.mock.calls[0][1].body;
	expect(first).toEqual({
		run: "run",
		revision: 3,
		key: "decision",
		evidence: "version-a",
		choice: "revise",
		notes: "Update tests",
		requestId: expect.any(String),
	});
	expect(host.POST.mock.calls[1][1].body).toEqual(first);
});

it("distinguishes a reported zero from an unavailable reader cost", async () => {
	const usage = { harness: "claude-code", model: "trial", inputTokens: 13, outputTokens: 7 };
	const steps = [undefined, 0].map((costUSD, index) => ({
		path: "$/reader",
		name: "reader",
		revision: index + 1,
		status: "settled",
		attempt: index + 1,
		usage: { ...usage, costUSD },
	}));
	host.GET.mockResolvedValue({ data: { run: "run", revision: 2, steps } });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowRun hostId="h" id="lead" />
		</QueryClientProvider>,
	);
	expect(await screen.findByText(/Cost unavailable · 13 input tokens/)).toBeInTheDocument();
	expect(screen.getByText(/\$0 USD · 13 input tokens/)).toBeInTheDocument();
});
