import { busyWorkspace, nearLimit } from "./test/itemHistory";
import { ScreenHeader } from "./Header";
import { restoreRoutes, Shell } from "./Shell";
import { choose, header, menu } from "./test/navigation";
import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, onTestFinished, expect, it, vi } from "vitest";
import { Fixture, lab } from "./test/Fixture";
import { DraftField, itemScope, ReadingPane, useView, Workspace, type Scope } from "./Workspace";
import { measure } from "./window";
import type { NativePort } from "./bridge";
import { workspaceLimit } from "./hosts";

function device() {
	const sent: { op: string; workspace: string }[] = [];
	const port: NativePort = { postMessage: raw => sent.push(JSON.parse(raw)), onmessage: null };
	return { port, sent, saved: () => sent.at(-1)?.workspace };
}
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const back = (handled = true) => act(() => { expect(window.aoBack?.()).toBe(handled); });
function resize(width: number, height = 760, scale = 1) {
	window.aoWindow = { scale, ime: false };
	Object.assign(window, { innerWidth: width, innerHeight: height });
	fireEvent(window, new Event("resize"));
}
afterEach(() => { delete window.aoWindow; vi.restoreAllMocks(); });

it("announces success once across a fold, expires it and clears it on navigation", async () => {
	vi.useFakeTimers();
	onTestFinished(() => { vi.useRealTimers(); });
	const { port } = device();
	resize(351);
	render(<Workspace port={port} handle={lab.handle} initial="">
		<Shell host={lab} project={{ id: "atlas", label: "Atlas" }} screens={{ Tasks: {
			list: nav => <><ScreenHeader title="Tasks" /><button onClick={() => nav.open({ kind: "newChat" })}>Open</button></>,
			detail: (_, nav) => <><ScreenHeader title="Creek survey" />
				<button onClick={() => nav.confirmed("Agent resumed")}>Confirm</button></>,
		} }} />
	</Workspace>);
	fireEvent.click(button("Open"));
	fireEvent.click(button("Confirm"));
	const status = document.querySelector(".sr-only[aria-live]");
	expect(status).toHaveTextContent("Agent resumed");
	expect(document.querySelector("header .header-success")).toHaveTextContent("Agent resumed");
	expect(document.querySelector(".task-feedback:not(:empty)")).toBeNull();
	resize(692, 716);
	await act(() => vi.advanceTimersByTimeAsync(4950));
	expect(document.querySelector(".sr-only[aria-live]")).toBe(status);
	expect(status).toHaveTextContent("Agent resumed");
	await act(() => vi.advanceTimersByTimeAsync(100));
	expect(status).toBeEmptyDOMElement();
	fireEvent.click(button("Confirm"));
	back();
	expect(screen.queryByText("Agent resumed")).toBeNull();
});

it.each([["atlas", "Task"], ["", "Chat"]])("confirms an archive back in search for project %s without disrupting editing", async (id, noun) => {
	vi.useFakeTimers();
	onTestFinished(() => { vi.useRealTimers(); });
	const { port } = device();
	resize(351);
	const scope = { project: id, form: "Tasks" };
	function Search() {
		const [value, change] = useView(scope, "search", "");
		return <ScreenHeader title="Tasks" search={{ scope, label: "Search", value, change, exclusive: true }} />;
	}
	render(<Workspace port={port} handle={lab.handle} initial="">
		<Shell host={lab} project={{ id, label: "Atlas" }} screens={{ Tasks: {
			list: nav => <><Search /><button onClick={e => nav.select({ kind: "task", sessionId: "a", instance: "a",
				agent: "a", tab: "Chat" }, e.currentTarget)}>Survey</button></>,
			detail: (_, nav) => <button onClick={() => nav.finished("a", true)}>Archive</button>,
		} }} />
	</Workspace>);
	header("Search");
	fireEvent.change(screen.getByRole("searchbox"), { target: { value: "survey" } });
	fireEvent.click(button("Survey"));
	fireEvent.click(button("Archive"));
	const field = screen.getByRole("searchbox") as HTMLInputElement;
	expect(field).toHaveValue("survey");
	expect(document.querySelector("header .header-success")).toHaveTextContent(noun + " archived");
	expect(document.querySelector(".sr-only[aria-live]")).toHaveTextContent(noun + " archived");
	expect(field).toHaveFocus();
	field.setSelectionRange(1, 3);
	await act(() => vi.advanceTimersByTimeAsync(5100));
	expect(screen.queryByText(noun + " archived")).toBeNull();
	expect(field).toHaveFocus();
	expect([field.selectionStart, field.selectionEnd]).toEqual([1, 3]);
});

it.each([
	[390, 800, 1, false], [820, 700, 1, true], [520, 700, 1, false],
	[920, 210, 1, false], [920, 700, 1.6, false], [1250, 720, 1.6, true],
] as const)("measures available %i × %i at %f", (width, height, scale, dual) => {
	expect(measure(width, height, 1, { scale, ime: false }).split).toBe(dual);
});

it("keeps both regions clear of a separating feature and falls back when the IME consumes one", () => {
	const book = { scale: 1, ime: false, hinge: { start: 800, end: 840, vertical: true } };
	expect(measure(850, 700, 2, book)).toMatchObject({ split: true, grid: { gridTemplateColumns: "400px 1fr", gap: 20 } });
	expect(measure(620, 700, 2, book)).toMatchObject({ split: false, safe: { width: 400, left: 0 } });
	const table = { ...book, hinge: { ...book.hinge, vertical: false } };
	expect(measure(850, 900, 2, table)).toMatchObject({
		split: true, horizontal: true, grid: { gap: 20 },
		safe: { top: 420, height: 480 }, spanningHeader: { top: 0, height: 400 },
	});
	expect(measure(850, 470, 2, { ...table, ime: true })).toMatchObject({ split: false, safe: { height: 400 } });
});

it("omits the redundant Tasks menu and skips a disabled switcher", () => {
	render(<Fixture port={device().port} />);
	expect(screen.queryByRole("button", { name: "More" })).toBeNull();
	header("Menu");
	expect(button(/Switch project or host/)).toBeDisabled();
	expect(button("Close Menu")).toHaveFocus();
});

it("preserves filtered task, agent, evidence version, draft, cursor and anchor across folds, refresh and recreation", () => {
	resize(900);
	const { sent, saved, port } = device();
	const app = render(<Fixture port={port} />);
	header("Search");
	fireEvent.change(screen.getByLabelText("Search tasks"), { target: { value: "tile" } });
	fireEvent.click(button(/Compare tile/));
	choose("Results");
	fireEvent.click(button(/coverage.md/));
	fireEvent.click(button("Beside chat"));
	const field = screen.getByLabelText("Reply to lead") as HTMLTextAreaElement;
	const pane = screen.getByRole("region", { name: "Conversation" });
	Object.defineProperty(pane, "clientHeight", { value: 300 });
	vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
		const i = Number(this.dataset.anchor?.split("-")[1]);
		const top = Number.isFinite(i) ? i * 100 - (this.closest(".reading")?.scrollTop ?? 0) : 0;
		return { top, bottom: top + 100 } as DOMRect;
	});
	pane.scrollTop = 425;
	fireEvent.scroll(pane);
	act(() => field.focus());
	fireEvent.change(field, { target: { value: "Check the inland route" } });
	field.setSelectionRange(6, 16, "backward");
	fireEvent.select(field);
	const before = sent.length;
	resize(352);
	expect(field).toHaveFocus();
	resize(920);
	app.rerender(<Fixture port={port} update />);
	expect(sent).toHaveLength(before);
	expect(field).toHaveFocus();
	expect(saved()).toContain("turn-4");
	app.unmount();
	vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(300);
	render(<Fixture port={port} initial={saved()} />);
	const restored = screen.getByLabelText("Reply to lead") as HTMLTextAreaElement;
	expect(restored).toHaveFocus();
	expect(restored).toHaveValue("Check the inland route");
	expect([restored.selectionStart, restored.selectionEnd, restored.selectionDirection]).toEqual([6, 16, "backward"]);
	expect(screen.getByRole("region", { name: "Conversation" }).scrollTop).toBe(425);
	expect(button(/coverage.md · v1/)).toBeVisible();
	back();
	expect(button("Beside chat")).toBeVisible();
	back();
	expect(screen.getByLabelText("Reply to lead")).toHaveValue("Check the inland route");
	back();
	expect(screen.getByLabelText("Search tasks")).toHaveValue("tile");
	back();
	back(false);
	expect(new Set(sent.map(x => x.op))).toEqual(new Set(["checkpoint"]));
});

it("keeps confirmation transient and restores focus through nested Back, Escape and explicit discard", () => {
	resize(380);
	const { port, saved } = device();
	const app = render(<Fixture port={port} />);
	menu("Queue");
	fireEvent.click(button(/Retry interrupted/));
	fireEvent.click(button("Edit brief"));
	const field = screen.getByRole("textbox", { name: "Brief" });
	field.focus();
	fireEvent.change(field, { target: { value: "new brief" } });
	back();
	expect(button("Keep editing")).toBeVisible();
	fireEvent.keyDown(window, { key: "Escape" });
	expect(field).toHaveFocus();
	back();
	app.unmount();
	render(<Fixture port={port} initial={saved()} />);
	expect(screen.queryByText("Discard changes?")).toBeNull();
	expect(screen.getByRole("textbox", { name: "Brief" })).toHaveValue("new brief");
	back();
	fireEvent.click(button("Discard"));
	expect(screen.queryByRole("dialog")).toBeNull();
	fireEvent.click(button("Edit brief"));
	expect(screen.getByRole("textbox", { name: "Brief" })).not.toHaveValue("new brief");
});

it("separates drafts by handle, project, task instance, agent, form and revision and reports storage failure", () => {
	const { port, saved } = device();
	const scope = { project: "a", agent: "b", instance: "c", form: "d", version: "e" };
	function field(next: Scope, handle = lab.handle) {
		return <Workspace port={port} handle={handle} initial={saved()}><DraftField scope={next} label="Notes" /></Workspace>;
	}
	const app = render(field(scope));
	const notes = () => screen.getByLabelText("Notes");
	fireEvent.change(notes(), { target: { value: "personal" } });
	for (const key of Object.keys(scope)) {
		app.rerender(field({ ...scope, [key]: "other" }));
		expect(notes()).toHaveValue("");
	}
	app.rerender(field(scope));
	expect(notes()).toHaveValue("personal");
	app.rerender(field(scope, "b".repeat(36)));
	expect(notes()).toHaveValue("");
	fireEvent(window, new Event("ao-storage-error"));
	expect(screen.getByRole("alert")).toHaveTextContent("Copy unsent text");
});

it("pops evidence when returning to Chat so a single Back opens the list after reload", () => {
	resize(390);
	const { port, saved } = device();
	const app = render(<Fixture port={port} />);
	fireEvent.click(button(/Compare tile/));
	for (let i = 0; i < 3; i++) {
		choose("Results");
		if (i === 0) fireEvent.click(button(/coverage.md · v2/));
		expect(button(/coverage.md · v1/)).toBeVisible();
		choose("Chat");
	}
	app.unmount();
	render(<Fixture port={port} initial={saved()} />);
	expect(screen.getByLabelText("Reply to lead")).toBeVisible();
	back();
	expect(screen.queryByLabelText("Reply to lead")).toBeNull();
	back(false);
});

it("bounds old and new item views by serialized cost and keeps the open revision across folds and reload", () => {
	const { port, saved, sent } = device();
	const project = "park";
	const item = "river-🌊";
	const detail = { kind: "item", item, revision: "1" };
	const protectedEntries: [string, unknown][] = [
		[JSON.stringify(["", null, null, null, null, "destination"]), { id: project }],
		[JSON.stringify([project, null, null, null, null, "history"]), [{ page: "Queue", detail }]],
		[JSON.stringify(["", null, null, null, null, "theme"]), "light"],
		[JSON.stringify([project, null, null, "inbox", null, "seen"]), { notice: "one" }],
		[JSON.stringify([project, item, null, "item", "1", "recovery"]), { id: "keep" }],
		[JSON.stringify([project, item, item, "queue/edit", "1", "intentId"]), { id: "mutation" }],
		[JSON.stringify([project, item, null, "run", "gate", "attempt"]), { id: "decision" }],
		[JSON.stringify([project, item, null, "receipt", "1", "status"]), { unconfirmed: true }],
		[JSON.stringify([project, item, null, "chat/reply", "1", "intentId"]), { id: "send" }],
		[JSON.stringify([project, project, project, "launch/new", "1", "intentId"]), { id: "launch" }],
	];
	const initial = busyWorkspace(lab.handle, protectedEntries);
	expect(initial.length).toBeGreaterThan(workspaceLimit - 512);
	expect(initial.length).toBeLessThanOrEqual(workspaceLimit);
	function Item({ scope }: { scope: Scope }) {
		const [section, select] = useView(scope, "section", "title");
		const [execution, expand] = useView(scope, "execution", false);
		const [technical, show] = useView(scope, "technical", false);
		return <ReadingPane label="Work item" scope={scope}>
			<button aria-pressed={execution && technical} onClick={() => {
				select("settings");
				expand(true);
				show(true);
			}}>{section}</button>
		</ReadingPane>;
	}
	const view = (i: number) => <Workspace port={port} handle={lab.handle} initial={saved() ?? initial}>
		<Item scope={{ project, form: "item", instance: i % 2 ? item : "支流🌊\"".repeat(32) + i,
			version: i % 2 ? String(i) : "2026-11-02T10:30:00Z" }} />
	</Workspace>;
	vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(300);
	const app = render(view(1));
	const pane = screen.getByRole("region", { name: "Work item" });
	expect(button("settings")).toHaveAttribute("aria-pressed", "true");
	expect(pane.scrollTop).toBe(425);
	const visit = app.container.querySelector("button")!;
	for (let i = 400; i <= 600; i++) {
		app.rerender(view(i));
		fireEvent.click(visit);
		pane.scrollTop = i;
		fireEvent.scroll(pane);
	}
	expect(screen.queryByRole("alert")).toBeNull();
	expect(sent.every(message => message.workspace.length <= workspaceLimit)).toBe(true);
	const entries = new Map<string, unknown>(JSON.parse(saved()!).entries);
	for (const [key, value] of protectedEntries) {
		expect(entries.get(key)).toEqual(value);
		entries.delete(key);
	}
	expect(JSON.stringify([...entries]).length - 1).toBeLessThanOrEqual(workspaceLimit / 4);
	const writes = sent.length;
	app.rerender(view(599));
	resize(351, 758);
	resize(692, 716);
	expect(sent).toHaveLength(writes);
	expect(pane.scrollTop).toBe(599);
	expect(button("settings")).toHaveAttribute("aria-pressed", "true");
	// Revisiting 599 without edits should put it ahead of 600 on the next save.
	app.rerender(view(601));
	fireEvent.click(visit);
	const views = (JSON.parse(saved()!).entries as [string, unknown][]).map(([key]) => JSON.parse(key))
		.filter(parts => parts[3] === "item" && parts[5] === "anchor");
	expect(views.at(-1)?.[4]).toBe("599");
	app.unmount();
	const restored = render(view(599));
	expect(button("settings")).toHaveAttribute("aria-pressed", "true");
	expect(screen.getByRole("region", { name: "Work item" }).scrollTop).toBe(599);
	restored.rerender(<Workspace port={port} handle={"b".repeat(36)} initial={saved()}>
		<Item scope={{ project, form: "item", instance: item, version: "599" }} />
	</Workspace>);
	expect(button("title")).toHaveAttribute("aria-pressed", "false");
});

it("saves the reopened item's anchor in the selection checkpoint before the pane mounts", () => {
	resize(351, 758);
	vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(300);
	const { port, sent, saved } = device();
	const project = { id: "park", label: "Park" };
	const createdAt = "2026-11-02T10:30:00Z";
	const target = { kind: "item", item: "trail", revision: "3", createdAt } as const;
	const anchor = (id: string) => JSON.stringify([project.id, id, null, "item", createdAt, "anchor"]);
	const initial = nearLimit(lab.handle, [
		[JSON.stringify(["", null, null, null, null, "destination"]), { id: project.id }],
		[JSON.stringify([project.id, null, null, null, null, "history"]), [{ page: "Queue" }]],
		[JSON.stringify([project.id, null, null, null, null, "editing"]), false],
		[anchor(target.item), { item: "settings", top: 425, offset: -14 }],
		...["lake", "river", "bridge"].map((id): [string, unknown] => [anchor(id), { item: "brief", top: 72, offset: 0 }]),
	]);
	const view = () => <Workspace port={port} handle={lab.handle} initial={saved() ?? initial}>
		<Shell host={lab} project={project} screens={{ Queue: {
			list: nav => <button data-anchor={target.item} data-created={createdAt}
				onClick={e => nav.select(target, e.currentTarget)}>Reopen trail</button>,
			detail: detail => detail.kind === "item" && <ReadingPane label="Work item" scope={itemScope(project.id, detail)}>Trail</ReadingPane>,
		} }} />
	</Workspace>;
	const app = render(view());
	fireEvent.click(button("Reopen trail"));
	expect(sent).toHaveLength(1);
	expect(saved()!.length).toBeLessThanOrEqual(workspaceLimit);
	app.unmount();
	render(view());
	expect(screen.getByRole("region", { name: "Work item" }).scrollTop).toBe(425);
	expect(new Map(JSON.parse(saved()!).entries).has(anchor("lake"))).toBe(false);
});

it("reclaims Team positions and open disclosures across many tasks and a reload", () => {
	vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(300);
	let saved = "";
	const port: NativePort = { onmessage: null, postMessage: raw => { saved = JSON.parse(raw).workspace; } };
	function TeamVisit({ index }: { index: number }) {
		const scope = { project: "atlas", form: "Team", instance: "lead-" + index };
		const agent = "member-" + index;
		const [, assignments] = useView({ ...scope, agent }, "assignments", false);
		const [, reports] = useView({ ...scope, agent }, "reports", false);
		const [, rounds] = useView<string[]>(scope, "earlier", []);
		const pin = JSON.stringify(["assignment", agent, "work-" + index, "turn-" + index]);
		return <ReadingPane label="Team" scope={{ ...scope, agent: scope.instance }}>
			<button data-anchor={pin} data-destination={pin} onClick={() => {
				assignments(true);
				reports(true);
				rounds(["https://example.org/atlas/pull/" + index]);
			}}>View turn</button>
		</ReadingPane>;
	}
	const view = (index: number) => <Workspace port={port} handle={lab.handle} initial={saved}>
		<TeamVisit index={index} />
	</Workspace>;
	for (const start of [0, 250]) {
		const app = render(view(start));
		for (let i = start; i < start + 250; i++) {
			app.rerender(view(i));
			fireEvent.click(app.container.querySelector("button")!);
		}
		expect(saved.length).toBeLessThan(workspaceLimit / 2);
		expect(saved).toContain("turn-" + (start + 249));
		expect(saved).not.toContain("lead-0");
		app.unmount();
	}
});

it("bounds Details checkpoints when focusing Technical details across many agents without scrolling", () => {
	let saved = "";
	const port: NativePort = { onmessage: null, postMessage: raw => { saved = JSON.parse(raw).workspace; } };
	const view = (index: number) => <Workspace port={port} handle={lab.handle} initial={saved}>
		<ReadingPane label="Details" scope={{ project: "atlas", form: "Details",
			instance: JSON.stringify(["lead", "2026-01-01T00:00:00Z"]),
			agent: JSON.stringify(["child-" + index, "2026-01-01T00:00:00Z"]) }}>
			<button key={index} data-anchor="technical">Technical details</button>
		</ReadingPane>
	</Workspace>;
	for (const start of [0, 425]) {
		const app = render(view(start));
		for (let i = start; i < start + 425; i++) {
			app.rerender(view(i));
			act(() => app.container.querySelector("button")!.focus());
		}
		expect(screen.queryByRole("alert")).toBeNull();
		app.unmount();
	}
	expect(saved.length).toBeLessThan(workspaceLimit / 2);
	expect(saved).toContain("child-849");
	expect(saved).not.toContain("child-0");
});

it("restores the lead draft and recent diff position after scrolling hundreds of files", () => {
	const { port, saved } = device();
	const task = { project: "atlas", instance: "river-199" };
	const url = "https://github.com/example/atlas/pull/34";
	const revision = JSON.stringify([url, "a".repeat(40), "b".repeat(40)]);
	function File({ index }: { index: number }) {
		const fingerprint = String(index).padStart(64, "0");
		const version = JSON.stringify([revision, "src/routes/area-" + index + ".ts"]);
		const [, pin] = useView({ ...task, form: "changes/" + url, version }, "fingerprint", "");
		return <>
			<button onClick={() => pin(fingerprint)}>Visit</button>
			<ReadingPane label="Patch" scope={{ ...task, form: "diff/0", version: JSON.stringify([version, fingerprint]) }}>
				<div>Patch</div>
			</ReadingPane>
		</>;
	}
	const view = (index: number) => <Workspace port={port} handle={lab.handle} initial={saved()}>
		<File index={index} />
		<DraftField label="Message" scope={{ ...task, form: "chat/reply" }} />
	</Workspace>;
	vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(300);
	const app = render(view(0));
	const pane = screen.getByRole("region", { name: "Patch" });
	const visit = button("Visit");
	for (let i = 0; i < 300; i++) {
		app.rerender(view(i));
		fireEvent.click(visit);
		pane.scrollTop = 100 + i;
		fireEvent.scroll(pane);
	}
	fireEvent.change(screen.getByLabelText("Message"), { target: { value: "Please recheck this." } });
	expect(screen.queryByRole("alert")).toBeNull();
	expect(saved()!.length).toBeLessThan(40000);
	app.unmount();
	const restored = render(view(299));
	expect(screen.getByLabelText("Message")).toHaveValue("Please recheck this.");
	expect(screen.getByRole("region", { name: "Patch" }).scrollTop).toBe(399);
	// A draft can reclaim space even after restoring a full reading cache.
	const long = "x".repeat(110000);
	fireEvent.change(screen.getByLabelText("Message"), { target: { value: long } });
	expect(screen.queryByRole("alert")).toBeNull();
	restored.unmount();
	render(view(299));
	expect(screen.getByLabelText("Message")).toHaveValue(long);
	expect(screen.getByRole("region", { name: "Patch" }).scrollTop).toBe(399);
});

it("skips retired project and group usage routes without losing a return path", () => {
	const usage = { kind: "settings", page: "usage", group: "maps" } as const;
	const root = { page: "Queue" } as const;
	const item = { ...root, detail: { kind: "item", item: "bridges", revision: "3" } } as const;
	expect(restoreRoutes([root, item, { ...root, detail: usage }])).toEqual([root, item]);
	expect(restoreRoutes([{ page: "Inbox", detail: { kind: "settings", page: "usage" } }])).toEqual([{ page: "Tasks" }]);
	expect(restoreRoutes([root, { ...root, detail: usage }, { ...root, detail: { kind: "settings", page: "appearance" } }]))
		.toEqual([root, { ...root, detail: { kind: "settings", page: "preferences" } }]);
});

it.each([
	[undefined, undefined, "dark", "compact"],
	["light", undefined, "light", "compact"],
	[undefined, false, "dark", "normal"],
	["light", false, "light", "normal"],
	["dark", true, "dark", "compact"],
] as const)("hydrates theme %s and Compact %s per host", (theme, compact, expected, density) => {
	const { port } = device();
	const entries = Object.entries({ theme, compact }).filter(([, v]) => v !== undefined)
		.map(([key, value]) => [JSON.stringify(["", null, null, null, null, key]), value]);
	const initial = JSON.stringify({ v: 1, handle: lab.handle, entries });
	const home = <Fixture port={port} initial={initial} />;
	const app = render(home);
	expect(document.documentElement.dataset).toMatchObject({ theme: expected, density });
	app.rerender(<Fixture port={port} host={{ ...lab, handle: "other" }} initial={initial} />);
	expect(document.documentElement.dataset).toMatchObject({ theme: "dark", density: "compact" });
	app.rerender(home);
	expect(document.documentElement.dataset).toMatchObject({ theme: expected, density });
});

it("distinguishes unknown, partial, other-project and clear counts without moving an open task", () => {
	resize(351);
	const { port, saved } = device();
	const renderCount = (attentionCount?: number, otherCount?: number, incomplete?: boolean) =>
		<Workspace port={port} handle={lab.handle}>
			<Shell host={lab} project={{ id: "atlas", label: "Atlas" }} {...{ attentionCount, otherCount, incomplete }}
				screens={{
					Tasks: { list: nav => <button onClick={() => nav.open({ kind: "settings", page: "preferences" })}>Open</button>,
						detail: () => <p>Still here</p> },
					Inbox: { list: () => <p>Inbox root</p> },
				}} />
		</Workspace>;
	const app = render(renderCount());
	expect(button("Menu")).toHaveTextContent("?");
	fireEvent.click(button("Open"));
	const prior = saved();
	app.rerender(renderCount(0, 0, true));
	expect(button("Menu")).toHaveTextContent("?");
	header("Menu");
	expect(button(/Inbox · count unavailable/)).not.toHaveTextContent("0");
	app.rerender(renderCount(0, 3));
	expect(button("Menu")).toHaveTextContent("•");
	expect(button(/Inbox · 3 open in other projects/)).not.toHaveTextContent("0");
	app.rerender(renderCount(0, 0));
	expect(button("Menu")).toHaveTextContent(/^$/);
	expect(button(/Inbox · 0 open in Atlas/)).toHaveTextContent(/^Inbox$/);
	back();
	expect(screen.getByText("Still here")).toBeVisible();
	expect(saved()).toEqual(prior);
});

it("keeps the first manual scroll when a wider pane clamps it before resize observation", async () => {
	const { port } = device();
	let wide = false;
	vi.spyOn(Element.prototype, "clientWidth", "get").mockImplementation(() => wide ? 692 : 351);
	vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(300);
	vi.spyOn(Element.prototype, "scrollHeight", "get").mockImplementation(() => wide ? 500 : 1000);
	vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
		const height = wide ? 50 : 100;
		const top = Number(this.dataset.anchor ?? 0) * height - (this.dataset.anchor ? this.closest(".reading")!.scrollTop : 0);
		return { top, bottom: top + height } as DOMRect;
	});
	const view = () => <Workspace port={port} handle={lab.handle}>
		<ReadingPane label="Report" scope={{ project: "atlas", instance: "one", form: "preview" }}>
			{Array.from({ length: 10 }, (_, i) => <div key={i} data-anchor={i}>{i}</div>)}
		</ReadingPane>
	</Workspace>;
	render(view());
	const pane = screen.getByRole("region", { name: "Report" });
	pane.scrollTop = 650;
	fireEvent.scroll(pane);
	wide = true;
	pane.scrollTop = 200;
	fireEvent.scroll(pane);
	wide = false;
	// Trigger the pane's reflow observer without remounting it.
	await act(async () => { pane.firstElementChild!.lastElementChild!.textContent = "Last"; });
	expect(pane.scrollTop).toBe(650);
});

function renderConversation(size: { chat: number; reply: number; work: number }, scrollHeight = 1202) {
	vi.spyOn(Element.prototype, "clientHeight", "get").mockImplementation(function (this: Element) {
		if (this.classList.contains("chat-work")) return size.work;
		if (this.classList.contains("reply")) return size.reply;
		return size.chat - size.reply - size.work;
	});
	vi.spyOn(Element.prototype, "scrollHeight", "get").mockReturnValue(scrollHeight);
	const { port } = device();
	render(<Workspace port={port} handle={lab.handle}>
		<div className="chat">
			<ReadingPane follow label="Conversation" scope={{ project: "atlas", instance: "one", form: "chat" }}>
				<div data-anchor="first">First message</div>
			</ReadingPane>
			<div className="chat-work" />
			<section className="reply" />
		</div>
	</Workspace>);
	return screen.getByRole("region", { name: "Conversation" });
}

it.each([
	{ change: "the hinge clears before the reply grows", chat: 346, work: 0, replyGrowth: 24, workGrowth: 0 },
	{ change: "Writing moves inline before the reply grows", chat: 403, work: 33, replyGrowth: 24, workGrowth: 0 },
	{ change: "the hinge clears before Writing moves below chat", chat: 346, work: 0, replyGrowth: 0, workGrowth: 33 },
	{ change: "a short transcript temporarily fits", chat: 346, work: 0, replyGrowth: 24, workGrowth: 0, transcript: 330 },
	{ change: "both rows consume all the space released by the hinge", chat: 346, work: 0, replyGrowth: 24, workGrowth: 33 },
])("keeps following when $change", async ({ chat, work, replyGrowth, workGrowth, transcript }) => {
	const size = { chat, work, reply: 60 };
	const pane = renderConversation(size, transcript);
	const bottom = () => Math.max(0, pane.scrollHeight - pane.clientHeight);
	let scrollTop = bottom();
	Object.defineProperty(pane, "scrollTop", {
		get: () => scrollTop,
		set: value => { scrollTop = Math.max(0, Math.min(value, bottom())); },
	});
	// Chromium clamps to the bottom of the taller pane. The reply or
	// Writing row then takes space before the scroll event arrives.
	size.chat = 403;
	size.work = 0;
	pane.scrollTop = scrollTop;
	size.reply += replyGrowth;
	size.work += workGrowth;
	fireEvent.scroll(pane);
	expect(pane.scrollTop).toBe(bottom());
	Object.defineProperty(pane, "scrollHeight", { value: pane.scrollHeight + 48 });
	await act(async () => { pane.firstElementChild!.append("Next message"); });
	expect(pane.scrollTop).toBe(bottom());
	expect(screen.queryByRole("button", { name: "Jump to latest" })).toBeNull();
});

it.each([
	[400, 300, 0],
	[880, 845, 24],
	[900, 845, 33],
])("keeps a history scroll from %i to %i when Writing moves inline", async (from, to, replyGrowth) => {
	const size = { chat: 403, work: 33, reply: 60 };
	const pane = renderConversation(size);
	pane.scrollTop = from;
	fireEvent.scroll(pane);
	// The indicator releases 33px. Even before the reply grows, the
	// browser could only clamp to 859, never to the reader's new position.
	size.work = 0;
	size.reply += replyGrowth;
	pane.scrollTop = to;
	fireEvent.scroll(pane);
	expect(pane.scrollTop).toBe(to);
	await act(async () => { pane.firstElementChild!.firstElementChild!.textContent = "Updated"; });
	expect(pane.scrollTop).toBe(to);
	expect(button("Jump to latest")).toBeVisible();
});

it("accepts an immediate history scroll when only the reply shrinks before resize observation", async () => {
	const size = { chat: 510, work: 0, reply: 210 };
	const pane = renderConversation(size, 1200);
	// A shorter reply gives the transcript room. The reader scrolls farther
	// than the new bottom before ResizeObserver delivers that size change.
	size.reply = 60;
	pane.scrollTop = 0;
	fireEvent.scroll(pane);
	expect(pane.scrollTop).toBe(0);
	expect(button("Jump to latest")).toBeVisible();

	// An enlarged pane can temporarily reach the saved anchor at the
	// live edge. Hide the arrow there without forgetting the anchor.
	pane.scrollTop = 150;
	fireEvent.scroll(pane);
	size.chat = 1110;
	await act(async () => { pane.firstElementChild!.firstElementChild!.textContent = "Updated"; });
	expect(screen.queryByRole("button", { name: "Jump to latest" })).toBeNull();
	size.chat = 360;
	await act(async () => { pane.firstElementChild!.firstElementChild!.textContent = "Updated again"; });
	expect(button("Jump to latest")).toBeVisible();
});
