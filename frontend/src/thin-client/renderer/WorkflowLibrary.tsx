import { skipToken, useMutationState, useQuery, useQueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState } from "react";
import { ArrowLeft, ArrowUpRight, Folder, Lock, Plus, Search, Workflow } from "../../renderer/components/app-icons";
import { Button } from "../../renderer/components/ui/button";
import { Pressable } from "../../renderer/components/ui/pressable";
import { Input } from "../../renderer/components/ui/input";
import {
	DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger,
} from "../../renderer/components/ui/dropdown-menu";
import { WorkflowEditor } from "../../renderer/components/WorkflowEditor";
import { dirty } from "../../renderer/lib/workflow-session";
import { WorkflowThumbnail } from "../../renderer/components/WorkflowThumbnail";
import type { WorkflowWrite } from "../../renderer/hooks/useWorkflowEditor";
import { useCatalogue } from "../../renderer/hooks/useTaskTypes";
import { useBackNavigation, useBackNavigationAction } from "../../renderer/lib/back-navigation";
import { remoteHostStatus } from "../../renderer/lib/remote-hosts";
import {
	draftKey, newWorkflow, rememberDraft, workflowName,
	type Catalogue, type Definition, type WorkflowDocument,
} from "../../renderer/lib/workflow-definitions";
import { STANDALONE_WORKSPACE_ID, type WorkspaceSummary } from "../../renderer/types/workspace";
import type { DaemonHost } from "./daemon-updates";

type Props = {
	hostId: string;
	host?: DaemonHost;
	workspaces: WorkspaceSummary[];
	preferredProject?: string;
	loaded: boolean;
	failed: boolean;
	onRetry: () => void;
	onClose: () => void;
};

export function WorkflowLibrary({ hostId, host, workspaces, preferredProject, loaded, failed, onRetry, onClose }: Props) {
	const cache = useQueryClient();
	const recentKey = ["workflow-project", hostId];
	const [chosen, setChosen] = useState(() => cache.getQueryData<string>(recentKey));
	const projects = workspaces.filter((w) => w.hostId === hostId && w.kind !== "standalone" && w.id !== STANDALONE_WORKSPACE_ID);
	const project = projects.find((w) => w.id === chosen)
		?? projects.find((w) => w.id === preferredProject && !w.folderMissing)
		?? projects.find((w) => !w.folderMissing)
		?? projects[0];
	const connected = host?.status === "connected";
	const available = connected && loaded && project && !project.folderMissing;
	const query = useCatalogue(hostId, project?.id, !!available, host?.revision);
	const [opened, setOpened] = useState<{ project: string; doc: WorkflowDocument }>();
	// Never remount a stale initial editor snapshot after losing a connection.
	// The current edits remain available on the appropriate draft card.
	if (opened && (opened.project !== project?.id || !available || !query.data || query.isError)) setOpened(undefined);
	const editor = opened?.doc;
	const back = useRef<HTMLButtonElement>(null);
	const origin = useRef<HTMLElement>(null);
	const navigation = useBackNavigationAction();
	const closeEditor = () => setOpened(undefined);
	useBackNavigation(!!editor, closeEditor, 81);
	useLayoutEffect(() => {
		if (origin.current) {
			const target = !editor && origin.current.isConnected && !origin.current.matches(":disabled") ? origin.current : back.current;
			target?.focus({ preventScroll: true });
			target?.scrollIntoView?.({ block: "nearest" });
			return;
		}
		// Wait for the sidebar menu to return focus to its trigger.
		const frame = requestAnimationFrame(() => back.current?.focus());
		return () => cancelAnimationFrame(frame);
	}, [editor]);

	const problem = !host ? "Host unavailable." : !connected ? remoteHostStatus(host)
		: !loaded ? (failed ? "Could not load projects." : "Loading projects…")
		: !project ? "Add a project from the host menu to create workflows."
		: project.folderMissing ? "Project folder unavailable. Choose another project or restore the folder."
		: query.isError ? query.error.message : !query.data ? "Loading workflows…" : "";
	const retry = !!problem && host?.status !== "connecting" &&
		(!connected || failed || project?.folderMissing || query.isError);
	const leave = () => {
		if (editor) return closeEditor();
		onClose();
		requestAnimationFrame(() => {
			document.querySelector<HTMLElement>(`[data-host-id="${CSS.escape(hostId)}"] button[aria-label^="Host settings"]`)?.focus();
		});
	};

	const breadcrumb = (
		<div className={`flex min-w-0 items-center gap-1 ${editor ? "" : "@max-2xl:w-full"}`}>
			<Button ref={back} variant="quiet" size="sm" aria-label={editor ? "Back to workflows" : "Back to workspace"} onClick={leave}>
				<ArrowLeft />{editor ? <span className="@max-2xl:hidden">Workflows</span> : "Back to workspace"}
			</Button>
			{loaded && project && (
				<label className="flex min-w-0 items-center gap-1 rounded-md bg-muted px-2 py-1">
					<Folder className={editor ? "size-4 shrink-0 @max-2xl:hidden" : "size-4 shrink-0"} />
					<select aria-label="Workflow project" title={project.name + " on " + (host?.label ?? hostId)} value={project.id} disabled={!connected}
						className={`min-w-0 max-w-40 ${editor ? "@max-2xl:max-w-24" : ""} cursor-pointer bg-transparent text-sm font-medium`}
						onChange={(event) => {
							setChosen(event.target.value);
							cache.setQueryData(recentKey, event.target.value);
							closeEditor();
						}}>
						{projects.map((item) => <option className="bg-background" key={item.id} value={item.id}>{item.name}</option>)}
					</select>
				</label>
			)}
			<span className={`truncate text-xs text-muted-foreground ${editor ? "@max-2xl:hidden" : ""}`} title={host?.label}>on {host?.label ?? hostId}</span>
			{editor && <span aria-hidden="true" className="ml-2 hidden text-muted-foreground @2xl:inline">/</span>}
		</div>
	);
	return (
		<section aria-label="Workflows" className="workflow-page absolute inset-0 z-40 flex min-w-0 flex-col bg-background text-sm"
			onKeyDown={(event) => {
				if (event.key !== "Escape" || event.defaultPrevented || event.nativeEvent.isComposing) return;
				event.stopPropagation();
				if (event.target instanceof HTMLTextAreaElement || event.target instanceof HTMLSelectElement ||
					(event.target instanceof HTMLInputElement && (editor || event.target.value))) return;
				if (!editor || !navigation.dismiss?.()) leave();
			}}>
			{!editor && <header className="flex min-h-12 shrink-0 items-center border-b border-border px-3 py-2">{breadcrumb}</header>}
			{problem ? (
				<div className="flex flex-wrap items-center gap-3 p-6">
					<p role={retry ? "alert" : "status"}>{problem}</p>
					{retry && <Button size="sm" variant="outline" onClick={() => query.isError && available ? void query.refetch() : onRetry()}>Retry</Button>}
				</div>
			) : query.data && project && (
				<>
					<div hidden={!!editor} className="min-h-0 overflow-auto">
						<Gallery key={project.id} hostId={hostId} projectId={project.id} catalogue={query.data}
							open={(doc, trigger) => {
								origin.current = trigger;
								setOpened({ project: project.id, doc });
							}} />
					</div>
					{editor && (
						<WorkflowEditor breadcrumb={breadcrumb} destination={project.name + " on " + (host?.label ?? hostId)}
							connection={host?.revision} hostId={hostId} projectId={project.id} catalogue={query.data} document={editor} />
					)}
				</>
			)}
		</section>
	);
}

const filters = ["All workflows", "Tasks", "Reusable", "Examples", "Drafts"] as const;

function entries(catalogue: Catalogue, local: WorkflowDocument[], filter: typeof filters[number], search: string) {
	const groups = new Map<string, Definition[]>();
	const matches = (d: Definition, kind: string) => {
		if (/^[^\s@]+@\d+$/.test(search)) return d.ref.toLowerCase() === search;
		return [workflowName(d.ref), d.ref, d.taskType, kind].join(" ").toLowerCase().includes(search);
	};
	const cards: { doc: WorkflowDocument; kind: string; older?: Definition[] }[] = [];
	const unsaved = local.filter((doc) => !("past" in doc) || dirty(doc) || doc.conflict);
	for (const doc of unsaved) cards.push({ doc, kind: "Unsaved" });
	for (const definition of catalogue.definitions) {
		if (!definition.published) {
			const edits = unsaved.filter((doc) => doc.base === definition.ref && doc.definition.ref === definition.ref);
			const resumed = local.find((doc) => "past" in doc && !dirty(doc) && !doc.conflict &&
				doc.definition.ref === definition.ref && doc.definition.revision === definition.revision);
			if (!edits.some((doc) => doc.definition.revision === definition.revision && !("conflict" in doc && doc.conflict)))
				cards.push({ doc: resumed ?? { definition }, kind: edits.length ? "Host draft" : "Draft" });
			continue;
		}
		// An upgrade may change task eligibility. Search and classify each
		// immutable revision before grouping the matching versions.
		if (filter === "Tasks" && !definition.taskType) continue;
		if (filter === "Reusable" && definition.taskType) continue;
		if (!matches(definition, definition.ref.startsWith("ao.") ? "Built-in" : "Published")) continue;
		const name = definition.ref.split("@")[0];
		const revisions = groups.get(name) ?? [];
		revisions.push(definition);
		groups.set(name, revisions);
	}
	for (const revisions of groups.values()) {
		const [definition, ...older] = revisions.sort((a, b) => Number(b.ref.split("@")[1]) - Number(a.ref.split("@")[1]));
		cards.push({ doc: { definition }, kind: definition.ref.startsWith("ao.") ? "Built-in" : "Published", older });
	}
	for (const definition of catalogue.examples) cards.push({ doc: { definition, example: true }, kind: "Example" });
	return cards.filter(({ doc: { definition, example }, kind }) => {
		if (filter === "Drafts" && (definition.published || example)) return false;
		if (filter === "Examples" && !example) return false;
		if ((filter === "Tasks" || filter === "Reusable") && !definition.published) return false;
		return definition.published || matches(definition, kind);
	});
}

function Gallery({ hostId, projectId, catalogue, open }: {
	hostId: string;
	projectId: string;
	catalogue: Catalogue;
	open: (doc: WorkflowDocument, trigger: HTMLElement) => void;
}) {
	const cache = useQueryClient();
	const key = draftKey(hostId, projectId);
	const pending = useMutationState({
		filters: { mutationKey: key, status: "pending" },
		select: (mutation) => (mutation.state.variables as WorkflowWrite).snapshot,
	});
	const { data: local = [] } = useQuery<WorkflowDocument[]>({
		queryKey: key, queryFn: skipToken, gcTime: Infinity,
	});
	const [filter, setFilter] = useState<typeof filters[number]>("All workflows");
	const [search, setSearch] = useState("");
	const create = useRef<HTMLButtonElement>(null);
	const start = (template?: Definition) => {
		const taken = [...catalogue.definitions.map((d) => d.ref), ...local.map((d) => d.definition.ref)];
		const next = newWorkflow(taken, template);
		rememberDraft(cache, key, next);
		open(next, create.current!);
	};
	const cards = entries(catalogue, local, filter, search.trim().toLowerCase());

	return (
		<div className="@container mx-auto max-w-7xl p-[clamp(16px,3vw,40px)]">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<h1 className="text-2xl font-semibold tracking-tight">Workflows</h1>
				<DropdownMenu>
					<DropdownMenuTrigger asChild><Button ref={create}><Plus />New workflow</Button></DropdownMenuTrigger>
					<DropdownMenuContent align="end" className="data-[state=closed]:animate-none!">
						<DropdownMenuItem onSelect={() => start()}>From scratch</DropdownMenuItem>
						{catalogue.examples.map((d) => (
							<DropdownMenuItem key={d.ref} onSelect={() => start(d)}>From template · {workflowName(d.ref)}</DropdownMenuItem>
						))}
					</DropdownMenuContent>
				</DropdownMenu>
			</div>
			<div className="mt-5 flex flex-wrap-reverse items-center justify-between gap-x-4 gap-y-2 border-b border-border">
				<div className="flex flex-wrap gap-x-3 @lg:gap-x-5">
					{filters.map((name) => (
						<Pressable key={name} aria-pressed={filter === name} onClick={() => setFilter(name)}
							className="border-b-2 border-transparent py-3 text-xs font-medium text-muted-foreground hover:text-foreground aria-pressed:border-foreground aria-pressed:text-foreground @lg:text-sm">
							{name}
						</Pressable>
					))}
				</div>
				<label className="relative mb-1 w-full @2xl:w-60">
					<Search className="absolute left-2.5 top-2 size-4 text-muted-foreground" />
					<Input type="search" aria-label="Search workflows" placeholder="Search workflows" className="h-8 pl-8"
						value={search} onChange={(event) => setSearch(event.target.value)} />
				</label>
			</div>
			<div className="mt-5 grid grid-cols-1 items-start gap-4 @xl:grid-cols-2 @4xl:grid-cols-3 @6xl:grid-cols-4">
				{cards.map(({ doc, kind, older }) => {
					const d = doc.definition;
					const draft = !doc.example && !d.published;
					const saving = draft && pending.some((item) => doc.localId ? item.localId === doc.localId : item.definition.ref === d.ref);
					const usage = saving ? "Saving…" : draft ? "Resume draft" : doc.example ? "View template" : !d.taskType ? "Callable only" :
						d.taskType === "planning" ? "Planning task" : d.taskType === "implementation" ? "Implementation task" : d.taskType;
					return (
						<article key={doc.localId ?? kind + d.ref} className="min-w-0 overflow-hidden rounded-xl border border-border bg-surface shadow-sm hover:border-muted-foreground">
							<Pressable disabled={saving} className="block w-full rounded-xl disabled:cursor-wait" onClick={(event) => open(doc, event.currentTarget)}>
								<WorkflowThumbnail definition={d} />
								<span className="flex items-start justify-between gap-2 px-4 pt-1.5">
									<span className="min-w-0 truncate text-base font-semibold" title={workflowName(d.ref)}>{workflowName(d.ref)}</span>
									<span className={`flex shrink-0 items-center gap-1 rounded px-1.5 py-0.5 text-xs ${draft ? "bg-status-needs-you/15" : kind === "Built-in" ? "bg-status-working/15" : "bg-muted"}`}>
										{d.published && <Lock className="size-3" />}{kind}
									</span>
								</span>
								<span className="block px-4 py-1 text-xs text-muted-foreground [overflow-wrap:anywhere]">{d.ref || "No revision yet"}</span>
								<span className="flex items-center gap-1.5 px-4 pb-4 pt-2 text-xs">
									<Workflow className="size-4" />{usage}<ArrowUpRight className="ml-auto size-4" />
								</span>
							</Pressable>
							{!!older?.length && (
								<details className="border-t border-border px-4 py-2 text-xs">
									<summary className="cursor-pointer">Older revisions ({older.length})</summary>
									{older.map((item) => (
										<Pressable key={item.ref} className="block py-1 underline [overflow-wrap:anywhere]"
											onClick={(event) => open({ definition: item }, event.currentTarget)}>{item.ref}</Pressable>
									))}
								</details>
							)}
						</article>
					);
				})}
			</div>
			{!cards.length && (
				<div className="space-y-2 rounded-xl border border-dashed border-border p-6 text-center">
					<p>{search ? "No matching workflows." : "No workflows here yet."}</p>
					{search || filter !== "All workflows"
						? <Button variant="outline" onClick={() => { setSearch(""); setFilter("All workflows"); }}>Show all workflows</Button>
						: <Button variant="outline" onClick={() => start()}>Start from scratch</Button>}
				</div>
			)}
		</div>
	);
}
