import { useEffect, useRef, useState } from "react";
import { consequence, recovery } from "../../frontend/src/renderer/lib/workflow-status";
import type { Step } from "../../frontend/src/renderer/lib/workflow-run";
import { digest } from "./Attachments";
import { HostError, type PairedClient, type Session } from "./client";
import type { Host } from "./hosts";
import { title, useWriteState } from "./discovery";
import { gateId, reviewId, sameRun, validation, verify, type Inspection } from "./run";
import { Sheet } from "./Surface";
import { DraftField, useCommitView, useDraft, useView, type Scope } from "./Workspace";

type Note = { version: string; revision: number; round?: number; run: string; effect: string };
type Attempt = { hash: string; id: string };
const lookupNotice = "This phone only requests a receipt check. Based on the result, the host may advance the workflow or retry work that was never accepted.";

function OldNote({ scope, note, step }: { scope: Scope; note: Note; step?: Step }) {
	const editor = { ...scope, version: note.version };
	const [{ text }, clear] = useDraft(editor);
	const [, index, notes] = useView<Note[]>(scope, "notes", []);
	const [, choose] = useView(editor, "choice", "");
	if (!text) return null;
	return <section className="run-card">
		<strong>{step?.decision ? "Already answered · " + step.decision.choice : "Earlier decision · No longer available"}</strong>
		<small>Run {note.run} · Step revision {note.revision}{note.round && " · Draft " + note.round}</small>
		{step?.decision?.notes && <p className="source">Recorded notes · {step.decision.notes}</p>}
		<label>Phone notes · select to copy<textarea readOnly value={text} onFocus={e => e.target.select()} /></label>
		<button className="ghost" onClick={() => {
			clear(undefined);
			choose(undefined);
			index(notes().filter(n => n.version !== note.version));
		}}>Discard phone notes</button>
	</section>;
}

export function OldNotes({ scope, inspection, active }: { scope: Scope; inspection: Inspection; active: string[] }) {
	const [notes] = useView<Note[]>(scope, "notes", []);
	return notes.filter(n => !active.includes(n.version)).map(note =>
		<OldNote key={note.version} scope={scope} note={note}
			step={inspection.run.run === note.run ? inspection.run.steps.find(s =>
				s.effectKey === note.effect && s.revision === note.revision) : undefined} />);
}

interface Props {
	scope: Scope; lead: Session; host: Host; expandDecision?: () => void; client?: PairedClient; inspection: Inspection; step: Step;
	stale: boolean; refresh: () => void; report: (message: string, uncertain?: Step) => void;
}

export function RunDecision({ scope, lead, host, expandDecision, client, inspection, step, stale, refresh, report }: Props) {
	const { run, task } = inspection;
	const version = gateId(run, step);
	const editor = { ...scope, version };
	const [draft, clear, latest] = useDraft(editor);
	const [, index, notes] = useView<Note[]>(scope, "notes", []);
	const [choice, choose] = useView(editor, "choice", "");
	const [receipt, save] = useView<Attempt | undefined>(editor, "attempt", undefined);
	const commit = useCommitView<Attempt>(editor, "attempt");
	const [confirmation, ask] = useState<{ client: PairedClient; key: string }>();
	const [pending, wait] = useState(false);
	const [unsupported, disable] = useState<PairedClient>();
	const busy = useRef<AbortController | null>(null);
	useEffect(() => () => busy.current?.abort(), []);
	useEffect(() => {
		if (!draft.text || notes().some(n => n.version === version)) return;
		index([...notes(), { version, revision: step.revision, round: step.location?.round, run: run.run, effect: step.effectKey! }]);
	}, [version, draft.text]);
	// The evidence pane can reflow the choices after the window resize.
	// Reveal the editor again once the new pane geometry has settled.
	const controls = useRef<HTMLDivElement>(null);
	useEffect(() => {
		const gate = controls.current?.closest(".run-gate");
		if (!gate) return;
		const observer = new ResizeObserver(() => {
			gate.querySelector("textarea:focus")?.scrollIntoView({ block: "nearest" });
		});
		observer.observe(gate);
		return () => observer.disconnect();
	}, []);
	const lookup = step.control === "recheck";
	const key = JSON.stringify([reviewId(lead, inspection, step), choice, draft.text]);
	const [comparison] = useView(editor, "comparison", "Current");
	const changed = confirmation && (key !== confirmation.key || client !== confirmation.client);
	const invalid = validation(step, choice, draft.text);
	const enabled = useWriteState(client) === "ready" && client !== unsupported && !pending && !stale && !invalid;
	const label = lookup ? recovery(step).action : choice ? "Review decision" : "Choose an answer";
	useEffect(() => { if (changed) ask(undefined); }, [changed]);

	async function submit() {
		if (!enabled || !client || busy.current || !confirmation || changed) return;
		const controller = new AbortController();
		const { signal } = controller;
		busy.current = controller;
		wait(true);
		report("");
		const checked = client.version;
		let sent = false;
		try {
			const hash = await digest(JSON.stringify([version, choice, draft.text]));
			const attempt = receipt?.hash === hash ? receipt : { id: crypto.randomUUID(), hash };
			const body = await verify(client, lead, reviewId(lead, inspection, step), step, choice, draft.text, attempt.id, signal);
			await commit(attempt, signal);
			if (latest().text !== draft.text || signal.aborted) throw new HostError("getWorkflowRun", 409);
			sent = true;
			const { body: result } = await client.write("decideWorkflowGate", { sessionId: lead.id, ...body }, checked, signal);
			if (!sameRun(run, result) || !(result.revision >= run.revision) || !Array.isArray(result.steps) ||
				!lookup && !result.steps.some(s => s.effectKey === step.key && s.revision === step.revision && s.decision?.choice === choice &&
					(s.decision.notes ?? "") === draft.text)) throw new Error();
			if (signal.aborted || latest().text !== draft.text) return;
			clear(undefined);
			save(undefined);
			choose(undefined);
			index(notes().filter(n => n.version !== version));
			report(lookup ? "Receipt lookup requested. Check Activity for the outcome." : "Decision recorded · " + choice);
		} catch (error) {
			if (signal.aborted) return;
			if (error instanceof HostError && error.unsupported) {
				disable(client);
				report("This host does not support the operation. Review on Desktop.");
			} else if (error instanceof HostError && (error.status === 409 || error.failure === "STALE")) {
				report("The task or decision changed. Check the recorded answer and refreshed evidence.");
			} else if (!sent) report("Couldn’t verify this request or save its identity. Nothing sent.");
			else report("Reply unconfirmed. Check Activity. Nothing will be sent again automatically.", step);
		} finally {
			busy.current = null;
			wait(false);
			ask(undefined);
			if (!client.signal.aborted) { client.invalidate(); refresh(); }
		}
	}

	return <>
		{lookup ? <p>{lookupNotice}</p> : <>
			{comparison === "Previous" && <p className="attention">Viewing the previous file. Your answer applies to the current file.</p>}
			<div role="group" aria-label="Decision choices" className="run-choices">
				{step.choices!.map(c => <button key={c} className="secondary" aria-pressed={c === choice}
					disabled={pending} onClick={() => choose(c)}>
					<strong className="prose">{c}</strong>
					<small>{consequence(step, c)} {step.requireNotes?.includes(c) && "Notes required."}</small>
				</button>)}
			</div>
			<DraftField scope={editor} readOnly={pending} label={"Decision notes" + (step.requireNotes?.includes(choice) ? " · required" : "")} />
			{invalid && choice && <p role="status">{invalid}</p>}
		</>}
		{receipt && !pending && <p role="status">An earlier request may have arrived. Check Activity before confirming again.</p>}
		{!client && <p>Reconnect to check the current decision.</p>}
		<div ref={controls} className="run-tools">
			<button disabled={!enabled} onClick={() => client && ask({ client, key })}>{pending ? "Checking…" : label}</button>
			{expandDecision && <button className="ghost" onClick={expandDecision}>Expand decision</button>}
		</div>
		{confirmation && <Sheet small title={lookup ? "Check original receipt?" : "Confirm your decision?"} close={() => ask(undefined)}
			actions={<>
				<button className="secondary" onClick={() => ask(undefined)}>{pending ? "Close" : "Cancel"}</button>
				<button disabled={!!changed || !enabled} onClick={submit}>{pending ? "Checking…" : lookup ? "Confirm lookup" : "Confirm decision"}</button>
			</>}>
			{changed ? <p role="alert">The reviewed version changed. Close and check the latest run.</p> : <section className="decision-review">
				<strong>{title(lead)} · {lead.id}</strong>
				<small>{host.label} · {host.address} · {lead.projectId}</small>
				<strong>{step.name}{step.location?.round && " · Draft " + step.location.round}</strong>
				{step.draft && step.location?.round === step.draft.limit && <p>This is the final draft.</p>}
				{step.target && <p>{step.target}</p>}
				{!lookup && <strong className="prose">{choice}</strong>}
				<p className="task-status attention">{lookup ? lookupNotice : consequence(step, choice)}</p>
				{comparison === "Previous" && step.candidate && <p>Your decision applies to the current file.</p>}
				{draft.text && <div className="prose">{draft.text}</div>}
				{receipt && <p>An earlier request may have arrived. Check Activity before confirming again.</p>}
				<small>{run.workflowRef} · Task revision {task.revision} · Step revision {step.revision} · Attempt {step.attempt}</small>
				<small>Run {run.run}</small>
				{step.candidate ? <small>Current file · {step.candidate.version}</small> : <small>Evidence · {step.evidence}</small>}
				{pending && <p role="status">Checking the host. Closing won’t withdraw the request.</p>}
			</section>}
		</Sheet>}
	</>;
}
