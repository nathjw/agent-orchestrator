import { useEffect, useEffectEvent, useState, type ReactNode } from "react";
import { openingEntry, openingHint, openings, baseline, guidance, noConnection, workflowEntry, type Health, type WorkflowSelection } from "./workflow-source";

type Row = { id: string; name: string; scope: string };
type Discovery = { health: Health; nextPage?: number; repositories?: Row[]; repository?: string; repositoryId?: string; workflows?: (Row & { path: string })[] };
export type DiscoveryRequest = { kind: "repositories" | "workflows"; scope: string; page: number };
type Read = (request: DiscoveryRequest, signal: AbortSignal) => Promise<Discovery>;
type Choice = { value: string; label: string; id?: string };
type Result = { key: string; choices: Choice[]; next?: number; error?: string };

function useChoices(key: string, request: Omit<DiscoveryRequest, "page">, read: Read, validate: (result: Discovery) => Choice[]) {
	const [result, setResult] = useState<Result>();
	const [page, setPage] = useState({ key, number: 1 });
	if (page.key !== key) {
		setPage({ key, number: 1 });
		setResult(undefined);
	}
	const number = page.key === key ? page.number : 1;
	const load = useEffectEvent(async (signal: AbortSignal) => {
		const data = await read({ ...request, page: number }, signal);
		const issue = guidance(data.health);
		if (issue) return { key, choices: [], error: issue + (data.health.nextPollAt ? " Retry after " + new Date(data.health.nextPollAt).toLocaleString() + "." : "") };
		const next = data.nextPage;
		if (!data.health.succeededAt || !Number.isFinite(Date.parse(data.health.succeededAt)) || next !== undefined && (!Number.isInteger(next) || next <= number || next > 200)) throw new Error();
		const choices = validate(data);
		if (choices.length > 100) throw new Error();
		return { key, choices, next };
	});
	useEffect(() => {
		if (!key) return;
		const control = new AbortController();
		void load(control.signal).then(data => {
			if (control.signal.aborted) return;
			setResult(old => {
				const previous = number > 1 && old?.key === key && !data.error ? old.choices : [];
				return { ...data, choices: [...new Map([...previous, ...data.choices].map(c => [c.value, c])).values()] };
			});
		}, () => {
			if (!control.signal.aborted) setResult({ key, choices: [], error: "Discovery failed. Check access on the host and refresh." });
		});
		return () => control.abort();
	}, [key, number]);
	const current = result?.key === key ? result : undefined;
	const loading = !!key && (!current || current.next === number);
	const more = current?.next && !loading ? () => setPage({ key, number: current.next! }) : undefined;
	return { choices: current?.choices ?? [], loading, more, error: current?.error };
}

// Names are display hints for the current connection only. Never authorize
// a choice, preview or save from this cache, or apply it to frozen evidence.
const labels = new WeakMap<object, Map<string, string>>();
export function workflowLabel(owner?: object, scope?: string) {
	return owner && scope ? labels.get(owner)?.get(scope) : undefined;
}

export function useWorkflowPicker(identity: string, entries: Parameters<typeof workflowEntry>[0][], selection: WorkflowSelection | undefined,
	scope: string | undefined, read: Read, owner?: object) {
	const [generation, refresh] = useState(0);
	const opening = selection?.opening;
	const roots = entries.filter(e => e.source.discoverWorkflows && workflowEntry(e));
	const available = openings.filter(kind => entries.some(e => e.source.id === kind.source && openingEntry(e) &&
		roots.some(root => root.source.scope === e.source.scope && root.source.resource === e.source.resource)));
	const allowed = (scope: string, name: string) => !opening || entries.some(e => e.source.id === opening && e.source.scope === scope && e.source.resource === name && openingEntry(e));
	const connections = roots.map(({ source: s }, i) => ({ value: s.scope, label: "GitHub · " + s.resource +
		(roots.some(e => e.source.scope !== s.scope && e.source.resource === s.resource) ? " · Connection " + (i + 1) : "") }));
	const connection = connections.find(c => c.value === selection?.connection)?.value ?? "";
	const key = selection && identity && connection ? JSON.stringify([identity, generation, connections, connection, opening]) : "";
	const repositories = useChoices(key, { kind: "repositories", scope: connection }, read, data =>
		(data.repositories ?? []).map(r => {
			if (!roots.some(e => e.source.scope === r.scope && e.source.resource === r.name) || !validId(r.id)) throw new Error();
			return { value: r.scope, label: r.name, id: r.id };
		}));
	const choices = repositories.choices.filter(c => allowed(c.value, c.label));
	const repository = choices.find(c => c.value === selection?.repository && (!selection.repositoryId || c.id === selection.repositoryId));
	const workflows = useChoices(repository && !opening ? JSON.stringify([key, repository]) : "", { kind: "workflows", scope: repository?.value ?? "" }, read, data => {
		if (data.repositoryId !== repository?.id || data.repository !== repository?.label) throw new Error();
		return (data.workflows ?? []).map(w => {
			if (!validId(w.id) || w.scope !== repository?.value + "." + w.id || typeof w.name !== "string" || !w.name || typeof w.path !== "string" || !w.path) throw new Error();
			return { value: w.scope, label: w.name + " · " + w.path };
		});
	});
	const selected = opening ? (repository?.value === scope ? repository : undefined) : workflows.choices.find(c => c.value === scope);
	useEffect(() => {
		if (!owner || !scope || !selection || opening) return;
		if (!selected) {
			labels.get(owner)?.delete(scope);
			return;
		}
		const names = labels.get(owner) ?? new Map<string, string>();
		names.set(scope, selected.label);
		labels.set(owner, names);
	}, [owner, scope, selected, selection, opening]);
	function selectKind(kind: string, previous?: WorkflowSelection) {
		const opening = available.find(item => item.source === kind)?.source;
		const connection = previous?.connection || (connections.length === 1 ? connections[0].value : "");
		const repository = opening && previous?.repository || "";
		return { opening, connection, repository, repositoryId: repository ? previous?.repositoryId : undefined };
	}
	return { available, selectKind, connections, connection, repositories: { ...repositories, choices }, repository, workflows, selected, refresh: () => refresh(g => g + 1) };
}
const validId = (id: string) => typeof id === "string" && /^[1-9]\d{0,18}$/.test(id);

export type Picker = ReturnType<typeof useWorkflowPicker>;
export function WorkflowPicker({ picker, selection, scope, update, choice, action }: {
	picker: Picker; selection: WorkflowSelection; scope: string; update: (selection: WorkflowSelection, scope: string) => void;
	choice: (label: string, value: string, options: Choice[], change: (value: string) => void) => ReactNode;
	action: (label: string, click: () => void) => ReactNode;
}) {
	const { connections, connection, repositories, repository, workflows, selected } = picker;
	const { opening } = selection;
	const error = repositories.error || workflows.error;
	return <>
		{connections.length ? !(opening && connections.length === 1 && connection) && choice("Connection", connection, connections, value => update({ opening, connection: value, repository: "" }, "")) :
			<p role="alert">{noConnection}</p>}
		{repositories.loading && <small role="status">Verifying GitHub access…</small>}
		{repositories.choices.length > 0 && <>
			<small>Verified by the host · Read only</small>
			{choice("Repository", repository?.value ?? "", repositories.choices, value =>
				update({ opening, connection, repository: value, repositoryId: repositories.choices.find(c => c.value === value)?.id }, opening ? value : ""))}
		</>}
		{repositories.more && action("More repositories", repositories.more)}
		{connection && !error && !repositories.loading && !repositories.more && !repository && (!repositories.choices.length || selection.repository) &&
			<p role="alert">Repository unavailable. Check repository access on the host.</p>}
		{workflows.loading && <small role="status">Checking workflows…</small>}
		{workflows.choices.length > 0 && choice("Workflow", selected?.value ?? "", workflows.choices, value => update(selection, value))}
		{workflows.more && action("More workflows", workflows.more)}
		{!opening && repository && !error && !workflows.loading && !workflows.more && !selected && (!workflows.choices.length || scope) &&
			<p role="alert">{scope ? "Selected workflow unavailable. Check access or choose a replacement." : "No workflows available. Check Actions access on the host."}</p>}
		{error && <p role="alert">{error}</p>}
		{connection && action("Refresh connection", picker.refresh)}
		<small>{opening ? openingHint : baseline}</small>
	</>;
}
