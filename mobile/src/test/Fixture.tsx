import { Settings } from "../Destination";
import { useState } from "react";
import logo from "../../../frontend/assets/ao-logo.svg";
import { ImageViewer } from "../ImageViewer";
import { GitMergeIcon, FileTextIcon, ChevronIcon } from "../../../packages/product-ui/src/icons";
import { Shell, type Detail, type Navigation } from "../Shell";
import { ScreenHeader, Views } from "../Header";
import { Feedback, Sheet } from "../Surface";
import { DraftField, ReadingPane, useDraft, useView, Workspace } from "../Workspace";
import type { NativePort } from "../bridge";
import type { Host } from "../hosts";
import { useWindow } from "../window";
import "./fixture.css";

export const lab: Host = { label: "Linux lab", status: "ONLINE", address: "https://lab.invalid", handle: "a".repeat(36) };
const project = { id: "trail", label: "Trail Atlas" };
const scope = { project: project.id };
const tasks = ["Compare tile providers", "Retry interrupted downloads", "Tune map contrast", "Validate trail licences"];
const notes = [
	"Both providers cover the coast at street level. The inland route has gaps at high zoom.",
	"Store the route index first so a partial download still has a useful overview.",
	"Switching providers changes the attribution. Keep the credit visible in offline mode.",
	"The sample route fits the current budget. Check storage again before adding satellite tiles.",
];
type Task = Extract<Detail, { kind: "task" }>;

function Tasks({ nav }: { nav: Navigation }) {
	const [filter, set] = useView(scope, "filter", "");
	const [refreshes, count] = useState(0);
	const [image, show] = useState<HTMLImageElement>();
	return <ReadingPane label="Task list" refresh={() => count(n => n + 1)} scope={{ ...scope, form: "tasks" }}>
		<ScreenHeader title="Tasks" search={{ scope, label: "Search tasks", value: filter, change: set }} />
		{tasks.map((title, i) => title.toLowerCase().includes(filter.toLowerCase()) &&
			<button className="fixture-row" data-anchor={i} key={title} aria-pressed={nav.route.detail?.kind === "task" && nav.route.detail.instance === String(i)}
				onClick={() => nav.open({ kind: "task", sessionId: String(i), instance: String(i), tab: "Chat", agent: "lead", version: "2" })}>
				<span>{title}<small className={i === 3 ? "merged" : undefined}>{["Needs you · Planning", "Working · Implementation", "In review", "Merged"][i]}</small></span>
				<ChevronIcon direction="right" />
			</button>)}
		{!tasks.some(t => t.toLowerCase().includes(filter.toLowerCase())) && <Feedback state="empty">No matches</Feedback>}
		<button className="ghost" data-refreshes={refreshes} onClick={() => {
			const preview = new Image();
			preview.className = "page-image";
			preview.src = logo;
			show(preview);
		}}>Open fixture image</button>
		{image && <ImageViewer image={image} name="Fixture image" close={() => show(undefined)} />}
	</ReadingPane>;
}

function Chat({ task, update = false }: { task: Task; update?: boolean }) {
	const chat = { ...scope, instance: task.instance, agent: task.agent, form: "chat" };
	return <>
		<ReadingPane scope={chat} label="Conversation">
			{update && <p data-anchor="earlier">Earlier messages loaded</p>}
			{Array.from({ length: 22 }, (_, i) => <article key={i} data-anchor={"turn-" + i}>
				<small>Lead · {i + 1}</small>
				<p>{notes[i % notes.length]}</p>
			</article>)}
		</ReadingPane>
		<DraftField scope={chat} label="Reply to lead" />
	</>;
}

function TaskDetail({ task, nav, update }: { task: Task; nav: Navigation; update?: boolean }) {
	const size = useWindow();
	return <>
		<ScreenHeader title={tasks[Number(task.instance)]} state={(nav.foldedReply ? "Chat" : task.tab) + " · Planning · Task " + (Number(task.instance) + 14)}>
		<Views label="Task view" tabs={["Chat", "Changes", "Results"] as const} current={task.tab}
			select={tab => {
				if (tab === task.tab) return;
				if (task.tab === "Chat") nav.open({ ...task, tab });
				else nav.replace({ ...task, tab });
			}} /></ScreenHeader>
		{task.tab === "Chat" ? <Chat task={task} update={update} /> :
			<ReadingPane label="Evidence" scope={{ ...scope, instance: task.instance, version: task.version, form: task.tab }}>
				{(size.split || nav.route.compare) && <button className="ghost" onClick={nav.compare}>
					{nav.route.compare ? "Close chat" : "Beside chat"}</button>}
				{task.tab === "Changes" ? <div className="merged bar"><GitMergeIcon />Merged</div> : <>
					<h2>Offline map coverage</h2>
					<button className="secondary" onClick={() => nav.replace({ ...task, version: task.version === "2" ? "1" : "2" })}>
						<FileTextIcon />coverage.md · v{task.version}
					</button>
					{notes.map((text, i) => <article data-anchor={i} key={text}>
						<strong>{["Route coverage", "Download order", "Attribution", "Storage"][i]}</strong><p>{text}</p>
					</article>)}
				</>}
			</ReadingPane>}
	</>;
}

function QueueItem({ item }: { item: Extract<Detail, { kind: "item" }> }) {
	const editor = { ...scope, form: "brief", instance: item.item, version: item.revision };
	const [open, setOpen] = useView(editor, "open", false);
	const original = "Resume a partial route download after the phone reconnects.";
	const [draft, setDraft] = useDraft(editor, original);
	return <ReadingPane scope={editor} label="Work item">
		<ScreenHeader title="Work item" /><small>Maps · Draft</small>
		<h2>{tasks[1]}</h2>
		<article>{original}</article>
		<button onClick={() => setOpen(true)}>Edit brief</button>
		{open && <Sheet title="Edit work item" dirty={draft.text !== original} close={() => setOpen(false)}
			discard={() => setDraft(undefined)}>
			<h2>{tasks[1]}</h2>
			<DraftField scope={editor} original={original} label="Brief" />
		</Sheet>}
	</ReadingPane>;
}

// The Pixel AVD has no hardware hinge. Supply just the numeric geometry
// reported by Kotlin, then let UI Automator check pane bounds.
function bookPosture() {
	const center = window.innerWidth * window.devicePixelRatio / 2;
	window.aoWindow = { scale: 1, ime: false, hinge: { vertical: true, start: center - 40, end: center + 40 } };
	window.dispatchEvent(new Event("ao-window"));
}

export function Fixture({ port, host = lab, initial, update }: {
	port: NativePort; host?: Host; initial?: string; update?: boolean;
}) {
	return <Workspace port={port} handle={host.handle} initial={initial}>
		<Shell host={host} project={project}
			tools={nav => <>
				<button className="ghost" onClick={bookPosture}>Test separating fold</button>
				<button className="ghost" onClick={() => nav.open({ kind: "settings", page: "preferences" })}>Settings</button>
			</>} screens={{
			Inbox: { list: () => <><ScreenHeader title="Inbox" /><Feedback state="empty">No decisions waiting</Feedback></> },
			Tasks: {
				list: nav => <Tasks nav={nav} />,
				detail: (task, nav) => task.kind === "settings" ? <Settings project={project.id} host={host} manage={() => {}} /> : task.kind === "task" && <TaskDetail task={task} nav={nav} update={update} />,
				beside: task => task.kind === "task" && <><h2 className="fixture-title">Chat</h2><Chat task={task} update={update} /></>,
			},
			Queue: {
				list: nav => <div className="fixture-title"><ScreenHeader title="Queue" /><small>Maps · 1 draft</small>
					<button className="fixture-row" onClick={() => nav.open({ kind: "item", item: "42", revision: "7" })}>
						{tasks[1]}<ChevronIcon direction="right" />
					</button></div>,
				detail: item => item.kind === "item" && <QueueItem item={item} />,
			},
		}} />
	</Workspace>;
}
