import { presentationText } from "../../renderer/lib/workflow-outputs";
import { skipToken, useMutationState, useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useLayoutEffect, useRef, useState } from "react";
import { ArrowLeft, ArrowUpRight, Ellipsis, Folder, Lock, Plus, Search, Workflow } from "../../renderer/components/app-icons";
import { Button } from "../../renderer/components/ui/button";
import { Pressable } from "../../renderer/components/ui/pressable";
import { Input } from "../../renderer/components/ui/input";
import {
	DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger,
} from "../../renderer/components/ui/dropdown-menu";
import { AgentTemplateLibrary, TemplateNavigation, type TemplateIntent } from "../../renderer/components/AgentTemplateLibrary";
import { PlanningAgentSettings, taskInputSummary } from "../../renderer/components/WorkflowBriefing";
import { WorkflowManagement } from "./WorkflowManagement";
import { WorkflowEditor } from "../../renderer/components/WorkflowEditor";
import { dirty } from "../../renderer/lib/workflow-session";
import { WorkflowThumbnail } from "../../renderer/components/WorkflowThumbnail";
import type { WorkflowWrite } from "../../renderer/hooks/useWorkflowEditor";
import { useCatalogue } from "../../renderer/hooks/useTaskTypes";
import { BackNavigationScope } from "./BackNavigation";
import { useBackNavigation, useBackNavigationAction } from "../../renderer/lib/back-navigation";
import { remoteHostStatus } from "../../renderer/lib/remote-hosts";
import {
	draftKey, familyOf, newWorkflow, projectRef, versionOf, rememberDraft, workflowName,
	type Catalogue, type Definition, type WorkflowDocument,
} from "../../renderer/lib/workflow-definitions";
import { STANDALONE_WORKSPACE_ID, type WorkspaceSummary } from "../../renderer/types/workspace";
import type { DaemonHost } from "./daemon-updates";

import { WorkflowDetail } from "../../renderer/components/WorkflowDetail";
import type { DetailActions } from "../../renderer/components/WorkflowConnections";
import type { ActivityItem } from "../../renderer/components/WorkflowActivity";

const NewChatPage = lazy(() => import("../../renderer/components/NewChatPage").then(m => ({ default: m.NewChatPage })));
const WorkflowRun = lazy(() => import("../../renderer/components/WorkflowRun").then(m => ({ default: m.WorkflowRun })));
const WorkQueue = lazy(() => import("./WorkQueue").then(m => ({ default: m.WorkQueue })));

const pagePriority = 81;
type Destination = { kind: "workflow"; ref: string; connections?: boolean } | { kind: "template"; ref: string } |
	{ kind: "activity"; item: ActivityItem } | { kind: "task"; definition: Definition };
type Props = {
	onOpenSession?: (projectId: string, sessionId: string, hostId: string) => void;
	hostId: string;
	host?: DaemonHost;
	workspaces: WorkspaceSummary[];
	preferredProject?: string;
	examplesProject?: string;
	loaded: boolean;
	failed: boolean;
	onRetry: () => void;
	onClose: () => void;
};

export function WorkflowLibrary({ hostId, host, workspaces, preferredProject, examplesProject, loaded, failed, onRetry, onClose, onOpenSession }: Props) {
	const cache = useQueryClient();
	const recentKey = ["workflow-project", hostId];
	const [chosen, setChosen] = useState(() => examplesProject ?? cache.getQueryData<string>(recentKey));
	const projects = workspaces.filter((w) => w.hostId === hostId && w.kind !== "standalone" && w.id !== STANDALONE_WORKSPACE_ID);
	const project = projects.find(w => w.id === chosen) ?? (examplesProject && chosen === examplesProject ? undefined :
		projects.find(w => w.id === preferredProject && !w.folderMissing) ?? projects.find(w => !w.folderMissing) ?? projects[0]);
	const connected = host?.status === "connected";
	const available = connected && loaded && project && !project.folderMissing;
	const query = useCatalogue(hostId, project?.id, !!available, host?.revision);
	const [opened, setOpened] = useState<{ project: string; doc: WorkflowDocument }>();
	// Never remount a stale initial editor snapshot after losing a connection.
	// The current edits remain available on the appropriate draft card.
	if (opened && (opened.project !== project?.id || !available || !query.data || query.isError)) setOpened(undefined);
	const editor = opened?.doc;
	const [templates, setTemplates] = useState(false);
	const [intent, setIntent] = useState<TemplateIntent>();
	const [templateBack, setTemplateBack] = useState<(() => void) | null>(null);
	const [stack, setStack] = useState<{ page: Destination; trigger: HTMLElement }[]>([]);
	const page = stack.at(-1)?.page;
	const inTemplates = (templates && !editor && !page) || !!intent;
	function push(page: Destination) {
		const trigger = document.activeElement as HTMLElement;
		setStack(previous => [...previous, { page, trigger }]);
		back.current?.focus({ preventScroll: true });
	}
	function pop() {
		const trigger = stack.at(-1)?.trigger;
		setStack(previous => previous.slice(0, -1));
		requestAnimationFrame(() => (trigger?.isConnected ? trigger : back.current)?.focus({ preventScroll: true }));
	}
	useBackNavigation(!!page && !editor, pop, pagePriority);
	const scopeKey = JSON.stringify([hostId, project?.id, host?.revision]);
	const previousScope = useRef(scopeKey);
	if (previousScope.current !== scopeKey || (intent && !editor)) {
		previousScope.current = scopeKey;
		if (page) setStack([]);
		if (intent) setIntent(undefined);
		if (editor) setOpened(undefined);
	}
	const library = useRef<HTMLElement>(null);
	const [opener] = useState(() => document.activeElement);
	const back = useRef<HTMLButtonElement>(null);
	const origin = useRef<HTMLElement>(null);
	const stepOrigin = useRef<HTMLElement>(null);
	const navigation = useBackNavigationAction();
	const closeEditor = () => setOpened(undefined);
	useBackNavigation(!!editor, closeEditor, pagePriority);
	const [manageBack, setManageBack] = useState<(() => void) | null>(null);
	useLayoutEffect(() => {
		if (editor && "past" in editor && editor.selection !== "$") return;
		if (page && !editor && !origin.current?.isConnected) { back.current?.focus(); return; }
		if (origin.current) {
			const target = !editor && origin.current.isConnected && !origin.current.matches(":disabled") ? origin.current : back.current;
			target?.focus({ preventScroll: true });
			target?.scrollIntoView?.({ block: "nearest" });
			return;
		}
		// Wait for the sidebar menu to return focus to its trigger.
		const frame = requestAnimationFrame(() => {
			// A fast catalogue may already have received keyboard focus.
			if (!library.current?.contains(document.activeElement)) back.current?.focus();
		});
		return () => cancelAnimationFrame(frame);
	}, [editor]);

	const problem = !host ? "Host unavailable." : !connected ? remoteHostStatus(host)
		: !loaded ? (failed ? "Could not load projects." : "Loading projects…")
		: !project ? examplesProject ? "This project is unavailable. Return to your draft and check the host." : "Add a project from the host menu to create workflows."
		: project.folderMissing ? "Project folder unavailable. Choose another project or restore the folder."
		: query.isError ? query.error.message : !query.data ? "Loading workflows…" : "";
	const retry = !!problem && host?.status !== "connecting" &&
		(!connected || failed || project?.folderMissing || query.isError);
	const leave = () => {
		if (inTemplates) return templateBack ? templateBack() : setTemplates(false);
		if (editor) return closeEditor();
		if (page?.kind === "activity" && navigation.dismiss?.()) return;
		if (page) return pop();
		if (manageBack) return manageBack();
		closeToWorkspace();
	};
	const closeToWorkspace = () => {
		onClose();
		requestAnimationFrame(() => {
			// The home shortcut stays mounted, while the sidebar menu item disappears.
			if (opener instanceof HTMLButtonElement && opener.isConnected) return opener.focus({ preventScroll: true });
			document.querySelector<HTMLElement>(`[data-host-id="${CSS.escape(hostId)}"] button[aria-label^="Host settings"]`)?.focus();
		});
	};

	const revealSession = project && onOpenSession ? (id: string) => onOpenSession(project.id, id, hostId) : undefined;
	const actions: DetailActions = {
		open: (d, connections) => d.published ? push({ kind: "workflow", ref: d.ref, connections }) : actions.edit({ definition: d }),
		template: ref => push({ kind: "template", ref }),
		activity: item => push({ kind: "activity", item }),
		start: revealSession ? definition => push({ kind: "task", definition }) : undefined,
		edit: (doc, trigger) => {
			if (!project) return;
			origin.current = trigger ?? document.activeElement as HTMLElement;
			if (doc.localId) rememberDraft(cache, draftKey(hostId, project.id), doc);
			setOpened({ project: project.id, doc });
		},
	};
	const parentLabel = templates ? "Back to agent templates" : "Back to workflows";
	const backLabel = page && (editor || page.kind !== "workflow") ? "Back to workflow"
		: page && stack.length > 1 ? "Back" : page || editor ? parentLabel
		: manageBack && !inTemplates ? "Back" : "Back to workspace";
	const templateScope = query.data && project && { hostId, projectId: project.id, connection: host?.revision, catalogue: query.data };
	const breadcrumb = (
		<div className={`flex min-w-0 items-center gap-1 ${editor ? "" : "@max-2xl:w-full"}`}>
			<Button ref={back} variant="quiet" size="sm" aria-label={backLabel} onClick={inTemplates ? closeToWorkspace : leave}>
				<ArrowLeft />{editor ? <span className="@max-2xl:hidden">{page ? "Workflow" : templates ? "Agent templates" : "Workflows"}</span> : backLabel}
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
						{projects.map((item) => <option className="bg-background" key={item.id} value={item.id}>{item.name}{projects.some(other => other.id !== item.id && other.name === item.name) && " · " + item.id}</option>)}
					</select>
				</label>
			)}
			<span className={`truncate text-xs text-muted-foreground ${editor ? "@max-2xl:hidden" : ""}`} title={host?.label}>on {host?.label ?? hostId}</span>
			{editor && <span aria-hidden="true" className="ml-2 hidden text-muted-foreground @2xl:inline">/</span>}
		</div>
	);
	return (
		<section ref={library} aria-label="Workflows" className="workflow-page absolute inset-0 z-40 flex min-w-0 flex-col bg-background text-sm"
			onKeyDown={(event) => {
				if (event.key !== "Escape" || event.defaultPrevented || event.nativeEvent.isComposing) return;
				event.stopPropagation();
				if (event.target instanceof HTMLTextAreaElement || event.target instanceof HTMLSelectElement ||
					(event.target instanceof HTMLInputElement && (editor || event.target.value))) return;
				if (inTemplates || (!editor && !page) || !navigation.dismiss?.()) leave();
			}}>
			{!editor && <header className="@container flex min-h-12 shrink-0 flex-wrap items-center gap-2 border-b border-border px-3 py-2">
				{breadcrumb}
				{available && !page && <nav aria-label="Workflow library" className="flex gap-1 rounded-lg bg-muted p-0.5 @2xl:ml-auto">
					{["Workflows", "Agent templates"].map((name, i) => <Button size="sm" key={name} variant={templates === !!i ? "outline" : "quiet"}
						aria-pressed={templates === !!i} onClick={() => setTemplates(!!i)}>{name}</Button>)}
				</nav>}
			</header>}
			{problem ? (
				<div className="flex flex-wrap items-center gap-3 p-6">
					<p role={retry ? "alert" : "status"}>{problem}</p>
					{retry && <Button size="sm" variant="outline" onClick={() => query.isError && available ? void query.refetch() : onRetry()}>Retry</Button>}
				</div>
			) : query.data && project && (
				<>
					<div hidden={!!editor || templates || !!page} className="min-h-0 overflow-auto">
						<Gallery showExamples={examplesProject === project.id} key={JSON.stringify([hostId,project.id,host?.revision])} register={setManageBack} connection={host?.revision} hostId={hostId} projectId={project.id} catalogue={query.data}
							detail={d => actions.open(d)} open={(doc, trigger) => {
								origin.current = trigger;
								setOpened({ project: project.id, doc });
							}} />
					</div>
					{templates && templateScope && <div hidden={!inTemplates || !!intent} className="min-h-0 flex-1">
						<div className="flex h-full flex-col">
							<AgentTemplateLibrary key={scopeKey} scope={templateScope} active={!editor && !page} register={setTemplateBack}
								open={d => actions.open(d, true)}
								close={() => setTemplates(false)} />
						</div>
					</div>}
					{templateScope && stack.map(({ page: destination }, i) => {
						const active = !editor && i === stack.length - 1;
						return <div key={i} hidden={!active} className="min-h-0 flex-1">
							<div className="flex h-full min-w-0 flex-col">
								{destination.kind === "workflow" && <WorkflowDetail scope={templateScope} actions={actions} active={active}
									initial={destination.ref} connections={destination.connections} />}
								{destination.kind === "template" && <AgentTemplateLibrary scope={templateScope} active={active} close={pop}
									intent={{ ref: destination.ref }} open={d => actions.open(d, true)} />}
								<Suspense fallback={<p role="status">Loading…</p>}>
									{destination.kind === "activity" && <BackNavigationScope priority={pagePriority + 1}>
										{destination.item.kind === "Queue item"
										? <WorkQueue embedded hostId={hostId} projectId={project.id} initialItemId={destination.item.id} onOpenSession={revealSession} />
										: <div className="min-h-0 flex-1 overflow-auto"><WorkflowRun id={destination.item.id} runId={destination.item.run}
											title={destination.item.title} hostId={hostId} projectId={revealSession ? project.id : undefined} onOpenSession={revealSession} /></div>}
									</BackNavigationScope>}
									{destination.kind === "task" && revealSession && <NewChatPage hostId={hostId} projectId={project.id}
										workflow={{ ref: destination.definition.ref, type: destination.definition.taskType === "planning" ? "planning" : "implementation",
											onCreated: revealSession }} />}
								</Suspense>
							</div>
						</div>;
					})}
					{intent && templateScope && <AgentTemplateLibrary key={scopeKey + "step"} scope={templateScope}
						active register={setTemplateBack} intent={intent} close={() => {
							setIntent(undefined);
							requestAnimationFrame(() => stepOrigin.current?.focus({ preventScroll: true }));
						}} />}
					{editor && templateScope && <TemplateNavigation.Provider value={{ scope: templateScope, open: next => {
						stepOrigin.current = document.activeElement as HTMLElement;
						setIntent(next);
					} }}>
						<div hidden={!!intent} className="min-h-0 flex-1">
							<div className="flex h-full flex-col">
								<WorkflowEditor key={scopeKey} breadcrumb={breadcrumb} destination={project.name + " on " + (host?.label ?? hostId)}
									connection={host?.revision} hostId={hostId} projectId={project.id} catalogue={query.data} document={editor} />
							</div>
						</div>
					</TemplateNavigation.Provider>}
				</>
			)}
		</section>
	);
}

const filters = ["All workflows", "Tasks", "Reusable", "Examples", "Drafts", "Archived"] as const;

function entries(catalogue: Catalogue, local: WorkflowDocument[], filter: typeof filters[number], search: string) {
	const groups = new Map<string, Definition[]>();
	const families = new Map(catalogue.definitions.map(d => [familyOf(d.ref), d.family]));
	const matches = (d: Definition, kind: string) => {
		const family = kind === "Example" ? undefined : families.get(familyOf(d.ref));
		if (/^[^\s@]+@\d+$/.test(search)) return d.ref.toLowerCase() === search;
		return [workflowName(d.ref, { ...d, family }), d.initialDetails?.description ?? family?.description, d.ref, d.taskType, kind].join(" ").toLowerCase().includes(search);
	};
	const cards: { doc: WorkflowDocument; kind: string; older?: Definition[] }[] = [];
	const unsaved = local.filter((doc) => !("past" in doc) || dirty(doc) || doc.conflict);
	for (const doc of unsaved) cards.push({ doc, kind: "Unsaved" });
	for (const definition of catalogue.definitions) {
		if (!definition.published) {
			const edits = unsaved.filter((doc) => "saved" in doc && doc.saved?.ref === definition.ref && doc.definition.ref === definition.ref);
			const resumed = local.find((doc) => "past" in doc && !dirty(doc) && !doc.conflict &&
				doc.definition.ref === definition.ref && doc.definition.revision === definition.revision);
			if (!edits.some((doc) => doc.definition.revision === definition.revision && !("conflict" in doc && doc.conflict)))
				cards.push({ doc: resumed ? { ...resumed, definition: { ...resumed.definition, family: definition.family } } : { definition }, kind: edits.length ? "Host draft" : "Draft" });
			continue;
		}
		if (!!definition.family?.archived !== (filter === "Archived")) continue;
		// An upgrade may change task eligibility. Search and classify each
		// immutable revision before grouping the matching versions.
		if ((filter === "Tasks" || filter === "Reusable") && catalogue.calls && !catalogue.calls[definition.ref]) continue;
		if (filter === "Tasks" && !definition.taskType) continue;
		if (filter === "Reusable" && definition.taskType) continue;
		if (!matches(definition, definition.ref.startsWith("ao.") ? "Built-in" : "Published")) continue;
		const name = familyOf(definition.ref);
		const revisions = groups.get(name) ?? [];
		revisions.push(definition);
		groups.set(name, revisions);
	}
	for (const revisions of groups.values()) {
		const [definition, ...older] = revisions.sort((a, b) => versionOf(b.ref) - versionOf(a.ref));
		cards.push({ doc: { definition }, kind: definition.family?.archived ? "Archived" : definition.ref.startsWith("ao.") ? "Built-in" : "Published", older });
	}
	// Keep examples with the same task type together without reordering published choices.
	const examples = [...catalogue.examples].sort((a, b) => Number(!a.taskType) - Number(!b.taskType) || (a.taskType ?? "").localeCompare(b.taskType ?? ""));
	for (const definition of examples) cards.push({ doc: { definition, example: true }, kind: "Example" });
	return cards.filter(({ doc: { definition, example }, kind }) => {
		if (filter === "Archived" && !definition.published) return false;
		if (filter === "Drafts" && (definition.published || example)) return false;
		if (filter === "Examples" && !example) return false;
		if ((filter === "Tasks" || filter === "Reusable") && !definition.published) return false;
		return definition.published || matches(definition, kind);
	});
}

function Gallery({ showExamples, hostId, projectId, connection, catalogue, open, detail, register }: {
	showExamples: boolean;
	detail: (d: Definition) => void;
	connection?: number;
	register: (handler: (() => () => void) | null) => void;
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
	const [managed, setManaged] = useState<{ doc: WorkflowDocument; kind: string; index: number }>();
	const [notice, setNotice] = useState("");
	const managementOrigin = useRef<HTMLButtonElement>(null);
	const gallery = useRef<HTMLDivElement>(null);
	type View = { filter: typeof filters[number]; search: string };
	const viewKey = ["workflow-library-view", hostId, projectId];
	const remembered = cache.getQueryData<View>(viewKey);
	const [filter, setFilter] = useState<View["filter"]>(showExamples ? "Examples" : remembered?.filter ?? "All workflows");
	const [search, setSearch] = useState(showExamples ? "" : remembered?.search ?? "");
	useLayoutEffect(() => {
		cache.setQueryData(viewKey, { filter, search });
	}, [filter, search, hostId, projectId, cache]);
	const create = useRef<HTMLButtonElement>(null);
	const start = (template?: Definition, trigger = create.current!) => {
		setManaged(undefined);
		const taken = [...catalogue.definitions.map((d) => d.ref), ...local.map((d) => d.definition.ref)];
		const next = newWorkflow(projectRef(template ? workflowName(template.ref, template) : "new", [...taken, ...catalogue.retired ?? [], ...catalogue.reserved ?? []]), template);
		rememberDraft(cache, key, next);
		open(next, trigger);
	};
	const cards = entries(catalogue, local, filter, search.trim().toLowerCase());
	const close = (message = "") => {
		setManaged(undefined);
		setNotice(message);
		const index = managed?.index ?? 0;
		requestAnimationFrame(() => {
			const items = gallery.current?.querySelectorAll<HTMLButtonElement>("[data-manage]");
			const el = managementOrigin.current?.isConnected ? managementOrigin.current :
				items?.[Math.min(index, items.length - 1)] ?? create.current;
			el?.focus({ preventScroll: true });
			el?.scrollIntoView?.({ block: "nearest" });
		});
	};
	const families = new Map(catalogue.definitions.map(d => [familyOf(d.ref), d.family]));

	return (
		<div ref={gallery} className="@container mx-auto max-w-7xl p-[clamp(16px,3vw,40px)]">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<h1 className="text-xl font-semibold tracking-tight">Workflows</h1>
				<DropdownMenu>
					<DropdownMenuTrigger asChild><Button ref={create}><Plus />New workflow</Button></DropdownMenuTrigger>
					<DropdownMenuContent align="end" className="data-[state=closed]:animate-none!">
						<DropdownMenuItem onSelect={() => start()}>From scratch</DropdownMenuItem>
						{catalogue.examples.map((d) => (
							<DropdownMenuItem key={d.ref} onSelect={() => start(d)}>From template · {workflowName(d.ref, d)}</DropdownMenuItem>
						))}
					</DropdownMenuContent>
				</DropdownMenu>
			</div>
			<div className="mt-5 flex flex-wrap-reverse items-center justify-between gap-x-4 gap-y-2 border-b border-border">
				<div className="flex flex-wrap gap-x-2 @lg:gap-x-5">
					{filters.map((name) => (
						<Pressable key={name} aria-pressed={filter === name} onClick={() => { setFilter(name); setManaged(undefined); setNotice(""); }}
							className="border-b-2 border-transparent py-3 text-xs font-medium text-muted-foreground hover:text-foreground aria-pressed:border-foreground aria-pressed:text-foreground @lg:text-sm">
							{name}
						</Pressable>
					))}
				</div>
				<label className="relative mb-1 w-full @2xl:w-60">
					<Search className="absolute left-2.5 top-2 size-4 text-muted-foreground" />
					<Input type="search" aria-label="Search workflows" placeholder="Search workflows" className="h-8 pl-8"
						value={search} onChange={(event) => { setSearch(event.target.value); setManaged(undefined); }} />
				</label>
			</div>
			{filter === "Examples" && <p className="mt-3 text-sm text-muted-foreground">Create a project copy, review the settings and publish it to make it available for new tasks. Try uses sample replies only.</p>}
			{notice && <p role="status" className="mt-3 [overflow-wrap:anywhere]">{notice}</p>}
			<div className="mt-5 flex items-start gap-4">
				<div className={managed ? "hidden min-w-0 flex-1 @3xl:block" : "min-w-0 flex-1"}>
					<div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,245px),1fr))] items-start gap-4">
						{cards.map(({ doc, kind, older }, index) => {
							const d = doc.definition;
							const family = doc.example ? undefined : families.get(familyOf(d.ref));
							const name = workflowName(d.ref, { ...d, family });
							const purpose = d.initialDetails?.description ?? family?.description;
							const requirement = !d.inspectionIssue && taskInputSummary(d);
							const description = [purpose, doc.example && requirement].filter(Boolean).join(" · ");
							const selected = managed && managed.doc.localId === doc.localId && managed.kind === kind && managed.doc.definition.ref === d.ref;
							const draft = !doc.example && !d.published;
							const saving = draft && pending.some((item) => doc.localId ? item.localId === doc.localId : item.definition.ref === d.ref);
							const usage = saving ? "Saving…" : draft ? "Resume draft" : doc.example ? "View template" :
								catalogue.calls && !catalogue.calls[d.ref] ? "Readiness unavailable" : !d.taskType ? "Callable only" :
								d.taskType === "planning" ? "Planning task" : d.taskType === "implementation" ? "Implementation task" : d.taskType;
							return (
								<article key={doc.localId ?? kind + d.ref} data-selected={!!selected} className="min-w-0 overflow-hidden rounded-xl border border-border bg-surface shadow-sm hover:border-muted-foreground data-[selected=true]:border-primary">
									<Pressable disabled={saving} className="block w-full rounded-xl disabled:cursor-wait" onClick={(event) => { setManaged(undefined); if (d.published) detail(d); else open(doc, event.currentTarget); }}>
										<WorkflowThumbnail definition={d} />
										<span className="flex items-start justify-between gap-2 px-4 pt-1.5">
											<span className="min-w-0 line-clamp-2 text-base font-semibold [overflow-wrap:anywhere]" title={name}>{name}</span>
											<span className={`flex shrink-0 items-center gap-1 rounded px-1.5 py-0.5 text-xs ${draft ? "bg-status-needs-you/15" : kind === "Built-in" ? "bg-status-working/15" : "bg-muted"}`}>
												{d.published && <Lock className="size-3" />}{kind}
											</span>
										</span>
										{description && <span title={description} className="mt-1 line-clamp-3 px-4 text-sm [overflow-wrap:anywhere]">{description}</span>}
										<span className="block px-4 py-1 text-xs text-muted-foreground [overflow-wrap:anywhere]">{presentationText(d) && presentationText(d) + " · "}{d.published && requirement && requirement + " · "}{kind === "Published" || kind === "Archived" ? "Project · " : ""}{d.ref || "No revision yet"}</span>
										{draft && family?.archived && <span className="block px-4 text-xs">Family archived</span>}
										<span className="flex items-center gap-1.5 px-4 pb-3 pt-2 text-xs">
											<Workflow className="size-4" />{usage}<ArrowUpRight className="ml-auto size-4" />
										</span>
									</Pressable>
									<div className="flex flex-wrap items-center justify-between border-t border-border px-3 py-1">
										{doc.example && <Button size="sm" variant="quiet" onClick={event => start(d, event.currentTarget)}>Create project copy</Button>}
										{!!older?.length && (
											<details className="min-w-0 px-1 py-1 text-xs">
												<summary className="cursor-pointer">Older revisions ({older.length})</summary>
												{older.map((item) => (
													<Pressable key={item.ref} className="block py-1 underline [overflow-wrap:anywhere]"
														onClick={() => { setManaged(undefined); detail(item); }}>{item.ref}</Pressable>
												))}
											</details>
										)}
										{d.published && <Button size="sm" variant="quiet" aria-label={"Open editor · " + d.ref}
											onClick={e => { setManaged(undefined); open(doc, e.currentTarget); }}>{kind === "Published" ? "Edit" : "View map"}</Button>}
										{(catalogue.management || kind === "Unsaved") && <Button data-manage variant="quiet" size="sm" className="ml-auto"
											aria-label={kind === "Unsaved" ? `Manage local changes · ${d.ref.replace("@", " version ")} · card ${index + 1}` : `Manage ${kind} ${d.ref}`} aria-expanded={!!selected} disabled={saving}
											onClick={e => {
												managementOrigin.current = e.currentTarget;
												setNotice("");
												setManaged({ doc, kind, index });
											}}><Ellipsis />Manage</Button>}
									</div>
									{(doc.example || d.published) && <PlanningAgentSettings definition={d} catalogue={catalogue} />}
								</article>
							);
						})}
					</div>
					{!cards.length && (
						<div className="space-y-2 rounded-xl border border-dashed border-border p-6 text-center">
							<p>{search ? "No matching workflows." : filter === "Archived" ? "No archived workflows. Archive a published project workflow to hide it from new choices. Restore it here at any time." : "No workflows here yet."}</p>
							{search || filter !== "All workflows"
								? <Button variant="outline" onClick={() => { setSearch(""); setFilter("All workflows"); }}>Show all workflows</Button>
								: <Button variant="outline" onClick={() => start()}>Start from scratch</Button>}
						</div>
					)}
				</div>
				{managed && <WorkflowManagement key={JSON.stringify([managed.doc.localId, managed.doc.definition.ref, managed.kind])}
					hostId={hostId} projectId={projectId} connection={connection} catalogue={catalogue} local={local}
					doc={managed.doc} kind={managed.kind} close={close} register={register} />}
			</div>
		</div>
	);
}
