import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { WorkflowRun } from "./WorkflowRun";
import implementationRun from "./testdata/implementation-run.json";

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

it("links each attempt to its own task agent and turn", async () => {
	const steps = [1, 2].map((attempt) => ({
		path: "$/assessment",
		name: "architect",
		attempt,
		revision: attempt,
		status: "settled",
		agentSession: "session-" + attempt,
		agentTurn: "turn-" + attempt,
		agentSettings: "codex · model · high",
	}));
	host.GET.mockResolvedValue({
		data: { run: "run", workflowRef: "team.build@1", selection: ["Lead · codex", "Approved GitHub publisher · @operator"], revision: 2, steps },
	});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowRun hostId="h" id="lead" />
		</QueryClientProvider>,
	);
	expect(await screen.findByRole("button", { name: "session-1" })).toBeInTheDocument();
	expect(screen.getByRole("button", { name: "session-2" })).toBeInTheDocument();
	expect(screen.getByText("team.build@1")).toBeInTheDocument();
	expect(screen.getByText("Lead · codex")).toBeInTheDocument();
	expect(screen.getByText("Approved GitHub publisher · @operator")).toBeInTheDocument();
	expect(screen.getByText("Turn turn-2")).toBeInTheDocument();
});

it("shows ordered branch progress for the pinned pass and keeps reports inspectable", async () => {
	const members = ["general", "intent", "compliance", "security"];
	const steps = [2, 0, 1, 3].map((i) => ({
		path: "$/panel/" + i,
		name: members[i] + " reader",
		attempt: 1,
		revision: 4,
		status: i === 3 ? "claimed" : "settled",
		received: i !== 3,
		target: "https://github.com/org/repo/pull/42 B",
		detail:
			i === 3
				? undefined
				: JSON.stringify({ summary: "Assessment " + members[i], requiredChanges: [], suggestions: [] }),
		location: {
			group: "pass",
			members,
			branch: members[i],
			calls: ["build · team.implementation@1", "panel · team.review-panel@1"],
		},
	}));
	host.GET.mockResolvedValue({ data: { run: "run", revision: 6, steps } });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowRun hostId="h" id="lead" />
		</QueryClientProvider>,
	);
	await screen.findByText("3 of 4 reports received, waiting for security on PR 42 at head B");
	expect(screen.getAllByRole("listitem").map((i) => i.textContent?.split(" ")[0])).toEqual(members);
	await userEvent.setup().click(screen.getByText("intent report · Attempt 1"));
	expect(screen.getByText("Assessment intent")).toBeVisible();
	expect(screen.queryByRole("button", { name: /approve/i })).toBeNull();
});

it.each([
	{
		state: "joined",
		result: { joined: true, completed: ["general", "intent", "compliance", "security"] },
		progress: "4 of 4 reports received",
		missing: "received",
	},
	{
		state: "in progress",
		result: { joined: false, completed: ["general", "security"], outstanding: ["intent", "compliance"] },
		progress: "2 of 4 reports received, waiting for intent, compliance",
		missing: "pending",
	},
	{
		state: "superseded",
		result: { joined: false, completed: ["general", "security"], superseded: true },
		progress: "2 of 4 reports received · superseded",
		missing: "superseded",
	},
])("uses $state group results when the command window contains only one reader", async ({ result, progress, missing }) => {
	const members = ["general", "intent", "compliance", "security"];
	const step = {
		path: "$/panel/security",
		name: "security reader",
		attempt: 1,
		revision: 4,
		status: "settled",
		received: true,
		location: { group: "pass", members, branch: "security" },
	};
	const groups = [
		{ id: "other", members, joined: false, outstanding: members },
		{ id: "pass", members, ...result },
	];
	host.GET.mockResolvedValue({ data: { run: "run", revision: 150, truncated: true, steps: [step], groups } });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowRun hostId="h" id="lead" />
		</QueryClientProvider>,
	);
	await screen.findByText(progress);
	expect(screen.getAllByRole("listitem").map((item) => item.textContent)).toEqual([
		"general · received",
		"intent · " + missing,
		"compliance · " + missing,
		"security · received · attempt 1",
	]);
});

it("sends only a recheck bound to the inspection and never replays an effect", async () => {
	const step = {
		path: "$/0",
		attempt: 1,
		revision: 7,
		key: "merge",
		status: "inspection",
		name: "ao.merge",
		request: "merge head A",
		evidence: "proof",
	};
	host.POST.mockReset().mockResolvedValue({ data: {} });
	host.GET.mockResolvedValue({ data: { run: "prior", revision: 8, steps: [step] } });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowRun hostId="h" id="lead" />
		</QueryClientProvider>,
	);
	const user = userEvent.setup();
	await user.click(await screen.findByRole("button", { name: "Recheck receipt" }));
	expect(host.POST.mock.calls[0][1].body).toEqual({
		operation: "recheck",
		run: "prior",
		revision: 7,
		key: "merge",
		evidence: "proof",
		requestId: expect.any(String),
	});
});

it("compares pinned documents and isolates feedback across hosts and evidence", async () => {
	const step = {
		path: "$/0",
		key: "gate",
		attempt: 1,
		name: "Ready?",
		status: "gate",
		revision: 2,
		evidence: "b",
		candidate: { version: "B", content: "New" },
		previous: { version: "A", content: "Old" },
		choices: ["revise"],
		requireNotes: ["revise"],
	};
	host.GET.mockResolvedValue({ data: { run: "r", revision: 3, steps: [step] } });
	const cache = new QueryClient();
	const page = (hostId: string) => (
		<QueryClientProvider client={cache}>
			<WorkflowRun hostId={hostId} id="lead" />
		</QueryClientProvider>
	);
	const view = render(page("one"));
	await screen.findByText("Pinned candidate · B");
	expect(screen.getByText("− Old")).toBeVisible();
	expect(screen.getByText("+ New")).toBeVisible();
	await userEvent.setup().type(screen.getByLabelText("Decision notes"), "private");
	view.rerender(page("two"));
	expect(await screen.findByLabelText("Decision notes")).toHaveValue("");
	view.rerender(page("one"));
	expect(await screen.findByLabelText("Decision notes")).toHaveValue("private");
	cache.setQueryData(["workflow-run", "one", "lead"], {
		run: "r",
		revision: 4,
		steps: [{ ...step, evidence: "c" }],
	});
	await waitFor(() => expect(screen.getByLabelText("Decision notes")).toHaveValue(""));
});

it("keeps recovery instructions visible while the graph waits for task completion", async () => {
	host.GET.mockResolvedValue({ data: { run: "run", steps: [], waits: ["awaiting ao.taskCompleted"] } });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowRun
				hostId="h"
				id="lead"
				reason="Lead assignment failed before dispatch"
				nextAction="Relaunch the Terminal and send the brief manually"
			/>
		</QueryClientProvider>,
	);
	await screen.findByText("Waiting for task completion");
	expect(screen.getByText(/Lead assignment failed before dispatch/)).toHaveTextContent(
		"Relaunch the Terminal",
	);
});

it("shows a pinned previous document alongside a proposed artifact with a custom input name", async () => {
	const step = {
		path: "$/0",
		name: "Confirm",
		status: "gate",
		attempt: 1,
		revision: 3,
		key: "gate",
		evidence: "e",
		previous: { version: "A", content: "Prior terms" },
		detail: JSON.stringify({ proposed: { version: "B", content: "New terms" } }),
		choices: ["approve"],
	};
	host.GET.mockResolvedValue({ data: { run: "run", steps: [step] } });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowRun hostId="h" id="lead" />
		</QueryClientProvider>,
	);
	await screen.findByText(/New terms/);
	expect(screen.getByText("Previous version · A")).toBeVisible();
	expect(screen.getByText("Prior terms")).toBeVisible();
	expect(screen.queryByText("Changes from previous version")).toBeNull();
});

it("keeps settled reports on a superseded pass and only waits for the new head", async () => {
	const members = ["general", "intent", "compliance", "security"];
	const steps = ["A", "B"].flatMap((head) =>
		members.map((branch) => ({
			path: head + "/" + branch,
			name: branch,
			attempt: 1,
			revision: 3,
			status: branch !== "security" ? "settled" : head === "A" ? "superseded" : "claimed",
			received: branch !== "security",
			detail: branch !== "security" ? head + " " + branch : undefined,
			target: "https://github.com/org/repo/pull/42 " + head,
			location: { group: head, members, branch },
		})),
	);
	host.GET.mockResolvedValue({ data: { run: "run", steps } });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowRun hostId="h" id="lead" />
		</QueryClientProvider>,
	);
	await screen.findByText(/waiting for security on PR 42 at head B/);
	expect(screen.queryByText(/waiting for security on PR 42 at head A/)).toBeNull();
	expect(screen.getByText("3 of 4 reports received · superseded on PR 42 at head A")).toBeVisible();
	await userEvent.setup().click(screen.getAllByText("intent report · Attempt 1")[0]);
	expect(screen.getByText("A intent")).toBeVisible();
});

it("refreshes saved reviewer and merge policy after reconnect", async () => {
	const client = new QueryClient();
	const run = { run: "r", workflowRef: "team.build@1", revision: 3, steps: [] };
	host.GET.mockResolvedValueOnce({ data: { ...run, selection: ["Auto Review off · Auto Merge on"] } });
	render(<QueryClientProvider client={client}><WorkflowRun hostId="host" id="task" /></QueryClientProvider>);
	await screen.findByText("Auto Review off · Auto Merge on");
	host.GET.mockResolvedValueOnce({ data: { ...run, revision: 4, selection: [
		"Auto Review on · Auto Merge off", "Primary reviewer · codex", "Additional reviewer · claude-code · saved",
	] } });
	await client.invalidateQueries({ queryKey: ["workflow-run", "host", "task"] });
	await screen.findByText("Additional reviewer · claude-code · saved");
	expect(screen.getByText("Auto Review on · Auto Merge off")).toBeInTheDocument();
	expect(screen.queryByText("Auto Review off · Auto Merge on")).toBeNull();
});

it("reuses the pinned topology only on the original host while it remains available", async () => {
	const client = new QueryClient();
	const queryKey = ["workflow-run", "first", "lead"];
	const { topology, snapshot, ...evidence } = implementationRun;
	host.GET.mockReset()
		.mockResolvedValueOnce({ data: implementationRun })
		.mockResolvedValueOnce({ data: { ...evidence, snapshot } })
		.mockResolvedValueOnce({ data: { ...evidence, snapshot, graphAvailable: false } })
		.mockResolvedValueOnce({ data: implementationRun });
	const inspector = (hostId: string) => (
		<QueryClientProvider client={client}>
			<WorkflowRun hostId={hostId} id="lead" />
		</QueryClientProvider>
	);
	const view = render(inspector("first"));
	await screen.findByText(/Lead assignment · pending/);
	await client.invalidateQueries({ queryKey });
	expect(host.GET.mock.calls[1][1].params.query).toEqual({ knownSnapshot: snapshot });
	expect(client.getQueryData(queryKey)).toMatchObject({ topology });
	await client.invalidateQueries({ queryKey });
	expect(client.getQueryData(queryKey)).not.toHaveProperty("topology");
	view.rerender(inspector("second"));
	await screen.findByText(/Lead assignment · pending/);
	expect(host.GET.mock.calls[3][1].params.query).toBeUndefined();
});
