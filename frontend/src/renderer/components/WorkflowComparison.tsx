import { conversationPolicy } from "../lib/workflow-language";
import { draftOutputs } from "../lib/workflow-outputs";
import { identityOf, isRecord, type Fields, type Value } from "../lib/workflow-session";
import type { Catalogue } from "../lib/workflow-definitions";
import { agentSettings } from "../lib/workflow-ports";
import { portableAgent } from "../lib/agent-templates";
import { label, record, workflowGraph } from "../lib/workflow-graph";
import { compareSteps } from "./WorkflowPreview";
import { codeBlock, subtle } from "./AgentTemplateSummary";

const fieldNames: Record<string, string> = {
	agents: "Workflow agents", template: "Template link", instructions: "Reusable instructions", prompt: "Step prompt",
	deliverable: "Present for acceptance", with: "Bindings", inputs: "Inputs", outputs: "Outputs", returns: "Result", validate: "Validators", types: "Data types",
	repeat: "Repeat limit", forward: "Forwarded events", roster: "Review roster", call: "Workflow call", human: "Human decision",
	requireNotes: "Required notes", watch: "Event handlers", signals: "Signals", if: "Condition", end: "Outcome", reason: "What happened?", guidance: "Suggested next step",
};
const name = (field: string) => Object.hasOwn(fieldNames, field) ? fieldNames[field] : label(field);
const show = (value?: Value) => value === undefined ? "Absent" : typeof value === "string" ? value : JSON.stringify(value);
type Difference = { path: string; before?: Value; after?: Value };
function differences(a?: Value, b?: Value, path = ""): Difference[] {
	if (a === b) return [];
	if (isRecord(a) && isRecord(b)) {
		return [...new Set([...Object.keys(a), ...Object.keys(b)])].flatMap(key =>
			differences(Object.hasOwn(a, key) ? a[key] : undefined, Object.hasOwn(b, key) ? b[key] : undefined, path + "/" + key.replaceAll("~", "~0").replaceAll("/", "~1")));
	}
	if (Array.isArray(a) && Array.isArray(b))
		return Array.from({ length: Math.max(a.length, b.length) }, (_, i) => differences(a[i], b[i], path + "/" + i)).flat();
	return [{ path, before: a, after: b }];
}

export function WorkflowComparison({ before, after, catalogue }: { catalogue?: Catalogue; before?: Fields; after?: Fields }) {
	if (!before || !after) return <p>Exact document unavailable. Open the source to check this version.</p>;
	const changes = differences(before, after);
	const rows: Difference[] = [];
	const root = (doc: Fields) => Object.fromEntries(Object.entries(doc).filter(([k]) => !["id", "steps", "watch", "deliverable"].includes(k)));
	const summary = (a: Fields, b: Fields, prefix = "") => {
		for (const change of differences(a, b)) {
			const [field, ...keys] = change.path.slice(1).split("/");
			if (prefix && field === "session" && !keys.length && a.agent && b.agent) {
				rows.push({ path: prefix + " · When this step runs again", before: conversationPolicy(change.before), after: conversationPolicy(change.after) });
				continue;
			}
			rows.push({ ...change, path: [prefix, name(field), ...keys.map(k => Object.hasOwn(fieldNames, k) ? name(k) : k)].filter(Boolean).join(" · ") });
		}
	};
	summary(root(before), root(after));
	const selected = (doc: Fields) => {
		const result = draftOutputs(doc, catalogue);
		return result.invalid ? "Unavailable" : result.needsDeliverable ? "Choose the file to present" : result.deliverable && result.deliverable + (result.explicit ? "" : " · Automatic");
	};
	const fromPort = selected(before), toPort = selected(after);
	if (fromPort || toPort) rows.unshift({ path: "Present for acceptance", before: fromPort, after: toPort });
	for (const alias of Object.keys(record(before.agents))) {
		const a = record(record(before.agents)[alias]), b = record(record(after.agents)[alias]);
		if (!Object.hasOwn(record(after.agents), alias) || a.template === b.template) continue;
		if (!a.template || !b.template) rows.push({ path: "Agent source · " + alias, before: a.template ?? "Independent", after: b.template ?? "Independent" });
		if (!catalogue) continue;
		const old = agentSettings(alias, before, catalogue), next = agentSettings(alias, after, catalogue);
		if (old && next) {
			const left = portableAgent(old, a.template ? old : before);
			const right = portableAgent(next, b.template ? next : after);
			if (identityOf(left) === identityOf(right)) rows.push({ path: alias + " · Same definition", before: "Unchanged", after: "Unchanged" });
			else summary(left, right, alias);
		} else rows.push({ path: alias + " · Definition unavailable", before: a.template, after: b.template });
	}
	const from = workflowGraph(before), to = workflowGraph(after);
	if (from && to && changes.some(c => /^\/(steps|watch)(\/|$)/.test(c.path))) {
		const { previous, removed, moved } = compareSteps(from, to, true);
		for (const node of removed) rows.push({ path: "Removed · " + node.title, before: node.detail });
		for (const node of to.nodes.values()) {
			const old = previous.get(node);
			if (!old) { rows.push({ path: "Added · " + node.title, after: node.detail }); continue; }
			if (moved.has(node)) rows.push({ path: "Moved · " + node.title, before: old.index + 1, after: node.index + 1 });
			const own = (doc: Fields) => Object.fromEntries(Object.entries(doc).filter(([k]) => !["steps", "parallel", "then", "else"].includes(k)));
			if (identityOf(old.value) !== identityOf(node.value)) summary(own(old.value), own(node.value), node.title);
		}
	}
	return <div className="min-w-0 space-y-2 [overflow-wrap:anywhere]">
		{!rows.length && <p>{changes.every(c => c.path === "/id") ? "Workflow content unchanged." : "See the exact field changes below."}</p>}
		{rows.map(({ path, before, after }, i) => <div className="grid gap-1 border-t border-border py-2 @2xl:grid-cols-[1fr_1fr_auto_1fr] @2xl:gap-3" key={i}>
			<strong>{path}</strong><span className="whitespace-pre-wrap text-muted-foreground">{show(before)}</span>
			<span aria-label="to">→</span><span className="whitespace-pre-wrap">{show(after)}</span>
		</div>)}
		<details className={subtle}><summary className="cursor-pointer">Exact field changes ({changes.length})</summary>
			<pre className={codeBlock}>{changes.map(c => c.path + "\n− " + (JSON.stringify(c.before) ?? "Absent") + "\n+ " + (JSON.stringify(c.after) ?? "Absent")).join("\n")}</pre>
		</details>
	</div>;
}
