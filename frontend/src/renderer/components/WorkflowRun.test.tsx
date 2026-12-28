import { readFileSync } from "node:fs";
import { join } from "node:path";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { useUiStore } from "../stores/ui-store";
import { resetPRTabs, usePRTabs } from "../lib/pr-tabs";
import { aoBridge } from "../lib/bridge";
import { useArchivedAgents, useAgentTurn, useSelectedAgent } from "../lib/task-agent-selection";
import { sessionUiKey } from "../lib/hosts";
import { projectRun, type Run } from "../lib/workflow-run";
import { WorkflowRun } from "./WorkflowRun";
import { withAttachmentReferences } from "./chat/messageAttachments";
import implementationResponse from "./testdata/implementation-run.json";
import { newChatDraftScope, readChatSessionDraft, writeChatComposerText } from "../lib/chat-drafts";

// Keep testing older hosts with no typed settings as well as the current HTTP contract.
const implementationRun = { ...implementationResponse, autoReview: undefined, autoMerge: undefined };

const host = vi.hoisted(() => ({ GET: vi.fn(), POST: vi.fn(), connected: true }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
vi.mock("../hooks/useHostConnection", () => ({ useConnectedHosts: () => host.connected ? ["h", "one", "two", "host", "first", "second"] : [] }));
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
	await user.click(screen.getByRole("button", { name: "Open Run" }));
	await user.type(screen.getByLabelText("Decision notes"), "Update tests{Escape}");
	expect(screen.getByRole("button", { name: "Back to task" })).toBeVisible();
	await user.click(revise);
	await user.click(screen.getByRole("button", { name: "Confirm “revise”" }));
	await screen.findByText(/Could not confirm the request/);
	await cache.invalidateQueries({ queryKey: ["workflow-run", "h", "lead"] });
	expect(screen.getByLabelText("Decision notes")).toHaveValue("Update tests");
	await user.click(revise);
	await user.click(screen.getByRole("button", { name: "Confirm “revise”" }));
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
	function Agent() {
		const [agent] = useSelectedAgent(sessionUiKey("lead", "h"));
		return <output>{agent}</output>;
	}
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowRun hostId="h" id="lead" /><Agent />
		</QueryClientProvider>,
	);
	const user = userEvent.setup();
	for (const n of [1, 2]) {
		await user.click(await screen.findByRole("button", { name: new RegExp("Architect.*Attempt " + n) }));
		await user.click(screen.getByRole("button", { name: "Open agent conversation" }));
		expect(screen.getByRole("status")).toHaveTextContent("session-" + n);
	}
	expect(screen.getByText("Build v1")).toBeVisible();
	expect(screen.getByText("Lead · codex")).toBeInTheDocument();
	expect(screen.getByText("Approved GitHub publisher · @operator")).toBeInTheDocument();
	await user.click(screen.getByText("Diagnostics"));
	expect(await screen.findByText(/turn-2/)).toBeVisible();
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
	await screen.findByRole("button", { name: /3 of 4 done/ });
	expect(screen.getByText(/Pinned target · org\/repo#42 · Revision B/)).toBeVisible();
	expect(screen.getAllByRole("listitem").map(i => i.textContent?.toLowerCase().replace(/complete|in progress/g, ""))).toEqual(members);
	await userEvent.setup().click(screen.getByRole("button", { name: /Intent.*Attempt 1/ }));
	expect(screen.getByText("Assessment intent")).toBeVisible();
	expect(screen.queryByRole("button", { name: /approve/i })).toBeNull();
});

it.each([
	{
		state: "joined",
		result: { joined: true, completed: ["general", "intent", "compliance", "security"] },
		progress: "4 of 4 done",
		missing: "Received",
	},
	{
		state: "in progress",
		result: { joined: false, completed: ["general", "security"], outstanding: ["intent", "compliance"] },
		progress: "2 of 4 done",
		missing: "Waiting",
	},
	{
		state: "superseded",
		result: { joined: false, completed: ["general", "security"], superseded: true },
		progress: "2 of 4 done",
		missing: "Superseded",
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
	const group = await screen.findByRole("button", { name: new RegExp("Parallel work.*" + progress) });
	expect(within(group.parentElement!).getAllByRole("listitem").map(item => item.textContent)).toEqual([
		"General" + (result.superseded ? "Superseded" : "Received"),
		"Intent" + missing, "Compliance" + missing, "Security" + (result.superseded ? "Superseded" : "Complete"),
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
	await user.click(await screen.findByRole("button", { name: "Check original merge" }));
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
	await screen.findByText("Draft for this decision · B");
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

it.each(["Relaunch the Terminal and send the brief manually", "Check the tracked request and send the brief manually"])(
	"keeps recovery instructions visible while the graph waits for task completion: %s", async nextAction => {
		host.GET.mockResolvedValue({ data: { run: "run", steps: [], waits: ["awaiting ao.taskCompleted"] } });
		render(
			<QueryClientProvider client={new QueryClient()}>
				<WorkflowRun
					hostId="h"
					id="lead"
					reason="Lead assignment failed before dispatch"
					nextAction={nextAction}
				/>
			</QueryClientProvider>,
		);
		await screen.findByText("Waiting for task completion");
		expect(screen.getByText(/Lead assignment failed before dispatch/)).toHaveTextContent(nextAction);
	},
);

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
	await screen.findByRole("button", { name: /3 of 4 done.*Waiting for 1/ });
	expect(screen.getByRole("button", { name: /3 of 4 done.*Superseded/ })).toBeVisible();
	await userEvent.setup().click(screen.getAllByRole("button", { name: /Intent.*Attempt 1/ })[0]);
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
	await screen.findByText(/Lead assignment · Queued/);
	await client.invalidateQueries({ queryKey });
	expect(host.GET.mock.calls[1][1].params.query).toEqual({ knownSnapshot: snapshot });
	expect(client.getQueryData(queryKey)).toMatchObject({ topology });
	await client.invalidateQueries({ queryKey });
	expect(client.getQueryData(queryKey)).not.toHaveProperty("topology");
	view.rerender(inspector("second"));
	await screen.findByText(/Lead assignment · Queued/);
	expect(host.GET.mock.calls[3][1].params.query).toBeUndefined();
});

const url = "https://github.com/org/repo/pull/42";
const subjects = [{ pr: url, head: "a".repeat(40), identity: "secret", version: 1, scope: "pr/" + url }];
// Reduced to the inspection fields exercised by TestWorkflowDesignPanel.
// In particular, the panel pass and the handler occurrence are distinct.
function panelRun(pass: string, joined = false) {
	const members = ["general", "intent", "compliance", "security"];
	const group = "group/" + pass;
	const location = { occurrence: "handler/" + pass, node: "$/split", handler: "$/watch/review", event: "ao.reviewTarget" };
	const steps = members.map((branch, i) => {
		const received = i < 3 || joined;
		return {
			path: "$/" + pass + "/" + branch, effectKey: pass + branch, name: branch + "-reviewer", kind: "agent",
			attempt: 1, status: received ? "settled" : "claimed", received, revision: 1, subjects,
			reviewPass: pass, location: { ...location, group, branch, members, node: "$/" + branch },
			report: received ? { approved: i < 3, requiredChanges: i < 3 ? 0 : 1, suggestions: 0 } : undefined,
			detail: received ? JSON.stringify({ summary: pass + " " + branch, requiredChanges: [], suggestions: [] }) : undefined,
		};
	});
	const nodes = [
		{ id: "$/split", arm: "main", workflow: "team.panel@2", kind: "parallel", join: "all" },
		...steps.map(s => ({ id: s.location.node, parent: "$/split", arm: "branch", kind: "agent", name: s.name,
			binding: s.location.branch, workflow: "team.panel@2" })),
	];
	return {
		...implementationRun, workflowRef: "team.panel@2", topology: { nodes, root: "team.panel@2" },
		selection: ["Auto Review on · Auto Merge off"], steps,
		pullRequests: [{ url, number: 42, head: subjects[0].head, ci: "pending", state: "open" }],
		reviews: [{ id: pass, batch: "batch", pr: url, head: subjects[0].head, comparison: "matching", status: "running" }],
		groups: [{ id: group, location, members, joined, completed: members.slice(0, joined ? 4 : 3), outstanding: joined ? [] : ["security"] }],
		events: [{ revision: 1, recorded: 1700000000000, changes: steps.map(s => ({ key: s.effectKey, kind: "requested" })) }],
	};
}

function reader(data: unknown) {
	const cache = new QueryClient();
	host.GET.mockReset().mockResolvedValue({ data });
	const page = () => <QueryClientProvider client={cache}>
		<div data-session-workspace="">
			<div className="session-split">
				<textarea aria-label="Chat draft" />
				<WorkflowRun id="lead" hostId="h" title="Harden validation" />
			</div>
		</div>
	</QueryClientProvider>;
	const rendered = render(page());
	return {
		user: userEvent.setup(),
		cache,
		rerender: () => rendered.rerender(page()),
		update: (updated: unknown) => act(async () => {
			host.GET.mockResolvedValue({ data: updated });
			await cache.invalidateQueries({ queryKey: ["workflow-run", "h", "lead"] });
		}),
	};
}

it.each([false, true])("refreshes the selected turn estimate on settlement (timestamped unknown receipt: %s)", async unknown => {
	const panel = (settled: boolean) => {
		const run = panelRun("pass", settled);
		return { ...run, steps: run.steps.map(step => step.location.branch === "security" ? {
			...step, status: settled ? "settled" : "running", agentSession: "reviewer", agentTurn: "second",
			receipt: settled ? "accepted" : unknown ? "unknown" : undefined,
			receivedAt: settled ? 1700000002000 : unknown ? 1700000001000 : undefined,
			conversation: { policy: "reuse", state: "continued", scope: "panel", basis: "subject" },
		} : step) };
	};
	const running = panel(false);
	const { user, cache } = reader(running);
	let amount = 0.01;
	host.GET.mockImplementation(async path => ({ data: path.endsWith("/chat-costs")
		? { turns: [{ turnId: "first", amount: 1 }, { turnId: "second", amount }] } : running }));
	const overview = await screen.findByRole("region", { name: "Run overview" });
	await user.click(within(overview).getByRole("button", { name: unknown ? /Security.*Outcome unknown/ : /Security.*Reviewing/ }));
	await user.click(screen.getByRole("button", { name: "Open Run" }));
	const details = within(screen.getByLabelText("Step details"));
	await details.findByText("Turn estimate · $0.01");
	amount = 0.05;
	act(() => { cache.setQueryData(["workflow-run", "h", "lead"], panel(true)); });
	await details.findByText("Turn estimate · $0.05");
});

it("keeps one host observer, chat position, keyboard focus and the chosen pass across expansion and new evidence", async () => {
	const first = panelRun("first");
	const { user, update } = reader(first);
	await screen.findByRole("heading", { name: "Security is reviewing PR #42" });
	const chat = screen.getByLabelText("Chat draft");
	await user.type(chat, "unsubmitted");
	chat.scrollTop = 83;
	const overview = screen.getByRole("region", { name: "Run overview" });
	expect(overview).toHaveTextContent("3 of 4 done");
	expect(overview).toHaveTextContent("Waiting for 1");
	await user.click(within(overview).getByRole("button", { name: /Intent.*Approved/ }));
	const open = screen.getByRole("button", { name: "Open Run" });
	open.focus();
	await user.keyboard("{Enter}");
	expect(screen.getByRole("button", { name: "Back to task" })).toHaveFocus();
	expect(screen.getByText("Harden validation")).toBeVisible();
	expect(screen.getByText("first intent")).toBeVisible();
	expect(host.GET).toHaveBeenCalledTimes(1);
	const card = within(overview).getByRole("button", { name: /Intent.*Approved/ });
	card.focus();
	const second = panelRun("second");
	await update({
		...second, revision: 2,
		groups: [{ ...first.groups[0], superseded: true, outstanding: [] }, ...second.groups],
		reviews: [{ ...first.reviews[0], comparison: "superseded" }, ...second.reviews],
		steps: [...first.steps.map(s => ({ ...s, superseded: true })), ...second.steps],
	});
	await waitFor(() => expect(card).toHaveTextContent("Superseded"));
	expect(card).toHaveFocus();
	expect(screen.getByText("first intent")).toBeVisible();
	expect(within(overview).queryByText("Approved")).toBeNull();
	await user.keyboard("{Escape}");
	await waitFor(() => expect(open).toHaveFocus());
	expect(chat).toHaveValue("unsubmitted");
	expect(chat.scrollTop).toBe(83);
	expect(screen.getByText("first intent")).toBeVisible();
	await user.click(screen.getByRole("button", { name: "Follow current work" }));
	expect(within(overview).getByRole("button", { name: /Security.*Reviewing/ })).toHaveAttribute("aria-pressed", "true");
	expect(screen.getByRole("region", { name: "Workflow run" }).textContent).not.toMatch(/\$\/|[a-f0-9]{24}|\{"|ao\.|claimed|dispatching|manual_merge/);
});

it("keeps a decision and notes mounted across expansion, disconnection, reconciliation and a rejection", async () => {
	const step = { ...implementationRun.steps[0], status: "gate", control: "decide", name: "Proceed?", kind: "human",
		choices: ["reject"], key: "gate", evidence: "gate-proof" };
	const run = { ...implementationRun, steps: [step] };
	const { user, rerender, update } = reader(run);
	await screen.findByText("Your decision needed");
	const notes = screen.getByLabelText("Decision notes");
	await user.type(notes, "Wrong target");
	await user.click(screen.getByRole("button", { name: "Open Run" }));
	const reject = screen.getByRole("button", { name: "reject" });
	try {
		host.connected = false;
		rerender();
		expect(screen.getByText(/Last known state/)).toBeVisible();
		expect(reject).toBeDisabled();
		expect(notes).toHaveValue("Wrong target");
	} finally {
		host.connected = true;
		rerender();
	}
	await waitFor(() => expect(reject).toBeEnabled());
	host.POST.mockResolvedValueOnce({ error: { message: "This decision expired" } });
	await user.click(reject);
	await user.click(screen.getByRole("button", { name: "Confirm “reject”" }));
	await screen.findByRole("alert");
	expect(notes).toHaveValue("Wrong target");
	await update({ ...run, steps: [{ ...step, status: "stale", control: undefined }] });
	await waitFor(() => expect(screen.queryByRole("button", { name: "reject" })).toBeNull());
	expect(screen.getByText("This draft has changed")).toBeVisible();
});

it("distinguishes publication from feedback, concurrent checks, delivery and confirmed settlement", async () => {
	const run = panelRun("first", true);
	const publish = { ...run.steps[3], effectKey: "publish", name: "ao.submitReview", location: {}, status: "pending", received: false };
	const { user, update } = reader({ ...run, steps: [...run.steps, publish] });
	await screen.findByText("1 required change in review on PR #42");
	const details = screen.getByRole("region", { name: "Step details" });
	expect(details).not.toHaveTextContent(/Received|Receipt/);
	expect(details).toHaveTextContent("Pinned target · org/repo#42 · Revision aaaaaaaa");
	await user.click(screen.getByRole("button", { name: "Open Run" }));
	expect(screen.queryByText("Feedback sent to the lead")).toBeNull();
	const feedback = { ...publish, effectKey: "feedback", name: "ao.sendFeedback", reviewPass: undefined, report: undefined, received: true, status: "settled" };
	await update({ ...run, steps: [...run.steps, { ...publish, received: true }, feedback] });
	expect(await screen.findByRole("heading", { name: "The lead received review feedback on PR #42" })).toBeVisible();
	expect(screen.getByText("Delivery is confirmed. A fix hasn’t been confirmed yet.")).toBeVisible();
	expect(document.querySelector(".wr-headline [data-tone]")).toHaveAttribute("data-tone", "active");
	const prs = [run.pullRequests[0], { url: url + "1", number: 421, state: "open", ci: "failing" }];
	await update({ ...run, pullRequests: prs, milestones: ["ready"] });
	expect(await screen.findByText("Checks failed on PR #421")).toBeVisible();
	expect(screen.getByText("Readiness recorded")).toBeVisible();
	expect(screen.getByRole("link", { name: /PR #421/ })).toBeVisible();
	expect(screen.queryByText("Merged")).toBeNull();
	await update({ ...run, active: false, outcome: "success", pullRequests: [{ ...prs[0], state: "merged", ci: "passing" }] });
	expect(await screen.findByRole("heading", { name: "PR #42 merged" })).toBeVisible();
	expect(screen.getByText("Merged")).toHaveAttribute("data-tone", "merged");
	expect(screen.getByText("Passed")).toBeVisible();
});

it("keeps a keyless publication settlement in the earlier pass of a shared handler", async () => {
	const first = panelRun("first", true);
	const next = panelRun("next");
	const head = "b".repeat(40);
	const location = { ...first.groups[0].location, node: "$/publish" };
	const publish = { ...first.steps[3], kind: "action", name: "ao.submitReview", location, effectKey: "publish",
		receivedAt: 1700000000000 };
	const node = { id: location.node, parent: location.handler, arm: "handler", kind: "action", name: publish.name };
	const { user } = reader({
		...next, topology: { ...next.topology, nodes: [...next.topology.nodes, node] },
		pullRequests: [{ ...next.pullRequests[0], head }],
		reviews: [{ ...first.reviews[0], comparison: "superseded" }, { ...next.reviews[0], head }],
		steps: [...first.steps, publish, ...next.steps.map(s => ({ ...s, subjects: [{ ...subjects[0], head }] }))],
		groups: [...first.groups, ...next.groups],
		events: [{ revision: 2, changes: [{ kind: "settled", location }] }],
	});
	const map = await screen.findByRole("region", { name: "Run overview" });
	expect(map).toHaveTextContent("3 of 4 done");
	expect(within(map).getByRole("button", { name: /Post one combined GitHub comment/ })).toHaveTextContent("After all reports");
	const details = screen.getByRole("region", { name: "Step details" });
	expect(details).toHaveTextContent("Revision bbbbbbbb");
	await user.click(screen.getByRole("button", { name: "Activity" }));
	await user.click(screen.getByRole("button", { name: /Post one combined GitHub comment.*Publication confirmed/ }));
	await user.click(screen.getByRole("button", { name: "Show on map" }));
	const earlier = screen.getByRole("region", { name: "Run overview" });
	expect(within(earlier).getByRole("button", { name: /Post one combined GitHub comment/ })).toHaveTextContent("Superseded");
	await user.click(within(details).getByText(/Pinned target · org\/repo#42 · Revision aaaaaaaa/));
	expect(await within(details).findByText(subjects[0].head)).toBeVisible();
	expect(details).toHaveTextContent("Receipt");
	expect(details).not.toHaveTextContent("bbbbbbbb");
	await user.click(screen.getByRole("button", { name: "Follow current work" }));
	expect(within(earlier).getByRole("button", { name: /Post one combined GitHub comment/ })).toHaveTextContent("After all reports");
	expect(details).toHaveTextContent("Revision bbbbbbbb");
});

it("matches native review by batch and target, keeps unknowns distinct and handles stopped and no-PR history", async () => {
	const run = { ...implementationRun, pullRequests: [{ url, number: 42, head: subjects[0].head }],
		steps: [{ ...implementationRun.steps[0], status: "settled", received: true,
		name: "ao.requestNativeReview", reviewBatch: "batch", subjects }],
		reviews: [{ batch: "batch", id: "native", pr: url, head: subjects[0].head, comparison: "matching", status: "running" }] };
	const { update } = reader(run);
	await screen.findByText("Review in progress on PR #42");
	expect(screen.getByRole("region", { name: "Step details" })).toHaveTextContent("Pinned target · org/repo#42 · Revision aaaaaaaa");
	await update({ ...run, reviews: [{ ...run.reviews[0], comparison: "unknown", verdict: "approved" }] });
	expect(await screen.findByText("Review revision unverified")).toBeVisible();
	expect(screen.queryByText("Approved")).toBeNull();
	expect(screen.getByRole("region", { name: "Step details" })).toHaveTextContent("Revision aaaaaaaa");
	await update({ ...run, graphAvailable: false, topology: undefined, outcome: "stopped" });
	expect(await screen.findByRole("heading", { name: "Run stopped" })).toBeVisible();
	expect(screen.getByText(/History only/)).toBeVisible();
	await update({ ...implementationRun, workflowRef: "ao.planning@1", steps: [], outcome: "success", topology: undefined });
	expect(await screen.findByText("Planning v1")).toBeVisible();
	expect(await screen.findByText("Run complete")).toBeVisible();
	expect(screen.queryByText("Merged")).toBeNull();
});

const decision = {
	path: "$/0", key: "approval", effectKey: "approval", evidence: "proof", attempt: 1, revision: 1,
	name: "Approve?", kind: "human", control: "decide", status: "gate", choices: ["approve"],
};

it("keeps each parallel approval beside its full question, independently of its map label", async () => {
	const prompts = ["Approve changes to src/api?", "Release the client with {debug: false}?"];
	const members = ["api", "client"];
	const steps = prompts.map((name, i) => ({
		...decision, name, key: members[i], effectKey: members[i], path: "$/" + i,
		location: { group: "pair", branch: members[i], members },
	}));
	const { user } = reader({ ...implementationRun, steps });
	const approvals = await screen.findAllByRole("button", { name: "approve" });
	expect(approvals).toHaveLength(2);
	for (const [i, button] of approvals.entries()) {
		const section = button.closest("section")!;
		expect(within(section).getByText(prompts[i])).toBeVisible();
		expect(section).not.toHaveTextContent(prompts[1 - i]);
	}
	host.POST.mockResolvedValueOnce({ data: {} });
	await user.click(approvals[1]);
	await user.click(screen.getByRole("button", { name: "Confirm “approve”" }));
	expect(host.POST.mock.lastCall?.[1].body.key).toBe("client");
});

it.each(["subjects", "target"])("distinguishes same-number pinned PRs and revisions using %s", async source => {
	const a = "https://github.com/org/a/pull/1";
	const b = "https://github.com/org/b/pull/1";
	const headA = "123abcde" + "0".repeat(32);
	const headB = "567def01" + "1".repeat(32);
	const pins = source === "subjects" ? { subjects: [{ pr: a, head: headA }, { pr: a, base: "base" }, { pr: b, head: headB }] } :
		{ target: a + " " + headA + ", " + b + " " + headB };
	const { user } = reader({ ...implementationRun, steps: [{ ...decision, ...pins }],
		pullRequests: [{ url: a, number: 1, head: headA }, { url: b, number: 1, head: headB }] });
	const section = (await screen.findByRole("button", { name: "approve" })).closest("section")!;
	for (const [repo, head] of [["org/a#1", headA], ["org/b#1", headB]]) {
		const summary = within(section).getByText(new RegExp(repo), { selector: "summary" });
		expect(summary).toHaveTextContent(head.slice(0, 8));
		await user.click(summary);
		expect(await within(summary.parentElement!).findByText(head)).toBeVisible();
	}
});

it("shows all named gate inputs even when one is called content", async () => {
	const detail = JSON.stringify({ content: "Draft", risks: ["Data loss"], files: ["src/db.ts"] });
	reader({ ...implementationRun, steps: [{ ...decision, detail }] });
	const section = (await screen.findByRole("button", { name: "approve" })).closest("section")!;
	for (const text of ["Draft", "risks", "Data loss", "src/db.ts"]) expect(within(section).getByText(text)).toBeVisible();
});

it("keeps version as a named gate input and hides only pinned artifact identifiers", async () => {
	const detail = JSON.stringify({ content: "Draft", version: "Release candidate" });
	const { update } = reader({ ...implementationRun, steps: [{ ...decision, detail }] });
	expect(await screen.findByText("Release candidate")).toBeVisible();
	const nested = JSON.stringify({
		draft: { version: "artifact-id", content: "Pinned draft" },
		request: { Kind: "Receipt", ID: "receipt-id", Fields: { reason: "Check src/app.ts" } },
	});
	await update({ ...implementationRun, steps: [{ ...decision, detail: nested }] });
	expect(await screen.findByText("Pinned draft")).toBeVisible();
	expect(screen.getByText("Check src/app.ts")).toBeVisible();
	expect(screen.queryByText(/artifact-id|receipt-id/)).toBeNull();
});

it("preserves authored paths and code in earlier artifacts, decisions and review findings", async () => {
	const steps = [
		{ name: "writer", kind: "agent", detail: "Update src/api.ts and return {ok: true}" },
		{ name: "ao.present", kind: "action", detail: "Plan in docs/plan.md" },
		{ name: "Proceed?", kind: "human", decision: { choice: "revise", notes: "Fix src/api.ts" } },
		{ name: "reviewer", kind: "agent", detail: JSON.stringify({ summary: "See lib/review.ts", suggestions: [],
			requiredChanges: [{ description: "Validate /api", recommendation: "Use check_id()" }] }) },
	].map((step, i) => ({ ...step, path: "$/" + i, attempt: i + 1, status: "settled", received: true, revision: i + 1 }));
	const { user } = reader({ run: "old", steps });
	await screen.findByText(/History only/);
	const details = screen.getByRole("region", { name: "Step details" });
	for (const [i, text] of ["Update src/api.ts and return {ok: true}", "Plan in docs/plan.md", "Fix src/api.ts", "See lib/review.ts"].entries()) {
		await user.click(screen.getByRole("button", { name: new RegExp("Attempt " + (i + 1)) }));
		expect(details).toHaveTextContent(text);
	}
	expect(details).toHaveTextContent("Validate /api");
	expect(details).toHaveTextContent("Use check_id()");
});

it.each([false, true])("opens PRs using the configured tab preview (%s)", async enabled => {
	const { developerMode, prView } = useUiStore.getState();
	useUiStore.setState({ developerMode: true, prView: enabled });
	const external = vi.spyOn(aoBridge.app, "openExternal").mockResolvedValue(undefined);
	const key = sessionUiKey("lead", "h");
	const { result } = renderHook(() => ({ agent: useSelectedAgent(key), tabs: usePRTabs(key) }));
	try {
		act(() => result.current.agent[1]("reader"));
		const { user } = reader(panelRun("preview"));
		await user.click(await screen.findByRole("button", { name: "Open Run" }));
		const pr = screen.getByRole(enabled ? "button" : "link", { name: "#42" });
		await user.click(pr);
		if (enabled) {
			expect(external).not.toHaveBeenCalled();
			expect(result.current.tabs.active).toBe(url);
			expect(result.current.agent[0]).toBeUndefined();
			expect(screen.getByRole("button", { name: "Open Run" })).toBeVisible();
		} else {
			expect(external).toHaveBeenCalledWith(url);
			expect(result.current.tabs.active).toBeNull();
			expect(result.current.agent[0]).toBe("reader");
			expect(screen.getByRole("button", { name: "Back to task" })).toBeVisible();
		}
	} finally {
		external.mockRestore();
		act(() => {
			result.current.agent[1](undefined);
			resetPRTabs();
			useUiStore.setState({ developerMode, prView });
		});
	}
});

it("shows one native review when its batch is reused by a targetless reconciliation", async () => {
	const request = { ...implementationRun.steps[0], name: "ao.requestNativeReview", reviewBatch: "batch", received: true, status: "settled" };
	reader({ ...implementationRun, steps: [{ ...request, subjects }, { ...request, effectKey: "reconcile", revision: 2 }],
		reviews: [{ batch: "batch", id: "native", pr: url, head: subjects[0].head, comparison: "matching", status: "running" }] });
	const map = await screen.findByRole("region", { name: "Run overview" });
	expect(within(map).getAllByRole("button", { name: /Native review.*Reviewing/ })).toHaveLength(1);
});

it("distinguishes offered, withdrawn and consumed readiness while retaining old host support", async () => {
	const run = { ...implementationRun, steps: [], milestones: ["ready"], pullRequests: [{ url, number: 42, ci: "failing" }] };
	const signal = { key: "offer", name: "ready", offered: true, consumed: false, revision: 3 };
	const { update } = reader({ ...run, signals: [signal] });
	await screen.findByRole("heading", { name: "Checks failed on PR #42" });
	expect(screen.getByText("Readiness offered to queue")).toBeVisible();
	expect(screen.queryByText(/Readiness delivered to queue/)).toBeNull();
	await update({ ...run, signals: [{ ...signal, offered: false }] });
	await waitFor(() => expect(screen.queryByText("Readiness offered to queue")).toBeNull());
	expect(screen.queryByText("Readiness recorded")).toBeNull();
	await screen.findByRole("heading", { name: "Checks failed on PR #42" });
	await update({ ...run, signals: [{ ...signal, offered: false, consumed: true }] });
	await screen.findByText("Readiness delivered to queue");
	expect(screen.getByText(/Readiness delivered to queue/)).toBeVisible();
	expect(screen.getByRole("heading", { name: "Checks failed on PR #42" })).toBeVisible();
	await update(run);
	await waitFor(() => expect(screen.queryByText("Readiness delivered to queue")).toBeNull());
	expect(screen.getByText("Readiness recorded")).toBeVisible();
	expect(screen.getByRole("heading", { name: "Checks failed on PR #42" })).toBeVisible();
});

it("compares the two pinned passes of one PR, independently of arrival order, feedback and other PRs", async () => {
	const first = panelRun("before", true);
	const next = panelRun("after");
	const head = "b".repeat(40);
	const unrelated = "https://github.com/other/repo/pull/42";
	const firstReport = JSON.stringify({ summary: "Check input", requiredChanges: [
		{ description: "Missing validation", recommendation: "Reject invalid input", file: "app.ts", line: 4 },
	], suggestions: [{ description: "Rename parameter" }] });
	const data = {
		...next,
		reviews: [{ ...next.reviews[0], head }, { ...first.reviews[0], comparison: "superseded", status: "complete", verdict: "changes_requested" },
			{ ...first.reviews[0], id: "elsewhere", pr: unrelated, body: "Unrelated review" }],
		pullRequests: [{ ...next.pullRequests[0], head }, { url: unrelated, number: 42 }],
		groups: [...next.groups, ...first.groups],
		steps: [
			...first.steps.map((s, i) => i === 3 ? { ...s, detail: firstReport, report: { ...s.report, suggestions: 1 } } : s),
			{ ...first.steps[3], name: "ao.submitReview", effectKey: "publish", location: {}, received: false, status: "pending" },
			...next.steps.map(s => ({ ...s, revision: 9, subjects: [{ ...subjects[0], head }] })).reverse(),
		],
	};
	const { user, update } = reader(data);
	await user.click(await screen.findByRole("button", { name: "Compare rounds" }));
	const detail = screen.getByRole("region", { name: "Review comparison" });
	expect(detail).toHaveTextContent("4 of 4 valid reports");
	expect(detail).toHaveTextContent("3 of 4 valid reports");
	expect(detail).toHaveTextContent("Reviewing · Security");
	expect(detail).toHaveTextContent("Missing validation");
	expect(detail).toHaveTextContent("Suggestion · Rename parameter");
	expect(detail).not.toHaveTextContent(/Unrelated review|Publication recorded|Feedback sent|Resolved/);
	await user.click(within(detail).getByText("Location"));
	const feedback = { name: "ao.sendFeedback", status: "settled", received: true, effectKey: "send", revision: 8, subjects };
	await update({ ...data, steps: [...data.steps, feedback] });
	await waitFor(() => expect(detail).toHaveTextContent("Feedback sent to lead · aaaaaaaa"));
	expect(within(detail).getByText("Location").parentElement).toHaveAttribute("open");
	expect(detail).not.toHaveTextContent("Resolved");
	await user.click(within(detail).getByRole("button", { name: "General" }));
	expect(detail).toHaveTextContent("before general");
	expect(detail).toHaveTextContent("after general");
});

it("keeps native drafts tied to their primary batch and head and separates the final verdict", async () => {
	const base = { pr: url, head: subjects[0].head, comparison: "matching", status: "complete", verdict: "approved" };
	const primary = { ...base, batch: "batch", id: "main", body: "Final report", expectedReports: 3 };
	const draft = { ...base, parent: "main", batch: "member", id: "child", harness: "codex", body: "First draft" };
	reader({ ...implementationRun, pullRequests: [{ url, number: 42, head: base.head }],
		steps: [{ ...implementationRun.steps[0], name: "ao.requestNativeReview", reviewBatch: "batch", subjects }],
		reviews: [draft, { ...draft, head: "old", id: "other", body: "Stale" }, primary,
			{ ...draft, id: "second", harness: "claude-code", status: "running", body: undefined, verdict: undefined }] });
	const user = userEvent.setup();
	await user.click(await screen.findByRole("button", { name: "Review details" }));
	const comparison = screen.getByRole("region", { name: "Review comparison" });
	expect(comparison).toHaveTextContent("1 of 3 valid reports");
	expect(comparison).toHaveTextContent("Missing reports · 1");
	expect(comparison).toHaveTextContent("First draft");
	expect(comparison).not.toHaveTextContent("Stale");
	await user.click(within(comparison).getByRole("button", { name: "Combined" }));
	expect(comparison).toHaveTextContent("Final report");
});

it.each([false, true])("opens a failed attempt from Activity by keyboard and returns to the live retry without replay (delayed frame: %s)", async delayed => {
	host.POST.mockClear();
	const data = panelRun("pass");
	const step = data.steps[3];
	const failed = { ...step, effectKey: "old", failed: true, status: "settled", agentSession: "archived", agentTurn: "previous-turn" };
	const retry = { ...step, attempt: 2, revision: 3 };
	const run = { ...data, steps: [failed, ...data.steps.slice(0, 3), retry],
		events: [{ revision: 2, changes: [{ key: "old", kind: "accepted" }] },
			{ revision: 3, changes: [{ key: retry.effectKey, kind: "requested" }] }] };
	const { user, update } = reader(run);
	const activity = await screen.findByRole("button", { name: "Activity" });
	activity.focus();
	// The first frame may arrive after the user has navigated to another entry.
	const frames: FrameRequestCallback[] = [];
	const frame = vi.spyOn(window, "requestAnimationFrame").mockImplementation(callback => frames.push(callback));
	try {
		await user.keyboard("{Enter}");
	} finally {
		frame.mockRestore();
	}
	const list = screen.getByRole("region", { name: "Run activity" });
	const paint = () => act(() => frames.forEach(callback => callback(performance.now())));
	if (!delayed) {
		paint();
		expect(within(list).getByRole("button", { name: /Security.*Attempt 2/ })).toHaveFocus();
	}
	const row = within(list).getByRole("button", { name: /Security.*Failed/ });
	act(() => row.focus());
	await update({ ...run, revision: 4, events: [...run.events, run.events[0]] });
	if (delayed) paint();
	expect(row).toHaveFocus();
	expect(within(list).getAllByRole("button", { name: /Security.*Failed/ })).toHaveLength(1);
	await user.keyboard("{Enter}");
	await waitFor(() => expect(screen.getByRole("region", { name: "Step details" }).parentElement).toHaveFocus());
	await user.tab();
	expect(screen.getByRole("button", { name: "Show on map" })).toHaveFocus();
	await user.keyboard("{Enter}");
	const map = screen.getByRole("region", { name: "Run overview" });
	await waitFor(() => expect(within(map).getByRole("button", { name: /Security.*Failed/ })).toHaveFocus());
	const { result } = renderHook(() => [useArchivedAgents(sessionUiKey("lead", "h"))[0], useAgentTurn(sessionUiKey("archived", "h"))[0]]);
	await user.click(screen.getByRole("button", { name: "Open agent conversation" }));
	expect(result.current).toEqual([true, "previous-turn"]);
	await user.click(screen.getByRole("button", { name: "Follow current work" }));
	expect(within(map).getByRole("button", { name: /Security.*Reviewing/ })).toHaveAttribute("aria-pressed", "true");
	expect(host.POST).not.toHaveBeenCalled();
});

it("loads bounded earlier pages with no controls and keeps overlapping gates bound to the current evidence", async () => {
	host.POST.mockClear();
	const run = { ...implementationRun, steps: [decision], olderBefore: 42, truncated: true, events: [
		{ revision: 42, changes: [{ kind: "requested", key: decision.key }] },
	] };
	const { user } = reader(run);
	await user.type(await screen.findByLabelText("Decision notes"), "Current only");
	await user.click(screen.getByRole("button", { name: "Activity" }));
	const past = Array.from({ length: 41 }, (_, i) => ({ ...decision, name: "Old " + i, revision: i + 1, effectKey: "old" + i,
		status: "settled", received: true, decision: { choice: "reject", notes: "past", actor: "daemon-control" } }));
	host.GET.mockResolvedValueOnce({ data: { ...run, steps: [...past, { ...decision, evidence: "other" }], olderBefore: undefined,
		events: past.map(s => ({ revision: s.revision, changes: [{ key: s.effectKey, kind: "accepted" }] })) } });
	await user.click(screen.getByRole("button", { name: "Load earlier history" }));
	const list = screen.getByRole("region", { name: "Run activity" });
	await waitFor(() => expect(within(list).getAllByText(/Operator chose/)).toHaveLength(16));
	expect(host.GET.mock.lastCall?.[1].params.query.beforeRevision).toBe(42);
	await user.click(within(list).getByRole("button", { name: /Old 40/ }));
	expect(screen.queryByRole("button", { name: "approve" })).toBeNull();
	await user.click(screen.getByRole("button", { name: "Follow current work" }));
	expect(screen.getByLabelText("Decision notes")).toHaveValue("Current only");
	expect(host.POST).not.toHaveBeenCalled();
});

it.each(["approve", "revise", "reject"])("locks %s through lost delivery and a fresh read, and expires changed evidence", async choice => {
	const gate = { ...decision, choices: ["approve", "revise", "reject"], requireNotes: ["revise"] };
	const run = { ...implementationRun, steps: [gate] };
	const { user, update } = reader(run);
	const notes = await screen.findByLabelText("Decision notes");
	const button = screen.getByRole("button", { name: choice });
	if (choice === "revise") expect(button).toBeDisabled();
	await user.type(notes, "Consider the test");
	const read = Promise.withResolvers<{ data: typeof run }>();
	host.GET.mockResolvedValueOnce({ data: run }).mockReturnValueOnce(read.promise);
	host.POST.mockReset().mockRejectedValueOnce(new Error("opaque host failure"));
	await user.click(button);
	expect(host.POST).not.toHaveBeenCalled();
	await user.dblClick(screen.getByRole("button", { name: "Confirm “" + choice + "”" }));
	expect(button).toBeDisabled();
	expect(host.POST).toHaveBeenCalledTimes(1);
	expect(host.POST.mock.lastCall?.[1].body).toMatchObject({ choice, notes: "Consider the test", key: gate.key, revision: gate.revision });
	read.resolve({ data: run });
	await waitFor(() => expect(button).toBeEnabled());
	expect(screen.queryByText(/opaque host/)).toBeNull();
	await update({ ...run, steps: [{ ...gate, evidence: "new evidence" }] });
	await waitFor(() => expect(screen.getByLabelText("Decision notes")).toHaveValue(""));
	expect(host.POST).toHaveBeenCalledTimes(1);
});

it("fails closed on missing evidence, read-only, held and superseded gates", async () => {
	const run = { ...implementationRun, steps: [decision] };
	const { update } = reader({ ...run, hold: "on_hold" });
	await screen.findByText("Run on hold");
	for (const step of [{ ...decision, evidence: "" }, { ...decision, control: undefined },
		{ ...decision, superseded: true }, { ...decision, status: "missing evidence" }]) {
		await update({ ...run, steps: [step] });
		expect(screen.queryByRole("button", { name: "approve" })).toBeNull();
	}
});

it("shows the native pilot's changed head and manual queue release before settlement", async () => {
	const batch = (head: string, revision: number) => ({
		name: "ao.requestNativeReview", effectKey: head, reviewBatch: head, revision, status: "settled", received: true,
		attempt: 1, superseded: true, target: url + " " + head,
	});
	const review = (head: string, earlier: boolean) => ({
		id: head, pr: url, batch: head, head, status: "complete", comparison: earlier ? "superseded" : "matching",
		verdict: earlier ? "changes_requested" : "approved", body: "Boundary check " + head,
	});
	const steps = [batch("A", 6), { ...batch("lookup", 8), target: undefined },
		{ ...batch("A", 11), effectKey: "delivery", name: "ao.sendFeedback", reviewBatch: undefined }, batch("B", 15)];
	const { user } = reader({ ...implementationRun, pullRequests: [{ url, number: 42, head: "B" }],
		reviews: [review("B", false), review("A", true)], steps,
		signals: [{ name: "ready", consumed: true, revision: 20, key: "queue" }],
		events: steps.flatMap(s => ["requested", "accepted"].map((kind, i) => ({
			revision: s.revision + i, changes: [{ kind, key: s.effectKey }],
		}))) });
	await screen.findByText(/Readiness delivered to queue/);
	await user.click(screen.getByRole("button", { name: "Activity" }));
	const list = screen.getByRole("region", { name: "Run activity" });
	expect(within(list).getAllByText(/Native review/)).toHaveLength(2);
	expect(list).toHaveTextContent(/Changes requested.*Sent to the lead.*Approved/);
	await user.click(screen.getByRole("button", { name: "Compare rounds" }));
	expect(screen.getByRole("region", { name: "Review comparison" })).toHaveTextContent(/Boundary check A.*Boundary check B/);
	expect(screen.queryByText("Merged")).toBeNull();
});

it("retains the identical receipt lookup across remount after an unknown reply, then changes ID for new evidence", async () => {
	const step = { ...decision, status: "inspection", name: "ao.merge", control: "recheck", request: "Merge head A" };
	const data = { ...implementationRun, steps: [step] };
	host.GET.mockResolvedValue({ data });
	host.POST.mockReset().mockResolvedValue({ data: { ...data, revision: undefined } });
	const client = new QueryClient();
	const page = () => render(<QueryClientProvider client={client}><WorkflowRun id="lead" hostId="h" /></QueryClientProvider>);
	const user = userEvent.setup();
	const first = page();
	await user.click(await screen.findByText("Original request"));
	expect(screen.getByText("Merge head A")).toBeVisible();
	await user.click(screen.getByRole("button", { name: "Check original merge" }));
	await screen.findByRole("alert");
	first.unmount();
	page();
	await waitFor(() => expect(screen.getByRole("button", { name: "Check original merge" })).toBeEnabled());
	await user.click(screen.getByRole("button", { name: "Check original merge" }));
	await screen.findByRole("alert");
	expect(host.POST.mock.calls[1][1].body).toEqual(host.POST.mock.calls[0][1].body);
	host.GET.mockResolvedValue({ data: { ...data, steps: [{ ...step, evidence: "changed" }] } });
	await act(async () => { await client.invalidateQueries({ queryKey: ["workflow-run"] }); });
	await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
	await user.click(screen.getByRole("button", { name: "Check original merge" }));
	expect(host.POST).toHaveBeenCalledTimes(3);
	const lookup = host.POST.mock.calls[2][1].body;
	expect(lookup).toMatchObject({ operation: "recheck", evidence: "changed" });
	expect(lookup.requestId).not.toBe(host.POST.mock.calls[0][1].body.requestId);
	expect(lookup).not.toHaveProperty("choice");
});

it("distinguishes an assigned plan from the exact approved plan", async () => {
	const step = { ...implementationRun.steps[0], plan: { version: "bound", content: "Read the pinned file" } };
	const { update } = reader({ ...implementationRun, steps: [step] });
	await screen.findByText("Provided plan");
	expect(screen.queryByText("Approved plan")).toBeNull();
	await update({ ...implementationRun, steps: [{ ...step, planApproved: true }] });
	await screen.findByText("Approved plan");
});

it("keeps a selected report and expanded location across a rolling inspection window", async () => {
	const before = panelRun("old", true);
	before.steps[3].detail = JSON.stringify({ summary: "Earlier finding", requiredChanges: [
		{ file: "test.ts", description: "Add coverage" },
	], suggestions: [] });
	const { user, update } = reader(before);
	await user.click(await screen.findByRole("button", { name: /Security.*1 required/ }));
	await user.click(screen.getByText("Location"));
	const next = panelRun("next");
	next.reviews[0].head = "new";
	next.steps = next.steps.map(s => ({ ...s, subjects: [{ ...subjects[0], head: "new" }] }));
	await update({ ...next, truncated: true, olderBefore: 200, revision: 327,
		events: [{ revision: 327 }], pullRequests: [{ ...next.pullRequests[0], head: "new" }] });
	const details = screen.getByRole("region", { name: "Step details" });
	await waitFor(() => expect(details).toHaveTextContent("Earlier version of this PR"));
	expect(details).toHaveTextContent("Earlier finding");
	expect(within(details).getByText("Location").parentElement).toHaveAttribute("open");
	await user.click(screen.getByRole("button", { name: "Follow current work" }));
	expect(details).not.toHaveTextContent("Earlier finding");
});

it("pairs native drafts by saved roster identity across launches sharing a harness", async () => {
	const launches = ["A", "B"].flatMap((head, i) => {
		const base = { pr: url, head, harness: "codex", status: "complete", verdict: "approved", comparison: i ? "matching" : "superseded" };
		const primary = { ...base, created: i * 10, id: head, batch: head, expectedReports: 2 };
		const drafts = ["security", "general"].map((settingId, j) => ({
			...base, settingId, created: i * 10 + (i ? 2 - j : j + 1), parent: head, id: head + j,
			reviewId: "launch-" + head + j, batch: head + j, body: head + " " + settingId,
		}));
		return [primary, ...drafts];
	});
	const { user } = reader({ ...implementationRun, steps: [], pullRequests: [{ url, number: 42, head: "B" }], reviews: launches });
	await user.click(await screen.findByRole("button", { name: "Compare rounds" }));
	const comparison = screen.getByRole("region", { name: "Review comparison" });
	const members = within(comparison).getAllByRole("button", { name: /codex/ });
	expect(members).toHaveLength(2);
	for (const [i, member] of members.entries()) {
		await user.click(member);
		const role = i === 0 ? "security" : "general";
		expect(within(comparison).getAllByText("codex · " + (i + 1))).toHaveLength(3);
		expect(comparison).toHaveTextContent("A " + role);
		expect(comparison).toHaveTextContent("B " + role);
		expect(comparison).not.toHaveTextContent("Unavailable");
	}
});

function historyWindow(first: number, last: number, visible: number[]) {
	const steps = visible.map(revision => ({ ...decision, name: "Gate " + revision, revision, effectKey: "gate" + revision,
		status: "settled", received: true, decision: { choice: "reject", actor: "daemon-control" } }));
	const events = Array.from({ length: last - first + 1 }, (_, i) => ({
		revision: first + i, changes: steps.filter(s => s.revision === first + i).map(s => ({ key: s.effectKey, kind: "accepted" })),
	}));
	return { ...implementationRun, steps, events, revision: last, truncated: first > 1, olderBefore: first > 1 ? first : undefined };
}

it("keeps the older page boundary when the journal replaces an attempt fallback", async () => {
	const run = historyWindow(121, 248, [101, ...Array.from({ length: 20 }, (_, i) => i + 121)]);
	const { user } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Activity" }));
	await user.click(screen.getByRole("button", { name: "Older" }));
	const list = screen.getByRole("region", { name: "Run activity" });
	expect(list).toHaveTextContent("Gate 101");
	host.GET.mockResolvedValueOnce({ data: historyWindow(1, 120, Array.from({ length: 101 }, (_, i) => i + 1)) });
	await user.click(screen.getByRole("button", { name: "Load earlier history" }));
	await waitFor(() => expect(list).toHaveTextContent("Gate 100"));
	expect(list).toHaveTextContent("Gate 85");
	expect(list).not.toHaveTextContent("Gate 140");
	await user.click(within(list).getByRole("button", { name: "Newer" }));
	expect(list).toHaveTextContent("Gate 101");
});

it("can fill a gap after polling moves beyond both a pinned window and an earlier page", async () => {
	const { user, update } = reader(historyWindow(101, 228, [101, 228]));
	await user.click(await screen.findByRole("button", { name: "Activity" }));
	host.GET.mockResolvedValueOnce({ data: historyWindow(1, 100, [1, 100]) });
	await user.click(screen.getByRole("button", { name: "Load earlier history" }));
	const list = screen.getByRole("region", { name: "Run activity" });
	await waitFor(() => expect(list).toHaveTextContent("Gate 100"));
	await update(historyWindow(301, 428, [301, 428]));
	expect(await screen.findByText(/History has a gap/)).toBeVisible();
	host.GET.mockResolvedValueOnce({ data: { ...historyWindow(173, 300, [228, 229, 300]), revision: 428 } });
	await user.click(await within(list).findByRole("button", { name: "Load missing history" }));
	expect(host.GET.mock.lastCall?.[1].params.query.beforeRevision).toBe(301);
	await waitFor(() => expect(list).toHaveTextContent(/Gate 1.*Gate 100.*Gate 101.*Gate 228.*Gate 229.*Gate 300.*Gate 301.*Gate 428/));
	expect(within(list).getAllByText("Gate 228")).toHaveLength(1);
	expect(list).not.toHaveTextContent(/Load missing history|Load earlier history/);
});

it("opens a terminal failed request when the block has no effect key and the node is shared", async () => {
	const location = { node: "$/agent" };
	const step = { name: "writer", kind: "agent", location, path: "$/agent", status: "settled", attempt: 1 };
	const { user } = reader({ ...implementationRun, topology: { nodes: [{ id: location.node, name: "writer", kind: "agent" }] },
		steps: [{ ...step, effectKey: "first", revision: 1, failed: true, agentSession: "failed-agent" },
			{ ...step, effectKey: "other", revision: 3, received: true }],
		events: [{ revision: 1, changes: [{ location, key: "first", kind: "requested" }] },
			{ revision: 2, changes: [{ location, kind: "blocked" }] },
			{ revision: 3, changes: [{ location, key: "other", kind: "requested" }] }] });
	await user.click(await screen.findByRole("button", { name: "Activity" }));
	const list = screen.getByRole("region", { name: "Run activity" });
	await user.click(within(list).getByRole("button", { name: /Writer.*Failed/ }));
	const details = screen.getByRole("region", { name: "Step details" });
	expect(details).toHaveTextContent("This attempt failed");
	expect(within(details).getByRole("button", { name: "Open agent conversation" })).toBeVisible();
});

it("reconnects a split publication only to the panel with the same handler occurrence", async () => {
	const first = panelRun("first", true);
	const second = panelRun("second", true);
	const members = (panel: typeof first, revision: number) => panel.steps.map(s => ({
		...s, revision, occurrence: s.location.occurrence, agentRequest: s.effectKey,
	}));
	const publication = (panel: typeof first, summary: string, revision: number) => ({
		name: "ao.submitReview", kind: "action", effectKey: summary, status: "settled", received: true,
		location: { handler: "$/watch/review", node: "$/publish" }, occurrence: panel.groups[0].location.occurrence,
		report: { summary, approved: false, requiredChanges: 1, suggestions: 0 }, revision, attempt: 1,
	});
	const live = { ...first, revision: 138, olderBefore: 11, truncated: true, reviews: [], groups: [],
		topology: { ...first.topology, nodes: [...first.topology.nodes,
			{ id: "$/publish", kind: "action", name: "ao.submitReview", parent: "$/watch/review" }] },
		steps: [publication(first, "Check bounds", 11), publication(second, "Fix permissions", 12)],
		events: [{ revision: 11, changes: [{ kind: "accepted", key: "Check bounds" }] }] };
	const { user } = reader(live);
	await user.click(await screen.findByRole("button", { name: "Activity" }));
	host.GET.mockResolvedValueOnce({ data: { ...live, olderBefore: undefined, steps: [...members(first, 2), ...members(second, 4)],
		events: [], reviews: [...first.reviews, ...second.reviews], groups: [...first.groups, ...second.groups] } });
	await user.click(screen.getByRole("button", { name: "Load earlier history" }));
	await user.click(await screen.findByRole("button", { name: "Compare rounds" }));
	const comparison = screen.getByRole("region", { name: "Review comparison" });
	await user.click(within(comparison).getByRole("button", { name: "Combined" }));
	expect(comparison).toHaveTextContent(/Check bounds.*Fix permissions/);
	expect(within(comparison).getAllByText("Publication recorded")).toHaveLength(2);
	await user.click(within(comparison).getAllByRole("button", { name: "Inspect outcome" })[0]);
	const details = screen.getByRole("region", { name: "Step details" });
	expect(details).toHaveTextContent("Check bounds");
	expect(details).not.toHaveTextContent("Fix permissions");
	await user.click(screen.getByRole("button", { name: "Show on map" }));
	const map = screen.getByRole("region", { name: "Run overview" });
	// A historical match alone cannot establish the current head.
	expect(within(map).getByRole("button", { name: /Post one combined GitHub comment.*Revision unverified/ })).toHaveAttribute("aria-pressed", "true");
});

it("refreshes a cached request when the gate settles outside the live command window", async () => {
	host.POST.mockClear();
	const newer = historyWindow(101, 228, Array.from({ length: 128 }, (_, i) => 101 + i));
	const gate = { ...decision, revision: 2, name: "Confirm delivery" };
	const run = { ...newer, steps: [gate, ...newer.steps] };
	const { user, update } = reader(run);
	await screen.findByRole("button", { name: "approve" });
	await user.click(screen.getByRole("button", { name: "Activity" }));
	const list = screen.getByRole("region", { name: "Run activity" });
	for (let i = 0; i < 8; i++) await user.click(within(list).getByRole("button", { name: "Older" }));
	const past = { ...historyWindow(1, 100, []), revision: 228,
		events: [{ revision: 2, changes: [{ kind: "requested", key: gate.effectKey }] }],
		steps: [{ ...gate, key: undefined, control: undefined, evidence: undefined }] };
	host.GET.mockResolvedValueOnce({ data: past });
	await user.click(within(list).getByRole("button", { name: "Load earlier history" }));
	await within(list).findByRole("button", { name: /Confirm delivery.*Decision requested/ });
	const settled = { ...newer, revision: 229, olderBefore: 102, events: [...newer.events.slice(1),
		{ revision: 229, changes: [{ kind: "accepted", key: gate.effectKey }] }] };
	const refreshed = { ...past, revision: 229, steps: [{ ...past.steps[0], status: "settled", received: true,
		decision: { actor: "daemon-control", choice: "approve", notes: "Verified the recipient" } }] };
	host.GET.mockResolvedValueOnce({ data: settled }).mockResolvedValueOnce({ data: refreshed });
	await update(settled);
	await waitFor(() => expect(host.GET.mock.calls.filter(([, opts]) => opts.params.query?.beforeRevision === 101)).toHaveLength(2));
	await user.click(within(list).getByRole("button", { name: "Latest" }));
	await user.click(await within(list).findByRole("button", { name: /Confirm delivery.*Operator chose.*approve/ }));
	const details = screen.getByRole("region", { name: "Step details" });
	expect(details).toHaveTextContent("Verified the recipient");
	await user.click(screen.getByRole("button", { name: "Show on map" }));
	expect(screen.queryByLabelText("Decision notes")).toBeNull();
	expect(host.POST).not.toHaveBeenCalled();
});

it("offers a read-only retry when the refreshed page belongs to a different run", async () => {
	host.POST.mockClear();
	const run = { ...historyWindow(101, 228, []), steps: [decision] };
	const { user, update } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Activity" }));
	const page = { ...historyWindow(1, 100, []), revision: 228, steps: [{ ...decision, control: undefined }] };
	host.GET.mockResolvedValueOnce({ data: page });
	await user.click(screen.getByRole("button", { name: "Load earlier history" }));
	await waitFor(() => expect(screen.queryByRole("button", { name: "Load earlier history" })).toBeNull());
	const live = historyWindow(102, 229, []);
	const read = { ...page, revision: 229, steps: [{ ...decision, status: "settled", received: true,
		decision: { choice: "reject", actor: "daemon-control" } }] };
	host.GET.mockResolvedValueOnce({ data: live }).mockResolvedValueOnce({ data: { ...read, run: "different" } });
	await update(live);
	const retry = await screen.findByRole("button", { name: "Load missing history" });
	expect(screen.queryByText(/Operator chose/)).toBeNull();
	host.GET.mockResolvedValueOnce({ data: read });
	await user.click(retry);
	await screen.findByText(/Operator chose.*reject/);
	expect(screen.queryByLabelText("Decision notes")).toBeNull();
	expect(host.POST).not.toHaveBeenCalled();
});

// Generated in a fresh directory by scripts/workflow-acceptance.sh journeys.
// Use the same query observer across revision changes, as in the session inspector.
const inspections = process.env.AO_WORKFLOW_TEST_INSPECTIONS;
it.skipIf(!inspections)("renders engine inspections from concurrent reports through settlement and recovery", async () => {
	const read = (name: string) => JSON.parse(readFileSync(join(inspections!, name + ".json"), "utf8"));
	const { user, update } = reader(read("reviewing"));
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	const run = screen.getByRole("region", { name: "Workflow run" });
	expect(run).toHaveTextContent("Security is reviewing PR #1");
	expect(run).toHaveTextContent("3 of 4 done");
	await update(read("joined"));
	expect(await screen.findByText("1 required change in review on PR #1")).toBeVisible();
	expect(run).toHaveTextContent("Publication is pending");
	expect(run).not.toHaveTextContent("Feedback sent to the lead");

	await update(read("checks"));
	await screen.findByText("Checks are running");
	await user.click(screen.getByRole("button", { name: "Activity" }));
	expect(screen.getByLabelText("Run activity")).toHaveTextContent(/Changes requested.*Sent to the lead.*Approved/);
	await user.click(screen.getByRole("button", { name: "Compare rounds" }));
	expect(screen.getByLabelText("Review comparison")).toHaveTextContent(/boundary check.*boundary check/);
	await update(read("decision"));
	await user.click(await screen.findByRole("button", { name: "Follow current work" }));
	expect(await screen.findByRole("button", { name: "approve" })).toBeEnabled();
	await update(read("settled"));
	await screen.findByRole("heading", { name: "PR #1 merged" });
	expect(screen.queryByRole("button", { name: "approve" })).toBeNull();
	expect(screen.getByText("Merge milestone delivered to queue")).toBeVisible();

	await update(read("manual"));
	await screen.findByRole("heading", { name: "PR #1 is ready for you to merge" });
	await screen.findByText(/Readiness delivered to queue/);
	expect(screen.queryByText("Merged")).toBeNull();
	await update(read("manual-followup"));
	await screen.findByRole("heading", { name: "The lead received review feedback on PR #1" });
	expect(screen.getByText("Readiness delivered to queue")).toBeVisible();
	expect(screen.queryByRole("heading", { name: /ready for you to merge|merged/i })).toBeNull();
	await update(read("correcting"));
	await screen.findByRole("heading", { name: "The lead received review feedback on PR #1" });
	expect(screen.getByText("Check the next revision for changes.")).toBeVisible();
	await update(read("receipt"));
	expect(await screen.findByRole("button", { name: "Check original request" })).toBeEnabled();
	await update(read("stopped"));
	await screen.findByRole("heading", { name: "Run stopped" });
	expect(screen.queryByRole("button", { name: "Check original request" })).toBeNull();
	await update(read("archive"));
	await screen.findByRole("heading", { name: "PR #1 merged" });
	await update(read("missing"));
	await screen.findByText(/History only/);
	expect(screen.getByLabelText("Run activity")).toHaveTextContent("Brief delivered");
});

it("walks a copied sequence, both conditional exits and nested repeats using opaque parents", async () => {
	const main = (id: string, binding: string) => ({ id, binding, kind: "agent", arm: "main" });
	const nodes = [
		main("alpha", "start"), main("beta", "prepare"), main("third", "validate"),
		{ ...main("conditional", "exit"), kind: "if" },
		{ id: "left", parent: "conditional", arm: "then", kind: "end", name: "rejected" },
		{ id: "right", parent: "conditional", arm: "else", kind: "repeat", limit: 2 },
		{ id: "inner", parent: "right", arm: "body", kind: "repeat", limit: 3 },
		{ ...main("leaf", "revisit"), parent: "inner", arm: "body" },
		main("later", "compile"), main("last", "package"), { id: "exit", arm: "main", kind: "end" },
	];
	const run = { ...implementationRun, workflowRef: "copy@2", topology: { root: "copy@2", nodes }, events: [],
		steps: [{ ...implementationRun.steps[0], name: "validate", location: { node: "third" }, status: "claimed" }] };
	const { user, update } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	const map = screen.getByLabelText("Run overview");
	expect(map).toHaveTextContent(/Start.*Prepare.*Validate.*Condition.*Compile.*Package.*Finish with the task result/);
	const click = (name: RegExp) => user.click(within(map).getByRole("button", { name }));
	await click(/^Condition/);
	expect(map).toHaveTextContent(/Then.*End · Rejected.*Else.*Repeat up to 2/);
	await click(/^Repeat up to 2 times.*Otherwise/);
	await click(/^Repeat up to 3 times.*If needed/);
	await click(/^Revisit/);
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Revisit");
	await update({ ...run, snapshot: "copy3", topology: { ...run.topology, nodes: [main("new", "audit"), ...nodes.slice(1)] } });
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	expect(screen.getByLabelText("Run overview")).toHaveTextContent(/Audit.*Prepare.*Validate/);
	expect(screen.getByLabelText("Run overview")).not.toHaveTextContent("Start");
});

it("projects overlapping non-review groups by invocation and branch, never by role or turn completion", async () => {
	const members = ["one", "two", "three", "four", "five"];
	const topology = { root: "research@1", nodes: [
		{ workflow: "research@1", id: "split", kind: "parallel", arm: "main", binding: "research", join: "all" },
		...members.map(binding => ({ workflow: "research@1", id: binding, parent: "split", arm: "branch", kind: "agent", name: "reader", binding })),
	]};
	const groups = ["older", "current"].map(id => ({
		id, location: { node: "split", occurrence: id }, members, completed: ["two", "three", "four"], outstanding: ["one", "five"], joined: false,
	}));
	const steps = groups.flatMap(group => members.map((branch, i) => ({
		kind: "agent", name: "reader", path: branch, effectKey: group.id + branch, revision: group.id === "older" ? 1 : 2,
		location: { ...group.location, group: group.id, node: branch, branch }, attempt: 1,
		received: group.completed.includes(branch), status: i === 4 ? "finished" : i ? "settled" : "claimed",
	})).reverse());
	const run = { ...implementationRun, events: [], steps, topology, groups };
	const view = projectRun(run as Run);
	expect(view.panels.get("older")?.branches.map(c => c.title)).toEqual(["One", "Two", "Three", "Four", "Five"]);
	expect(view.panels.get("current")?.branches[4].text).toBe("Result unconfirmed");
	expect(view.panels.get("current")?.join.text).toBe("Waiting for 2");
	expect(view.map.occurrences.get("split")?.map(c => c.group?.id)).toEqual(["older", "current"]);
	const { user } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	const overview = screen.getByLabelText("Run overview");
	expect(overview).toHaveTextContent(/One.*Two.*Three.*Four.*Five.*Join results.*Outstanding · One, Five/);
	expect(overview).not.toHaveTextContent("Post one combined GitHub comment");
});

it("separates same-number PRs, concurrent requests and unapplied receipts", async () => {
	const urls = [url, "https://github.com/org/other/pull/42"];
	const run = { ...implementationRun, events: [], pullRequests: urls.map(url => ({ url, number: 42, head: "same" })),
		steps: urls.map((pr, i) => ({ ...implementationRun.steps[0], name: "ao.sendFeedback", revision: 2,
			effectKey: "feedback" + i, status: "settled", received: i === 0, receipt: i ? "unapplied" : "accepted",
			subjects: [{ ...subjects[0], pr, head: "same" }], location: { node: "unknown" } })) };
	const { user } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	expect(screen.getByLabelText("Recorded on org/repo#42")).toHaveTextContent("Feedback delivered to lead");
	expect(screen.getByLabelText("Recorded on org/other#42")).not.toHaveTextContent("delivered");
	expect(screen.getByRole("link", { name: "org/other#42" })).toBeVisible();
});

it.skipIf(!inspections)("follows engine inspections from native publication through delivery and recheck without losing the earlier verdict", async () => {
	host.POST.mockClear();
	const read = (name: string) => JSON.parse(readFileSync(join(inspections!, name + ".json"), "utf8"));
	const { user, update } = reader(read("published"));
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	const map = screen.getByLabelText("Run overview");
	expect(map).toHaveTextContent(/Brief delivered.*Task completion.*Finish with the task result.*Changes requested · Published/);
	expect(map).not.toHaveTextContent("Feedback delivered");
	await update(read("recheck"));
	await screen.findByRole("heading", { name: "Review in progress on PR #1" });
	expect(map).toHaveTextContent(/Review 1.*Feedback delivered to lead.*Different revision · B.*Review 2.*Reviewing/);
	const review = within(map).getByRole("button", { name: /Review 1/ });
	review.focus();
	await user.keyboard("{Enter}");
	const details = screen.getByLabelText("Step details");
	expect(details).toHaveTextContent(/Revision A.*Changes requested.*Publication recorded.*boundary check/);
	expect(screen.getByRole("heading", { name: "Review in progress on PR #1" })).toBeVisible();
	await user.click(within(map).getByRole("button", { name: /Show .* other events/ }));
	expect(map.querySelectorAll(".wr-event-grid button")).toHaveLength(10);
	await update(read("native-checks"));
	await screen.findByRole("heading", { name: "Checks are running" });
	expect(review).toHaveAttribute("aria-pressed", "true");
	expect(details).toHaveTextContent("Revision A");
	expect(screen.getByRole("heading", { name: "Checks are running" })).toBeVisible();
	expect(map).toHaveTextContent(/Review 2.*Approved/);
	expect(map).not.toHaveTextContent("Resolved");
	await user.click(screen.getByRole("button", { name: "Activity" }));
	await user.click(within(screen.getByLabelText("Run activity")).getByRole("button", { name: /Sent to the lead/ }));
	await user.click(screen.getByRole("button", { name: "Show on map" }));
	expect(details).toHaveTextContent("Feedback delivered to the lead");
	expect(map).toHaveTextContent("Send feedback to the lead");
	await user.click(screen.getByRole("button", { name: "Follow current work" }));
	expect(details).toHaveTextContent("Checks · In progress");
	await update(read("local"));
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	expect(screen.getByLabelText("Run overview")).not.toHaveTextContent(/Recorded on|Brief delivered/);
	await update(read("two-prs"));
	await screen.findByRole("link", { name: "PR #1" });
	expect(screen.getByRole("link", { name: "PR #1" })).toBeVisible();
	expect(screen.getByRole("link", { name: "PR #2" })).toBeVisible();
	expect(host.POST).not.toHaveBeenCalled();
});

it.skipIf(!inspections)("opens engine inspections of nested drafts and retries with the live decision reachable", async () => {
	host.POST.mockClear();
	const read = (name: string) => JSON.parse(readFileSync(join(inspections!, name + ".json"), "utf8"));
	const { user, update } = reader(read("draft-one"));
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	await update(read("draft-two"));
	await screen.findByRole("button", { name: "Draft 2" });
	const map = screen.getByLabelText("Run overview");
	expect(map).toHaveTextContent(/Analysis.*Combine files.*Lab revisions.*Implementation.*If needed/);
	expect(map).toHaveTextContent(/Stop at the limit.*Draft 1.*Draft 2.*Approve · Revise · Reject/);
	expect(screen.getByText(/Passes this file to the lead for implementation/)).toBeVisible();
	await user.type(screen.getByLabelText("Decision notes"), "Keep this draft");
	await user.click(within(map).getByRole("button", { name: "Draft 1" }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Iteration 1");
	await user.click(within(map).getByRole("button", { name: /^If approve/ }));
	const approved = within(map).getByText("Then").parentElement!;
	await user.click(within(approved).getByRole("button", { name: /^Finish with the task result.*Wasn’t needed/ }));
	const decision = within(map).getByRole("button", { name: /^Decision/ });
	expect(within(decision).getByText("Revise")).toBeVisible();
	expect(within(map).getByRole("button", { name: "Draft 1" })).toHaveAttribute("data-picked", "true");
	await user.click(decision);
	expect(screen.getByLabelText("Step details")).toHaveTextContent(/Iteration 1.*decision · revise/);
	expect(screen.queryByRole("button", { name: "approve" })).toBeNull();
	await user.click(screen.getByRole("button", { name: "Open current decision" }));
	expect(screen.getByLabelText("Decision notes")).toHaveValue("Keep this draft");
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Iteration 2");
	await user.click(within(map).getByRole("button", { name: /Analysis.*branches/ }));
	expect(map).toHaveTextContent(/Impact.*Tests.*Join results.*Joined/);
	await update(read("retry"));
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	await user.click(within(screen.getByLabelText("Run overview")).getByRole("button", { name: /Draft.*Complete/ }));
	const records = screen.getByRole("combobox", { name: "Recorded occurrences" });
	await user.selectOptions(records, within(records).getByRole("option", { name: /Attempt 1.*Failed/ }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("This attempt failed");
	expect(host.POST).not.toHaveBeenCalled();
});

it("keeps disconnected nodes reachable and never reuses an omitted topology across epochs", async () => {
	const { topology, ...base } = implementationRun;
	const { user, update } = reader({ ...base, topology: { ...topology, nodes: [
		...topology.nodes, { id: "loose", parent: "absent", arm: "then", kind: "wait", name: "approval" },
	] } });
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	const map = screen.getByLabelText("Run overview");
	expect(map).toHaveTextContent("Parent context unavailable");
	await user.click(within(map).getByRole("button", { name: /Approval/ }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Approval");
	await update({ ...base, epoch: base.epoch + 1 });
	expect(await screen.findByText(/History only/)).toBeVisible();
	expect(screen.queryByLabelText("Run overview")).toBeNull();
	await user.click(screen.getByRole("button", { name: "Activity" }));
	expect(screen.getByLabelText("Run activity")).toHaveTextContent("Lead assignment");
});

it("expands the running review handler without borrowing a settled call or publication from another PR", async () => {
	const first = panelRun("first", true);
	const next = panelRun("next");
	const handler = next.groups[0].location.handler;
	const review = { ...next.reviews[0], pr: url + "1" };
	const action = (run: typeof first, node: string, name: string, revision: number, pr: string) => ({
		name, revision, kind: "action", attempt: 1, status: "settled", received: true,
		path: node, effectKey: node + revision, reviewPass: run.reviews[0].id, subjects: [{ ...subjects[0], pr }],
		location: { ...run.groups[0].location, node },
	});
	const { user } = reader({
		...next, revision: 6,
		topology: { ...next.topology, nodes: [
			{ id: handler, arm: "watch", kind: "watch", name: "ao.reviewTarget" },
			{ id: "reserve", parent: handler, arm: "handler", kind: "action", name: "ao.reserveReview" },
			{ id: "panel", parent: handler, arm: "handler", kind: "call", name: "team.panel@2" },
			{ id: "publish", parent: handler, arm: "handler", kind: "action", name: "ao.submitReview" },
			{ ...next.topology.nodes[0], arm: "call", parent: "panel" }, ...next.topology.nodes.slice(1),
		] },
		groups: [...first.groups, ...next.groups],
		reviews: [{ ...first.reviews[0], status: "complete", verdict: "approved" }, review],
		events: [{ revision: 3, changes: [{ kind: "settled", location: { ...first.groups[0].location, node: "panel" } }] }],
		steps: [
			action(first, "reserve", "ao.reserveReview", 1, url), ...first.steps,
			{ ...action(first, "publish", "ao.submitReview", 4, url), report: { approved: true } },
			action(next, "reserve", "ao.reserveReview", 5, review.pr),
			...next.steps.map(s => ({ ...s, revision: 6, subjects: [{ ...subjects[0], pr: review.pr }] })),
		],
	});
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	const map = within(screen.getByLabelText("Run overview"));
	await user.click(map.getByRole("button", { name: /A pull request is ready for review.*Reviewing/ }));
	const publication = map.getByRole("button", { name: /^Post one combined GitHub comment/ });
	expect(publication).toHaveTextContent("After all reports");
	await user.click(publication);
	expect(map.getByRole("button", { name: /^Reserve the pull request for review/ })).toHaveTextContent("Complete");
	expect(map.getByRole("button", { name: /^Panel v2/ })).not.toHaveTextContent("Recorded");
	await user.click(map.getByRole("button", { name: /^Panel v2/ }));
	expect(map.getByRole("button", { name: /^Post one combined GitHub comment/ })).toHaveTextContent("After all reports");
});

function inspection(name: string): Run {
	return JSON.parse(readFileSync(join(inspections!, name + ".json"), "utf8"));
}

it.skipIf(!inspections)("selects replacement gates with equal attempts in retargeted engine inspections", async () => {
	const run = inspection("retarget");
	const keys = run.steps.slice(-2).map(s => s.effectKey);
	for (const groups of [run.groups, undefined]) {
		const earlierRetry = run.steps.map(s => s.superseded || s.status === "superseded" ? { ...s, attempt: 2 } : s);
		for (const steps of [run.steps, run.steps.toReversed(), earlierRetry]) {
			const [panel] = projectRun({ ...run, groups, steps }).panels.values();
			expect(panel.branches.map(c => c.step?.effectKey)).toEqual(keys);
			expect(panel.join.group?.outstanding).toEqual(["first", "second"]);
		}
	}
	const { user } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	const map = screen.getByLabelText("Run overview");
	await user.click(map.querySelector<HTMLButtonElement>(".wr-panel > button")!);
	const branches = within(map.querySelector<HTMLElement>(".wr-branches")!);
	await user.click(branches.getByRole("button", { name: /First.*Decision needed/ }));
	const records = screen.getByRole("combobox", { name: "Recorded occurrences" });
	await user.selectOptions(records, within(records).getByRole("option", { name: /Superseded/ }));
	expect(branches.getByRole("button", { name: /First.*Superseded/ })).toHaveAttribute("aria-pressed", "true");
	expect(branches.getByRole("button", { name: /Second.*Decision needed/ })).toBeVisible();
	expect(screen.getByRole("button", { name: "Open current decision" })).toBeVisible();
});

it.skipIf(!inspections)("retains the selected CI observation when engine inspections add its command", async () => {
	host.POST.mockClear();
	const { user, update } = reader(inspection("two-prs"));
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	expect(screen.getByRole("heading", { name: "Checks failed on PR #1" })).toBeVisible();
	expect(screen.getByRole("link", { name: "unit" })).toHaveAttribute("href", "https://github.com/org/r/pull/1/checks");
	const trail = within(screen.getByLabelText("Recorded on org/r#1"));
	await user.click(trail.getByRole("button", { name: /Checks failed/ }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("org/r#1 · same");
	await update(inspection("two-dispatched"));
	await trail.findByRole("button", { name: /Send failed checks to the lead.*Queued/ });
	expect(screen.getByText("With the lead").closest(".wr-pr")).toHaveTextContent("PR #2");
	expect(screen.getByRole("heading", { name: "Checks failed on PR #1" })).toBeVisible();
	expect(screen.queryByText(/outside the latest history window/)).toBeNull();
	expect(trail.getByRole("button", { name: /Checks failed/ })).toHaveAttribute("aria-pressed", "true");
	expect(screen.getByLabelText("Step details")).toHaveTextContent(/Checks failed.*Observed.*org\/r#1 · same/);
	expect(host.POST).not.toHaveBeenCalled();
});

it.skipIf(!inspections)("keeps a reopened wait live in engine inspections while another node is selected", async () => {
	const run = inspection("reopened");
	const { user } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	const map = within(screen.getByLabelText("Run overview"));
	await user.click(map.getByRole("button", { name: /^Finish with the task result/ }));
	const wait = map.getByRole("button", { name: /^A pull request opens Waiting/ });
	expect(wait).toHaveTextContent("Waiting");
	await user.click(wait);
	const records = screen.getByRole("combobox", { name: "Recorded occurrences" });
	await user.selectOptions(records, within(records).getByRole("option", { name: /Superseded/ }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Superseded");
	expect(projectRun({ ...run, waitDetails: [] }).map.occurrences.get(run.waitDetails![0].location!.node!)?.at(-1)?.text)
		.toBe("Superseded");
});

it("supersedes only the matching wait occurrence and iteration", () => {
	const node = implementationRun.topology.nodes.find(n => n.kind === "wait")!.id;
	const location = { node, occurrence: "one", iterations: [1, 1] };
	const run = {
		...implementationRun, steps: [], waitDetails: [{ state: "waiting", location }],
		events: [{ revision: 1, changes: [
			{ kind: "settled", location },
			{ kind: "settled", location: { ...location, iterations: [1, 2] } },
			{ kind: "settled", location: { ...location, occurrence: "two" } },
		] }, { revision: 2, changes: [{ kind: "wait_superseded", location }] }],
	};
	const records = projectRun(run as Run).map.occurrences.get(node);
	expect(records?.map(c => c.text)).toEqual(["Superseded", "Recorded", "Recorded", "Waiting"]);
});

it.skipIf(!inspections)("opens the replacement draft and retains the earlier command in retargeted engine inspections", async () => {
	host.POST.mockClear();
	const run = inspection("retargeted-draft");
	const drafts = run.steps.filter(s => s.name === "specification-writer" && s.location?.iterations?.[0] === 2);
	expect(drafts.map(s => s.attempt)).toEqual([1, 1]);
	expect(drafts[0].location).toEqual(drafts[1].location);
	expect(drafts[0].effectKey).not.toBe(drafts[1].effectKey);
	expect(run.steps.find(s => s.control === "decide")?.candidate?.content).toBe("draft-Y");
	const { user, update } = reader(inspection("original-draft"));
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	const map = within(screen.getByLabelText("Run overview"));
	const second = map.getByRole("button", { name: "Draft 2" });
	await user.click(second);
	const details = screen.getByLabelText("Step details");
	expect(details).toHaveTextContent("draft-X");
	await update(run);
	const records = screen.getByRole("combobox", { name: "Recorded occurrences" });
	const previous = await within(records).findByRole("option", { name: /Iteration 2.*Result not applied/ });
	expect(details).toHaveTextContent("draft-X");
	await user.click(second);
	expect(details).toHaveTextContent("draft-Y");
	await user.selectOptions(records, previous);
	expect(details).toHaveTextContent("draft-X");
	await user.click(second);
	expect(details).toHaveTextContent("draft-Y");
	expect(host.POST).not.toHaveBeenCalled();
});

it("keeps shared outer indices and drops unrelated inner indices across possible steps", async () => {
	const nodes = [
		{ id: "outer", arm: "main", kind: "repeat", limit: 4 },
		{ id: "left", parent: "outer", arm: "body", kind: "repeat", limit: 2 },
		{ id: "writer", parent: "left", arm: "body", kind: "agent", binding: "writer" },
		{ id: "optional", parent: "left", arm: "body", kind: "agent", binding: "optional" },
		{ id: "right", parent: "outer", arm: "body", kind: "repeat", limit: 3 },
		{ id: "verifier", parent: "right", arm: "body", kind: "agent", binding: "verifier" },
	];
	const step = (node: string, iterations: number[], revision: number) => ({
		kind: "agent", name: node, path: node, revision, effectKey: node + revision, attempt: 1,
		location: { node, iterations }, status: "settled", received: true,
	});
	const { user } = reader({ ...implementationRun, revision: 4, events: [], waitDetails: [],
		topology: { root: "copy@2", nodes }, steps: [
			step("writer", [1, 1], 1), step("writer", [1, 2], 2), step("verifier", [1, 2], 3),
			step("writer", [2, 1], 4),
		] });
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	const map = within(screen.getByLabelText("Run overview"));
	// The outer iteration starts at the first writer in the inner repeat.
	await user.click(map.getAllByRole("button", { name: "Writer 1" })[0]);
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Iteration 1 › 1");
	await user.click(map.getByRole("button", { name: /^Optional/ }));
	await user.click(map.getByRole("button", { name: /^Writer Complete/ }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Iteration 1 › 1");
	await user.click(map.getByRole("button", { name: /^Repeat up to 3 times/ }));
	await user.click(map.getByRole("button", { name: /^Verifier Complete/ }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Iteration 1 › 2");
});

const failing = { url, head: subjects[0].head, number: 42, state: "open", ci: "failing",
	checks: [{ name: "import_test.ts", status: "failed", url: url + "/checks" }] };
const sendCI = { ...implementationRun.steps[0], name: "ao.sendCI", subjects, effectKey: "ci", occurrence: "first",
	location: { node: "$/watch/ci/0", handler: "$/watch/ci", occurrence: "first" },
	status: "settled", received: true, receipt: "accepted" };
const lostMerge = { ...sendCI, name: "ao.merge", effectKey: "merge", received: false, receipt: "unknown",
	status: "inspection", control: "recheck", key: "merge", evidence: "original", mergeOutcome: "unknown",
	location: { node: "$/watch/merge/0", handler: "$/watch/merge", occurrence: "merge" } };

function situation(overrides: object, stale = false) {
	return projectRun({ ...implementationRun, steps: [], pullRequests: [failing], ...overrides } as unknown as Run, stale);
}

it("uses stable PR ties and requires confirmed delivery of the same failure and revision", () => {
	const other = { ...failing, url: "https://github.com/org/other/pull/42" };
	for (const pullRequests of [[failing, other], [other, failing]]) {
		expect(situation({ pullRequests }).headline.title).toBe("Checks failed on org/other#42");
		expect(situation({ pullRequests, steps: [sendCI] }).headline.title).toBe("Checks failed on org/other#42");
	}
	const sent = situation({ steps: [sendCI] });
	expect(sent.current?.step).toBe(sendCI);
	expect(sent.headline).toMatchObject({ tone: "active", title: "The lead received the failing check on PR #42" });
	expect(sent.headline.reason).toContain("import_test.ts failed");
	for (const change of [{ received: false }, { receipt: "unapplied" }, { failed: true }, { superseded: true },
		{ subjects: [{ ...subjects[0], head: "older" }] }, { subjects: [{ ...subjects[0], pr: other.url }] },
		{ subjects: [...subjects, { scope: "failure", superseded: true }] }, { subjects: [] }]) {
		expect(situation({ steps: [{ ...sendCI, ...change }] }).headline.title).toBe("Checks failed on PR #42");
	}
	const rerun = situation({ steps: [sendCI], events: [{ revision: 4, observations: [
		{ key: "second", event: "ao.ciFailure", pr: url, head: failing.head, state: "ready" },
	] }] });
	expect(rerun.prs[0].sent).toBe(false);
	expect(rerun.headline.tone).toBe("failed");
});

it("qualifies cached results, replaced runs and terminal states before considering controls", () => {
	expect(projectRun(panelRun("active") as unknown as Run, true).headline.title).toBe("Connection lost during review");
	const replaced = situation({ outcome: "success", currentEpoch: false, steps: [lostMerge] });
	expect(replaced.headline.title).toBe("Earlier run");
	expect(replaced.actions).toHaveLength(0);
	for (const [outcome, title] of [["success", "Run complete"], ["rejected", "Rejected"],
		["exhausted", "Limit reached"], ["stopped", "Run stopped"]]) {
		const result = situation({ outcome, steps: [decision, lostMerge] });
		expect(result.headline.title).toBe(title);
		expect(result.headline.reason).not.toMatch(/merged|working/i);
		expect(result.actions.map(c => c.step)).toEqual([lostMerge]);
		expect(result.concurrent).toHaveLength(0);
	}
	expect(situation({ hold: "paused", steps: [decision, lostMerge] }).headline.title).toBe("Run on hold");
	expect(situation({ lifecycle: "archived", steps: [decision] }).actions).toHaveLength(0);
	expect(situation({ graphAvailable: false }).headline.title).toBe("Checks failed on PR #42");
	expect(situation({ steps: [{ ...decision, subjects: [{ ...subjects[0], head: "other" }] }] }).actions).toHaveLength(0);
});

it("requires applicable readiness and provider confirmation, independent of queue delivery", () => {
	const pr = { ...failing, checks: [], ci: "passing" };
	const run = { pullRequests: [pr], waits: ["manual_merge"] };
	const signal = { name: "ready", offered: true, consumed: false, revision: 2, key: "ready", subjects };
	expect(situation({ ...run, signals: [signal] }).headline.title).toBe("PR #42 is ready for you to merge");
	for (const change of [{ subjects: [] }, { offered: false }, { subjects: [{ ...subjects[0], superseded: true }] },
		{ subjects: [{ ...subjects[0], head: "old" }] }]) {
		expect(situation({ ...run, signals: [{ ...signal, ...change }] }).headline.title).not.toContain("ready for you");
	}
	for (const [mergeOutcome, title] of [["unsent", "Merge not sent for PR #42"], ["refused", "The provider declined the merge of PR #42"],
		["accepted", "Waiting for merge confirmation on PR #42"]]) {
		const result = situation({ ...run, steps: [{ ...sendCI, name: "ao.merge", mergeOutcome }] });
		expect(result.headline.title).toBe(title);
		expect(result.headline.tone).not.toBe("merged");
	}
	const merged = situation({ pullRequests: [{ ...pr, state: "merged" }] });
	expect(merged.headline).toMatchObject({ tone: "merged", title: "PR #42 merged" });
	expect(merged.headline.reason).not.toMatch(/queue|closed/i);
	expect(situation({ pullRequests: [], waits: ["awaiting ao.planAccepted"] }).headline.title).toBe("Waiting for Planning acceptance");
	expect(situation({ pullRequests: [] }).headline.reason).not.toMatch(/PR|review|queue/);
});

it("reports missing panel output without treating a finished turn as a valid report", () => {
	const run = panelRun("missing");
	const step = run.steps[3];
	const { headline } = situation({ ...run, steps: [...run.steps.slice(0, 3), { ...step, status: "finished" }] });
	expect(headline.reason).toMatch(/3 of 4 reports received.*Security/);
	expect(headline.title).not.toContain("is reviewing");
});

it("keeps the current failure in both views and Activity while reading old feedback", async () => {
	const feedback = { ...sendCI, name: "ao.sendFeedback", location: { node: "$/watch/feedback/0", handler: "$/watch/feedback" } };
	const run = { ...implementationRun, steps: [feedback], pullRequests: [{ ...failing, ci: "passing", checks: [] }] };
	const { user, update } = reader(run);
	await screen.findByRole("heading", { name: "The lead received review feedback on PR #42" });
	const title = "Checks failed on PR #42";
	await user.click(screen.getByRole("button", { name: "Open Run" }));
	await user.click(screen.getByRole("button", { name: "Activity" }));
	const prior = within(screen.getByLabelText("Run activity")).getByRole("button", { name: /Sent to the lead/ });
	await user.click(prior);
	await update({ ...run, truncated: true, olderBefore: 2, revision: 3, steps: [], pullRequests: [{ ...failing, head: "new" }] });
	const heading = await screen.findByRole("heading", { name: title });
	expect(heading.parentElement).toHaveAttribute("aria-live", "polite");
	expect(heading.parentElement).toHaveTextContent("import_test.ts failed");
	expect(prior).toHaveAttribute("aria-pressed", "true");
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Feedback delivered");
	await user.click(screen.getByRole("button", { name: "Follow current work" }));
	const map = screen.getByLabelText("Run overview");
	expect(within(map).getByRole("button", { name: /PR #42.*Checks · Failed/ })).toHaveAttribute("aria-pressed", "true");
	expect(screen.getByRole("link", { name: "import_test.ts" })).toHaveAttribute("href", url + "/checks");
	await user.click(screen.getByRole("button", { name: "Back to task" }));
	expect(screen.getByRole("heading", { name: title })).toBeVisible();
	await user.click(screen.getByRole("button", { name: "Inspect checks on PR #42" }));
	expect(screen.getByRole("link", { name: "import_test.ts" })).toBeVisible();
});

it("keeps both decisions and original-request lookup reachable beside failing CI and after Stop only as authorised", async () => {
	const run = { ...implementationRun, steps: [lostMerge, decision, { ...decision, key: "b", effectKey: "b", name: "Publish?" }],
		pullRequests: [failing] };
	const { update, user } = reader(run);
	expect(await screen.findAllByRole("button", { name: "approve" })).toHaveLength(2);
	expect(screen.getByText(/won’t send another merge/)).toBeVisible();
	expect(screen.getByText("Failed")).toBeVisible();
	await update({ ...run, outcome: "stopped", active: false });
	await screen.findByRole("heading", { name: "Run stopped" });
	expect(screen.queryByRole("button", { name: "approve" })).toBeNull();
	const check = screen.getByRole("button", { name: "Check original merge" });
	host.POST.mockReset().mockRejectedValue(new Error("lost"));
	await user.click(check);
	expect(host.POST.mock.calls[0][1].body).toMatchObject({ operation: "recheck", evidence: "original" });
	await update({ ...run, outcome: "stopped", active: false, steps: [{ ...lostMerge, control: undefined }] });
	await waitFor(() => expect(screen.queryByRole("button", { name: "Check original merge" })).toBeNull());
	expect(host.POST).toHaveBeenCalledTimes(1);
});

it("preserves required notes and request identity across a lost reply and reconnect, then resets on a new draft and Stop", async () => {
	const gate = { ...decision, choices: ["revise"], requireNotes: ["revise"], candidate: { version: "A", content: "First" } };
	const run = { ...implementationRun, steps: [gate] };
	host.POST.mockReset().mockRejectedValue(new Error("private failure"));
	const { user, rerender, update } = reader(run);
	const notes = await screen.findByLabelText("Decision notes");
	const revise = screen.getByRole("button", { name: "revise" });
	await user.type(notes, "  ");
	expect(revise).toBeDisabled();
	await user.type(notes, "Test src/file.ts");
	await user.click(revise);
	await user.dblClick(screen.getByRole("button", { name: "Confirm “revise”" }));
	await screen.findByRole("alert");
	expect(host.POST).toHaveBeenCalledTimes(1);
	const reconnect = Promise.withResolvers<{ data: typeof run }>();
	try {
		host.connected = false;
		rerender();
		expect(revise).toBeDisabled();
		host.GET.mockReturnValueOnce(reconnect.promise);
	} finally {
		host.connected = true;
		rerender();
	}
	expect(revise).toBeDisabled();
	reconnect.resolve({ data: run });
	await waitFor(() => expect(revise).toBeEnabled());
	expect(notes).toHaveValue("  Test src/file.ts");
	await user.click(revise);
	await user.click(screen.getByRole("button", { name: "Confirm “revise”" }));
	await screen.findByRole("alert");
	expect(host.POST.mock.calls[1][1].body).toEqual(host.POST.mock.calls[0][1].body);
	await update({ ...run, steps: [{ ...gate, candidate: { version: "B", content: "Second" } }] });
	await waitFor(() => expect(screen.getByLabelText("Decision notes")).toHaveValue(""));
	expect(screen.getByRole("button", { name: "revise" })).toBeDisabled();
	await update({ ...run, outcome: "stopped", active: false });
	await screen.findByRole("heading", { name: "Run stopped" });
	expect(screen.queryByRole("button", { name: "revise" })).toBeNull();
	expect(host.POST).toHaveBeenCalledTimes(2);
});

it("keeps a failed optional job inspectable without overriding the provider pipeline status", async () => {
	const optional = { name: "Optional browser tests", status: "failed", url: "https://gitlab.com/jobs/201" };
	const pr = { ...failing, url: "https://gitlab.com/org/repo/-/merge_requests/42", ci: "passing", checks: [optional] };
	const { user } = reader({ ...implementationRun, steps: [], pullRequests: [pr], waits: ["awaiting ao.taskCompleted"] });
	await screen.findByRole("heading", { name: "Waiting for task completion" });
	expect(screen.getByText("Passed")).toBeVisible();
	expect(screen.queryByText(/Optional browser tests/)).toBeNull();
	await user.click(screen.getByRole("button", { name: "Inspect checks on PR #42" }));
	const job = screen.getByRole("link", { name: optional.name });
	expect(job).toHaveAttribute("href", optional.url);
	expect(job.parentElement).toHaveTextContent("Failed");
	for (const ci of ["pending", "unknown"]) {
		const view = situation({ pullRequests: [{ ...pr, ci }] });
		expect(view.headline.tone).not.toBe("failed");
		expect(view.prs[0].failure).toBeUndefined();
	}
	const previous = situation({ pullRequests: [{ ...failing, ci: "passing", checks: [optional] }], steps: [sendCI] });
	expect(previous.prs[0]).toMatchObject({ sent: false, ci: { text: "Passed" } });
	const mixed = situation({ pullRequests: [{ ...pr, ci: "failing", checks: [optional, ...failing.checks] }] });
	expect(mixed.headline.title).toBe("Checks failed on PR #42");
	expect(mixed.headline.reason).not.toContain(optional.name);
});

it("keeps counts on the publication when a different feedback batch arrives on the same head", async () => {
	const publish = { ...sendCI, name: "ao.submitReview", effectKey: "publication", occurrence: "panel",
		report: { requiredChanges: 2, approved: false, suggestions: 0 }, location: {} };
	const comment = { ...sendCI, name: "ao.sendFeedback", effectKey: "human-comment", revision: 3,
		sourceEvidence: "new-comment", occurrence: "comment", location: { node: "$/watch/feedback/0" } };
	const { user } = reader({ ...implementationRun, pullRequests: [{ ...failing, ci: "passing", checks: [] }],
		steps: [publish, comment], events: [] });
	await screen.findByRole("heading", { name: "The lead received review feedback on PR #42" });
	expect(document.querySelector(".wr-headline")).not.toHaveTextContent("2 required changes");
	await user.click(screen.getByRole("button", { name: "Activity" }));
	await user.click(within(screen.getByLabelText("Run activity")).getByRole("button", { name: /Publication confirmed/ }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Combined report · 2 required changes");
});

it("explains the approval wait on the selected merge event without exposing unknown diagnostics", async () => {
	const location = { node: "$/watch/merge", handler: "$/watch/merge", event: "ao.mergeEligible" };
	const blocked = { location, state: "blocked", reason: "approval_required", key: "eligibility", subjects };
	const run = { ...implementationRun, steps: [], pullRequests: [{ ...failing, ci: "passing", checks: [] }],
		autoMerge: true, autoReview: true, waits: ["awaiting ao.taskCompleted", "approval_required"],
		waitDetails: [blocked, { location: { node: "$/1" }, state: "waiting", reason: "awaiting ao.taskCompleted" }] };
	const { user, update } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	await user.click(screen.getByRole("button", { name: /Merge when ready/ }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Approval required");
	expect(screen.getByRole("heading")).toHaveTextContent("Waiting for approval to merge PR #42");
	const older = { ...blocked, subjects: [{ ...subjects[0], head: "earlier" }] };
	expect(situation({ ...run, waitDetails: [older] }).headline.title).toBe("Waiting for task completion");
	await update({ ...run, waits: ["awaiting ao.taskCompleted"], waitDetails: [{ ...blocked, reason: "private host error" }] });
	await screen.findByRole("heading", { name: "Waiting for task completion" });
	expect(screen.getByLabelText("Step details")).not.toHaveTextContent(/Approval required|private host error/);
});

it("distinguishes a closed sibling on a direct task from a queue requiring all PRs to merge", () => {
	const merged = { ...failing, ci: "passing", checks: [], state: "merged" };
	const closed = { ...merged, number: 43, url: url.replace("42", "43"), state: "closed" };
	const run = { pullRequests: [merged, closed], waits: ["awaiting ao.taskCompleted"] };
	const direct = situation(run);
	expect(direct.headline.title).toBe("PR #42 merged");
	expect(direct.prs[1].card.text).toBe("Closed");
	for (const delivery of [{ item: "queue", contract: "merged" }, { waits: ["closed_unmerged"] },
		{ waitDetails: [{ state: "blocked", reason: "closed_unmerged" }] }]) {
		expect(situation({ ...run, ...delivery }).headline).toMatchObject({ tone: "blocked", title: "PR #43 closed without merging" });
	}
});

it("keeps a same-head merge conflict ahead of consumed readiness until the conflict clears", async () => {
	const episode = { scope: "conflict/" + url, identity: "conflict", version: 3 };
	const conflict = { ...sendCI, name: "ao.sendConflict", effectKey: "conflict", subjects: [...subjects, episode],
		location: { node: "$/watch/conflict/0", handler: "$/watch/conflict", occurrence: "first" } };
	const pr = { ...failing, ci: "passing", checks: [] };
	const signal = { name: "ready", offered: false, consumed: true, revision: 1, key: "ready", subjects };
	const run = { ...implementationRun, pullRequests: [pr], steps: [conflict], signals: [signal], waits: ["manual_merge"],
		autoMerge: false, autoReview: true, events: [] };
	const { user, update } = reader(run);
	await screen.findByRole("heading", { name: "Merge conflict on PR #42" });
	expect(document.querySelector(".wr-headline")).toHaveTextContent("The lead received the conflict");
	expect(screen.getByText("Readiness delivered to queue")).toBeVisible();
	await user.click(screen.getByRole("button", { name: "Open Run" }));
	expect(screen.getByRole("heading")).toHaveTextContent("Merge conflict on PR #42");
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Sent to lead");
	const pending = { ...conflict, received: false, receipt: undefined, status: "pending" };
	expect(situation({ ...run, steps: [pending] }).headline.reason).not.toContain("lead received");
	const observed = { key: "first", event: "ao.stackConflict", pr: url, head: pr.head, state: "ready", subjects: conflict.subjects };
	expect(situation({ ...run, steps: [], events: [{ revision: 3, observations: [observed] }] }).headline.title)
		.toBe("Merge conflict on PR #42");
	await update({ ...run, pullRequests: [failing] });
	await screen.findByRole("heading", { name: "Checks failed on PR #42" });
	await user.click(screen.getByRole("button", { name: "Merge conflict" }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Sent to lead");
	const cleared = [...subjects, { ...episode, superseded: true }];
	await update({ ...run, steps: [{ ...conflict, subjects: cleared }],
		events: [{ revision: 3, observations: [{ ...observed, subjects: cleared }] }] });
	await screen.findByRole("heading", { name: "PR #42 is ready for you to merge" });
	expect(screen.getByText("Readiness delivered to queue")).toBeVisible();
	for (const change of [{ superseded: true }, { subjects: [{ ...subjects[0], head: "old" }, episode] }]) {
		expect(situation({ ...run, steps: [{ ...conflict, ...change }] }).headline.title).toContain("ready for you");
	}
});

it("uses the blocking approval observation across merge candidates and falls back when ambiguous", () => {
	const approved = { ...failing, ci: "passing", checks: [] };
	const missing = { ...approved, number: 43, url: url.replace("42", "43"), head: "b".repeat(40) };
	const event = "ao.mergeEligible";
	const waitDetails = [approved, missing].map(pr => ({
		location: { event, node: "$/watch/merge" }, state: "blocked", reason: "approval_required", sequence: 9,
		key: "candidate-" + pr.number, subjects: [{ ...subjects[0], scope: "pr/" + pr.url, pr: pr.url, head: pr.head }],
	}));
	const observations = waitDetails.map(w => ({ event, state: "blocked", key: w.key, subjects: w.subjects,
		pr: missing.url, head: missing.head }));
	const current = { sequence: 9, revision: 15, observations };
	const old = { sequence: 8, revision: 14, observations: observations.map(o => ({ ...o, pr: url, head: approved.head })) };
	const run = { waitDetails, pullRequests: [approved, missing], waits: ["approval_required", "awaiting ao.taskCompleted"],
		reviews: [{ id: "approved", pr: url, head: approved.head, comparison: "matching", status: "complete", verdict: "approved" }] };
	for (const events of [[old, current], [current, old]]) {
		const view = situation({ ...run, events });
		expect(view.headline.title).toBe("Waiting for approval to merge PR #43");
		expect(view.prs.filter(r => r.highlighted).map(r => r.name)).toEqual(["PR #43"]);
		expect(view.current).toBe(view.prs[1].card);
		const triggers = view.map.occurrences.get("$/watch/merge");
		expect(triggers?.map(c => c.pin)).toEqual([[missing.url, missing.head], [missing.url, missing.head]]);
	}
	for (const events of [[], [old], [{ ...current, observations: observations.map(o => ({ ...o, head: "old" })) }],
		[{ ...current, observations: [{ ...observations[0], key: "unrelated" }] }],
		[{ ...current, observations: [{ ...observations[0], subjects: [{ ...subjects[0], superseded: true }] }] }],
		[{ ...current, observations: [observations[0], old.observations[1]] }]]) {
		const view = situation({ ...run, events });
		expect(view.headline.title).toBe("Waiting for review approval");
		expect(view.prs.some(r => r.highlighted)).toBe(false);
	}
	const partial = situation({ ...run, events: [] });
	const history = projectRun({ ...implementationRun, ...run, events: [current] } as unknown as Run, false, partial.presentation);
	expect(history.headline.title).toBe("Waiting for review approval");
	expect(history.map.occurrences.get("$/watch/merge")?.map(c => c.pin)).toEqual([undefined, undefined]);
});

it.skipIf(!inspections)("directs a confirmed Planning lead to Planning results in engine inspections", () => {
	const run = inspection("planning-lead");
	expect(run.waits).toContain("awaiting ao.taskCompleted");
	expect(run.steps).toMatchObject([{ name: "task.lead", received: true }]);
	expect(projectRun(run).headline.reason).toContain("Planning results");
});

it.skipIf(!inspections)("recognises a presented file awaiting acceptance in engine inspections", () => {
	const run = inspection("planning-presented");
	expect(run.active).toBe(true);
	expect(run.waits).toContain("awaiting ao.taskCompleted");
	expect(projectRun(run).headline.reason).toBe("Review the presented file in Planning results.");
});

it("only gives missing PR guidance to an implementation lead", () => {
	const waiting = { pullRequests: [], waits: ["awaiting ao.taskCompleted"], steps: [{ name: "task.lead", received: true }] };
	const reason = (taskType?: string) => situation({ ...waiting, taskType }).headline.reason;
	expect(reason("implementation")).toContain("No pull request");
	expect(reason("planning")).toContain("Planning results");
	expect(reason()).not.toContain("pull request");
	expect(reason("pr_review")).not.toContain("pull request");
});

it.skipIf(!inspections)("keeps the automatic paths independent in engine inspections", () => {
	for (const name of ["disabled", "review-only", "merge-only", "both"]) {
		const run = inspection(name);
		const view = projectRun(run);
		const event = (key: string) => [...view.definitions.values()].find(c => c.node?.name === key);
		expect(event("ao.reviewBatch")?.text).toBe(run.autoReview ? "When a review is due" : "Off for this task");
		expect(event("ao.mergeEligible")?.text).toBe(run.autoMerge ? "When merge requirements are met" : "Off for this task");
		expect(event("ao.feedbackReady")?.text).toBe("When feedback arrives");
		expect(event("ao.sendCI")?.text).toBe("If checks fail");
		expect(view.headline.tone).not.toBe("attention");
	}
	const earlier = inspection("reviewing");
	const changed = projectRun(inspection("review-disabled"));
	expect(changed.headline.title).toEqual(projectRun(earlier).headline.title);
	expect(changed.definitions.get(changed.current!.step!.location!.handler!)?.text).toBe("Off for this task");
	expect(changed.steps.some(c => c.step?.received)).toBe(true);
});

it.skipIf(!inspections)("shows a post-work ending in compact and full engine inspections without inferring a missing cause", async () => {
	const files = inspection("no-findings");
	const { user, update } = reader(files);
	expect(await screen.findByText(files.exit!.reason!)).toBeVisible();
	expect(screen.queryByText(/Monitoring task|wait for the lead/i)).toBeNull();
	await user.click(screen.getByRole("button", { name: "Open Run" }));
	expect(screen.getByText(files.exit!.reason!)).toBeVisible();
	expect(screen.getByLabelText("Run overview")).toHaveTextContent("Ended here");
	expect(screen.getByLabelText("Run overview")).not.toHaveTextContent(/If needed|Possible|If true/);
	const readers = inspection("no-findings");
	await update(readers);
	const completed = await screen.findByLabelText("Confirmed work");
	expect(screen.getByText(readers.exit!.reason!)).toBeVisible();
	await user.click(within(completed).getByRole("button", { name: /Support/ }));
	const details = screen.getByLabelText("Step details");
	expect(details).toHaveTextContent("Evidence reader v1");
	expect(details).toHaveTextContent(/Requested.*Assigned.*Supplied files/);
	await user.click(within(completed).getByRole("button", { name: /Challenge/ }));
	expect(details).toHaveTextContent("Independent agent");
	expect(details).not.toHaveTextContent("Evidence reader v1");
	await update(inspection("readers-history"));
	await user.click(within(screen.getByLabelText("Confirmed work")).getByRole("button", { name: /Support/ }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("Evidence reader v1");
	await update({ ...readers, steps: readers.steps.map(s => ({ ...s, template: undefined, agentSource: undefined })),
		topology: { ...readers.topology, nodes: readers.topology!.nodes.map(n => ({ ...n, template: undefined })) } });
	expect(await screen.findByText("Agent details weren’t recorded")).toBeVisible();
	expect(screen.queryByText("Independent agent")).toBeNull();
	await update({ ...files, graphAvailable: false, topology: undefined, exit: undefined, truncated: true });
	expect(await screen.findByText(/The reason is unavailable/)).toBeVisible();
	expect(screen.getByText("Some earlier activity is unavailable.")).toBeVisible();
	expect(screen.queryByText(files.exit!.reason!)).toBeNull();
	expect(projectRun({ ...files, currentEpoch: false }).headline.title).toBe("Earlier run");
});

const question = "Foldable Android phones?";
const stagedPDF = ".ao/attachments/attachment-1.pdf";
const example = withAttachmentReferences(question, ["docs/example.pdf"]);
it.skipIf(!inspections).each([
	{ brief: "plain question", draftQuestion: question, expected: question },
	{ brief: "question with staged PDF", draftQuestion: withAttachmentReferences(question, [stagedPDF]), expected: question },
	{ brief: "staged PDF only", draftQuestion: withAttachmentReferences("", [stagedPDF]), expected: "" },
	{ brief: "authored example", draftQuestion: example, expected: example },
])("opens an isolated unsent draft from empty Chat engine inspections with the keyboard ($brief)", async ({ draftQuestion, expected }) => {
	const run = inspection("no-findings");
	const user = userEvent.setup();
	host.POST.mockReset();
	host.GET.mockReset().mockImplementation(async (path, options) => {
		if (path.endsWith("/task-types")) return { data: { types: [{ type: "planning" }] } };
		if (path.endsWith("/workflows")) return { data: { definitions: [run.workflowRef, "ao.planning@1"].map(ref =>
			({ ref, taskType: "planning", published: true, requirements: { prompt: {type:"Text", nonBlank:true}, files: {type:"Artifact[]", minItems:1} } })) } };
		return { data: options.params.query?.draftFor ? { ...run, draftQuestion } : run };
	});
	writeChatComposerText(newChatDraftScope("h"), "Another draft");
	render(<QueryClientProvider client={new QueryClient()}>
		<WorkflowRun summaryOnly hostId="h" id="lead" projectId="project" />
	</QueryClientProvider>);
	const action = await screen.findByRole("button", { name: "Add documents" });
	expect(screen.getByText(run.exit!.reason!)).toBeVisible();
	expect(screen.queryByRole("button", { name: "Activity" })).toBeNull();
	action.focus();
	await user.keyboard("{Enter}");
	await waitFor(() => expect(useUiStore.getState().newTaskRequest?.recovery?.ref).toBe(run.workflowRef));
	const draft = useUiStore.getState().newTaskRequest!.recovery!;
	const scope = newChatDraftScope(JSON.stringify(["h", "project", "recovery", draft.draftId]));
	expect(readChatSessionDraft(scope).composer.text).toBe(expected);
	expect(draft.missing).toBe(!expected);
	expect(readChatSessionDraft(newChatDraftScope("h")).composer.text).toBe("Another draft");
	host.GET.mockResolvedValueOnce({ data: run });
	screen.getByRole("button", { name: "Choose another workflow" }).focus();
	await user.keyboard("{Enter}");
	await waitFor(() => expect(useUiStore.getState().newTaskRequest?.recovery?.draftId).not.toBe(draft.draftId));
	expect(useUiStore.getState().newTaskRequest?.recovery?.missing).toBe(true);
	expect(useUiStore.getState().newTaskRequest?.recovery?.ref).toBeUndefined();
	expect(host.POST).not.toHaveBeenCalled();
});

it.skipIf(!inspections)("explains the final decision in standalone and nested engine inspections", async () => {
	const standalone = inspection("draft-three");
	const nested = inspection("final-design");
	host.POST.mockReset();
	const { user, update } = reader(standalone);
	expect(await screen.findByText(/Coding won’t start/)).toBeVisible();
	expect(screen.getByText(/Requesting changes will end this run/)).toBeVisible();
	await update(nested);
	expect(await screen.findByText(/Passes this file to the lead/)).toBeVisible();
	expect(screen.getByRole("heading", { name: "Review draft 3 of 3" })).toBeVisible();
	expect(screen.getByRole("button", { name: "revise" })).toBeDisabled();
	await user.type(screen.getByLabelText("Decision notes"), "Another check");
	await user.click(screen.getByRole("button", { name: "revise" }));
	expect(screen.getByRole("button", { name: "Confirm “revise”" })).toBeVisible();
	expect(host.POST).not.toHaveBeenCalled();
	const aliases = projectRun(nested).steps.filter(c => c.step?.name === "specification-writer");
	expect(aliases.map(c => c.step?.template)).toEqual(["ao.impact-reader@1", ...Array(3).fill("ao.specification-writer@1")]);
	expect(aliases.map(c => c.step?.location?.round)).toEqual([undefined, 1, 2, 3]);
});

it("keeps custom choices neutral and sends the exact selected answer once", async () => {
	const step = { ...decision, choices: ["Use draft B", "reject", "Later"] };
	const run = { ...implementationRun, steps: [step] };
	host.POST.mockReset().mockResolvedValue({ data: run });
	const { user } = reader(run);
	const choice = await screen.findByRole("button", { name: "Use draft B" });
	expect(choice).toHaveAccessibleDescription(/depends on the workflow/);
	await user.click(choice);
	expect(host.POST).not.toHaveBeenCalled();
	await user.dblClick(screen.getByRole("button", { name: "Confirm “Use draft B”" }));
	expect(host.POST).toHaveBeenCalledTimes(1);
	expect(host.POST.mock.calls[0][1].body).toEqual({ choice: "Use draft B", evidence: step.evidence,
		key: step.key, revision: step.revision, run: run.run, notes: "", requestId: expect.any(String) });
});

it.skipIf(!inspections)("fences archived and replaced sources in engine inspections", async () => {
	const run = inspection("no-findings");
	host.POST.mockReset();
	host.GET.mockReset().mockImplementation(async path => {
		if (path.endsWith("/task-types")) return { data: { types: [{ type: "planning" }] } };
		if (path.endsWith("/workflows")) return { data: { definitions: [
			{ ref: run.workflowRef, published: true, taskType: "planning", family: { archived: true } },
			{ ref: "ao.planning@1", published: true, taskType: "planning" },
		] } };
		return { data: run };
	});
	const cache = new QueryClient();
	render(<QueryClientProvider client={cache}><WorkflowRun hostId="h" id="lead" projectId="project" /></QueryClientProvider>);
	const choose = await screen.findByRole("button", { name: "Choose another workflow" });
	expect(screen.queryByRole("button", { name: "Add documents" })).toBeNull();
	const before = useUiStore.getState().newTaskRequest;
	host.GET.mockResolvedValueOnce({ data: { ...run, currentEpoch: false } });
	await userEvent.setup().click(choose);
	expect(await screen.findByRole("alert")).toHaveTextContent("Check the current run");
	expect(useUiStore.getState().newTaskRequest).toBe(before);
	act(() => { cache.setQueryData(["workflow-run", "h", "lead"], { ...run, lifecycle: "archived" }); });
	await waitFor(() => expect(choose).not.toBeInTheDocument());
	expect(host.POST).not.toHaveBeenCalled();
});

it.skipIf(!inspections)("engine inspections · displays the actual source limits and keeps untrusted references inert", async () => {
	const run = inspection("open-empty");
	const { user, update } = reader(run);
	expect(await screen.findByText(run.exit!.reason!)).toBeVisible();
	const completed = await screen.findByLabelText("Confirmed work");
	expect(within(completed).getAllByRole("button")).toHaveLength(3);
	await user.click(within(completed).getAllByRole("button")[0]);
	expect(screen.getByLabelText("Step details")).toHaveTextContent("could not reach the platform documentation");
	const step = run.steps.find(s => s.name === "technical-researcher")!;
	const finding = { statement: "<img src=x onerror=alert(1)>", title: "Untrusted", reference: "javascript:alert(1)", locator: "§3", stance: "challenges", kind: "web" };
	await update({ ...run, steps: run.steps.map(s => s === step ? { ...s, detail: JSON.stringify({ findings: [finding, { ...finding, reference: "https://example.org/paper" }], gaps: [] }) } : s) });
	await user.click(within(screen.getByLabelText("Confirmed work")).getByRole("button", { name: /Feasibility/ }));
	const panel = screen.getByLabelText("Step details");
	expect(panel).toHaveTextContent(finding.statement);
	expect(panel).toHaveTextContent(finding.reference);
	expect(panel.querySelector("img")).toBeNull();
	expect(within(panel).getAllByRole("link")).toHaveLength(1);
	expect(within(panel).getByRole("link")).toHaveAttribute("href", "https://example.org/paper");
	expect(projectRun(inspection("open-presented")).headline.reason).toContain("Planning results");
});

it.skipIf(!inspections)("engine inspections · recovers the question with a published question-first version only", async () => {
	const run = inspection("no-findings");
	const choices = JSON.parse(readFileSync(join(inspections!, "research-catalogue.json"), "utf8"));
	const open = choices.definitions[1];
	const draftQuestion = "What about foldables?";
	host.GET.mockReset().mockImplementation(async (path, options) => {
		if (path.endsWith("/task-types")) return { data: { types: [{ type: "planning" }] } };
		if (path.endsWith("/workflows")) return { data: { ...choices, archived: [
			{ ...open, ref: "other@8", family: { ...open.family, archived: true } },
		] } };
		return { data: options.params.query?.draftFor === run.run ? { ...run, draftQuestion } : run };
	});
	render(<QueryClientProvider client={new QueryClient()}><WorkflowRun summaryOnly hostId="h" id="lead" projectId="project" /></QueryClientProvider>);
	const action = await screen.findByRole("button", { name: /Use Device study/ });
	expect(screen.queryByRole("button", { name: /Use Open research/ })).toBeNull();
	await userEvent.setup().click(action);
	await waitFor(() => expect(useUiStore.getState().newTaskRequest?.recovery?.ref).toBe(open.ref));
	const draft = useUiStore.getState().newTaskRequest!.recovery!;
	const key = newChatDraftScope(JSON.stringify(["h", "project", "recovery", draft.draftId]));
	expect(readChatSessionDraft(key).composer.text).toBe(draftQuestion);
});

it.skipIf(!inspections)("engine inspections · avoids question-only recovery for a legacy document example", async () => {
	const run = inspection("no-findings");
	const choices = JSON.parse(readFileSync(join(inspections!, "research-catalogue.json"), "utf8"));
	const { ref, source, document } = choices.examples.find((d: { requirements?: { files: {minItems?: number} } }) => d.requirements?.files.minItems === 1);
	host.GET.mockReset().mockImplementation(async path => {
		if (path.endsWith("/task-types")) return { data: { types: [{ type: "planning" }] } };
		if (path.endsWith("/workflows")) return { data: {
			launchChecks: true, launchInputs: true, examples: [{ ref, source, document }],
			definitions: [{ ref: run.workflowRef, published: true, taskType: "planning", requirements: { prompt: {type:"Text", nonBlank:true}, files: {type:"Artifact[]", minItems:1} } }],
		} };
		return { data: run };
	});
	render(<QueryClientProvider client={new QueryClient()}><WorkflowRun summaryOnly hostId="h" id="lead" projectId="project" /></QueryClientProvider>);
	expect(await screen.findByRole("button", { name: "Add documents" })).toBeVisible();
	expect(screen.queryByText(/For a question alone/)).toBeNull();
	expect(screen.queryByRole("button", { name: "Choose another workflow" })).toBeNull();
});

it("keeps long authored explanations inert, separates task state and hides paths in diagnostics", async () => {
	const intro = "The order was declined.";
	const reason = intro + " " + "No further action. ".repeat(14).trimEnd();
	const guidance = "<a href='command:approve'>approved</a>";
	const run = { ...implementationRun, currentEpoch: true, lifecycle: "open", active: false, steps: [], events: [],
		outcome: "rejected", exit: { location: { node: "$/0/then/5" }, workflow: "orders@1", outcome: "rejected", reason, guidance } };
	const { user, update } = reader(run);
	expect(await screen.findByText(intro)).toBeVisible();
	expect(screen.getByText(reason)).not.toBeVisible();
	await user.click(screen.getByText("Show more"));
	expect(screen.getByText(reason)).toBeVisible();
	expect(screen.getByText(guidance)).toBeVisible();
	expect(screen.getByText("The task is still open.")).toBeVisible();
	expect(screen.queryByRole("link", { name: "approved" })).toBeNull();
	expect(screen.queryByRole("button", { name: /approve/i })).toBeNull();
	expect(screen.queryByText(/\$\/0\/then\/5/)).toBeNull();
	await user.click(screen.getByText("Diagnostics"));
	expect(await screen.findByText(/\$\/0\/then\/5/)).toBeVisible();
	await user.click(screen.getByText("Diagnostics"));
	await update({ ...run, exit: undefined });
	expect(await screen.findByText("The reason is unavailable.")).toBeVisible();
	expect(screen.queryByText(guidance)).toBeNull();
});

it.skipIf(!inspections)("engine inspections · distinguishes matching outcomes on different nested paths", async () => {
	const a = inspection("shipping-missing");
	const b = inspection("shipping-SKU42");
	const { update } = reader(a);
	expect(await screen.findByText("Unknown product.")).toBeVisible();
	expect(screen.getByText("Check the catalogue number.")).toBeVisible();
	await update(b);
	expect(await screen.findByText("Stock was not confirmed.")).toBeVisible();
	expect(screen.queryByText("Unknown product.")).toBeNull();
	expect(screen.getByText("Check delivery dates.")).toBeVisible();
	expect(screen.queryByText(/reader|briefing|findings/i)).toBeNull();
});

it.skipIf(!inspections)("engine inspections · separates the assigned appendix, source pin and presented session file", async () => {
	const run = inspection("named-outputs");
	const { user } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	await user.click(screen.getByRole("button", { name: "Activity" }));
	const work = within(await screen.findByLabelText("Run activity"));
	await user.click(work.getAllByRole("button", { name: /Check|Analyst/ }).at(-1)!);
	const details = screen.getByLabelText("Step details");
	expect(details).toHaveTextContent(/Evidence ← Research → Appendix · v1/);
	expect(details).toHaveTextContent("$research.status.count");
	await user.click(work.getAllByRole("button", { name: /Present/i }).at(-1)!);
	expect(details).toHaveTextContent("Source file ← briefing · v1");
	const ref = run.steps!.find(s => s.name === "ao.present")!.presented!;
	expect(details).toHaveTextContent("Presented for acceptance · " + ref.reference + " · v1");
	expect(details).toHaveTextContent("Session artifact · " + ref.artifactId);
});

it.skipIf(!inspections)("engine inspections · compares conversations and opens the linked earlier turn", async () => {
	const run: Run = JSON.parse(readFileSync(join(inspections!, "panel-mixed.json"), "utf8"));
	const { user } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	await user.click(screen.getByRole("button", { name: "Compare rounds" }));
	const comparison = within(screen.getByRole("region", { name: "Review comparison" }));
	expect(comparison.getAllByText("Continued from round 1")).toHaveLength(2);
	expect(comparison.getAllByText("New conversation")).toHaveLength(4);
	expect(comparison.getByRole("row", { name: /Security/ })).not.toHaveTextContent("Continued");
	const intent = run.steps.find(s => s.name === "intent" && s.reviewRound === 1)!;
	host.GET.mockImplementation(async path => ({ data: path.endsWith("/chat-costs")
		? { turns: [{ turnId: intent.agentTurn, amount: 0.05 }] } : run }));
	await user.click(comparison.getAllByRole("button", { name: "Inspect attempt 1" })[1]);
	const detail = screen.getByLabelText("Step details");
	expect(detail).toHaveTextContent("Round 2 · Attempt 1");
	expect(detail).toHaveTextContent("Continued from round 1");
	expect(detail).not.toHaveTextContent("Turn estimate");
	await user.click(within(detail).getByRole("button", { name: "Open previous assignment" }));
	expect(detail).toHaveTextContent(/Superseded.*Round 1.*New conversation/);
	await within(detail).findByText("Turn estimate · $0.05");
	const { result } = renderHook(() => useAgentTurn(sessionUiKey(intent.agentSession!, "h"))[0]);
	await user.click(within(detail).getByRole("button", { name: "Open agent conversation" }));
	expect(result.current).toBe(intent.agentTurn);
});

it.skipIf(!inspections)("engine inspections · follows the writer and keeps unconfirmed context distinct", async () => {
	const read = (name: string): Run => JSON.parse(readFileSync(join(inspections!, name + ".json"), "utf8"));
	const run = read("spec-reuse");
	const { user, update } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Activity" }));
	await user.click(screen.getByRole("button", { name: /Draft.*Result received.*Continued from round 1/ }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("revised draft");
	await user.click(screen.getByRole("button", { name: "Open previous assignment" }));
	expect(screen.getByLabelText("Step details")).toHaveTextContent("first draft");
	for (const name of ["context", "locked"]) {
		const blocked = read("spec-" + name);
		const last = projectRun(blocked).steps.at(-1)!;
		expect(last.conversation).toBe("Conversation blocked");
		expect(last.step?.agentTurn).toBeUndefined();
		await update(blocked);
		expect(await screen.findAllByText(name === "context" ? /Cannot restore the original chat context/ : /Agent is locked/)).not.toHaveLength(0);
	}
	const missing = projectRun({ ...run, steps: run.steps.slice(2), truncated: true });
	expect(missing.steps[0].previous).toBeUndefined();
	expect(missing.steps[0].conversation).not.toContain("round 1");
});

it.skipIf(!inspections)("engine inspections · separates matching PR numbers, busy agents and superseded reports", () => {
	const read = (name: string): Run => JSON.parse(readFileSync(join(inspections!, name + ".json"), "utf8"));
	const separate = projectRun(read("separate-prs"));
	const beta = separate.steps.filter(c => c.step?.conversation && c.review?.pr.includes("/beta/"));
	expect(beta).toHaveLength(3);
	expect(beta.every(c => !c.previous && c.step?.reviewRound === 1 && c.conversation === "New conversation")).toBe(true);
	expect(projectRun(read("spec-unknown")).steps.at(-1)?.conversation).toBe("Delivery unconfirmed");
	const busy = projectRun(read("panel-busy"));
	expect(busy.steps.some(c => c.step?.conversation?.state === "waiting" && !c.step.agentTurn)).toBe(true);
	expect(busy.steps.some(c => c.step?.name === "ao.submitReview" && c.text === "Published")).toBe(false);
});

it.skipIf(!inspections)("engine inspections · requests a revision and approves only the writer’s second file", async () => {
	const read = (name: string): Run => JSON.parse(readFileSync(join(inspections!, "spec-" + name + ".json"), "utf8"));
	const first = read("first"), second = read("reuse"), approved = read("approved");
	const { user } = reader(first);
	host.POST.mockReset();
	for (const data of [second, approved]) host.POST.mockImplementationOnce(async () => {
		host.GET.mockResolvedValue({ data });
		return { data };
	});
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	const notes = second.steps.find(s => s.decision)?.decision?.notes!;
	await user.type(screen.getByLabelText("Decision notes"), notes);
	for (const [run, choice] of [[first, "revise"], [second, "approve"]] as const) {
		const step = run.steps.find(s => s.control === "decide")!;
		if (choice === "approve") {
			await screen.findByText("Previous decision · revise · " + notes);
			expect(step.previous?.version).toBe(first.steps.at(-1)?.candidate?.version);
			expect(step.candidate?.version).not.toBe(step.previous?.version);
		}
		await user.click(screen.getByRole("button", { name: choice }));
		await user.click(screen.getByRole("button", { name: "Confirm “" + choice + "”" }));
		expect(host.POST.mock.calls.at(-1)![1].body).toMatchObject({
			run: run.run, key: step.key, revision: step.revision, evidence: step.evidence, choice,
			...(choice === "revise" && { notes }),
		});
	}
	await waitFor(() => expect(screen.queryByRole("button", { name: "approve" })).toBeNull());
});

it.skipIf(!inspections)("engine inspections · explains the proposal before a revision", async () => {
	const { update } = reader(inspection("proposal-2"));
	const revise = await screen.findByRole("button", { name: "revise" });
	expect(screen.getByRole("heading", { name: "Review draft 2 of 3" })).toBeVisible();
	expect(revise).toHaveAccessibleDescription(/this file and your notes to the writer for draft 3/);
	await update(inspection("proposal-3"));
	await screen.findByRole("heading", { name: "Review draft 3 of 3" });
	expect(screen.getByRole("button", { name: "revise" })).toHaveAccessibleDescription(/This is the final draft. Requesting changes will end this run.*Notes required/);
	expect(screen.getByRole("button", { name: "approve" })).toHaveAccessibleDescription(/Planning acceptance/);
	expect(screen.getByRole("button", { name: "reject" })).toHaveAccessibleDescription(/Stops the run. The proposed specification was rejected/);
});

it.skipIf(!inspections)("engine inspections · changing guidance clears the confirmation and preserves notes", async () => {
	const run = inspection("proposal-2");
	const { user, update } = reader(run);
	const notes = await screen.findByLabelText("Decision notes");
	await user.type(notes, "Keep my feedback");
	await user.click(screen.getByRole("button", { name: "revise" }));
	await update({ ...run, steps: run.steps.map(step => ({ ...step })) });
	expect(screen.getByRole("button", { name: "Confirm “revise”" })).toBeEnabled();
	await update({ ...run, steps: run.steps.map(step => ({ ...step, guidance: undefined })) });
	expect(screen.getByLabelText("Decision notes")).toHaveValue("Keep my feedback");
	expect(await screen.findByRole("button", { name: "Choose an answer" })).toBeDisabled();
	expect(screen.getByRole("button", { name: "revise" })).toHaveAccessibleDescription(/depends on the workflow/);
});

it.skipIf(!inspections)("engine inspections · keeps compact guidance scoped to the current gate even with partial history", () => {
	const run = inspection("proposal-3");
	const step = run.steps.find(s => s.control === "decide")!;
	const partial = { ...run, steps: [step], truncated: true };
	expect(projectRun(partial).headline.next).toBe("Choosing “revise” will end this run.");
	const check = { ...step, candidate: undefined, previous: undefined, inputVersions: undefined, name: "Continue?",
		guidance: { round: 2, limit: 4, choices: [{ choice: "revise", kind: "decision" as const, nextRound: 3 }] } };
	const summary = projectRun({ ...partial, steps: [check] }).headline;
	expect(summary.title).toBe("Round 2 of 4");
	expect(summary.next).not.toMatch(/end this run|draft/);
	for (const unavailable of [{ ...partial, topology: undefined }, { ...partial, graphAvailable: false },
		{ ...partial, steps: [{ ...step, candidate: undefined }] }, { ...partial, steps: [{ ...step, superseded: true }] }]) {
		const view = projectRun(unavailable);
		expect(view.actions).toHaveLength(0);
		expect(view.headline.next).not.toBe("Choosing “revise” will end this run.");
	}
});

it("rechecks the host before confirming when a parallel decision can change guidance", async () => {
	const gate = { ...decision, choices: ["revise"], requireNotes: ["revise"] };
	const run = { ...implementationRun, steps: [gate, { ...decision, key: "other", effectKey: "other", path: "$/1" }] };
	host.POST.mockReset().mockResolvedValue({ data: run });
	const { user } = reader(run);
	const revise = await screen.findByRole("button", { name: "revise" });
	const notes = within(revise.closest("section")!).getByLabelText("Decision notes");
	await user.type(notes, "Keep my feedback");
	await user.click(revise);
	expect(revise).toHaveAccessibleDescription(/depends on the workflow/);
	const fresh = { ...run, revision: run.revision + 1, steps: [{ ...gate, guidance: { draft: true, round: 3, limit: 3,
		choices: [{ choice: "revise", kind: "end", finalRevision: true, outcome: "exhausted" }] } }] };
	host.GET.mockResolvedValue({ data: fresh });
	await user.click(screen.getByRole("button", { name: "Confirm “revise”" }));
	await waitFor(() => expect(revise).toHaveAccessibleDescription(/Requesting changes will end this run/));
	expect(host.POST).not.toHaveBeenCalled();
	expect(notes).toHaveValue("Keep my feedback");
	expect(screen.getByRole("button", { name: "Choose an answer" })).toBeDisabled();
	await user.click(revise);
	await user.click(screen.getByRole("button", { name: "Confirm “revise”" }));
	await waitFor(() => expect(host.POST).toHaveBeenCalledTimes(1));
	expect(host.POST.mock.calls[0][1].body).toMatchObject({ choice: "revise", notes: "Keep my feedback" });
});

it("sends nothing when the confirmation read fails and keeps notes for fresh review", async () => {
	const run = { ...implementationRun, steps: [decision] };
	host.POST.mockReset();
	const { user } = reader(run);
	await user.type(await screen.findByLabelText("Decision notes"), "Check this again");
	await user.click(screen.getByRole("button", { name: "approve" }));
	host.GET.mockRejectedValueOnce(new Error("offline"));
	await user.click(screen.getByRole("button", { name: "Confirm “approve”" }));
	expect(await screen.findByText("Could not verify this decision. Nothing was sent.")).toBeVisible();
	expect(host.POST).not.toHaveBeenCalled();
	expect(screen.getByLabelText("Decision notes")).toHaveValue("Check this again");
	expect(screen.getByRole("button", { name: "Choose an answer" })).toBeDisabled();
});

it("shows the original merge evidence even after the watch is superseded", () => {
	for (const [response, attribution, text] of [
		["accepted", "workflow", "Merged automatically by this workflow."],
		["unsent", "external", "Merged outside this workflow."],
		["unknown", "unknown", "PR merged. Who requested the merge is unknown."],
		["accepted", undefined, "Merge requested. Waiting for confirmation."],
		["unsent", undefined, "Merge request no longer needed."],
		["unknown", undefined, "Checking whether the PR merged."],
	]) {
		const step = { ...lostMerge, status: "superseded", superseded: true, control: undefined, mergeOutcome: response,
			merge: { response, confirmed: !!attribution, attribution, recovered: response === "unknown", summary: "private diagnostic" } };
		const pr = { ...failing, state: attribution ? "merged" : "open", ci: "passing", checks: [] };
		const view = situation({ steps: [step], pullRequests: [pr], events: [
			{ revision: 8, changes: [{ kind: "superseded", key: step.effectKey }] },
		] });
		expect(view.steps[0].text).toBe(text);
		expect(view.activity.some(row => row.text.includes(text!))).toBe(true);
		if (attribution) {
			expect(view.headline.reason).toContain(text);
			const changed = situation({ steps: [step], pullRequests: [{ ...pr, head: "replacement" }] });
			expect(changed.headline.reason).not.toContain(text);
		}
	}
});

it("prefers the accepted attempt over a refusal on the same merged head", () => {
	const step = { ...lostMerge, status: "superseded", superseded: true, control: undefined, receipt: "unapplied" };
	const accepted = { ...step, merge: { response: "accepted", confirmed: true, attribution: "workflow" } };
	const refused = { ...step, effectKey: "previous", merge: { response: "refused", confirmed: true, attribution: "unknown" } };
	for (const steps of [[refused, accepted], [accepted, refused]]) {
		const view = situation({ steps, pullRequests: [{ ...failing, state: "merged", ci: "passing", checks: [] }] });
		expect(view.headline.reason).toContain("Merged automatically by this workflow.");
	}
});

it.skipIf(!inspections)("keeps a late acceptance in Activity for engine inspections", async () => {
	const run = inspection("merge");
	expect(projectRun(run).activity.filter(row => row.text.includes("Merged automatically by this workflow."))).toHaveLength(1);
	const { user } = reader(run);
	await user.click(await screen.findByRole("button", { name: "Open Run" }));
	await user.click(await screen.findByRole("button", { name: "Activity" }));
	expect(await screen.findAllByText(/Merged automatically by this workflow/)).not.toHaveLength(0);
});

it.skipIf(!inspections)("shows live merge claims without an intervention prompt in engine inspections", () => {
	const view = projectRun(inspection("merge-claimed"));
	expect(view.headline.tone).toBe("active");
	expect(view.headline.title).toMatch(/^Merge request/);
	expect(view.actions).toHaveLength(0);
	expect(view.steps.find(c => c.step?.name === "ao.merge")?.text).toBe("Merge request in progress.");
});

it("keeps a quiet task open without guessing PR or delivery state", async () => {
	const quiet = { ...implementationRun, lifecycle: "open", steps: [], pullRequests: undefined,
		waits: ["disabled", "awaiting ao.taskCompleted", "already_approved"] };
	const { update } = reader(quiet);
	await screen.findByRole("heading", { name: "Task open" });
	const headline = () => document.querySelector(".wr-headline")!;
	expect(headline().querySelector("p")).toBeNull();
	expect(headline()).not.toHaveTextContent(/disabled|approved|received|pull request|Open Chat/i);
	await update({ ...quiet, lifecycle: "on_hold" });
	await screen.findByRole("heading", { name: "Task on hold" });
	expect(headline()).toHaveTextContent("The workflow is paused.");
	expect(screen.getByRole("button", { name: "Open Run" })).toBeVisible();
	await update({ ...quiet, steps: [decision] });
	await screen.findByRole("button", { name: "approve" });
	expect(headline()).not.toHaveTextContent(/on hold|paused/);
	expect(situation({ ...quiet, lifecycle: "on_hold", steps: [lostMerge] }).headline.reason).toContain("unconfirmed");
});
