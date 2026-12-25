import { createContext, useLayoutEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useBackNavigation } from "../lib/back-navigation";
import { familyOf, nextVersion, projectRef, versionOf, type Definition } from "../lib/workflow-definitions";
import { projection, type Fields } from "../lib/workflow-session";
import { templateDraft, titleOf, provenance, type Template, type TemplateDraft } from "../lib/agent-templates";
import { parseTemplateSource, requestTemplate, useAgentTemplates, useTemplateRead, type TemplateScope } from "../hooks/useAgentTemplates";
import { ArrowLeft, Bot, Plus } from "./app-icons";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { Pressable } from "./ui/pressable";
import { AgentTemplateEditor } from "./AgentTemplateEditor";
import { panel, subtle, TemplateList, TemplateSummary, TemplateUses } from "./AgentTemplateSummary";

export type TemplateIntent = { ref: string } | { agent: Fields; link: (ref: string) => void };
export const TemplateNavigation = createContext<{ scope: TemplateScope; open: (intent: TemplateIntent) => void } | undefined>(undefined);
const filters = ["All", "Project", "Included with AO", "Drafts", "Archived"] as const;
type View = { search: string; filter: typeof filters[number]; ref?: string; key?: string };
type Props = {
	scope: TemplateScope;
	active: boolean;
	close: () => void;
	open?: (d: Definition) => void;
	register?: (back: (() => () => void) | null) => void;
	intent?: TemplateIntent;
};

export function AgentTemplateLibrary({ scope, active, open, close, intent, register }: Props) {
	const store = useAgentTemplates(scope);
	const { templates, local, query, remember } = store;
	const cache = useQueryClient();
	const viewKey = ["template-view", scope.hostId, scope.projectId];
	const [view, setView] = useState<View>(() => intent ? { search: "", filter: "All", ref: "ref" in intent ? intent.ref : undefined } :
		cache.getQueryData<View>(viewKey) ?? { search: "", filter: "All" });
	const { ref, key, filter, search } = view;
	const [confirm, setConfirm] = useState<Template>();
	const [published, setPublished] = useState<{ ref: string; base?: string }>();
	const [full, setFull] = useState<{ ref: string; doc: Fields }>();
	const { pending, error, reset, run } = useTemplateRead();
	const current = templates.find(t => t.ref === ref && t.published);
	const draft = local.find(d => d.key === key) ?? (store.submitting?.key === key ? store.submitting : undefined);
	const taken = [...templates, ...local, ...scope.catalogue.definitions].map(t => t.ref);
	const create = (original?: Fields, base?: string) => {
		const target = base ? nextVersion(base, taken) : projectRef(String(original?.name || "new-agent"), taken);
		if (!target) return;
		const next = templateDraft(target, original, base);
		remember(next);
		navigate({ key: next.key });
	};
	const started = useRef(false);
	useLayoutEffect(() => {
		if (started.current || query.isError || !intent || !("agent" in intent) || !query.data || query.isFetching) return;
		started.current = true;
		create(intent.agent);
	}, [query.data, query.isFetching]);
	const list = useRef<HTMLDivElement>(null);
	const origin = useRef<HTMLElement | null>(null);
	const backButton = useRef<HTMLButtonElement>(null);
	const busy = store.busy || !!pending || query.isFetching || query.isError;
	function navigate(next: Partial<View>) {
		reset();
		setConfirm(undefined);
		setPublished(undefined);
		setView({ ...view, ...next });
	}
	function back() {
		if (confirm) return setConfirm(undefined);
		if (intent) return close();
		if (key) navigate({ key: undefined });
		else if (ref) navigate({ ref: undefined });
		else close();
	}
	const deeper = !!(ref || key || intent);
	useLayoutEffect(() => {
		if (key && !draft && !store.busy && !store.hasLocal(key)) {
			if (intent) close();
			else navigate({ key: undefined });
		}
	}, [key, draft, store.busy]);
	useBackNavigation(active, back, 85);
	useLayoutEffect(() => {
		if (!intent) cache.setQueryData(viewKey, view);
		if (!active) return;
		register?.(() => back);
		return () => register?.(null);
	}, [active, view, confirm, intent]);
	useLayoutEffect(() => {
		if (!active) return;
		if (deeper) backButton.current?.focus({ preventScroll: true });
		else if (origin.current?.isConnected) origin.current.focus({ preventScroll: true });
	}, [ref, key, active]);
	useLayoutEffect(() => {
		setFull(undefined);
		if (!ref || key) return;
		void run("Loading exact version…", async () => {
			const { template } = await requestTemplate(scope, { operation: "validate", ref });
			const doc = projection(template?.source);
			if (!template?.published || template.ref !== ref || doc?.id !== ref) throw new Error("This version is unavailable.");
			return { ref, doc };
		}, setFull);
		return reset;
	}, [ref, key]);

	function resume(t: Template) {
		origin.current = document.activeElement as HTMLElement;
		void run("Opening draft…", async () => {
			const { template } = await requestTemplate(scope, { operation: "get", ref: t.ref });
			if (!template || template.ref !== t.ref || template.published || template.revision !== t.revision) {
				void query.refetch();
				throw new Error("Draft changed. Check the updated list.");
			}
			const source = template.source ?? "";
			const doc = await parseTemplateSource(scope, t.ref, source).catch(() => undefined);
			const base = templates.filter(p => p.published && familyOf(p.ref) === familyOf(t.ref))
				.sort((a, b) => versionOf(b.ref) - versionOf(a.ref))[0]?.ref;
			return { key: crypto.randomUUID(), ref: t.ref, source, saved: template, doc: doc?.id === t.ref ? doc : undefined, base };
		}, next => {
			remember(next);
			navigate({ key: next.key });
		});
	}
	function archive(target: Template) {
		void run(target.archived ? "Restoring…" : "Archiving…", () => store.write({
			operation: target.archived ? "restore" : "archive", target,
		}), () => navigate({ filter: target.archived ? "Project" : "Archived" }));
	}
	const drafts = local.filter(d => d.rows || d.source !== d.saved?.source ||
		templates.some(t => t.ref === d.ref && !t.published && t.revision === d.saved?.revision));
	const saved = templates.filter(t => !t.published && !drafts.some(d => d.saved?.ref === t.ref && d.saved.revision === t.revision));
	const count = drafts.length + saved.length;
	const match = (...words: unknown[]) => words.join(" ").toLowerCase().includes(search.trim().toLowerCase());
	const matchingLocal = drafts.filter(d => match(d.ref, d.doc?.name, d.doc?.description));
	const matchingSaved = saved.filter(t => match(t.ref, t.name, t.description));
	const filtered = templates.filter(t => filter === "Project" ? !t.included : filter !== "Included with AO" || t.included);
	const canManage = !!scope.catalogue.management;
	const exact = full?.ref === ref ? full?.doc : undefined;
	const localRow = (d: TemplateDraft) => <Pressable className="block w-full rounded-lg p-2 text-left hover:bg-muted" key={d.key}
		disabled={busy} onClick={() => { origin.current = document.activeElement as HTMLElement; navigate({ key: d.key }); }}>
		<strong>{String(d.doc?.name || d.ref || "Untitled")}</strong> · {d.ref} · {d.rows || d.source !== d.saved?.source ? "Local changes" : "Saved draft"} · Resume
	</Pressable>;
	return <section aria-label="Agent templates" className="@container flex min-h-0 flex-1 flex-col [overflow-wrap:anywhere]">
		<div hidden={deeper} ref={list} className="min-h-0 overflow-auto">
			<div className="mx-auto max-w-5xl space-y-4 p-4 @2xl:p-7">
				<div className="flex flex-wrap items-center justify-between gap-3">
					<div className="flex items-center gap-3">
						<Bot className="size-7 shrink-0 text-status-working" />
						<div><h1 className="text-xl font-semibold">Agent templates</h1>
							<p className="text-muted-foreground">Reuse instructions, settings and data contracts across workflows.</p></div>
					</div>
					{canManage && <Button disabled={busy || !query.data} onClick={() => create()}><Plus />New template</Button>}
				</div>
				<div className="flex flex-wrap items-center justify-between gap-3">
					<div className="flex flex-wrap gap-3">
						{filters.map(f => <Pressable key={f} aria-pressed={filter === f}
							className="border-b-2 border-transparent py-1 text-muted-foreground aria-pressed:border-foreground aria-pressed:text-foreground"
							onClick={() => navigate({ filter: f })}>{f}{f === "Drafts" && count > 0 && " (" + count + ")"}</Pressable>)}
					</div>
					<Input type="search" className="h-8 @2xl:max-w-64" aria-label="Find a template" placeholder="Find a template"
						value={search} onChange={e => navigate({ search: e.target.value })} />
				</div>
				{pending && <p role="status">{pending}</p>}
				{error && <p className="text-error" role="alert">{error}</p>}
				{(filter === "All" || filter === "Drafts" || filter === "Project") && (count > 0 || filter === "Drafts") &&
					<div className={panel}>
						<h2 className="font-semibold">Working drafts</h2>
						{matchingLocal.map(localRow)}
						{matchingSaved.map(t => <Pressable key={t.ref}
							className="block w-full rounded-lg p-2 text-left hover:bg-muted" disabled={busy} onClick={() => resume(t)}>
							<strong>{titleOf(t)}</strong> · {t.ref} · Resume draft
						</Pressable>)}
						{!matchingLocal.length && !matchingSaved.length && <p>{search ? "No matching drafts." : "No working drafts."}</p>}
					</div>}
				{filter !== "Drafts" && query.data && <div className={panel}>
					<TemplateList templates={filtered} search={search} archived={filter === "Archived"} choose={t => {
						origin.current = document.activeElement as HTMLElement;
						navigate({ ref: t.ref });
					}} />
				</div>}
			</div>
		</div>
		{deeper && <div className="flex shrink-0 flex-wrap items-center gap-2 px-4 py-2">
			<Button ref={backButton} variant="quiet" size="sm" onClick={back}><ArrowLeft />{intent ? "Back to workflow" : key && ref ? "Back to version" : "Back to templates"}</Button>
			{intent && <span className={subtle}>{scope.projectId} · {scope.hostId}</span>}
		</div>}
		{query.isError ? <p className="p-4" role="alert">{query.error.message} <button className="underline" onClick={() => query.refetch()}>Retry</button></p> :
			!query.data && <p className="p-4" role="status">Loading agent templates…</p>}
		{ref && <div hidden={!!key} className="min-h-0 overflow-auto">
			<div className="mx-auto max-w-4xl space-y-4 p-4">
				{pending && <p role="status">{pending}</p>}
				{error && <p role="alert" className="text-error">{error}</p>}
				{query.data && !current && !query.isFetching && <p role="alert">Version unavailable · {ref}. Check the project or choose another version.</p>}
				{current && exact && <>
					<div className="flex flex-wrap items-center justify-between gap-3">
						<div><h1 className="text-xl font-semibold">{titleOf(current)} · v{versionOf(ref)}</h1>
							<p className={subtle}>{provenance(current)} · {ref}{current.archived && " · Archived"}</p></div>
						{canManage && !intent && <div className="flex flex-wrap gap-2">
							{!current.included && !current.archived && nextVersion(ref, taken) &&
								<Button disabled={busy} onClick={() => create(exact, ref)}>Edit as v{versionOf(nextVersion(ref, taken)!)}</Button>}
							<Button variant={current.included ? "primary" : "outline"} disabled={busy} onClick={() => create(exact)}>
								{current.included ? "Duplicate to project" : "Duplicate"}
							</Button>
							{!current.included && <Button variant="quiet" disabled={busy}
								onClick={() => current.archived ? archive(current) : setConfirm(current)}>{current.archived ? "Restore" : "Archive"}</Button>}
						</div>}
					</div>
					{confirm && <div className={panel}>
						<p>Archive every version? This hides the family from future selection. Existing workflows and runs keep their exact links.</p>
						<Button variant="outline" disabled={busy} onClick={() => setConfirm(undefined)}>Cancel</Button>{" "}
						<Button disabled={busy} onClick={() => archive(confirm)}>Archive template</Button>
					</div>}
					{published?.ref === ref && <div className={panel}>
						<p role="status">Published v{versionOf(ref)}. {published.base && "Existing workflows still use v" + versionOf(published.base) + "."}</p>
						{published.base && <TemplateUses scope={scope} target={published.base} open={open} />}
						{intent && "link" in intent && <>
							<p>The step is still independent. Review the exact version before linking it.</p>
							<Button variant="outline" onClick={close}>Leave independent</Button>{" "}
							<Button onClick={() => { intent.link(ref); close(); }}>Review link to v{versionOf(ref)}</Button>
						</>}
					</div>}
					<div className="grid items-start gap-4 @3xl:grid-cols-[3fr_2fr]">
						<div className={panel}><TemplateSummary doc={exact} /></div>
						<div className={panel}><TemplateUses scope={scope} target={ref} open={intent ? undefined : open} /></div>
					</div>
				</>}
			</div>
		</div>}
		{draft && <div className="min-h-0 overflow-auto">
			<div className="mx-auto max-w-6xl p-4">
				<AgentTemplateEditor key={key} draft={draft} store={store} scope={scope} back={back} published={(ref, base) => {
					if (list.current) list.current.scrollTop = 0;
					origin.current = null;
					navigate({ key: undefined, ref });
					setPublished({ ref, base });
				}} />
			</div>
		</div>}
	</section>;
}
