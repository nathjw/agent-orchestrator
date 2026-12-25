import { useMemo, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useBackNavigation } from "../lib/back-navigation";
import { useWorkflowEditor, type EditorProps } from "../hooks/useWorkflowEditor";
import { messageNode, wireIssues } from "../lib/workflow-composition";
import { visualNodeLimit, workflowGraph } from "../lib/workflow-graph";
import { projection } from "../lib/workflow-session";
import { Button } from "./ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogTitle, DialogTrigger } from "./ui/dialog";
import { Code2, Copy, PanelLeft, Undo2, Workflow, X } from "./app-icons";
import { WorkflowCanvas } from "./WorkflowCanvas";
import { newViewports } from "./useWorkflowViewport";
import { WorkflowPreview } from "./WorkflowPreview";
import { familyOf, workflowName } from "../lib/workflow-definitions";
import { WorkflowDetails } from "./WorkflowDetails";
import { WorkflowSource } from "./WorkflowSource";

export function WorkflowEditor(props: EditorProps & { breadcrumb?: ReactNode; destination?: string }) {
	const editor = useWorkflowEditor(props);
	const { session, readOnly, writing, reading, preview, failure, conflict } = editor;
	const { definition: draft, yaml, lastParsed } = session;
	const doc = useMemo(() => projection(draft.document), [draft.document]);
	const graph = useMemo(() => {
		const g = doc && workflowGraph(doc, props.catalogue.contracts);
		return g && doc ? wireIssues(g, props.catalogue, doc, failure) : undefined;
	}, [doc, props.catalogue, failure]);
	const failedStep = graph && messageNode(graph, failure, props.catalogue);
	const [jump, setJump] = useState<{ path: string }>();
	function locate(path: string) {
		setHidden(preview);
		editor.mode(false);
		editor.select(path);
		setJump({ path });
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
	const revision = useRef<HTMLInputElement>(null);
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
		if (previous.current !== session.localId) (readOnly ? copy.current : revision.current)?.focus();
		previous.current = session.localId;
	}, [session.localId, readOnly]);
	const status = writing ? publishing ? "Publishing…" : "Saving…" : conflict ? "Conflicted" :
		readOnly ? session.example ? "Example · Read-only" : "Published · Read-only" :
		editor.unsaved ? "Unsaved" : "Draft saved";
	const family = !session.example && props.catalogue.definitions.find(d => familyOf(d.ref) === familyOf(draft.ref))?.family;
	const archived = family && family.archived;
	const detailsConflict = !!family && !!draft.initialDetails;
	const invalidDetails = detailsConflict || (draft.initialDetails && !draft.initialDetails.name.trim());
	const canPublish = !archived && !invalidDetails && preview && !preview.issues?.length && !writing && !conflict && !draft.ref.startsWith("ao.");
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
					(event.target as HTMLElement).closest("input,textarea,select,[contenteditable]")) return;
				const key = event.key.toLowerCase();
				if (key !== "z" && key !== "y") return;
				event.preventDefault();
				editor.history(event.shiftKey || key === "y");
			}}>
			<header className="flex max-h-[50%] shrink-0 flex-col overflow-auto border-b border-border">
				<div className="flex min-h-13 @max-2xl:min-h-10 @max-2xl:py-1 shrink-0 flex-wrap items-center gap-2 border-b border-border px-3 py-2">
					{props.breadcrumb}
					<input aria-label="Revision" ref={revision} value={draft.ref}
						placeholder="team.example@1" title={draft.ref + (view ? " · Edit id in the YAML source" : " · Workflow ID and version")}
						disabled={readOnly || publishing} readOnly={view}
						className="min-w-28 flex-1 rounded border border-border bg-transparent px-2 py-1 font-semibold read-only:border-transparent"
						onChange={(event) => doc && editor.edit({ ...doc, id: event.target.value })} />
					{readOnly ? (
						<Button ref={copy} size="sm" disabled={!doc} onClick={editor.copy}><Copy />Make a copy</Button>
					) : (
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
						{!readOnly && <Button size="sm" variant="outline" disabled={!!writing || !!invalidDetails} onClick={() => editor.submit("draft")}>Save draft</Button>}
						<Button ref={validate} size="sm" variant="accent" aria-disabled={reading === "validate"} disabled={!!writing} onClick={() => reading !== "validate" && editor.submit("validate")}>
							{reading === "validate" ? "Validating…" : "Validate and preview"}
						</Button>
					</div>
				</div>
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
				{family && family.name && !detailsConflict && <p className="px-3 pb-2 text-xs">{family.name}</p>}
				{oversized && <p className="px-3 pb-2">This draft exceeds the visual editor limit of {visualNodeLimit} steps and handlers. Edit it in YAML.</p>}
				{reading === "parse" && <p className="px-3 pb-2">Parsing YAML…</p>}
				{conflict && (
					<div className="flex shrink-0 flex-wrap items-center gap-2 bg-muted px-3 py-2">
						<p>{conflict} changed on the host. Your local edits stay in Drafts.</p>
						<Button size="sm" variant="outline" disabled={!!writing} onClick={editor.reload}>Reload host version</Button>
						<Button size="sm" disabled={!!writing} onClick={editor.copy}>Make a copy</Button>
					</div>
				)}
				{failure && !view && (failedStep ? <div className="flex flex-wrap items-center gap-2 px-3 pb-2">
					<button className="underline" onClick={() => locate(failedStep.path)}>Check {failedStep.title}</button>
					<span role="alert" className="text-error">{failure.split(": ").at(-1)}</span>
					<details className="text-xs text-muted-foreground"><summary>Details</summary>{failure}</details>
				</div> : <p role="alert" className="px-3 pb-2 text-error">{failure}</p>)}
				{!readOnly && draft.ref.startsWith("ao.") && <p className="px-3 pb-2 text-error">Choose a project revision outside the reserved ao. namespace.</p>}
			</header>
			<div className="flex min-h-0 flex-1 flex-col @3xl:flex-row">
				{view ? (
					<WorkflowSource views={views} source={draft.source} name={draft.ref} readOnly={readOnly || publishing} failure={failure}
						update={(source) => editor.update({ ...draft, source, document: undefined })}
						reset={!readOnly && !writing && lastParsed && lastParsed.source !== draft.source ?
							() => editor.update({ ...lastParsed, presets: draft.presets }) : undefined} />
				) : (
					<WorkflowCanvas focusMode={focus} key={session.localId} hostId={props.hostId} catalogue={props.catalogue} doc={doc}
						draft={draft} readOnly={readOnly || publishing} preview={preview} message={failure}
						edit={editor.edit} update={editor.update} select={editor.select} selection={session.selection}
						views={views} graph={graph} jump={jump} />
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
