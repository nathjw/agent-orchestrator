import { definitionProblem, lineOf, technical } from "../lib/workflow-diagnostics";
import { useRef, useState } from "react";
import { inputError, updateTemplate, type TemplateDraft, type TemplateResponse } from "../lib/agent-templates";
import { familyOf, nextVersion, versionOf } from "../lib/workflow-definitions";
import { record } from "../lib/workflow-graph";
import { formatSource, projection, type Fields, type Value } from "../lib/workflow-session";
import { parseTemplateSource, requestTemplate, useTemplateRead, type TemplateScope, type TemplateStore } from "../hooks/useAgentTemplates";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { RecordTypes, TypeChoice } from "./WorkflowContracts";
import { input, WorkflowAgentFields } from "./WorkflowField";
import { ValidationRules } from "./WorkflowSettings";
import { codeBlock, DataExample, panel, subtle, TemplateSummary, TemplateUses } from "./AgentTemplateSummary";

type Props = {
	scope: TemplateScope;
	store: TemplateStore;
	draft: TemplateDraft;
	back: () => void;
	published: (ref: string, base?: string) => void;
};

function TemplateInputs({ draft, change }: { draft: TemplateDraft; change: (next: TemplateDraft) => void }) {
	const doc = draft.doc!;
	const rows = draft.rows ?? Object.entries(record(doc.inputs));
	const update = (next: [string, Value][]) => change(updateTemplate(draft, {}, next));
	return <>
		<div className="flex flex-wrap items-center justify-between gap-2">
			<h2 className="font-semibold">What it receives</h2>
			<Button variant="outline" size="sm" onClick={() => update([...rows, ["", "Text"]])}>Add input</Button>
		</div>
		{!rows.length && <p>No inputs. The step can still supply a prompt.</p>}
		{rows.map(([key, value], i) => {
			const name = "Input " + (i + 1);
			const error = inputError(rows, key);
			function set(pair: [string, Value]) {
				const next = rows.slice();
				next[i] = pair;
				update(next);
			}
			return <div key={i} className="space-y-2 border-b border-border pb-3">
				<div className="flex items-center gap-1">
					<Input aria-label={name + " name"} className="min-w-0 flex-1" placeholder="Input name"
						value={key} aria-invalid={!!error} onChange={e => set([e.target.value, value])} />
					{!!i && <Button variant="quiet" size="sm" aria-label={"Move input " + (i + 1) + " earlier"} onClick={() => {
						const next = rows.slice();
						next.splice(i - 1, 0, ...next.splice(i, 1));
						update(next);
					}}>↑</Button>}
					<Button variant="quiet" size="sm" aria-label={"Remove input " + (i + 1)}
						onClick={() => update(rows.filter((_, j) => j !== i))}>Remove</Button>
				</div>
				{error && <p className="text-error">{error}</p>}
				<TypeChoice name={name} value={value} doc={doc} change={v => set([key, v])} />
			</div>;
		})}
		<h2 className="font-semibold">Required result</h2>
		<TypeChoice doc={doc} name="Result" result value={doc.returns ?? ""} change={returns => change(updateTemplate(draft, { returns }))} />
	</>;
}

export function AgentTemplateEditor({ scope, store, draft: opened, back, published }: Props) {
	// Query notifications are batched. Keep typing synchronous even when the
	// next input event arrives before the library observes the previous edit.
	const [buffer, setDraft] = useState(opened);
	// A save started before navigation can finish in this editor's lifetime.
	// Only adopt the acknowledgement for this local buffer, never the host list's revision.
	const draft = opened.saved && opened.ref === buffer.ref && opened.saved.revision > (buffer.saved?.revision ?? 0)
		? { ...buffer, saved: opened.saved } : buffer;
	const { ref, doc, saved, source, base } = draft;
	const [raw, setRaw] = useState(!doc);
	const [review, setReview] = useState<TemplateResponse>();
	const [confirm, setConfirm] = useState<string>();
	const { pending, error, issue, run, reset, setError } = useTemplateRead();
	const remote = store.templates.find(t => t.ref === ref);
	const conflict = !!store.query.data && (remote ? remote.published || remote.revision !== (saved?.revision ?? 0) : !!saved);
	const family = store.templates.filter(t => familyOf(t.ref) === familyOf(ref));
	const archived = family.some(t => t.archived);
	const next = nextVersion(ref, [...family, ...store.local].map(t => t.ref));
	const invalid = !versionOf(ref) || ref.startsWith("ao.");
	const dirty = source !== saved?.source || !!draft.rows;
	const locked = store.busy || !!pending;
	const stale = !scope.catalogue.management || !store.query.data || store.query.isError || store.query.isFetching;
	const occupied = !saved && (scope.catalogue.definitions.some(t => familyOf(t.ref) === familyOf(ref)) ||
		store.local.some(d => d.key !== draft.key && d.ref === ref));
	// A family can advance without changing this draft revision (archive or restore).
	const target = saved && remote && !conflict ? remote : saved ?? { ref, revision: 0, generation: 0, published: false, archived: false };
	const discardToken = JSON.stringify([ref, remote?.revision, remote?.generation, remote?.published, !!saved && !conflict]);
	const change = (value: TemplateDraft) => {
		reset();
		setReview(undefined);
		setConfirm(undefined);
		setDraft(value);
		store.remember(value);
	};
	const patch = (fields: Fields) => change(updateTemplate(draft, fields));
	const check = async () => {
		setConfirm(undefined);
		if (draft.rows) return setError("Fix the highlighted input names before review.");
		if (invalid || !source.trim()) return setError("Choose a project ID with a numeric version and enter the template YAML.");
		await run("Checking template…", async () => {
			const result = await requestTemplate(scope, { operation: "preview", ref, source });
			if (result.template?.ref !== ref || !projection(result.template.source)) throw new Error("Could not verify the template.");
			return result;
		}, setReview);
	};
	const validated = projection(review?.template?.source);
	function write(operation: "draft" | "publish" | "discard") {
		void run(operation === "draft" ? "Saving…" : operation === "publish" ? "Publishing…" : "Discarding…",
			() => store.write({ operation, target, draft }), saved => {
				if (operation === "draft" && saved) setDraft(current => ({ ...current, saved }));
				if (operation === "publish") published(ref, base);
				if (operation === "discard") back();
			});
	}
	function recover() {
		if (!next) return;
		const moved = { ...draft, ref: next, saved: undefined, base: remote?.published ? ref : base };
		if (doc) change(updateTemplate(moved, { id: next }));
		else change(moved);
	}
	function visual() {
		if (doc) return setRaw(false);
		void run("Reading YAML…", () => parseTemplateSource(scope, ref, source), parsed => {
			if (parsed.id !== ref) return setError("Set the YAML id to " + ref + " before switching to visual editing.");
			change({ ...draft, doc: parsed });
			setRaw(false);
		});
	}
	const area = useRef<HTMLDivElement>(null);
	function locate() {
		const [, section, key] = issue?.path.split(".") ?? [];
		const index = Object.keys(record(doc?.inputs)).indexOf(key);
		const name = raw || !doc ? "Template YAML" : section === "inputs" && index >= 0 ? "Input " + (index + 1) + " type" :
			section === "instructions" ? "Instructions" : section === "returns" ? "Result type" :
			section === "validate" ? "Bind " + key + " rule" : ["model", "effort", "harness"].includes(section) ? "settings" : "";
		const target = Array.from(area.current?.querySelectorAll<HTMLElement>("[aria-label], [data-repair]") ?? [])
			.find(el => el.getAttribute("aria-label") === name || el.dataset.repair === name);
		if (!target) return;
		for (let el = target.parentElement; el && el !== area.current; el = el.parentElement)
			if (el instanceof HTMLDetailsElement) el.open = true;
		target.focus();
		target.scrollIntoView?.({ block: "center" });
		const line = lineOf(issue, ref);
		if (name === "Template YAML" && target instanceof HTMLTextAreaElement && line > 0) {
			const lines = target.value.split("\n");
			const offset = lines.slice(0, line - 1).reduce((n, row) => n + row.length + 1, 0);
			if (lines[line - 1] !== undefined) target.setSelectionRange(offset, offset + lines[line - 1].length);
		}
	}
	return <div ref={area} className="space-y-4">
		<div className="sticky top-0 z-10 flex flex-wrap items-center justify-between gap-3 bg-background py-2">
			<div>
				<h1 className="text-xl font-semibold">{validated ? "Review before publishing" : "Edit agent template"}</h1>
				<p className={subtle} role="status">{pending || (conflict ? "Concurrent changes" : dirty ? "Local changes" : "Draft saved")} · {ref}</p>
			</div>
			<div className="flex flex-wrap gap-2">
				{validated ? <>
					<Button variant="outline" disabled={locked} onClick={() => { setReview(undefined); reset(); }}>Back to editing</Button>
					<Button disabled={locked || stale || occupied || !!error || conflict || archived} onClick={() => write("publish")}>Publish v{versionOf(ref)}</Button>
				</> : <>
					<Button size="sm" variant="quiet" disabled={locked || stale} onClick={() => {
						if (!saved && draft.initial === source && !draft.rows) { store.forget(draft); back(); }
						else setConfirm(discardToken);
					}}>Discard draft</Button>
					<Button size="sm" variant="outline" disabled={locked || stale || occupied || conflict || invalid || !!draft.rows || !dirty}
						onClick={() => write("draft")}>Save draft</Button>
					<Button size="sm" disabled={locked || stale || occupied || conflict} onClick={check}>Review &amp; publish</Button>
				</>}
			</div>
		</div>
		{occupied && <p className="text-error">Choose a different ID. This one belongs to a workflow or another local draft.</p>}
		{error && !conflict && <div className="space-y-1">
			<p className="text-error" role="alert">{issue ? definitionProblem(issue) : draft.rows || invalid || !source.trim() ? error : "Check the template and host connection, then retry."}</p>
			{issue && !validated && (raw || !doc || ["inputs", "returns", "instructions", "harness", "model", "effort", "validate"].includes(issue.path.split(".")[1])) &&
				<button type="button" className="underline" onClick={locate}>Fix here</button>}
			<details><summary>Technical details</summary>{error}</details>
		</div>}
		{conflict && <div role="alert" className={panel}>
			<p>{remote?.published ? "This version was published." : "The host draft changed."} Your work is still here. Continue separately to keep both versions.</p>
			{next && <Button disabled={locked || stale} onClick={recover}>Continue as v{versionOf(next)}</Button>}
			{!doc && <p>After recovery, update the id in YAML before review.</p>}
		</div>}
		{archived && <p>Restore the archived family before publishing.</p>}
		{confirm === discardToken && <div className={panel}>
			<p>{saved && !conflict ? "Discard this saved draft and its local changes?" : "Discard these local changes? Host versions will stay unchanged."}</p>
			<Button disabled={locked} variant="outline" onClick={() => setConfirm(undefined)}>Cancel</Button>{" "}
			<Button disabled={locked || stale} onClick={() => {
				setConfirm(undefined);
				if (saved && !conflict) write("discard");
				else { store.forget(draft); back(); }
			}}>Confirm discard</Button>
		</div>}
		{validated ? <div className="grid items-start gap-4 @3xl:grid-cols-[3fr_2fr]">
			<div className={panel}>
				<h2 className="text-lg font-semibold">{String(validated.name || ref)} · v{versionOf(ref)}</h2>
				<TemplateSummary doc={validated} />
			</div>
			<div className={panel}>
				{review?.issues?.map(issue => <details key={issue}>
					<summary>Check host access, model and account settings before publishing.</summary>{technical(issue)}
				</details>)}
				{review?.effective && <p>Host preview · {review.effective.harness} · {review.effective.model} · {review.effective.effort}</p>}
				<p>Publishing makes this version available in the project. Existing assignments stay pinned.</p>
				{base && <TemplateUses scope={scope} target={base} />}
				<DataExample doc={validated} />
			</div>
		</div> : <fieldset className="min-w-0 space-y-3" disabled={locked}>
			<div className="flex flex-wrap items-center gap-2">
				<label className="flex min-w-0 flex-1 flex-wrap items-center gap-2">Project template ID
					<Input className="max-w-72" readOnly={!!saved || !!base} aria-label="Project template ID" value={ref}
						onChange={e => {
							const ref = e.target.value;
							change(doc ? updateTemplate({ ...draft, ref }, { id: ref }) : { ...draft, ref });
						}} />
				</label>
				<Button variant="outline" size="sm" disabled={!!draft.rows} onClick={() => raw ? visual() : setRaw(true)}>
					{raw ? "Visual editor" : "YAML"}
				</Button>
			</div>
			{invalid && <p className="text-error">Choose a project ID such as team.reviewer@1. AO reserves ao. IDs.</p>}
			{raw || !doc ? <>
				<p>Keep the YAML id equal to {ref}. Visual changes reformat YAML and remove comments.</p>
				<textarea className={input + " w-full font-mono"} rows={24} aria-label="Template YAML" value={source}
					onChange={e => change({ ...draft, doc: undefined, source: e.target.value })} />
			</> : <div className="grid items-start gap-4 @3xl:grid-cols-[1.15fr_1fr]">
				<div className={panel}>
					<h2 className="font-semibold">What this agent does</h2>
					{(["name", "description"] as const).map(key => <label key={key} className="block space-y-1">
						{key === "name" ? "Name" : "Description"}
						<Input value={String(doc[key] ?? "")} onChange={e => patch({ [key]: e.target.value })} />
					</label>)}
					<WorkflowAgentFields hostId={scope.hostId} name="Template" harness={String(doc.harness ?? "")} model={String(doc.model ?? "")}
						effort={String(doc.effort ?? "")} readOnly={false} onChange={patch} />
					<label className="block space-y-1">Instructions
						<textarea aria-label="Instructions" className={input + " w-full leading-relaxed"} rows={9} value={String(doc.instructions ?? "")}
							onChange={e => patch({ instructions: e.target.value })} />
					</label>
					<p className={subtle}>Applies to every use. Put the individual assignment in the step prompt.</p>
					{source !== formatSource(doc) && <p className={subtle}>Visual changes reformat YAML and remove comments.</p>}
				</div>
				<div className={panel}>
					<TemplateInputs draft={draft} change={change} />
					<details><summary>Record types</summary><RecordTypes doc={doc} edit={patch} /></details>
					<details><summary>Validation rules</summary>
						<ValidationRules doc={doc} catalogue={scope.catalogue} readOnly={false} edit={next => {
							const updated = updateTemplate({ ...draft, doc: next }, {});
							change(updated);
						}} />
					</details>
					{!draft.rows && <DataExample doc={doc} />}
					<details><summary>Exact data contract</summary><pre className={codeBlock}>
						{formatSource({ inputs: doc.inputs, returns: doc.returns, types: doc.types, validate: doc.validate })}
					</pre></details>
				</div>
			</div>}
		</fieldset>}
	</div>;
}
