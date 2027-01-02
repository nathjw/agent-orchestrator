import { Connection, connectionProgress } from "./Header";
import { Bot, CalendarClock, Monitor, Expand, Layers, ListChecks, SlidersHorizontal, UserRoundCheck, Workflow } from "lucide-react";
import { Pull } from "./Pull";
import { DelayedNotice, TaskWarning } from "./Status";
import { useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { CheckIcon, ChevronIcon, MoreHorizontalIcon } from "../../packages/product-ui/src/icons";
import { Sheet } from "./Surface";
import { useWindow } from "./window";
import type { FieldIssue } from "./workSettings";
import "./brief-editor.css";

export interface SettingSection {
	icon?: typeof Bot;
	name: NonNullable<FieldIssue["section"]>;
	summary: string;
	detail: ReactNode;
	fields: ReactNode | ((open: (name: SettingSection["name"]) => void) => ReactNode);
	inline?: ReactNode;
	page?: (close: () => void) => ReactNode;
}

const sectionIcons = { "Work items": ListChecks, "Run context": Layers, Trigger: CalendarClock, Schedule: CalendarClock, Workspace: Monitor, Lane: Layers, Task: Workflow, Agent: Bot, Prerequisites: ListChecks, Reviewers: UserRoundCheck };

interface Props {
	refresh: () => unknown;
	title: string;
	subtitle: ReactNode;
	progress?: string;
	label: string;
	close: () => void;
	heading: ReactNode;
	brief: ReactNode;
	attachments: ReactNode;
	sections: SettingSection[];
	settingsSummary?: string;
	settingsTitle?: string;
	initialSection?: SettingSection["name"];
	taskType?: string;
	issue?: FieldIssue;
	notices: ReactNode;
	actions: ReactNode;
	more: (close: () => void) => ReactNode;
	disabled: boolean;
	edited: () => void;
	children: ReactNode | ((fix: (issue: FieldIssue) => void) => ReactNode);
}

// Keep the writing controls in place. Only the summaries participate in
// the adaptive split. A single modal owns the actual settings at every size.
export function BriefEditor({ refresh, title, subtitle, progress, label, close, heading, brief, attachments, sections, settingsSummary, settingsTitle, initialSection, taskType, issue,
	notices, actions, more, disabled, edited, children }: Props) {
	const size = useWindow();
	// The editor is modal. Give its header and body ownership of connection
	// feedback so the only Reconnect action stays reachable while writing.
	const { phase, banner, setEditor } = useContext(Connection);
	useLayoutEffect(() => {
		setEditor?.(true);
		return () => setEditor?.(false);
	}, [setEditor]);
	const [focused, focus] = useState(false);
	const [menu, show] = useState(false);
	const [settings, configure] = useState<SettingSection["name"] | "">();
	// The draft store can mount the editor before React commits the selected row.
	useLayoutEffect(() => configure(initialSection), [initialSection]);
	const section = settingsTitle && settings ? sections.find(s => s.name === settings ||
		(s.name === "Trigger" || s.name === "Schedule") && (settings === "Trigger" || settings === "Schedule")) : undefined;
	const closeSetting = () => configure(undefined);
	const requested = useRef<FieldIssue>(undefined);
	const pane = useRef<HTMLDivElement>(null);
	const fields = useRef<HTMLDivElement>(null);
	const opener = useRef<HTMLButtonElement>(null);
	const wasOpen = useRef(false);
	const split = !taskType && size.split && !size.separated && !size.ime && !size.short && size.scale <= 1.15;
	const compact = size.short || size.ime;
	const fix = (problem: FieldIssue) => {
		if (problem.section) {
			requested.current = problem;
			configure(problem.section);
			return;
		}
		const control = pane.current?.querySelector<HTMLElement>(problem.field === "Attachments" ?
			".attachments > button" : ".draft textarea");
		control?.focus();
		control?.scrollIntoView?.({ block: "nearest" });
	};
	const toggle = () => {
		focus(!focused);
		pane.current?.querySelector<HTMLTextAreaElement>(".draft textarea")?.focus({ preventScroll: true });
	};
	useLayoutEffect(() => {
		// Resizing can remove the summary that opened the sheet.
		if (wasOpen.current && settings === undefined && document.activeElement === document.body)
			opener.current?.focus();
		wasOpen.current = settings !== undefined;
		if (!settings || !fields.current || section && !requested.current) return;
		const area = fields.current;
		const problem = requested.current ?? issue;
		requested.current = undefined;
		const target = settings === problem?.section && problem?.field ?
			Array.from(area.querySelectorAll<HTMLElement>("[data-anchor]")).find(el => el.dataset.anchor === problem.field) : undefined;
		const input = target?.querySelector<HTMLElement>("input:enabled, select:enabled, button:enabled") ??
			area.querySelector<HTMLElement>("select:enabled, input:enabled, button:enabled, [tabindex]");
		// A tap can keep focus on the disclosure. Keyboard and validation jumps enter the field.
		if (target || !area.previousElementSibling?.matches(":focus:not(:focus-visible)"))
			input?.focus({ preventScroll: true });
		// Keep the active heading in view unless jumping to a validation error.
		(target ?? area.parentElement)?.scrollIntoView?.({ block: target || size.width < 541 ? "start" : "nearest" });
		input?.scrollIntoView?.({ block: "nearest" });
	}, [settings]);
	useLayoutEffect(() => {
		const active = document.activeElement;
		if (active && (fields.current?.contains(active) || pane.current?.contains(active)))
			active.scrollIntoView?.({ block: "nearest" });
	}, [size, focused]);
	const summaryRow = (sheet: boolean, { name, icon, summary, detail, inline, fields: controls }: SettingSection) => {
		const Icon = icon ?? sectionIcons[name];
		const content = typeof controls === "function" ? controls(configure) : controls;
		// An optional source catalog may finish loading while Schedule is open.
		const open = sheet && (settings === name || (name === "Trigger" || name === "Schedule") &&
			(settings === "Trigger" || settings === "Schedule"));
		return <div key={name}>
			<button type="button" className="ghost setting-summary" disabled={disabled} aria-expanded={sheet ? open : undefined}
				onMouseDown={event => {
					if (settingsTitle && document.activeElement instanceof HTMLTextAreaElement) event.preventDefault();
				}} onClick={() => configure(open ? "" : name)}>
				<Icon aria-hidden="true" />
				<span>{name === "Lane" && <span className="sr-only">Lane · </span>}{summary}<small>{detail}</small>
					{(sheet || !settingsSummary) && !(open && (name === "Schedule" || name === "Trigger" || name === "Run context" || name === "Work items")) && issue?.section === name && <small role="alert">{issue.message}</small>}</span>
				<ChevronIcon direction={open ? "down" : "right"} />
			</button>
			{!sheet && inline}
			{open && <div className="setting-fields" ref={fields}>{content}</div>}
		</div>;
	};
	const summaries = (sheet: boolean) => {
		const boundary = sections.findIndex(s => s.name === "Prerequisites" || s.name === "Reviewers");
		const groups = boundary > 0 ? [sections.slice(0, boundary), sections.slice(boundary)] : [sections];
		return groups.map(group => <div className="setting-group" key={group[0]?.name}>
			{group.map(section => summaryRow(sheet, section))}
		</div>);
	};
	const target = issue?.section ?? issue?.field;
	const message = issue && (taskType ? <TaskWarning>{issue.message}</TaskWarning> :
		target ? <span role="alert">{issue.message}</span> : <p role="alert">{issue.message}</p>);
	const warning = issue && target ? <button className="ghost fix-setting" aria-label={"Fix " + target + " · " + issue.message}
		disabled={disabled} onClick={() => fix(issue)}>
		{message}<ChevronIcon direction="right" />
	</button> : message;
	return <Sheet panel="editor" title={focused ? "Brief" : title}
		subtitle={subtitle} progress={settings === undefined ? connectionProgress(phase, progress) : undefined} guardEdits={!focused}
		close={focused ? toggle : close} done={focused} actions={!focused && !taskType && actions} tools={!focused && <>
			{!taskType && <button className="ghost" aria-label="Expand brief" onClick={toggle}>
				<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round">
					<path d="M14 4h6v6m0-6-7 7M10 20H4v-6m0 6 7-7" />
				</svg>
			</button>}
			<button className="ghost" aria-label="More" onClick={() => show(true)}><MoreHorizontalIcon /></button>
		</>}>
		{banner}
		<div ref={pane} role="region" aria-label={label} className={"brief-editor" + (focused ? " focused" : compact ? " compact" : "")}>
			<fieldset disabled={disabled} onChangeCapture={edited}>
				<div className="brief-title" hidden={focused}>{heading}</div>
				<div className={split && !focused ? "writing-area split" : "writing-area"}>
					<div className="writing-column">
						{brief}
						<div hidden={focused} className={taskType ? "brief-files launch-files" : settingsTitle ? "editor-summaries" : "brief-files"}>
							{attachments}
							{settingsTitle ? (compact ? <button className="ghost" ref={opener} aria-label="Settings" aria-description={settingsSummary}
								onMouseDown={event => event.preventDefault()} onClick={() => configure("")}>
								<SlidersHorizontal />{settingsSummary}
							</button> : !split && <><strong>Run settings</strong>{summaries(false)}</>) : taskType ? <>
								<button type="button" className="ghost" ref={opener} aria-label={"Settings · " + taskType}
									aria-description={settingsSummary} aria-haspopup="dialog"
									onMouseDown={event => {
										// Let Sheet restore a typing target on touch. Tab still focuses the opener.
										if (document.activeElement instanceof HTMLTextAreaElement) event.preventDefault();
									}}
									onClick={() => configure("Task")}>
									<span>{taskType}</span><SlidersHorizontal aria-hidden="true" />
								</button>
								{actions}
							</> : <button className="ghost" ref={opener} aria-label="Settings" aria-description={settingsSummary}
								onClick={() => configure(settingsSummary ? "Task" : "")}>
								{settingsSummary && !split ? <span>Settings<small>{settingsSummary}</small></span> : "Settings"}
							</button>}
						</div>
					</div>
					{split && !focused && <aside aria-label="Execution settings"><small>{settingsTitle ? "Run settings" : "Execution"}</small>{summaries(false)}</aside>}
				</div>
			</fieldset>
			{!focused && settings === undefined && <Pull name="settings" read={refresh} />}
		</div>
		<div className="editor-notices" hidden={focused}>
			{notices}
			{taskType && issue ? <DelayedNotice key={issue.message}>{warning}</DelayedNotice> : warning}
		</div>
		{menu && <Sheet panel="options" title="More" close={() => show(false)}>
			<div className="panel-list">
				{taskType && <button className="ghost" onClick={() => { show(false); toggle(); }}><Expand />Expand brief</button>}
				{more(() => show(false))}
			</div>
		</Sheet>}
		{section ? section.page ? section.page(closeSetting) :
			<Sheet back key={section.name} title={section.name === "Agent" ? "Agent & permissions" : section.name}
				subtitle={subtitle} progress={connectionProgress(phase, progress)}
				close={closeSetting} actions={<button onClick={closeSetting}><CheckIcon />Done</button>}>
				<div className="brief-settings"><div className="setting-fields direct-fields" ref={fields}>
					{typeof section.fields === "function" ? section.fields(configure) : section.fields}
				</div></div>
				<Pull name="settings" read={refresh} />
			</Sheet> :
			settings !== undefined && <Sheet title={settingsTitle ?? "Settings"} subtitle={settingsTitle && subtitle} progress={connectionProgress(phase, progress)}
			closeIcon={taskType || settingsTitle ? <CheckIcon /> : undefined} close={() => configure(undefined)}>
			<div className="brief-settings">{summaries(true)}</div>
			<Pull name="settings" read={refresh} />
		</Sheet>}
		{typeof children === "function" ? children(fix) : children}
	</Sheet>;
}
