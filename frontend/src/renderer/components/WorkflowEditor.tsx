import { draftOutputs } from "../lib/workflow-outputs";
import { WorkflowTry } from "./WorkflowTry";
import { useMemo, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useBackNavigation } from "../lib/back-navigation";
import { useWorkflowEditor, type EditorProps } from "../hooks/useWorkflowEditor";
import { definitionProblem, explain, lineOf, technical, type Repair } from "../lib/workflow-diagnostics";
import { previousLink } from "../lib/workflow-repair";
import { wireIssues } from "../lib/workflow-composition";
import { visualNodeLimit, workflowGraph } from "../lib/workflow-graph";
import { projection } from "../lib/workflow-session";
import { Input } from "./ui/input";
import { Button } from "./ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogTitle, DialogTrigger } from "./ui/dialog";
import { Code2, Copy, PanelLeft, Undo2, Workflow, X } from "./app-icons";
import { WorkflowCanvas } from "./WorkflowCanvas";
import { newViewports } from "./useWorkflowViewport";
import { WorkflowPreview } from "./WorkflowPreview";
import { familyOf, versionOf, workflowName } from "../lib/workflow-definitions";
import { WorkflowDetails } from "./WorkflowDetails";
import { WorkflowSource } from "./WorkflowSource";

export function WorkflowEditor(props: EditorProps & { breadcrumb?: ReactNode; destination?: string }) {
	const editor = useWorkflowEditor(props);
	const { session, readOnly, writing, reading, preview, failure, conflict } = editor;
	const { definition: draft, yaml, lastParsed } = session;
	const doc = useMemo(() => projection(draft.document), [draft.document]);
	const graph = useMemo(() => {
		const g = doc && workflowGraph(doc, props.catalogue.contracts, props.catalogue.templates);
		return g && doc ? wireIssues(g, props.catalogue, doc) : undefined;
	}, [doc, props.catalogue]);
	const hostIssue = editor.issue && graph && doc && explain(editor.issue, doc, graph, props.catalogue);
	const repairs: Repair[] = graph ? [...graph.nodes.values()].flatMap(node =>
		node.repairs.map(r => ({ ...r, path: node.path }))) : [];
	if (doc && draftOutputs(doc, props.catalogue, graph).invalid) repairs.unshift({
		path: "$.inputs", section: "outputs", field: "Present for acceptance",
		message: "The selected file is unavailable. Check Outputs.",
	});
	if (hostIssue) {
		const index = repairs.findIndex(r => r.path === hostIssue.path && r.field === hostIssue.field && r.section === hostIssue.section);
		if (index >= 0) repairs.splice(index, 1);
		repairs.unshift(hostIssue);
	}
	const [cursor, setCursor] = useState(0);
	useLayoutEffect(() => setCursor(0), [graph, failure]);
	const problem = repairs[cursor] ?? repairs[0];
	const subject = problem?.section === "outputs" ? "Outputs" : problem?.path && graph?.nodes.get(problem.path)?.title;
	const summary = problem && subject && !problem.message.includes(subject) ? subject + " · " + problem.message : problem?.message;
	const selected = graph?.nodes.get(session.selection);
	const prior = useMemo(() => doc && graph && selected && !readOnly ?
		previousLink(selected, doc, graph, session.past.at(-1)?.definition, props.catalogue) ??
		previousLink(selected, doc, graph, editor.original, props.catalogue) : undefined,
		[doc, graph, selected, readOnly, session.past, props.catalogue, editor.original]);
	const [jump, setJump] = useState<{ path: string; field?: string; agent?: string; section?: string; source?: string } | undefined>(() =>
		!session.saved && session.selection !== "$" ? { path: session.selection } : undefined);
	function locate(path: string, field?: string, agent?: string, section?: string) {
		setHidden(preview);
		editor.mode(false);
		editor.select(path);
		setJump({ path, field, agent, section, source: draft.source });
	}
	const oversized = !!doc && !graph;
	const views = useMemo(newViewports, [session.localId]);
	const preference = "ao.thin.workflow-view.v1." + JSON.stringify([props.hostId, props.projectId]);
	const [focus, setFocus] = useState(() => {
		try { return localStorage.getItem(preference) === "focus"; } catch { return false; }
	});
	function visual(next: boolean) {
		setFocus(next);
		try { localStorage.setItem(preference, next ? "focus" : "canvas"); } catch { /* Session only. */ }
		editor.mode(false);
	}
	const publishing = writing === "publish";
	const [confirmation, setConfirmation] = useState<typeof preview>();
	const [hidden, setHidden] = useState<typeof preview>();
	const [duplicate, setDuplicate] = useState<string>();
	const copy = useRef<HTMLButtonElement>(null);
	const validate = useRef<HTMLButtonElement>(null);
	const previewOpen = !!preview && preview !== hidden;
	function dismissPreview() {
		setHidden(preview);
		validate.current?.focus();
	}
	useBackNavigation(previewOpen, dismissPreview, 83);
	const previous = useRef(session.localId);
	useLayoutEffect(() => {
		if (previous.current !== session.localId) (readOnly ? copy.current : validate.current)?.focus();
		previous.current = session.localId;
	}, [session.localId, readOnly]);
	const status = writing ? publishing ? "Publishing…" : "Saving…" : conflict ? "Conflicted" :
		readOnly ? session.example ? "Example · Read-only" : "Published · Read-only" :
		editor.unsaved ? "Unsaved" : "Draft saved";
	const family = !session.example && props.catalogue.definitions.find(d => familyOf(d.ref) === familyOf(draft.ref))?.family;
	const archived = family && family.archived;
	const detailsConflict = !!family && !!draft.initialDetails;
	const invalidDetails = detailsConflict || (draft.initialDetails && !draft.initialDetails.name.trim());
	const project = readOnly && !session.example && !draft.ref.startsWith("ao.");
	const version = versionOf(draft.ref);
	const name = workflowName(draft.ref, { ...draft, family: family || undefined });
	const destination = duplicate === undefined ? "" : editor.suggestId(duplicate);
	const invalidTarget = invalidDetails || editor.localConflict || editor.retired || !version || draft.ref.startsWith("ao.");
	const canSave = !writing && !editor.localConflict && (!draft.document || (!invalidTarget && !conflict));
	const canPublish = !archived && !invalidTarget && preview && !preview.issues?.length && !writing && !conflict;
	const view = yaml || !doc || !graph;

	return (
		<section aria-label="Workflow editor" className="@container flex min-h-0 min-w-0 flex-1 flex-col text-sm [overflow-wrap:anywhere]"
			onBlurCapture={editor.endTyping}
			onKeyDown={(event) => {
				if (previewOpen && event.key === "Escape" && !event.defaultPrevented && !event.nativeEvent.isComposing) {
					event.stopPropagation();
					dismissPreview();
					return;
				}
				if (readOnly || writing || event.defaultPrevented || event.nativeEvent.isComposing ||
					!(event.ctrlKey || event.metaKey) || event.altKey ||
					(event.target as HTMLElement).closest("input:not([type=radio]),textarea,select,[contenteditable]")) return;
				const key = event.key.toLowerCase();
				if (key !== "z" && key !== "y") return;
				event.preventDefault();
				editor.history(event.shiftKey || key === "y");
			}}>
			<header className="flex max-h-[50%] shrink-0 flex-col overflow-auto border-b border-border">
				<div className="flex min-h-13 @max-2xl:min-h-10 @max-2xl:py-1 shrink-0 flex-wrap items-center gap-2 border-b border-border px-3 py-2">
					{props.breadcrumb}
					<div className="min-w-32 flex-1">
						<div className="flex items-baseline gap-1.5">
							<strong className="truncate" title={name}>{name}</strong>
							{!!version && <span className="text-xs text-muted-foreground">v{version}</span>}
						</div>
						{project && !archived && editor.next && <p className="text-xs text-muted-foreground">
							{editor.historic ? "Restore" : "Edit"} as draft v{versionOf(editor.next)}
						</p>}
						{!readOnly && <p className="text-xs text-muted-foreground">
							{session.sourceRef && <>From {session.sourceRef} → </>}
							<span className="inline-block max-w-full">{doc ? "Publish as " : "Check YAML ID · "}{draft.ref || "No ID"}</span>
						</p>}
					</div>
					<WorkflowTry key={JSON.stringify([props.hostId, props.projectId, props.connection, session.localId])}
						scope={props} definition={draft.published ? props.catalogue.definitions.find(d => d.published && d.ref === draft.ref) ?? draft : draft}
						disabled={!!writing} repair={issue => {
							const target = issue && doc && graph && explain(issue, doc, graph, props.catalogue);
							if (target?.path) locate(target.path, target.field, target.agent, target.section);
							else editor.mode(true);
						}} />
					{readOnly ? <>
						{project && !archived && <>
							{editor.drafts.map(item => <Button key={item.localId ?? item.definition.ref} size="sm"
								disabled={editor.busy(item)} onClick={() => editor.resume(item)}>
								Resume v{versionOf(item.definition.ref)}{item.localId && !("saved" in item && item.saved) ? " · Local" : ""}
							</Button>)}
							{!editor.next ? <span className="text-xs">No higher version available.</span> :
								<Button size="sm" variant={editor.drafts.length ? "outline" : "primary"} disabled={!doc}
									title={"Create draft " + editor.next + " from " + draft.ref}
									onClick={() => editor.next && editor.create(editor.next)}>
									{editor.historic ? "Restore as new version" : editor.drafts.length ? "Start v" + versionOf(editor.next) + " from v" + version : "Edit workflow"}
								</Button>}
						</>}
						<Dialog open={duplicate !== undefined} onOpenChange={open => setDuplicate(open ?
							(project ? name.slice(0, 85) + " copy" : name.slice(0, 90)) : undefined)}>
							<DialogTrigger asChild><Button ref={copy} variant="outline" size="sm" disabled={!doc}><Copy />Duplicate as new</Button></DialogTrigger>
							<DialogContent className="workflow-page" onKeyDown={e => e.stopPropagation()}>
								<DialogTitle>Duplicate as new</DialogTitle>
								<DialogDescription className="[overflow-wrap:anywhere]">
									Copy the steps, exact calls and agent settings from {draft.ref}. This project copy starts its own history at v1.
								</DialogDescription>
								<label className="grid gap-1 text-sm">New workflow name
									<Input maxLength={90} value={duplicate ?? ""} onChange={e => setDuplicate(e.target.value)} />
								</label>
								<p className="text-sm [overflow-wrap:anywhere]">New draft · {destination}</p>
								<DialogFooter>
									<DialogClose asChild><Button variant="outline">Cancel</Button></DialogClose>
									<Button disabled={!duplicate?.trim()} onClick={() => {
										setDuplicate(undefined);
										editor.create(destination, duplicate);
									}}>Create draft</Button>
								</DialogFooter>
							</DialogContent>
						</Dialog>
					</>
					: (
						<Dialog open={confirmation === preview && !!canPublish} onOpenChange={(open) => setConfirmation(open ? preview : undefined)}>
							<DialogTrigger asChild><Button size="sm" disabled={!canPublish}>Publish</Button></DialogTrigger>
							<DialogContent className="workflow-page" onKeyDown={(e) => e.stopPropagation()}>
								<DialogTitle>Publish workflow?</DialogTitle>
								<DialogDescription className="[overflow-wrap:anywhere]">
									Publish {draft.ref} to {props.destination ?? props.projectId + " on " + props.hostId}?
									This version will be immutable. Existing callers keep their pinned versions.
									Publishing normalises YAML and removes comments. This will not start a task.
								</DialogDescription>
								<DialogFooter>
									<DialogClose asChild><Button variant="outline">Cancel</Button></DialogClose>
									<Button disabled={!canPublish} onClick={() => { setConfirmation(undefined); void editor.submit("publish"); }}>
										Publish version
									</Button>
								</DialogFooter>
							</DialogContent>
						</Dialog>
					)}
				</div>
				<div className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 px-3 py-2 @max-2xl:py-1">
					<div className="flex items-center rounded-lg bg-muted p-0.5">
						<Button size="sm" variant="quiet" aria-pressed={!view && !focus} disabled={!!writing || oversized}
							onClick={() => visual(false)}><Workflow />Canvas</Button>
						<Button size="sm" variant="quiet" aria-pressed={!view && focus} disabled={!!writing || oversized}
							onClick={() => visual(true)}><PanelLeft />Focus</Button>
						<Button size="sm" variant="quiet" aria-pressed={view} disabled={!!writing}
							onClick={() => editor.mode(true)}><Code2 />YAML</Button>
					</div>
					{!readOnly && <div className="flex">
						<Button variant="quiet" size="icon-sm" aria-label="Undo" title="Undo (Ctrl/⌘ Z)"
							disabled={!!writing || !session.past.length} onClick={() => editor.history(false)}><Undo2 /></Button>
						<Button variant="quiet" size="icon-sm" aria-label="Redo" title="Redo (Ctrl/⌘ Shift Z)"
							disabled={!!writing || !session.future.length} onClick={() => editor.history(true)}><Undo2 className="-scale-x-100" /></Button>
					</div>}
					<span role="status" className="ml-auto text-xs text-muted-foreground">{status}</span>
					<div className="flex flex-wrap gap-2 @max-2xl:ml-auto">
						{!readOnly && <Button size="sm" variant="outline" disabled={!canSave} onClick={() => editor.submit("draft")}>Save draft</Button>}
						<Button ref={validate} size="sm" variant="accent" aria-disabled={reading === "validate"} disabled={!!writing} onClick={() => reading !== "validate" && editor.submit("validate")}>
							{reading === "validate" ? "Validating…" : "Validate and preview"}
						</Button>
					</div>
				</div>
				<details className="px-3 pb-2 text-xs">
					<summary className="cursor-pointer text-muted-foreground">{readOnly ? "Exact ID · " + draft.ref : "Advanced · Workflow ID"}</summary>
					<input aria-label="Revision" value={draft.ref} placeholder="team.example@1"
						disabled={readOnly || !!writing} readOnly={view}
						className="mt-1 w-full max-w-md rounded border border-border bg-background px-2 py-1"
						onChange={event => doc && editor.edit({ ...doc, id: event.target.value })} />
					{!readOnly && <p>{view ? "Edit id in YAML." : "Change the exact ID only for an import or a different destination."}</p>}
				</details>
				{editor.moving && <p className="px-3 pb-2">Saving moves the draft from {editor.moving.ref} to {draft.ref}. Published versions stay unchanged.</p>}
				{editor.localConflict && <p role="alert" className="px-3 pb-2">Another local draft uses {draft.ref}. Choose a different ID.</p>}
				{editor.retired && <p role="alert" className="px-3 pb-2">This ID was permanently deleted. Choose another ID.</p>}
				{!readOnly && !version && <p role="alert" className="px-3 pb-2">Choose an ID such as team.build@1 with a version from 1 to 999999999.</p>}
				{archived && <p className="px-3 pb-2">Archived · Restore this workflow in the library before publishing.</p>}
				{!readOnly && (!family || detailsConflict) && props.catalogue.management && (
					<details className="px-3 pb-2" open={detailsConflict || undefined}>
						<summary className="cursor-pointer text-xs">Name and description · {workflowName(draft.ref, draft)}</summary>
						<div className={detailsConflict ? "grid max-w-4xl items-start gap-3 py-2 @3xl:grid-cols-2" : "max-w-md py-2"}>
							{detailsConflict && family && <div role="alert" className="grid justify-items-start gap-2 rounded-lg bg-muted p-3">
								<p>{familyOf(draft.ref)} already has shared details. Change the ID to keep your entries, or use these details.</p>
								<strong>{family.name || workflowName(draft.ref)}</strong>
								<p className="whitespace-pre-wrap">{family.description || "No description"}</p>
								<Button variant="outline" size="sm" disabled={!!writing}
									onClick={() => editor.update({ ...draft, initialDetails: undefined })}>Use existing details</Button>
							</div>}
							<WorkflowDetails value={draft.initialDetails ?? { name: workflowName(draft.ref), description: "" }}
								disabled={!!writing} change={initialDetails => editor.update({ ...draft, initialDetails })} />
						</div>
					</details>
				)}
				{oversized && <p className="px-3 pb-2">This draft exceeds the visual editor limit of {visualNodeLimit} steps and handlers. Edit it in YAML.</p>}
				{reading === "parse" && <p className="px-3 pb-2">Parsing YAML…</p>}
				{conflict && (
					<div className="flex shrink-0 flex-wrap items-center gap-2 bg-muted px-3 py-2">
						<p role="alert">{conflict} changed on the host. Your local edits stay in Drafts.</p>
						<Button size="sm" variant="outline" disabled={!!writing} onClick={editor.reload}>Reload host version</Button>
						{draft.initialDetails && doc ?
							<Button size="sm" disabled={!!writing} onClick={() => editor.freshVersion(editor.suggestId(name))}>
								Use {editor.suggestId(name)}
							</Button> : !editor.next ? <span>No higher version available.</span> : doc ?
							<Button size="sm" disabled={!!writing} onClick={() => editor.freshVersion()}>Use {editor.next}</Button> :
							<Button size="sm" disabled={!!writing} onClick={() => editor.submit("parse")}>Check YAML ID</Button>}
					</div>
				)}
				{!view && (!conflict || hostIssue) && (failure || problem) && <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-t border-border bg-muted/50 px-3 py-2 text-[13px]">
					<div className="min-w-40 flex-1">
						<p role="status">{failure && !hostIssue ? failure : summary}</p>
						{editor.detail && !cursor && <details className="text-xs text-muted-foreground"><summary>Technical details</summary>
							{editor.detail}
							{editor.issue && <pre className="whitespace-pre-wrap">{technical(JSON.stringify(editor.issue, null, 2))}</pre>}
						</details>}
					</div>
					{(!failure || hostIssue) && repairs.length > 1 && <button className="underline" onClick={() => setCursor((cursor + 1) % repairs.length)}>
						{cursor + 1} of {repairs.length} · Next
					</button>}
					{problem && (!failure || hostIssue) && (problem.yaml ?
						<Button size="sm" variant="outline" onClick={() => editor.mode(true)}>Show YAML</Button> :
						problem.path && <Button size="sm" variant="outline" onClick={() => locate(problem.path!, problem.field, problem.agent, problem.section)}>
							{readOnly || !problem.field ? "Show step" : "Fix here"}
						</Button>)}
				</div>}
				{!readOnly && draft.ref.startsWith("ao.") && <p className="px-3 pb-2 text-error">Choose a project revision outside the reserved ao. namespace.</p>}
			</header>
			<div className="flex min-h-0 flex-1 flex-col @3xl:flex-row">
				{view ? (
					<WorkflowSource views={views} source={draft.source} name={draft.ref} readOnly={readOnly || publishing} failure={hostIssue?.message || (editor.issue ? definitionProblem(editor.issue) : failure)} detail={editor.detail} problem={lineOf(editor.issue, draft.ref)}
						update={(source) => editor.update({ ...draft, source, document: undefined })}
						reset={!readOnly && !writing && lastParsed && lastParsed.source !== draft.source ?
							() => editor.update(lastParsed) : undefined} />
				) : (
					<WorkflowCanvas projectId={props.projectId} focusMode={focus} key={session.localId} hostId={props.hostId} catalogue={props.catalogue} doc={doc}
						draft={draft} readOnly={readOnly || publishing}
						previousLink={prior && { ...prior, pending: !!reading || !!writing || !!conflict,
							restore: () => void editor.restoreLink(prior.proposed, session.selection) }}
						edit={editor.edit} update={editor.update} select={editor.select} selection={session.selection}
						views={views} graph={graph} jump={jump?.source && jump.source !== draft.source ? undefined : jump} />
				)}
				{preview && previewOpen && (
					<aside aria-label="Validation preview" className="max-h-[48%] shrink-0 overflow-auto border-t border-border bg-surface p-3 @3xl:max-h-none @3xl:w-88 @3xl:border-t-0 @3xl:border-l">
						<div className="flex items-center justify-between">
							<strong>{preview.issues?.length ? "Check these settings" : "Validation passed"}</strong>
							<Button size="icon-sm" variant="quiet" aria-label="Close preview" onClick={dismissPreview}><X /></Button>
						</div>
						<WorkflowPreview catalogue={props.catalogue} graph={graph} locate={locate} preview={preview} original={editor.original} draft={draft} />
					</aside>
				)}
			</div>
		</section>
	);
}
