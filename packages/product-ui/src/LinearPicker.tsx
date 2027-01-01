import { useEffect, useEffectEvent, useState, type ReactNode } from "react";
import { disconnected, linearBaseline, linearCadence, linearCoverage, linearEntry, linearGuidance, linearId,
	priorities, type LinearDraft, type linearEvidence } from "./linear-source";
import type { Health } from "./workflow-source";

type Row = { id: string; name: string; teamId?: string; scope?: string };
type Option = { value: string; label: string };
type Kind = "workspace" | "teams" | "labels" | "statuses";
type Read = (request: { scope: string; kind: Kind; after?: string }, signal: AbortSignal) =>
	Promise<{ choices?: Row[]; workspaceId?: string; workspaceName?: string; health: Health; nextCursor?: string }>;
type Result = { key: string; rows: Row[]; name?: string; next?: string; error?: string };

function usePage(identity: string, scope: string, resource: string, kind: Kind, read: Read, selected?: string) {
	const key = identity && JSON.stringify([identity, scope, resource, kind]);
	const [result, setResult] = useState<Result>();
	const [page, setPage] = useState<{ key: string; after?: string; pages: number }>({ key, pages: 0 });
	if (page.key !== key) {
		setPage({ key, pages: 0 });
		setResult(undefined);
	}
	const after = page.key === key ? page.after : undefined;
	const load = useEffectEvent(async (signal: AbortSignal): Promise<Result> => {
		const data = await read({ scope, kind, after }, signal);
		const error = linearGuidance(data.health);
		if (error) return { key, rows: [], error };
		const { workspaceName: name, workspaceId, choices: rows = [], nextCursor: next } = data;
		if (!workspaceId || !linearId.test(workspaceId) || resource !== "discover" && workspaceId !== resource ||
			!name || typeof name !== "string" || !data.health.succeededAt || !Number.isFinite(Date.parse(data.health.succeededAt)) ||
			next !== undefined && (next === after || !/^[A-Za-z0-9_./+=:-]{1,512}$/.test(next)) ||
			!Array.isArray(rows) || rows.length > 50 || rows.some(row => typeof row.id !== "string" || !linearId.test(row.id) || !row.name || typeof row.name !== "string" ||
				(row.teamId !== undefined || kind === "statuses") && !linearId.test(row.teamId ?? "") ||
				kind === "labels" && row.scope !== scope + "." + row.id)) throw new Error();
		return { key, name, rows, next };
	});
	useEffect(() => {
		if (!key) return;
		const control = new AbortController();
		void load(control.signal).then(data => {
			if (control.signal.aborted) return;
			setResult(old => {
				const prior = after && old?.key === key && !data.error ? old.rows : [];
				return { ...data, rows: [...new Map([...prior, ...data.rows].map(r => [r.id, r])).values()] };
			});
		}, () => {
			if (!control.signal.aborted) setResult({ key, rows: [], error: "Couldn’t verify Linear. Check read-only access on the host and refresh." });
		});
		return () => control.abort();
	}, [key, after]);
	const current = result?.key === key ? result : undefined;
	const loading = !!key && (!current || !!after && current.next === after);
	// Follow a saved ID past the first page, with an explicit continuation
	// after five pages so a large workspace cannot exhaust the host budget.
	const next = current?.next;
	const seek = !!(next && !loading && selected && !current.rows.some(r => r.id === selected));
	const automatic = seek && page.pages < 4;
	useEffect(() => {
		if (automatic) setPage({ key, after: next, pages: page.pages + 1 });
	}, [automatic, key, next, page.pages]);
	const more = next && !loading && !automatic ? () => setPage({ key, after: next, pages: 0 }) : undefined;
	return { rows: current?.rows ?? [], loading: loading || automatic, more, seek, name: current?.name, error: current?.error };
}

// Only look up names when the user opens Linear with multiple bindings.
// A name never substitutes for a verified workspace or a child scope.
function useWorkspaceNames(key: string, roots: Parameters<typeof linearEntry>[0][], read: Read) {
	const [names, setNames] = useState<{ key: string; labels: Map<string, string> }>();
	const load = useEffectEvent(async (signal: AbortSignal) => {
		const labels = new Map<string, string>();
		for (const { source } of roots.slice(0, 8)) {
			if (signal.aborted) return;
			try {
				const data = await read({ kind: "workspace", scope: source.scope }, signal);
				if (signal.aborted) return;
				if (data.workspaceId === source.resource && typeof data.workspaceName === "string" &&
					data.health.succeededAt && !linearGuidance(data.health)) {
					labels.set(source.scope, data.workspaceName);
					setNames({ key, labels: new Map(labels) });
				}
			} catch { /* The selected workspace reports its own access failure. */ }
		}
	});
	useEffect(() => {
		if (!key) return;
		const controller = new AbortController();
		void load(controller.signal);
		return () => controller.abort();
	}, [key]);
	return names?.key === key ? names.labels : undefined;
}

function options(rows: Row[]): Option[] {
	return rows.map(r => {
		const others = rows.filter(o => o.id !== r.id && o.name === r.name);
		const suffix = r.id.slice(-8);
		const unique = others.some(o => o.id.endsWith(suffix)) ? r.id : suffix;
		return { value: r.id, label: r.name + (others.length ? " · " + unique : "") };
	});
}

export function useLinearPicker(identity: string, entries: Parameters<typeof linearEntry>[0][], draft: LinearDraft | undefined, read: Read, editing = false) {
	const [generation, refresh] = useState(0);
	const roots = entries.filter(e => e.source.discoverLinear && linearEntry(e));
	const scope = draft?.linear ?? "";
	const source = roots.find(e => e.source.scope === scope)?.source;
	const resource = source?.resource ?? "";
	const key = identity && source ? JSON.stringify([identity, generation, scope, resource]) : "";
	const discovery = resource === "discover";
	const input = (field: string) => draft?.rules.find(r => r.field === field)?.input ?? "";
	const teamId = input("teamId");
	const statusId = input("statusId");
	const teams = usePage(key, scope, resource, discovery ? "workspace" : "teams", read, teamId);
	const nameKey = identity && editing && draft && roots.length > 1 ? JSON.stringify([identity, generation, roots.map(r => r.source.scope)]) : "";
	const names = useWorkspaceNames(nameKey, roots, read);
	const workspaces = options(roots.map(({ source: s }) => ({
		id: s.scope, name: s.scope === scope && teams.name || names?.get(s.scope) || s.resource!,
	})));
	const team = teams.rows.find(r => r.id === teamId);
	// The label is bound by workspace scope. A saved rule may have no
	// team predicate, even when the label itself belongs to a team.
	const selectedScope = draft?.scope ?? "";
	const canReadLabels = !!teams.name && !discovery && (teamId ? !!team : !!selectedScope);
	const teamKey = canReadLabels ? JSON.stringify([key, teamId]) : "";
	const labels = usePage(teamKey, scope, resource, "labels", read, selectedScope.split(".")[1]);
	const states = usePage(teamKey, scope, resource, "statuses", read, statusId);
	const labelRows = labels.rows.filter(r => !teamId || !r.teamId || r.teamId === teamId);
	const label = labelRows.find(r => r.scope === selectedScope);
	const statusTeam = teamId || label?.teamId;
	const statuses = states.rows.filter(r => !statusTeam || r.teamId === statusTeam);
	const status = statuses.find(r => r.id === statusId);
	const priority = input("priority");
	const loading = teams.loading || labels.loading || states.loading;
	const error = teams.error || labels.error || states.error ||
		(!source && (scope || !roots.length) ? disconnected : discovery && teams.name ? "Ask the host owner to bind this workspace before choosing a team." :
			!loading && teams.name && !teams.more && !team && (teamId || !selectedScope && !teams.rows.length) ? "Team unavailable. Review team access or choose another team." :
			!loading && canReadLabels && !labels.more && !label && (draft?.scope || !labelRows.length) ? "Label no longer visible in this team. Check access or choose another label." :
			!loading && canReadLabels && !states.more && statusId && !status ? "Status unavailable. Choose another status or explicitly clear this filter." : undefined);
	const ready = !!(canReadLabels && label && (!statusId || status) && !loading && !error);
	const summary = teams.name ? [teams.name, team?.name ?? (!teamId && selectedScope ? "Any team" : ""), options(labelRows).find(r => r.value === label?.id)?.label,
		priority && priorities[Number(priority)], status?.name].filter(Boolean).join(" · ") : "";
	const continueSearch = [teams, labels, states].find(page => page.seek && page.more)?.more;
	return { continueSearch, workspaces, scope, teams, teamId, selectedScope, canReadLabels, labels, labelRows, label, states, statuses, statusId, priority,
		loading, error, ready, summary, refresh: () => refresh(g => g + 1), coverage: source?.coverage };
}

export type LinearPickerState = ReturnType<typeof useLinearPicker>;
export function LinearPicker({ picker, update, choice, action }: {
	picker: LinearPickerState;
	update: (linear: string, scope: string, rules: { field: string; operator: "equals"; input: string }[]) => void;
	choice: (label: string, value: string, options: Option[], change: (value: string) => void) => ReactNode;
	action: (label: string, click: () => void) => ReactNode;
}) {
	const { workspaces, scope, teams, teamId, selectedScope, canReadLabels, labels, labelRows, label, states, statuses, statusId, priority } = picker;
	function select(id: string, child = "", level = "", status = "") {
		const rules = [["teamId", id], ["priority", level], ["statusId", status]].filter(([, input]) => input)
			.map(([field, input]) => ({ field, input, operator: "equals" as const }));
		update(scope, child, rules);
	}
	return <>
		{!!workspaces.length && choice("Workspace", scope, workspaces, root => { if (root !== scope) update(root, "", []); })}
		{(!!teams.rows.length || canReadLabels) && choice("Team", teamId || (selectedScope ? "any" : ""),
			[...(selectedScope ? [{ value: "any", label: "Any team" }] : []), ...options(teams.rows)], value => {
				const id = value === "any" ? "" : value;
				if (id !== teamId) select(id, selectedScope, priority, statusId);
			})}
		{teams.more && action("More teams", teams.more)}
		{canReadLabels && <>
			{choice("Label", label?.id ?? "", options(labelRows), id => select(teamId, labelRows.find(r => r.id === id)!.scope, priority, statusId))}
			{labels.more && action("More labels", labels.more)}
			{label && <>
				{choice("Priority", priority || "any", [{ value: "any", label: "Any priority" }, ...priorities.map((label, i) => ({ value: String(i), label }))],
					value => select(teamId, label.scope, value === "any" ? "" : value, statusId))}
				{choice("Status", statusId || "any", [{ value: "any", label: "Any status" }, ...options(statuses)],
					value => select(teamId, label.scope, priority, value === "any" ? "" : value))}
				{states.more && action("More statuses", states.more)}
			</>}
		</>}
		{picker.loading && <small role="status">Checking Linear access…</small>}
		{picker.error && <p role="alert" className="hint text-warning">{picker.error}</p>}
		{scope && action("Refresh connection", picker.refresh)}
		<small className="block text-muted-foreground">{linearCadence} {linearBaseline} {picker.coverage || linearCoverage}</small>
	</>;
}

export function LinearEvidence({ evidence }: { evidence: ReturnType<typeof linearEvidence> }) {
	if (!evidence) return null;
	const { key, fields, issue, change, scope, occurredAt } = evidence;
	return <details className="attempt-reference select-text text-xs [overflow-wrap:anywhere]">
		<summary className="cursor-pointer font-medium">View {key} · Issue evidence</summary>
		<p>Label added · {priorities[fields.priority?.integer!]}</p>
		<p>Observed change · {new Date(occurredAt).toLocaleString()}</p>
		<p>Issue · {issue}</p><p>History entry · {change}</p>
		<p>Team · {fields.teamId?.text}</p><p>Status · {fields.statusId?.text}</p>
		<p>Label · {scope.split(".")[1]}</p>
	</details>;
}
