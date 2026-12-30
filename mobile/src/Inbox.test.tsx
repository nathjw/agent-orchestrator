import { full } from "./test/setup";
import { choose, header, menu, pull } from "./test/navigation";
import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { Workspace, useActivityMarks, useCommitView, useDraft, useView } from "./Workspace";
import { ProjectHome } from "./ProjectHome";
import { PairedClient, type Projects } from "./client";
import { destination, markRead, type Entry } from "./inboxModel";
import { workspaceLimit } from "./hosts";
import type { NativePort } from "./bridge";

const time = "2026-01-01T00:00:00Z";
const gate: Entry = { project: "same", task: "lead", agent: "lead", created: time, agentCreated: time,
	kind: "gate", ref: "key", run: "survey", evidence: "digest", revision: 2, title: "Check design" };
const result: Entry = { ...gate, kind: "planning", run: undefined, evidence: undefined, ref: "delivery", title: "Review report" };
const button = (name: string | RegExp) => screen.getByRole("button", { name });

function fixture(handle: string, entries: Entry[], saved = "", activity: Entry[] = [], sessions: object[] = []) {
	const scope = { handle, generation: handle + "-connection" };
	const host = { handle, label: handle, address: "https://lab.invalid", status: "ONLINE" as const };
	const data = { ...scope, synced: 1, projects: ["same", "other"].map(id => ({ id, name: id })) as Projects["projects"] };
	const calls: string[] = [];
	const feed = { beforePage: (_page: number) => {}, snapshot: undefined as string | undefined, status: 200 };
	const paging = { hold: false, release: () => {} };
	const attention = { hasMore: false, status: 200, hold: false, release: () => {} };
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const request = JSON.parse(raw);
		const { op, args } = request;
		if (op === "cancel") return;
		calls.push(op);
		if (op === "getInbox" && args.view === "activity") feed.beforePage(args.page);
		const page = !paging.hold ? { sessions } : args.cursor ?
			{ sessions: sessions.slice(1) } : { sessions: sessions.slice(0, 1), nextCursor: "older" };
		const body = op === "getInbox" ? args.view === "activity" ?
			{ activitySnapshot: feed.snapshot, entries: activity.slice((args.page - 1) * 60, args.page * 60), hasMore: activity.length > args.page * 60 } :
			{ entries, hasMore: attention.hasMore } :
			op === "getProjectWorkQueue" ? { queue: { projectId: "same", running: true, revision: 1 }, items: [], lanes: [], hasMore: false } :
			op === "listSessions" ? page : { groups: [] };
		const status = op !== "getInbox" ? 200 : args.view === "attention" ? attention.status : feed.status;
		const data = JSON.stringify({ ...request, status, body });
		const send = () => port.onmessage?.(new MessageEvent("message", { data }));
		if (op === "getInbox" && args.view === "attention" && attention.hold) attention.release = send;
		else if (op === "listSessions" && paging.hold && args.cursor) paging.release = send;
		else queueMicrotask(send);
	} };
	const writes = { hold: false, refused: false, release: () => {} };
	const registry: NativePort = { onmessage: null, postMessage(raw) {
		const { op, id, workspace } = JSON.parse(raw);
		if (op === "checkpoint") saved = workspace;
		if (op !== "commitCheckpoint") return;
		const send = () => {
			if (!writes.refused) saved = workspace;
			registry.onmessage?.(new MessageEvent("message", {
				data: JSON.stringify({ v: 1, id, result: { error: writes.refused ? "storage" : "" } }),
			}));
		};
		if (writes.hold) writes.release = send;
		else queueMicrotask(send);
	} };
	const client = new PairedClient(port, scope, vi.fn());
	const view = (cold = true) => <Workspace handle={handle} initial={saved} port={registry}>
		<ProjectHome {...{ data, host, client, cold }} warning="" manage={vi.fn()} reconnect={vi.fn()} />
	</Workspace>;
	return { paging, attention, feed, writes, registry, calls, view, client, data, saved: () => saved };
}

it("keeps colliding task and project IDs isolated by pairing and restores Activity on recreation", async () => {
	const one = fixture("Home", [gate, gate, { ...result, project: "other" }]);
	const two = fixture("Office", [result]);
	const app = render(one.view());
	menu(/^Inbox ·/);
	expect(await screen.findByText("Check design")).toBeVisible();
	header(/^Choose view/);
	expect(button("Needs you · 1")).toBeVisible();
	expect(within(screen.getByRole("dialog")).getByRole("button", { name: "other · 1 open" })).toBeVisible();
	fireEvent.click(button(/^Activity ·/));
	await screen.findByText("No recent activity");
	app.rerender(two.view());
	menu(/^Inbox ·/);
	expect(await screen.findByText("Review report")).toBeVisible();
	expect(screen.queryByText("Check design")).toBeNull();
	header("Menu");
	expect(button(/Inbox · 1 open in same$/)).toBeVisible();
	app.rerender(one.view(false));
	expect(await screen.findByText("No recent activity")).toBeVisible();
	header(/^Choose view/);
	expect(button(/^Activity ·/)).toHaveAttribute("aria-pressed", "true");
	await act(async () => one.client.invalidate());
	await waitFor(() => expect(one.calls.filter(op => op === "getInbox")).toHaveLength(6));
	expect(button(/^Activity ·/)).toHaveAttribute("aria-pressed", "true");
	expect(one.calls.filter(op => op !== "getInbox")).toEqual(["listTaskGroups", "listSessions"]);
	one.client.close();
	two.client.close();
});

it("keeps a warm search through attention updates and clears it on cold launch", async () => {
	const entries: Entry[] = [];
	const home = fixture("Home", entries);
	const app = render(home.view());
	fireEvent.click(await screen.findByRole("button", { name: "Search" }));
	const search = await screen.findByLabelText("Search tasks");
	fireEvent.change(search, { target: { value: "draft" } });
	search.focus();
	entries.push(result);
	await act(async () => home.client.invalidate());
	await waitFor(() => expect(button("Menu")).toHaveAttribute("aria-description", expect.stringContaining("Inbox · 1 open")));
	expect(search).toHaveFocus();
	expect(search).toHaveValue("draft");
	app.unmount();
	const restarted = fixture("Home", entries, home.saved());
	render(restarted.view());
	expect(await screen.findByText(/No tasks/)).toBeVisible();
	expect(screen.queryByRole("searchbox")).toBeNull();
	expect(screen.queryByLabelText("Clear filters")).toBeNull();
	expect(button("Menu")).toHaveTextContent("1");
	expect(restarted.calls.sort()).toEqual(["getInbox", "listSessions", "listTaskGroups"]);
	home.client.close();
	restarted.client.close();
});

it("opens the first Active row without fetching saved pages and keeps later pages on warm return", async () => {
	const key = (form: string, name: string, project = "same") => JSON.stringify([project, null, null, form, null, name]);
	const anchor = { item: JSON.stringify(["old", time]), offset: 0, top: 3400 };
	const saved = JSON.stringify({ v: 1, handle: "Home", entries: [
		[key("current", "pages"), 3], [key("current", "anchor"), anchor],
		[key("tasks", "filters"), { status: "Completed", search: "old" }],
		[key("current", "pages", "other"), 3], [key("archive", "anchor"), anchor],
	] });
	const row = { projectId: "same", kind: "worker", statusReadiness: "ready", status: "idle", prs: [], createdAt: time, updatedAt: time };
	const rows = [{ ...row, id: "new", displayName: "Survey" },
		{ ...row, id: "old", displayName: "Old survey", taskLifecycle: "completed" }];
	const home = fixture("Home", [], saved, [], rows);
	home.paging.hold = true;
	const app = render(home.view());
	const first = await screen.findByText("Survey");
	expect(first).toBeVisible();
	expect(home.calls.filter(op => op === "listSessions")).toHaveLength(1);
	const entries = new Map(JSON.parse(home.saved()).entries);
	expect(entries.has(key("current", "pages"))).toBe(false);
	expect(entries.has(key("current", "anchor"))).toBe(false);
	expect(entries.get(key("current", "pages", "other"))).toBe(3);
	expect(entries.get(key("archive", "anchor"))).toEqual(anchor);
	fireEvent.click(button("Load more"));
	expect(home.calls.filter(op => op === "listSessions")).toHaveLength(2);
	expect(first).toBeVisible();
	expect(screen.queryByText("Old survey")).toBeNull();
	await act(async () => home.paging.release());
	expect(await screen.findByText("Old survey")).toBeVisible();
	app.unmount();
	home.client.close();

	const warm = fixture("Home", [], home.saved(), [], rows);
	warm.paging.hold = true;
	render(warm.view(false));
	await waitFor(() => expect(warm.calls.filter(op => op === "listSessions")).toHaveLength(2));
	await act(async () => warm.paging.release());
	expect(await screen.findByText("Old survey")).toBeVisible();
	warm.client.close();
});

it.each([
	{ id: "other", expected: "other" },
	{ id: "", from: "other", expected: "other" },
	{ id: "removed", expected: "same" },
	{ id: "", from: "archived", expected: "same" },
])("opens All tasks for $expected from '$id' before a partial Inbox replies", async ({ id, from, expected }) => {
	const key = (project: string, form: string | null, field: string) => JSON.stringify([project, null, null, form, null, field]);
	const other = expected === "same" ? "other" : "same";
	const saved = JSON.stringify({ v: 1, handle: "Home", entries: [
		[key("", null, "destination"), { id, from }],
		[key("", null, "switch-project"), true],
		[key("", "projects", "searching"), true],
		[key(expected, null, "history"), [{ page: "Inbox", detail: { kind: "settings", page: "preferences" } }]],
		[key(expected, "Tasks", "searching"), true],
		[key(expected, "tasks", "filters"), { status: "Archived", search: "hidden" }],
		[key(other, "tasks", "filters"), { status: "Active", search: "retained" }],
	] });
	const home = fixture("Home", [{ ...gate, project: other }], saved, [], [{ id: "lead", projectId: expected,
		kind: "worker", displayName: "Survey", statusReadiness: "ready", status: "idle", prs: [], createdAt: time, updatedAt: time }]);
	home.attention.hold = home.attention.hasMore = true;
	render(home.view());
	const row = await screen.findByText("Survey");
	expect(row).toBeVisible();
	expect(screen.queryByRole("searchbox")).toBeNull();
	expect(button(/^Choose view · Tasks/)).toBeVisible();
	expect(home.saved()).toContain("retained");
	header("Search");
	const search = screen.getByLabelText("Search tasks");
	await act(async () => home.attention.release());
	expect(search).toHaveFocus();
	expect(row).toBeVisible();
	expect(button("Menu")).toHaveAccessibleDescription(/1.*other projects/);
	expect(home.calls.filter(op => op === "getInbox")).toHaveLength(1);
	home.client.close();
});

it.each([
	{ general: false, removed: false },
	{ general: false, removed: true },
	{ general: true, removed: false },
	{ general: true, removed: true },
])("restores the last project after Back to the chooser (General Chat $general, removed $removed)", async ({ general, removed }) => {
	const home = fixture("Home", []);
	const app = render(home.view());
	await screen.findByText(/No tasks/);
	menu("Projects & hosts");
	fireEvent.click(button("other"));
	expect(button("Choose view · Tasks")).toBeVisible();
	act(() => { expect(window.aoBack?.()).toBe(true); });
	expect(screen.getByText("Projects & hosts")).toBeVisible();
	if (general) {
		fireEvent.click(button("General Chat"));
		expect(button("New chat")).toBeVisible();
	}
	app.unmount();
	home.client.close();

	const restarted = fixture("Home", [gate], home.saved());
	if (removed) restarted.data.projects.pop();
	render(restarted.view());
	await screen.findByText(/No tasks/);
	expect(button("Choose view · Tasks")).toBeVisible();
	header("Menu");
	expect(button(/^Switch project or host/)).toHaveTextContent(removed ? "same" : "other");
	restarted.client.close();
});

it("falls back to General Chat with no active projects and an unavailable Inbox", async () => {
	const home = fixture("Home", [gate]);
	home.data.projects = [];
	home.attention.status = 503;
	render(home.view());
	expect(await screen.findByRole("button", { name: "New chat" })).toBeVisible();
	expect(screen.queryByRole("searchbox")).toBeNull();
	expect(home.calls).toEqual(["getInbox", "listSessions"]);
	home.client.close();
});

it("keeps partial project counts, then shows other projects when this one clears", async () => {
	const entries = [gate, { ...result, project: "other" }];
	const home = fixture("Home", entries);
	home.attention.hasMore = true;
	render(home.view());
	menu(/^Inbox ·/);
	await screen.findByText("Check design");
	expect(button("Menu")).toHaveTextContent("1+");
	expect(button(/^Choose view/)).toHaveTextContent("Needs you · 1+");
	expect(button("other · 1+ open")).toBeVisible();
	entries.shift();
	pull("Inbox");
	await screen.findByText("Needs you · 0+");
	expect(screen.queryByText("All caught up")).toBeNull();
	expect(button(/Partial count/)).toBeVisible();
	home.attention.hasMore = false;
	pull("Inbox");
	expect(await screen.findByText("All caught up")).toBeVisible();
	expect(button("Menu")).toHaveTextContent("•");
	fireEvent.click(button("other · 1 open"));
	expect(await screen.findByText("Review report")).toBeVisible();
	act(() => { expect(window.aoBack?.()).toBe(true); });
	expect(button("other · 1 open")).toHaveFocus();
	home.client.close();
});

it("keeps manual PR feedback in Needs you and routine jobs in Activity across drawer visits", async () => {
	const review: Entry = { ...result, kind: "review", number: 32, prUrl: "https://example.invalid/pull/32", title: "Improve map contrast" };
	const activity: Entry[] = [{ ...review, kind: "ci_pending", ref: "checks", status: "unread", updated: time },
		{ ...review, kind: "automation", ref: "auto", status: "unread", updated: time, chat: true, prUrl: undefined }];
	const home = fixture("Home", [review], "", activity);
	render(home.view());
	menu(/^Inbox ·/);
	await screen.findByText("Improve map contrast");
	expect(button(/Review PR feedback/)).toHaveTextContent("PR #32");
	expect(destination(review)).toMatchObject({ tab: "Changes", pr: { url: review.prUrl, number: 32, checks: false } });
	expect(screen.queryByText("Checks running")).toBeNull();
	expect(screen.queryByText("Automated instruction")).toBeNull();
	header(/^Choose view/);
	fireEvent.click(await screen.findByRole("button", { name: "Activity · 2 unread" }));
	expect(screen.getByText("Checks running")).toBeVisible();
	expect(screen.getByText("Automated instruction")).toBeVisible();
	menu("Tasks");
	menu(/^Inbox ·/);
	await screen.findByText("Review PR feedback");
	header(/^Choose view/);
	expect(await screen.findByRole("button", { name: "Activity · 2 unread" })).toBeVisible();
	home.client.close();
});

it("names the target of each same-task merge when the subject mentions both PRs", async () => {
	const entries = [470, 471].map((number): Entry => {
		const prUrl = "https://example.invalid/pull/" + number;
		return { project: "same", task: "lead", agent: "lead", created: time, agentCreated: time,
			title: "Update PR #470 and #471", kind: "merge", ref: prUrl, prUrl, number };
	});
	const home = fixture("Home", entries);
	render(home.view());
	menu(/^Inbox/);
	const rows = await screen.findAllByRole("button", { name: /Manual merge/ });
	expect(rows).toHaveLength(2);
	for (const [i, { number, prUrl }] of entries.entries()) {
		expect(rows[i]).toHaveAccessibleName(new RegExp("Manual merge · PR #" + number));
		expect(rows[i].querySelector("small")).toHaveTextContent("Manual merge · PR #" + number);
		expect(JSON.parse(rows[i].dataset.destination!)).toMatchObject({ tab: "Changes", pr: { number, url: prUrl } });
	}
	home.client.close();
});

it("opens Tasks even when the first attention request fails", async () => {
	const home = fixture("Home", [gate]);
	home.attention.status = 503;
	render(home.view());
	expect(await screen.findByText(/No tasks/)).toBeVisible();
	expect(button(/^Choose view · Tasks/)).toBeVisible();
	expect(button("Menu")).toHaveTextContent("?");
	expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
	expect(home.calls.filter(op => op === "getInbox")).toHaveLength(1);
	home.client.close();
});

it("explains an older host without advertising an empty Inbox", async () => {
	const home = fixture("Home", []);
	home.attention.status = 501;
	render(home.view());
	await screen.findByText(/No tasks/);
	menu(/^Inbox · count unavailable/);
	expect(await screen.findByText(/Update AO on the host to load human requests/)).toBeVisible();
	expect(button(/^Choose view/)).toHaveTextContent("Needs you · ?");
	expect(screen.queryByText("All caught up")).toBeNull();
	home.client.close();
});

it("distinguishes same-named queue blockers and budget stops by visible item or group ID", async () => {
	const items: Entry[] = ["maps", "trails"].map(item => ({ project: "same", title: "Retry downloads",
		kind: "item", ref: item, item, revision: 3, created: time }));
	const groups: Entry[] = ["field", "office"].map(group => ({ project: "same", title: "Operations",
		kind: "group_cost", ref: group, group }));
	const home = fixture("Home", [...items, ...groups]);
	render(home.view());
	menu(/^Inbox ·/);
	await screen.findAllByText("Retry downloads");
	for (const entry of items) {
		const row = button(new RegExp(entry.title + ".*" + entry.ref));
		expect(row.querySelector(".row-id")).toBeNull();
		expect(destination(entry)).toMatchObject({ item: entry.item });
	}
	expect(button("Menu")).toHaveTextContent("4");
	for (const entry of groups) {
		const cue = screen.getByText(new RegExp("· " + entry.ref)).closest(".task-row")!;
		expect(cue).toHaveTextContent(/Operations.*Group budget stop.*on hold.*Desktop/);
		expect(cue.closest("button")).toBeNull();
		expect(destination(entry)).toBeUndefined();
	}
	home.client.close();
});

it("pins each route to the owner, message, inspection, delivery, group, item or pull request", () => {
	expect(destination({ ...result, kind: "approval", chat: true, agent: "child", ref: "request" })).toMatchObject({
		tab: "Chat", agent: "child", agentInstance: JSON.stringify(["child", time]), messageId: "request", sessionId: "lead",
	});
	expect(destination(gate)).toMatchObject({ tab: "Run", runId: "survey", stepId: "key", evidence: "digest", gateRevision: 2 });
	expect(destination(result)).toMatchObject({ tab: "Results", result: { revision: 2, id: "delivery" } });
	expect(destination({ ...result, kind: "cost" })).toMatchObject({ tab: "Details" });
	expect(destination({ ...result, kind: "group_cost", group: "g" })).toMatchObject({ kind: "task", sessionId: "lead", tab: "Details" });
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
	menu(/^Inbox ·/);
	fireEvent.click(await screen.findByRole("button", { name: /^Choose view/ }));
	fireEvent.click(await screen.findByRole("button", { name: "Activity · 1 unread" }));
	await act(async () => fireEvent.click(screen.getByText(notice.title)));
	app.unmount();
	failure.revision++;
	activity.push({ ...failure, ref: "new-notice", title: "Retry failed" });
	const two = fixture("Home", [gate], one.saved(), activity);
	render(two.view(false));
	fireEvent.click(button("Back"));
	await waitFor(() => expect(document.querySelectorAll(".inbox-row")).toHaveLength(2));
	expect(document.querySelectorAll(".unread")).toHaveLength(1);
	expect(screen.getByText("Retry failed").closest(".inbox-row")?.querySelector(".unread")).toBeTruthy();
	expect(destination(failure)).toMatchObject({ item: "item", revision: "2" });
	one.client.close();
	two.client.close();
});

it("keeps all three Activity pages seen through refresh", async () => {
	const activity = Array.from({ length: 180 }, (_, i) => ({ ...notice, ref: "n" + i, title: "Notice " + i }));
	const home = fixture("Home", [gate], "", activity);
	render(home.view());
	menu(/^Inbox ·/);
	fireEvent.click(await screen.findByRole("button", { name: /^Choose view/ }));
	fireEvent.click(await screen.findByRole("button", { name: "Activity · 60+ unread" }));
	for (const total of [120, 180]) {
		fireEvent.click(screen.getByText(/Load more activity/));
		await screen.findByText("Notice " + (total - 1));
	}
	const notices = screen.getAllByText(/^Notice /);
	await act(async () => { for (const n of notices.slice(0, 101)) fireEvent.click(n); });
	activity[0].title = "First refresh";
	pull("Inbox");
	await screen.findByText("First refresh");
	expect(document.querySelectorAll(".unread")).toHaveLength(79);
	await act(async () => { for (const n of notices.slice(101)) fireEvent.click(n); });
	activity[0].title = "Updated label";
	pull("Inbox");
	await screen.findByText("Updated label");
	expect(document.querySelectorAll(".unread")).toHaveLength(0);
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 0 unread");
	// An incoming failure displaces the last item, not the oldest visible mark.
	activity.pop();
	activity.unshift({ ...notice, title: "Fresh failure" });
	pull("Inbox");
	const fresh = await screen.findByText("Fresh failure");
	await act(async () => fireEvent.click(fresh));
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 0 unread");
	home.client.close();
}, 20000);

it("makes old projects' read marks expendable while keeping the current window, draft and decision receipt", async () => {
	let saved = "";
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const { op, id, workspace } = JSON.parse(raw);
		saved = workspace;
		if (op === "commitCheckpoint") queueMicrotask(() => port.onmessage?.(new MessageEvent("message", {
			data: JSON.stringify({ v: 1, id, result: { error: "" } }),
		})));
	} };
	const editor = { project: "p8", instance: "lead", form: "run", version: "design" };
	const receipt = { id: crypto.randomUUID(), hash: "a".repeat(64) };
	const setup = (project: string) => renderHook(({ project }) => ({
		marks: useActivityMarks(project),
		draft: useDraft(editor),
		padding: useView(editor, "navigation", ""),
		attempt: useView<typeof receipt | undefined>(editor, "attempt", undefined),
		commit: useCommitView<typeof receipt>(editor, "attempt"),
	}), { initialProps: { project }, wrapper: ({ children }) =>
		<Workspace handle="Home" port={port} initial={saved}>{children}</Workspace> });
	const app = setup("p0");
	let active: Record<string, string> = {};
	for (let i = 0; i < 10; i++) {
		const project = "p" + i;
		app.rerender({ project });
		const events = Array.from({ length: 180 }, () => ({ ...notice, project, ref: "ntf_" + crypto.randomUUID() }));
		const marks = events.reduce<Record<string, string>>((seen, e) => markRead(seen, events, e), {});
		await act(async () => app.result.current.marks[1](() => marks, new AbortController().signal, () => true));
		if (i === 8) active = marks;
	}
	expect(saved.length).toBeLessThan(workspaceLimit / 2);
	// Revisit without writing another mark. Keep this window ahead of p9.
	app.rerender({ project: "p8" });
	// Fill the navigation budget independently of the editor body.
	act(() => app.result.current.padding[1]("p".repeat(110000)));
	const draft = { ...app.result.current.draft[0], text: "x".repeat(110000) };
	act(() => app.result.current.draft[1](draft));
	await act(async () => app.result.current.commit(receipt, new AbortController().signal));
	expect(screen.queryByRole("alert")).toBeNull();
	expect(saved.length).toBeLessThanOrEqual(workspaceLimit);
	app.unmount();
	const restored = setup("p8");
	expect(restored.result.current.marks[0]).toEqual(active);
	expect(restored.result.current.draft[0].text === draft.text).toBe(true);
	expect(restored.result.current.attempt[0]).toEqual(receipt);
	for (const project of ["p0", "p9"]) {
		restored.rerender({ project });
		expect(restored.result.current.marks[0]).toEqual({});
	}
});

it("separates late notices from cold landing and keeps revisions, projects and replacement work items distinct", async () => {
	const old = fixture("Old", [notice], "", [notice]);
	old.attention.hold = true;
	const app = render(old.view());
	expect(await screen.findByLabelText("Task list")).toBeVisible();
	expect(button("Menu")).toHaveAccessibleDescription("Inbox · count unavailable");
	old.attention.hold = false;
	await act(async () => old.attention.release());
	expect(button("Menu")).toHaveAccessibleDescription("Inbox · 0 open in same");
	menu(/^Inbox/);
	header(/^Choose view/);
	fireEvent.click(await screen.findByRole("button", { name: /^Activity/ }));
	expect(await screen.findByText("Launch failed")).toBeVisible();
	const item: Entry = { project: "same", kind: "item", ref: "q", title: "Latest", item: "q", created: time, revision: 3 };
	const mixed = fixture("Mixed", [notice, item, { ...item, revision: 1, title: "Old" }, { ...item, project: "other" },
		{ ...item, created: "2026-01-02T00:00:00Z", title: "Replacement" }, gate, result]);
	app.rerender(mixed.view());
	menu(/^Inbox ·/);
	await screen.findByText("Replacement");
	expect(button(/^Choose view/)).toHaveTextContent("Needs you · 4");
	expect(button(/Latest/)).toHaveTextContent("r3");
	expect(button("other · 1 open")).toBeVisible();
	expect(screen.queryByText("Launch failed")).toBeNull();
	old.client.close();
	mixed.client.close();
});

it("holds the same empty Inbox through refresh, then retires it on failure, partial data or a new request", async () => {
	const entries = [{ ...gate }];
	const home = fixture("Home", entries);
	render(home.view());
	menu(/^Inbox ·/);
	await screen.findByText("Check design");
	// Move the request out of the current project, retaining the project link.
	entries[0].project = "other";
	pull("Inbox");
	const empty = await screen.findByText("All caught up");
	const link = button("other · 1 open");
	link.focus();
	home.attention.hold = true;
	const start = home.calls.length;
	pull("Inbox");
	expect(empty).toBeVisible();
	expect(screen.getByText("No open requests in this project.")).toBeVisible();
	expect(link).toHaveFocus();
	await act(async () => home.attention.release());
	expect(empty).toBeVisible();
	expect(link).toHaveFocus();
	expect(home.calls.slice(start)).toEqual(["getInbox", "getInbox"]);
	home.attention.status = 503;
	pull("Inbox");
	expect(empty).toBeVisible();
	await act(async () => home.attention.release());
	expect(empty).not.toBeInTheDocument();
	home.attention.status = 200;
	home.attention.hasMore = true;
	fireEvent.click(button("Retry"));
	expect(screen.queryByText("All caught up")).toBeNull();
	await act(async () => home.attention.release());
	expect(screen.queryByText("All caught up")).toBeNull();
	home.attention.hasMore = false;
	entries.push(gate);
	fireEvent.click(button(/Load more requests/));
	await act(async () => home.attention.release());
	await act(async () => home.attention.release());
	expect(button(/Check design/)).toBeVisible();
	expect(button(/^Choose view/)).toHaveTextContent("Needs you · 1");
	home.client.close();
});

it.each([
	{ name: "pending", receipt: { unconfirmed: true }, pending: true },
	{ name: "legacy pending", receipt: { key: "one", text: "Receipt unconfirmed. Check the current request before trying again." }, pending: true },
	{ name: "legacy accepted", receipt: { key: "one", text: "Host accepted your response. Refreshing…" }, pending: false },
])("restores a $name phone receipt in Tasks and Inbox", async ({ receipt, pending }) => {
	const lead = JSON.stringify(["lead", time]);
	const key = JSON.stringify(["same", lead, lead, "receipt", "question", "status"]);
	const saved = JSON.stringify({ v: 1, handle: "Home", entries: [[key, receipt]] });
	const home = fixture("Home", [], saved, [], [{ id: "lead", projectId: "same", kind: "worker", displayName: "Survey",
		statusReadiness: "ready", status: "idle", prs: [], createdAt: time, updatedAt: time }]);
	render(home.view());
	await screen.findByText("Survey");
	choose("Needs you");
	expect(await screen.findByText(pending ? /Receipt unconfirmed/ : "You’re all caught up")).toBeVisible();
	expect(!!screen.queryByRole("button", { name: "All tasks" })).toBe(!pending);
	menu(/^Inbox/);
	expect(await screen.findByText(pending ? /Receipt unconfirmed/ : "All caught up")).toBeVisible();
	await act(async () => pull("Inbox"));
	expect(!!screen.queryByText("All caught up")).toBe(!pending);
	home.client.close();
});

it("keeps identical events, distinguishing owners, agents and exact PR numbers outside the clamped subject", async () => {
	const title = "Check all the crossings on the northern extension of the ridge track ".repeat(3).trim();
	const event: Entry = { ...notice, kind: "idle", title: "hi", task: "standalone-6", agent: "standalone-6", created: time, agentCreated: time };
	const activity: Entry[] = [event, { ...event, ref: "second", agent: "standalone-5", task: "standalone-5" },
		{ ...event, ref: "repeat" }, { ...event, ref: "own", title: "standalone-6", kind: "automation" },
		{ ...event, ref: "peer", title, agent: "field" }, { ...event, ref: "child", title, agent: "survey" },
		{ ...event, ref: "a", title: "Review PR #470.", number: 47, kind: "review_changes_requested" },
		{ ...event, ref: "b", title: "Review PR #470.", number: 470, kind: "ci_pending" }];
	const home = fixture("Home", [], "", activity);
	render(home.view());
	menu(/^Inbox/);
	header(/^Choose view/);
	fireEvent.click(await screen.findByRole("button", { name: "Activity · 8 unread" }));
	const rows = Array.from(document.querySelectorAll(".inbox-open"));
	expect(rows.map(row => row.querySelector("strong")?.textContent)).toEqual(activity.map(e => e.title));
	expect(new Set(rows.map(row => row.getAttribute("data-anchor"))).size).toBe(activity.length);
	for (const i of [0, 1, 2, 4, 5]) {
		expect(rows[i].querySelector("small")).toHaveTextContent(activity[i].agent!);
		expect(rows[i].querySelector(".row-id")?.textContent ?? "").not.toContain(activity[i].agent!);
		expect(rows[i]).toHaveAccessibleName(expect.stringContaining(activity[i].title));
		expect(rows[i]).toHaveAccessibleName(expect.stringContaining(activity[i].agent!));
	}
	expect(rows[3].querySelector("small")).not.toHaveTextContent("standalone-6");
	expect(rows[6].querySelector("small")).toHaveTextContent("Review changes requested · PR #47");
	expect(rows[7].querySelector("small")).not.toHaveTextContent("#470");
	expect(rows[7]).toHaveAccessibleName(/Checks running.*Unread/);
	expect(rows[7].querySelector(".chat-lattice")).toBeInTheDocument();
	expect(rows[0].querySelector(".chat-lattice")).toBeNull();
	home.client.close();
});

it("groups consecutive days without sorting and relabels at local midnight and on resume", async () => {
	const local = (day: number) => new Date(2026, 0, day, 23, 59, 59);
	const activity = [2, 2, 1, 2, 0].map((day, i) => ({ ...notice, ref: String(i), updated: local(day).toISOString() }));
	const home = fixture("Home", [], "", activity);
	const app = render(home.view());
	menu(/^Inbox/);
	header(/^Choose view/);
	const open = await screen.findByRole("button", { name: "Activity · 5 unread" });
	const days = () => Array.from(document.querySelectorAll(".inbox-day"), el => el.textContent);
	vi.useFakeTimers({ toFake: ["Date", "setTimeout", "clearTimeout"] });
	try {
		vi.setSystemTime(local(2));
		fireEvent.click(open);
		expect(days()).toEqual(["Today", "Yesterday", "Today", expect.stringContaining("2025")]);
		const stamp = document.querySelector(".inbox-row time");
		expect(stamp).toHaveAttribute("datetime", activity[0].updated);
		expect(stamp).toHaveAccessibleName(/2026.*:59:59.*GMT/);
		act(() => vi.advanceTimersByTime(1000));
		expect(days()).toEqual(["Yesterday", expect.not.stringContaining("2026"), "Yesterday", expect.stringContaining("2025")]);
		vi.setSystemTime(local(2));
		fireEvent(document, new Event("visibilitychange"));
		expect(days()[0]).toBe("Today");
	} finally {
		app.unmount();
		home.client.close();
		vi.useRealTimers();
	}
});

it("marks history only without navigation, persisting through refresh and recreation until the version changes", async () => {
	const activity = [{ ...notice }];
	const first = fixture("Home", [], "", activity);
	const app = render(first.view());
	menu(/^Inbox/);
	header(/^Choose view/);
	fireEvent.click(await screen.findByRole("button", { name: "Activity · 1 unread" }));
	const history = button(/History only.*Unread/);
	expect(history).not.toHaveAttribute("data-destination");
	await act(async () => fireEvent.click(history));
	expect(history).toHaveAccessibleName(/History only/);
	expect(history.querySelector(".unread, svg:last-child")).toBeNull();
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 0 unread");
	activity[0].title = "Earlier launch";
	pull("Inbox");
	expect(await screen.findByText("Earlier launch")).toBeVisible();
	expect(history).not.toHaveAccessibleName(/Unread/);
	app.unmount();
	const next = fixture("Home", [], first.saved(), activity);
	render(next.view(false));
	await screen.findByText("Earlier launch");
	expect(button(/History only/)).not.toHaveAccessibleName(/Unread/);
	activity[0].updated = "2026-01-01T00:00:01Z";
	pull("Inbox");
	expect(await screen.findByRole("button", { name: /History only.*Unread/ })).toBeVisible();
	first.client.close();
	next.client.close();
});

const point = (version: number) => "a".repeat(32) + ":" + version;
const all = "Mark all as read";
async function openFeed() {
	menu(/^Inbox ·/);
	await screen.findByText("Check design");
	header(/^Choose view/);
	fireEvent.click(await screen.findByRole("button", { name: /^Activity · \d/ }));
}

it("keeps the original send identity after a refused read mark and a concurrent failed draft deletion", async () => {
	const home = fixture("Home", []);
	const editor = { project: "same", instance: "lead", form: "chat/reply" };
	const setup = () => renderHook(() => ({
		marks: useActivityMarks("same"),
		draft: useDraft(editor),
		intent: useView(editor, "intentId", ""),
	}), { wrapper: ({ children }) =>
		<Workspace handle="Home" port={home.registry} initial={home.saved()}>{children}</Workspace> });
	const app = setup();
	await act(async () => {
		app.result.current.draft[1]({ ...app.result.current.draft[0], text: "Send once" });
		app.result.current.intent[1]("original-request");
	});
	home.writes.hold = home.writes.refused = true;
	let pending!: Promise<void>;
	await act(async () => {
		pending = app.result.current.marks[1](() => ({ through: point(1) }), new AbortController().signal, () => true);
	});
	full.add("Home");
	await act(async () => {
		app.result.current.draft[1](undefined);
		app.result.current.intent[1](undefined);
	});
	expect(button("Retry save")).toBeVisible();
	await act(async () => {
		home.writes.release();
		await expect(pending).rejects.toThrow();
	});
	app.unmount();
	const restored = setup();
	expect(restored.result.current.draft[0].text).toBe("Send once");
	expect(restored.result.current.intent[0]).toBe("original-request");
	expect(restored.result.current.marks[0]).toEqual({});
	home.client.close();
});

it("keeps a partial count when dismissal moves the last unread update onto the previous page", async () => {
	const events: Entry[] = Array.from({ length: 61 }, (_, i) =>
		({ ...notice, ref: String(i), status: i === 60 ? "unread" : "read", activityVersion: i + 1 }));
	const home = fixture("Home", [gate], "", events);
	home.feed.snapshot = point(61);
	home.feed.beforePage = page => {
		if (page === 2) {
			events.shift();
			home.feed.snapshot = point(62);
		}
	};
	render(home.view());
	await openFeed();
	await act(async () => fireEvent.click(screen.getByText(/Load more activity/)));
	expect(screen.queryByText(/Load more activity/)).toBeNull();
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 0+ unread");
	expect(button(all)).toBeEnabled();
	await act(async () => pull("Inbox"));
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 1 unread");
	expect(button(/^Mark as read ·/)).toBeVisible();
	home.client.close();
});

it("marks a single version in place and keeps later tied notices, sessions and checks unread during a bulk save", async () => {
	const task = { ...gate, run: undefined, revision: undefined, evidence: undefined, updated: time };
	const session: Entry = { ...task, title: "Inspect", kind: "idle", ref: "lead", activityVersion: 1 };
	const ci: Entry = { ...task, title: "Test", kind: "ci_passing", ref: "pr", number: 1, activityVersion: 2 };
	const history = { ...notice, activityVersion: 3 };
	const events = [history, { ...history, title: "Second", ref: "second" }, session, ci];
	const home = fixture("Home", [gate], "", events);
	home.feed.snapshot = point(3);
	render(home.view());
	await openFeed();
	const dot = button(/^Mark as read · Launch failed/);
	expect(dot.previousElementSibling).toHaveAccessibleName(/History only.*Unread/);
	await act(async () => fireEvent.click(dot));
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 1 unread");
	expect(button(/^Mark as read · Second/)).toBeVisible();
	expect(screen.getByText("Update marked as read.")).toHaveAttribute("aria-live", "polite");
	history.activityVersion = 4;
	home.feed.snapshot = point(4);
	await act(async () => pull("Inbox"));
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 2 unread");
	home.writes.hold = true;
	await act(async () => fireEvent.click(button(all)));
	expect(button(all)).toBeDisabled();
	expect(document.querySelectorAll(".unread")).toHaveLength(2);
	// Same wall time, including a notice sorting ahead of the snapshot.
	session.activityVersion = 5;
	ci.activityVersion = 6;
	events.unshift({ ...history, title: "Arrival", ref: "a", activityVersion: 7 });
	home.feed.snapshot = point(7);
	await act(async () => pull("Inbox"));
	expect(document.querySelectorAll(".unread")).toHaveLength(5);
	await act(async () => home.writes.release());
	expect(screen.getAllByRole("button", { name: /^Mark as read ·/ }).map(el => el.previousElementSibling?.querySelector("strong")?.textContent))
		.toEqual(["Arrival", "Inspect", "Test"]);
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 3 unread");
	header(/^Choose view/);
	fireEvent.click(button("Needs you · 1"));
	expect(button(/Workflow decision/)).toHaveAttribute("data-destination", JSON.stringify(destination(gate)));
	expect(screen.queryByRole("button", { name: all })).toBeNull();
	home.client.close();
});

it("persists one project boundary beyond 180 rows, across re-entry and restart without crossing pairings or General Chat", async () => {
	const events = Array.from({ length: 201 }, (_, i) =>
		({ ...notice, title: "Event " + i, ref: String(i), activityVersion: i }));
	const home = fixture("Home", [gate], "", events);
	home.feed.snapshot = point(200);
	const app = render(home.view());
	await openFeed();
	const start = home.calls.length;
	await act(async () => fireEvent.click(button(all)));
	expect(home.calls.slice(start)).toEqual([]);
	expect(home.saved()).toContain(point(200));
	expect(home.saved()).not.toContain("notice:");
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 0 unread");
	expect(screen.queryByRole("button", { name: all })).toBeNull();
	for (const i of [119, 179, 200]) {
		fireEvent.click(screen.getByText(/Load more activity/));
		await screen.findByText("Event " + i);
		expect(document.querySelector(".unread")).toBeNull();
	}
	menu("Tasks");
	await openFeed();
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 0 unread");
	app.unmount();
	home.client.close();
	const saved = home.saved();
	const next = fixture("Home", [gate], saved, events);
	next.feed.snapshot = point(200);
	const restarted = render(next.view(false));
	await screen.findByText("Event 0");
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 0 unread");
	for (const id of ["", "other"]) {
		for (const event of events) event.project = id;
		if (id === "") menu("General Chat");
		else {
			menu("Projects & hosts");
			fireEvent.click(button("other"));
		}
		menu(/^Inbox ·/);
		await screen.findByText("All caught up");
		header(/^Choose view/);
		fireEvent.click(await screen.findByRole("button", { name: "Activity · 60+ unread" }));
		expect(button(all)).toBeVisible();
	}
	restarted.unmount();
	next.client.close();
	for (const event of events) event.project = "same";
	const office = fixture("Office", [gate], saved, events);
	office.feed.snapshot = point(200);
	render(office.view());
	await openFeed();
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 60+ unread");
	office.client.close();
}, 20000);

it("keeps marks unconfirmed through stale reads and refused checkpoints, then retries", async () => {
	const home = fixture("Home", [gate], "", [{ ...notice, activityVersion: 1 }]);
	home.feed.snapshot = point(1);
	render(home.view());
	await openFeed();
	home.feed.status = 503;
	await act(async () => pull("Inbox"));
	fireEvent.click(button(all));
	expect(screen.getByText(/Couldn’t verify Activity/)).toBeVisible();
	expect(button(/^Mark as read/)).toBeVisible();
	home.feed.status = 200;
	await act(async () => pull("Inbox"));
	home.writes.refused = true;
	for (const label of [all, /^Mark as read/]) {
		await act(async () => fireEvent.click(button(label)));
		expect(screen.getByText(/Couldn’t save read status/)).toBeVisible();
		expect(button(/^Choose view/)).toHaveTextContent("Activity · 1 unread");
		expect(home.saved()).not.toContain("through");
	}
	home.writes.refused = false;
	home.writes.hold = true;
	await act(async () => fireEvent.click(button(all)));
	await act(async () => {
		home.client.loseContinuity();
		home.writes.release();
	});
	expect(home.saved()).not.toContain("through");
	expect(button(/^Mark as read/)).toBeVisible();
	home.writes.hold = false;
	await act(async () => pull("Inbox"));
	await act(async () => fireEvent.click(button(all)));
	expect(button(/^Choose view/)).toHaveTextContent("Activity · 0 unread");
	home.client.close();
});

it("does not apply a previous database boundary or clear with an invalid Activity version", async () => {
	const event = { ...notice, activityVersion: 12 };
	const home = fixture("Home", [gate], "", [event]);
	home.feed.snapshot = point(12);
	render(home.view());
	await openFeed();
	await act(async () => fireEvent.click(button(all)));
	expect(document.querySelector(".unread")).toBeNull();
	event.activityVersion = 1;
	home.feed.snapshot = "b".repeat(32) + ":1";
	await act(async () => pull("Inbox"));
	expect(button(/^Mark as read/)).toBeVisible();
	event.activityVersion = 2;
	await act(async () => pull("Inbox"));
	fireEvent.click(button(all));
	expect(screen.getByText(/Couldn’t verify Activity/)).toBeVisible();
	expect(button(/^Mark as read/)).toBeVisible();
	home.client.close();
});

it("distinguishes long owner IDs only while another owner needs a cue", async () => {
	const long = "survey-very-long-name-shared";
	const peer = "survey-other-long-name-shared";
	const item = (id: string, ref: string): Entry => ({ ...notice, ref, task: id, agent: id, created: time, agentCreated: time });
	const events = [item(long, "1"), item(long, "2")];
	const home = fixture("Home", [gate], "", events);
	render(home.view());
	await openFeed();
	const hidden = () => document.querySelectorAll(".inbox-event .row-id");
	expect(hidden()).toHaveLength(2);
	events.push(item(peer, "3"));
	await act(async () => pull("Inbox"));
	const visible = () => Array.from(document.querySelectorAll(".inbox-event small"), el => {
		const copy = el.cloneNode(true) as HTMLElement;
		copy.querySelector(".row-id")?.remove();
		return copy.textContent;
	});
	const [first, second, third] = visible();
	expect(first).toEqual(second);
	expect(first).not.toEqual(third);
	expect(first).not.toContain(long);
	expect(third).not.toContain(peer);
	events.pop();
	await act(async () => pull("Inbox"));
	expect(hidden()).toHaveLength(2);
	expect(visible()[0]).not.toContain("…");
	home.client.close();
});
