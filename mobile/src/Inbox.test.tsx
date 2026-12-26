import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { Workspace } from "./Workspace";
import { ProjectHome } from "./ProjectHome";
import { PairedClient, type Projects } from "./client";
import { destination, type Entry } from "./inboxModel";
import type { NativePort } from "./bridge";

const time = "2026-01-01T00:00:00Z";
const gate: Entry = { project: "same", task: "lead", agent: "lead", created: time, agentCreated: time,
	kind: "gate", ref: "key", run: "survey", evidence: "digest", revision: 2, title: "Check design" };
const result: Entry = { ...gate, kind: "planning", run: undefined, evidence: undefined, ref: "delivery", title: "Review report" };
const button = (name: string | RegExp) => screen.getByRole("button", { name });

function fixture(handle: string, entries: Entry[], saved = "", activity: Entry[] = []) {
	const scope = { handle, generation: handle + "-connection" };
	const host = { handle, label: handle, address: "https://lab.invalid", status: "ONLINE" as const };
	const data = { ...scope, synced: 1, projects: ["same", "other"].map(id => ({ id, name: id })) as Projects["projects"] };
	const calls: string[] = [];
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const request = JSON.parse(raw);
		const { op, args } = request;
		if (op === "checkpoint") { saved = request.workspace; return; }
		if (op === "cancel") return;
		calls.push(op);
		const body = op === "getInbox" ? args.view === "activity" ?
			{ entries: activity.slice((args.page - 1) * 60, args.page * 60), hasMore: activity.length > args.page * 60 } :
			{ entries, hasMore: false } :
			op === "listSessions" ? { sessions: [] } : { groups: [] };
		queueMicrotask(() => port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...request, status: 200, body }) })));
	} };
	const client = new PairedClient(port, scope, vi.fn());
	const view = (cold = true) => <Workspace handle={handle} initial={saved} port={port}>
		<ProjectHome {...{ data, host, client, cold }} warning="" manage={vi.fn()} reconnect={vi.fn()} />
	</Workspace>;
	return { calls, view, client, saved: () => saved };
}

it("keeps colliding task and project IDs isolated by pairing and restores Activity on recreation", async () => {
	const one = fixture("Home", [gate, gate, { ...result, project: "other" }]);
	const two = fixture("Office", [result]);
	const app = render(one.view());
	expect(await screen.findByText("Check design")).toBeVisible();
	expect(button("Needs you · 1")).toBeVisible();
	expect(button("other · 1 open")).toBeVisible();
	fireEvent.click(button(/Activity ·/));
	await screen.findByText("No recent activity");
	app.rerender(two.view());
	expect(await screen.findByText("Review report")).toBeVisible();
	expect(screen.queryByText("Check design")).toBeNull();
	expect(button(/Inbox · 1 open in same$/)).toBeVisible();
	app.rerender(one.view(false));
	expect(await screen.findByText("No recent activity")).toBeVisible();
	expect(button(/Activity ·/)).toHaveAttribute("aria-pressed", "true");
	await act(async () => one.client.invalidate());
	await waitFor(() => expect(one.calls.filter(op => op === "getInbox")).toHaveLength(6));
	expect(button(/Activity ·/)).toHaveAttribute("aria-pressed", "true");
	expect(one.calls.every(op => op === "getInbox")).toBe(true);
	one.client.close();
	two.client.close();
});

it("lands in Tasks when clear, keeps a warm search and starts a fresh launch at the new requirement", async () => {
	const entries: Entry[] = [];
	const home = fixture("Home", entries);
	const app = render(home.view());
	const search = await screen.findByLabelText("Search tasks");
	fireEvent.change(search, { target: { value: "draft" } });
	search.focus();
	entries.push(result);
	fireEvent.click(button("Refresh tasks"));
	await waitFor(() => expect(button(/Inbox · 1 open/)).toBeVisible());
	expect(search).toHaveFocus();
	expect(search).toHaveValue("draft");
	app.unmount();
	const restarted = fixture("Home", entries, home.saved());
	render(restarted.view());
	expect(await screen.findByText("Review report")).toBeVisible();
	expect(restarted.calls).toEqual(["getInbox", "getInbox"]);
	home.client.close();
	restarted.client.close();
});

it("pins each route to the owner, message, inspection, delivery, group, item or pull request", () => {
	expect(destination({ ...result, kind: "approval", chat: true, agent: "child", ref: "request" })).toMatchObject({
		tab: "Chat", agent: "child", agentInstance: JSON.stringify(["child", time]), messageId: "request", sessionId: "lead",
	});
	expect(destination(gate)).toMatchObject({ tab: "Run", runId: "survey", stepId: "key", evidence: "digest", gateRevision: 2 });
	expect(destination(result)).toMatchObject({ tab: "Results", result: { revision: 2, id: "delivery" } });
	expect(destination({ ...result, kind: "cost" })).toMatchObject({ tab: "Details" });
	expect(destination({ ...result, kind: "group_cost", group: "g" })).toMatchObject({ page: "usage", group: "g" });
	expect(destination({ ...result, kind: "item", item: "q" })).toMatchObject({ item: "q", revision: "2", createdAt: time });
	expect(destination({ ...result, kind: "ci_passing", prUrl: "pr", number: 7 })).toMatchObject({
		tab: "Changes", pr: { url: "pr", number: 7, checks: true },
	});
});

const notice: Entry = { project: "same", kind: "work_queue_failed", ref: "notice", title: "Launch failed", updated: time, status: "unread" };

it("keeps a failure seen as the item changes, while targeting its new revision and counting new notices", async () => {
	const failure = { ...notice, item: "item", created: time, revision: 1 };
	const activity: Entry[] = [failure];
	const one = fixture("Home", [gate], "", activity);
	const app = render(one.view());
	fireEvent.click(await screen.findByRole("button", { name: "Activity · 1 unread" }));
	fireEvent.click(screen.getByText(notice.title));
	app.unmount();
	failure.revision++;
	activity.push({ ...failure, ref: "new-notice", title: "Retry failed" });
	const two = fixture("Home", [gate], one.saved(), activity);
	render(two.view(false));
	fireEvent.click(button("Back"));
	await waitFor(() => expect(document.querySelectorAll(".inbox-row")).toHaveLength(2));
	expect(document.querySelectorAll(".unread")).toHaveLength(1);
	expect(screen.getByText("Retry failed").closest("button")?.querySelector(".unread")).toBeTruthy();
	expect(destination(failure)).toMatchObject({ item: "item", revision: "2" });
	one.client.close();
	two.client.close();
});

it("keeps all three Activity pages seen through refresh", async () => {
	const activity = Array.from({ length: 180 }, (_, i) => ({ ...notice, ref: "n" + i, title: "Notice " + i }));
	const home = fixture("Home", [gate], "", activity);
	render(home.view());
	fireEvent.click(await screen.findByRole("button", { name: "Activity · 60+ unread" }));
	for (const total of [120, 180]) {
		fireEvent.click(screen.getByText(/Load more activity/));
		await screen.findByText("Notice " + (total - 1));
	}
	const notices = screen.getAllByText(/^Notice /);
	for (const n of notices.slice(0, 101)) fireEvent.click(n);
	activity[0].title = "First refresh";
	fireEvent.click(screen.getByLabelText("Refresh Inbox"));
	await screen.findByText("First refresh");
	expect(document.querySelectorAll(".unread")).toHaveLength(79);
	for (const n of notices.slice(101)) fireEvent.click(n);
	activity[0].title = "Updated label";
	fireEvent.click(screen.getByLabelText("Refresh Inbox"));
	await screen.findByText("Updated label");
	expect(document.querySelectorAll(".unread")).toHaveLength(0);
	expect(button("Activity · 0 unread")).toBeVisible();
	// An incoming failure displaces the last item, not the oldest visible mark.
	activity.pop();
	activity.unshift({ ...notice, title: "Fresh failure" });
	fireEvent.click(screen.getByLabelText("Refresh Inbox"));
	fireEvent.click(await screen.findByText("Fresh failure"));
	expect(button("Activity · 0 unread")).toBeVisible();
	home.client.close();
}, 20000);
