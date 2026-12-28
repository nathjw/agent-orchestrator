import { consequence, decisionRound } from "../lib/workflow-status";
import { presentationText } from "../lib/workflow-outputs";
import { useLayoutEffect, useRef, useState } from "react";
import type { components } from "../../api/schema";
import type { TemplateScope } from "../hooks/useAgentTemplates";
import { apiErrorException } from "../lib/api-error-exception";
import { clientForSessionHost } from "../lib/host-clients";
import { technical, diagnostic, definitionProblem, type Diagnostic } from "../lib/workflow-diagnostics";
import type { Definition } from "../lib/workflow-definitions";
import { conversationPolicy, dataType, label, operation, port, versionName } from "../lib/workflow-language";
import { indexMap } from "../lib/workflow-run-map";
import { nodeTitle, type Card, type Node } from "../lib/workflow-run";
import { Button } from "./ui/button";
import { Pressable } from "./ui/pressable";
import { Dialog, DialogContent, DialogDescription, DialogTitle, DialogTrigger } from "./ui/dialog";
import { Check, FlaskConical, Play, RotateCcw } from "./app-icons";
import { workflowIcon } from "./WorkflowThumbnail";
import { codeBlock, subtle } from "./AgentTemplateSummary";

import { taskRequirements } from "./WorkflowBriefing";
import { WorkflowEnding } from "./WorkflowEnding";
import { SampleReply } from "./WorkflowTryReply";

type Schema = components["schemas"];
type Trace = Schema["WorkflowSimulationTrace"];
type Answer = Schema["WorkflowSampleAnswer"];
type Step = Schema["WorkflowSimulationStep"];
type Props = {
	scope: TemplateScope;
	definition: Definition;
	repair: (issue?: Diagnostic) => void;
	disabled?: boolean;
};

const field = "block mt-1 w-full min-w-0 rounded-md border border-border bg-background p-2 text-sm";
const initial = { prompt: "Check the upload size limit and explain the boundary.", files: "brief.md, design.md", inputs: "", scenario: "" };

// Mounted alongside the editor, scoped by its host, connection, project and
// local document. Closing the dialog never writes to the editor's history.
export function WorkflowTry({ scope, definition, repair, disabled }: Props) {
	const [open, show] = useState(false);
	const [form, edit] = useState(() => {
		const contract = taskRequirements(definition);
		if (!contract) return initial;
		return { ...initial, files: contract.files.minItems === 0 ? "" : initial.files };
	});
	const [result, setResult] = useState<{ source: string; form: typeof initial; trace: Trace; submitted: Answer[] }>();
	const [error, fail] = useState<Error>();
	const [busy, loading] = useState(false);
	const [position, move] = useState({ at: 0, inspect: 0 });
	const controller = useRef<AbortController | undefined>(undefined);
	const { source, published, ref } = definition;
	const changed = result && result.source !== source;
	const trace = result?.trace;
	const current = !changed && result?.form === form && !error && !busy ? trace : undefined;

	function abort() {
		controller.current?.abort();
		loading(false);
	}
	useLayoutEffect(() => {
		abort();
		fail(undefined);
		return () => controller.current?.abort();
	}, [source]);
	function change(next: typeof form) {
		abort();
		fail(undefined);
		edit(next);
	}
	async function replay(next = form, answers: Answer[] = [], end = false, fresh = false) {
		abort();
		const request = new AbortController();
		controller.current = request;
		fail(undefined);
		loading(true);
		try {
			const { data, error } = await clientForSessionHost(scope.hostId).POST("/api/v1/projects/{projectId}/workflows/simulate", {
				params: { path: { projectId: scope.projectId } }, signal: request.signal,
				body: {
					source, published: published ? ref : undefined, snapshot: changed || fresh ? undefined : trace?.snapshot,
					scenario: next.scenario, prompt: next.prompt, inputs: next.inputs,
					files: next.files.split(",").map(f => f.trim()).filter(Boolean), answers,
				},
			});
			if (request.signal.aborted) return;
			if (!data || error) throw apiErrorException(error, "Simulation unavailable on this host.");
			const accepted = { ...next, scenario: data.scenario };
			edit(accepted);
			setResult({ source, form: accepted, trace: data, submitted: answers });
			const at = end || data.status === "invalid" ? Math.max(0, data.steps.length - 1) : 0;
			move({ at, inspect: target(data, at) });
		} catch (e) {
			if (!request.signal.aborted) fail(e as Error);
		} finally {
			if (!request.signal.aborted) loading(false);
		}
	}
	const issue = diagnostic(error);
	const ports = Object.entries(trace?.ports ?? {});
	// Earlier API v1 simulators always read these two canonical ports from
	// the top-level replay fields. Current traces explicitly identify them.
	const legacy = trace?.requirements === undefined ? trace?.ports : undefined;
	const promptPort = trace?.promptPort ?? (legacy?.prompt?.replace(/\?$/, "") === "Text" ? "prompt" : undefined);
	const filesPort = trace?.filesPort ?? (legacy?.files?.replace(/\?$/, "") === "Artifact[]" ? "files" : undefined);
	const extra = ports.filter(([k]) => k !== promptPort && k !== filesPort);
	return <Dialog open={open} onOpenChange={value => {
		show(value);
		if (!value) abort();
		else if (!result) void replay();
	}}>
		<DialogTrigger asChild><Button variant="outline" size="sm" disabled={disabled}><FlaskConical />Try workflow</Button></DialogTrigger>
		<DialogContent className="workflow-page @container h-[min(94dvh,840px)] max-w-[min(96vw,1140px)] gap-0 overflow-hidden p-0 text-sm [overflow-wrap:anywhere]"
			onKeyDown={e => e.stopPropagation()}>
			<header className="shrink-0 space-y-1 border-b border-border px-4 py-3 pr-10">
				<div className="flex flex-wrap items-center gap-x-3 gap-y-1">
					<DialogTitle className="text-lg">Try workflow</DialogTitle>
					<strong className="flex items-center gap-1 rounded-md bg-status-working/10 px-2 py-1 text-xs text-status-working"><FlaskConical className="size-4" />Simulation only</strong>
					<span className={subtle}>{published ? "Published" : "Working copy"} · {ref}</span>
				</div>
				<DialogDescription className={subtle}>This example uses no tokens, starts no agents, changes no files and sends nothing to GitHub. Sources are fictional. No web requests are made. It grants no approvals.</DialogDescription>
			</header>
			<div className="max-h-[36%] shrink-0 space-y-2 overflow-auto border-b border-border bg-muted/30 px-4 py-2">
				{current && presentationText(current) && <p className="font-medium">{presentationText(current)}{current.deliverable && " · On success in Planning only"}</p>}
				{trace && <div className="flex flex-wrap items-center gap-2">
					<label className="flex min-w-0 max-w-full items-center gap-2"><span className="shrink-0">Example</span>
						<select aria-label="Example" className="min-w-0 rounded-md border border-border bg-background p-1.5" value={form.scenario}
							onChange={e => {
								const next = { ...form, scenario: e.target.value };
								change(next);
								void replay(next);
							}}>
							{trace.scenarios.map(s => <option key={s}>{s}</option>)}
						</select>
					</label>
					<details className="min-w-0 open:w-full">
						<summary className="cursor-pointer font-medium">Sample inputs</summary>
						<div className="grid gap-3 py-2 @2xl:grid-cols-2">
							{promptPort && <label>Sample prompt<textarea className={field} rows={2} value={form.prompt} onChange={e => change({ ...form, prompt: e.target.value })} /></label>}
							{form.scenario === "No source files" ? <p>This example leaves the file list empty.</p> : filesPort && <label>Mock files · comma-separated names<input className={field} value={form.files} onChange={e => change({ ...form, files: e.target.value })} /></label>}
							{(extra.length > 0 || form.inputs !== "") && <label>Other inputs · JSON or YAML
								<span className={"block " + subtle}>{extra.length
									? extra.map(([k, v]) => k + " · " + dataType(v)).join(", ") + ". Use sample:design.md for a file."
									: "This draft no longer has other inputs. Clear this field to replay."}</span>
								<textarea className={field} rows={2} value={form.inputs} onChange={e => change({ ...form, inputs: e.target.value })} /></label>}
						</div>
					</details>
				</div>}
				{busy ? <div role="status">Replaying… <Button size="sm" variant="outline" onClick={abort}>Cancel</Button></div> :
					error ? <div className="space-y-2">
						<p role="alert">{issue && definitionProblem(issue)} {technical(error.message)}</p>
						<Button size="sm" onClick={() => void replay({ ...form, scenario: "" }, [], false, true)}>Retry current definition</Button>{" "}
						<Button size="sm" variant="outline" onClick={() => { show(false); repair(issue); }}>Open in editor</Button>
					</div> : !current && <div role="status">
						{changed ? "Definition changed. The previous trace is out of date." : "Replay to use these inputs."}{" "}
						<Button size="sm" onClick={() => void replay()}>{changed ? "Try current draft" : "Replay example"}</Button>
					</div>}
			</div>
			{current && result && <Playback trace={current} position={position} move={move} submitted={result.submitted}
				submit={answers => void replay(form, answers, true)} />}
		</DialogContent>
	</Dialog>;
}

function target(trace: Trace, at: number) {
	const pending = trace.pending && at === trace.steps.length - 1 ? trace.steps.findIndex(s => s.request?.key === trace.pending) : -1;
	return pending >= 0 ? pending : at;
}

function caption(step: Step, node?: Node) {
	if (step.exit) return;
	if (step.answer) {
		if (node?.kind === "human") return step.answer.value;
		if (step.title === "Sample event") return operation(step.answer.value);
		return node ? nodeTitle(node) : step.detail;
	}
	if (step.request?.kind === "event") return "Choose a sample event";
	if (step.request?.kind === "decision") return step.request.name;
	return node ? nodeTitle(node) : step.detail;
}

type Position = { at: number; inspect: number };
function Playback({ trace, position, move, submit, submitted }: {
	trace: Trace; position: Position; move: (next: Position) => void; submit: (answers: Answer[]) => void; submitted: Answer[];
}) {
	const { at, inspect } = position;
	const { steps, status } = trace;
	const last = steps.length - 1;
	const finite = !["waiting", "invalid", "limit", "unanswered", "unsupported"].includes(status);
	const nodes = new Map(trace.graph?.nodes.map(n => [n.id, n]));
	const step = steps[inspect];
	const node = nodes.get(step?.location.node ?? "");
	const selected = useRef<HTMLButtonElement>(null);
	const inspector = useRef<HTMLElement>(null);
	useLayoutEffect(() => {
		selected.current?.scrollIntoView?.({ block: "nearest" });
		if (inspector.current) inspector.current.scrollTop = 0;
	}, [at, inspect]);
	function go(next: number) {
		move({ at: next, inspect: target(trace, next) });
	}
	if (!step && trace.inputIssues?.length) return <div className="space-y-2 p-4" role="alert">
		<strong>Check sample inputs before starting</strong>
		{trace.inputIssues.map(issue => <p key={issue.path}>{issue.path.split(".").at(-1)} · {issue.message}</p>)}
		<p>No steps ran. Edit Sample inputs or choose another example.</p>
	</div>;
	if (!step) return <p className="p-4" role="alert">{label(status)} · {trace.reason}</p>;
	const answered = steps.flatMap(s => s.answer ?? []);
	const req = step.request ?? steps.find(s => step.answer && s.request?.key === step.answer.key)?.request;
	const index = answered.findIndex(a => a.key === req?.key);
	const answer = index >= 0 ? answered[index] : submitted.find(a => a.key === req?.key);
	const reached = at === last;
	const active = target(trace, at);
	const awaiting = reached && req && req.key === trace.pending;
	const reply = req && (index >= 0 || awaiting) && <SampleReply key={req.key} request={req} answer={answer}
		pending={!!awaiting} save={a => submit([...answered.slice(0, index < 0 ? answered.length : index), a])} />;
	return <>
		<div className="grid min-h-0 flex-1 grid-rows-[minmax(0,2fr)_minmax(0,3fr)] @3xl:grid-cols-[minmax(0,1fr)_minmax(340px,0.95fr)] @3xl:grid-rows-1">
			<nav aria-label="Sample trace" className="min-w-0 space-y-1 overflow-auto border-b border-border p-3 @3xl:border-r @3xl:border-b-0">
				<SampleMap nodes={nodes} steps={steps.slice(0, at + 1)} selected={inspect} choose={i => move({ at, inspect: i })} />
				{steps.slice(0, at + 1).map((row, i) => {
					const n = nodes.get(row.location.node ?? "");
					const Icon = workflowIcon(n?.kind === "watch" ? "event" : n?.kind ?? "end", n?.name);
					const group = row.location.group;
					return <div key={i}>
						{group && steps[i-1]?.location.group !== group && <p className="px-3 py-1 font-medium">In parallel · wait for all {row.location.members?.length} results</p>}
						<Pressable ref={i === inspect ? selected : undefined} aria-pressed={inspect === i} aria-current={active === i ? "step" : undefined}
							className={"flex w-full items-center gap-3 rounded-lg border border-transparent p-2 hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring aria-pressed:border-status-working/50 aria-pressed:bg-status-working/10 " + (group ? "pl-6" : "")}
							onClick={() => { move({ at, inspect: i }); inspector.current?.focus({ preventScroll: true }); }}>
							<span className="rounded-lg bg-muted p-2"><Icon className="size-4" /></span>
							<span className="min-w-0 flex-1">
								<span className="block font-medium">{caption(row, n) || row.title}</span>
								<span className={subtle}>{caption(row, n) && row.title}{row.location.round ? " · Round " + row.location.round : ""}</span>
							</span>
							{active === i ? <span className="text-xs font-medium text-status-working">{reached && trace.pending ? "Waiting" : "Here"}</span> : <Check className="size-4 text-muted-foreground" />}
						</Pressable>
					</div>;
				})}
			</nav>
			<aside tabIndex={-1} ref={inspector} aria-label="Sample step" className="min-w-0 space-y-3 overflow-auto bg-muted/20 p-4 outline-none focus-visible:ring-2 focus-visible:ring-inset">
				<div className="flex flex-wrap items-center justify-between gap-2">
					<span className={subtle}>Step {inspect + 1} · {node?.workflow ?? trace.graph?.root}{step.location.round ? " · Round " + step.location.round : ""}</span>
					{inspect !== active && <Button size="sm" variant="outline" onClick={() => go(at)}>Back to current</Button>}
				</div>
				{reached && inspect === active && <SampleRounds steps={steps} nodes={nodes} selected={inspect} choose={i => move({ at, inspect: i })} />}
				<h2 className="text-lg font-semibold">{step.exit ? label(step.exit.outcome) : step.title}{caption(step, node) && " · " + caption(step, node)}</h2>
				{!!step.location.calls?.length && <p className={subtle}>{step.location.calls.join(" → ")}</p>}
				{step.exit && <WorkflowEnding {...step.exit} />}
				{node?.condition && <p>Tested {node.condition}</p>}
				{step.output && <pre className={codeBlock}>{pretty(step.output)}</pre>}
				{awaiting && status === "invalid" && <p role="alert" className="text-destructive">{technical(trace.reason)}</p>}
				{req?.kind === "decision" && <DecisionOptions request={req} />}
				{awaiting && reply}
				{step.request && <Request request={step.request} node={node} />}
				{!awaiting && reply}
				<details><summary className="cursor-pointer">Technical details</summary>
					<pre className={codeBlock}>{JSON.stringify({ snapshot: trace.snapshot, node, location: step.location, request: req?.key }, null, 2)}</pre>
				</details>
			</aside>
		</div>
		<footer className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-border px-3 py-2">
			<div role="status" className="min-w-0 max-h-16 overflow-auto text-xs">
				Step {at + 1}{finite && " of " + steps.length} · {reached ? trace.exit ? label(status) : trace.reason : "In progress"}
			</div>
			<div className="flex flex-wrap items-center gap-1">
				<Button size="sm" variant="ghost" onClick={() => go(0)}><RotateCcw />Restart</Button>
				<Button size="sm" variant="outline" disabled={!at} onClick={() => go(at-1)}>Back</Button>
				<Button size="sm" variant="outline" disabled={reached} onClick={() => go(at+1)}>Step</Button>
				<Button size="sm" onClick={() => reached ? submit(trace.pending ? submitted : answered) : go(last)}><Play />{reached ? "Replay" : "Play"}</Button>
			</div>
		</footer>
	</>;
}

// Only pair simulated requests for the same call site and enclosing
// iterations. An answer row is never a second assignment.
function SampleRounds({ steps, nodes, selected, choose }: {
	steps: Step[]; nodes: Map<string, Node>; selected: number; choose: (index: number) => void;
}) {
	const rows = new Map<string, number[]>();
	const conversations = new Set<string>();
	let count = 0;
	for (const [index, { request, location }] of steps.entries()) {
		if (!request?.conversation || !location.node || !(request.reviewRound || location.round)) continue;
		const key = JSON.stringify([location.node, location.iterations?.slice(0, -1), request.reviewRound ? undefined : location.occurrence]);
		const row = rows.get(key) ?? [];
		row.push(index);
		rows.set(key, row);
		conversations.add(request.conversation.scope);
		if ((request.attempt ?? 1) === 1) count++;
	}
	if (![...rows.values()].some(row => row.length > 1)) return null;
	return <section aria-label="Simulated conversations" className="space-y-2 rounded-lg border border-border bg-background p-3">
		<strong>{conversations.size} {conversations.size === 1 ? "conversation" : "conversations"} · {count} assignments</strong>
		<p className={subtle}>Each round needs a new answer. Select a turn to inspect its inputs.</p>
		{[...rows.values()].map(row => {
			const node = nodes.get(steps[row[0]].location.node!);
			return <div key={row[0]}>
				<p className="mb-1 font-medium">{node ? nodeTitle(node) : steps[row[0]].request!.name}</p>
				<div className="grid grid-cols-2 gap-2">{row.map(i => {
					const request = steps[i].request!;
					const conv = request.conversation!;
					const attempt = request.attempt ?? 1;
					return <button key={request.key} type="button" aria-pressed={selected === i} onClick={() => choose(i)}
						className="rounded-md border border-border px-2 py-1.5 text-left text-xs hover:bg-muted aria-pressed:border-status-working aria-pressed:bg-status-working/10">
						<span className={subtle}>Round {request.reviewRound ?? steps[i].location.round}{attempt > 1 ? " · Retry " + (attempt - 1) : <span className="sr-only"> · New assignment</span>}</span>
						<span className="block font-medium">{conv.scope} · {label(conv.state)}</span>
					</button>;
				})}</div>
			</div>;
		})}
	</section>;
}

function pretty(value: string) {
	try {
		const parsed = JSON.parse(value);
		return typeof parsed === "string" ? parsed : JSON.stringify(parsed, null, 2);
	} catch { return value; }
}

function DecisionOptions({ request }: { request: Schema["WorkflowSampleRequest"] }) {
	return <section className="space-y-2" aria-label="Decision choices">
		<strong>{decisionRound(request)}</strong>
		{request.choices?.map(choice => <p key={choice}>
			<strong>{choice}</strong> · {consequence(request, choice)} {request.required?.includes(choice) && "Notes required."}
		</p>)}
	</section>;
}

function Request({ request: r, node }: { request: Schema["WorkflowSampleRequest"]; node?: Node }) {
	const agent = r.reader;
	return <>
		{agent && <div className="space-y-2 rounded-lg border border-border bg-background p-3">
			<strong>{agent.role} · {agent.template ? (node?.templateName || versionName(agent.template)) + " · " + agent.template : "Independent agent"}</strong>
			{r.conversation && <p>{r.conversation.scope} · {label(r.conversation.state)} · {conversationPolicy(r.conversation.policy)}
				{r.attempt && r.attempt > 1 ? " · Retry " + (r.attempt - 1) : " · New assignment"}</p>}
			<p className={subtle}>Proposed · {[agent.harness, agent.model, agent.effort].join(" · ")}</p>
			<p className="whitespace-pre-wrap">{agent.instructions}</p>
		</div>}
		{r.prompt && <div><strong>Step prompt</strong><p className="whitespace-pre-wrap">{r.prompt}</p></div>}
		{r.inputs && <dl className="divide-y divide-border rounded-lg border border-border bg-background px-3">
			{Object.entries(r.inputs).map(([name,value]) => <div key={name} className="py-2">
				<dt className="font-medium">{port(name)} {r.origins?.[name] && <span className={subtle}>from {r.origins[name]}</span>}</dt>
				<dd className="whitespace-pre-wrap">{pretty(value) || "Empty"}</dd>
			</div>)}
		</dl>}
		<p>Expects {dataType(r.result)}</p>
		{r.contract && <details><summary className="cursor-pointer">Result contract</summary><pre className={codeBlock}>{r.contract}</pre></details>}
	</>;
}

// Index only the visible prefix. The static topology can explain alternate
// branches without projecting any unseen reply as an actual occurrence.
function SampleMap({ nodes, steps, selected, choose }: {
	nodes: Map<string, Node>; steps: Step[]; selected: number; choose: (i: number) => void;
}) {
	const definitions = new Map<string, Card>();
	for (const [id, node] of nodes) {
		definitions.set(id, { id, node, kind: node.kind === "watch" ? "event" : node.kind, title: nodeTitle(node), text: "", tone: "possible" });
	}
	const records = steps.flatMap(({ location }, revision) => {
		const definition = definitions.get(location.node ?? "");
		return definition ? [{ ...definition, revision, location }] : [];
	});
	const { children, occurrences } = indexMap(definitions, records, new Map(), []);
	function branch(id: string) {
		return children.get(id)?.map(card => {
			const node = card.node!;
			const visits = occurrences.get(node.id) ?? [];
			return <li key={card.id} className="ml-2 border-l border-border pl-2">
				{node.arm === "then" || node.arm === "else" ? label(node.arm) + " · " : ""}
				{card.title}
				{visits.map(v => <Button key={v.revision} size="xs" variant="ghost" aria-pressed={selected === v.revision}
					onClick={() => choose(v.revision!)}>Step {v.revision! + 1}</Button>)}
				{children.has(card.id) && <ol>{branch(card.id)}</ol>}
			</li>;
		});
	}
	return <details className="p-1 text-xs leading-6">
		<summary className="cursor-pointer font-medium">Workflow map · {nodes.size} nodes</summary>
		<ol>{branch("")}</ol>
	</details>;
}
