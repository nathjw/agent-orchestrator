import { compactionResult, nextConversation, type Conversation, type ConversationManifest } from "./schedule-conversation";
import type { ReactNode } from "react";
import { filePolicy, fileResult, nextFile, pinLabel, readablePin, reportsPolicy, saveFailed, saveFailureLabel, selectedFile, type FilePin } from "./schedule-file";

type Run = Parameters<typeof fileResult>[0] & { checkpoint?: ConversationManifest };

export function ConversationEvidence({ run, settings }: { run: Run; settings?: Conversation }) {
	const m = run.checkpoint;
	if (!settings?.continueConversation && !m?.conversationInput && !m?.conversationOutput && !m?.compaction) return null;
	const input = m?.conversationInput;
	const output = m?.conversationOutput;
	const result = compactionResult(run);
	return <>
		<strong>Conversation checkpoint</strong>
		<p>Input · {m?.status === "missing" ? "Unavailable" : input ? `Run ${input.runId} · ${input.turnCount} turn${input.turnCount === 1 ? "" : "s"}` :
			run.status === "pending" ? "Selected at launch" : !m || m.status === "superseded" ? "Unavailable" : "First run · No earlier messages"}</p>
		{result && <p role="status">{result}</p>}
		{run.status === "completed" && m?.status === "saved" && output ? <p>Output · Run {output.runId} · {output.turnCount} turn{output.turnCount === 1 ? "" : "s"} saved</p> :
			saveFailed(run) ? <p>Checkpoint unchanged. Retry the save without relaunching the agent or repeating compaction.</p> :
			(run.status === "failed" || run.status === "cancelled" || m?.status === "superseded") && <p>Conversation unchanged.</p>}
	</>;
}
type FileReader = (pin: FilePin) => ReactNode;

export function FileEvidence({ run, name, reader = pinLabel }: { run: Run; name?: string; reader?: FileReader }) {
	const m = run.checkpoint;
	const show = (pins: FilePin[]) => pins.length === 1 && readablePin(pins[0]) && pins[0].name === m?.name
		? reader(pins[0]) : <small>Saved file version unavailable.</small>;
	if (!m?.name && !name) return m?.status === "missing" ? <p role="alert">{fileResult(run)}</p> : null;
	return <>
		<strong>Run context · {m?.name || name}</strong>
		{!m ? <p>{run.status === "pending" ? "The host selects the file at launch." : "No file receipt available."}</p> : <>
			<p>Input · Read only</p>
			{m.inputs?.length ? show(m.inputs) : <small>{m.status === "missing" && !m.conversationInput ? "Version missing" : "No file selected"}</small>}
			<p>Output · {fileResult(run)}</p>
			{m.outputs?.length ? show(m.outputs) : <small>No replacement registered</small>}
		</>}
	</>;
}

export function ScheduleContext<T extends Run>({ item, rows, reader, view, retry, reset, limit, receipt, recoveryFirst }: {
	item: Parameters<typeof selectedFile>[0] & Conversation & { checkpoint?: ConversationManifest }; rows: T[]; reader: FileReader; view: (run: T) => ReactNode;
	recoveryFirst?: boolean; receipt?: Run | null; retry: (run: T) => ReactNode; reset?: ReactNode; limit?: number;
}) {
	const name = item.checkpointName;
	const pin = selectedFile(item);
	const chat = rows.find(row => row.id === item.checkpoint?.conversationInput?.runId);
	const conversation = nextConversation(item, chat ?? receipt ?? undefined);
	const source = rows.find(row => row.id === pin?.runId);
	// History is ordered by scheduled time. A released occurrence can commit
	// after a newer manual run. Each successful commit advances the generation.
	const generation = item.checkpointGeneration ?? 0;
	let latest: T | undefined;
	let failed: T | undefined;
	let last: T | undefined;
	let compacting: T | undefined;
	for (const row of rows) {
		const m = row.checkpoint;
		if (!m) continue;
		if (row.status === "completed" && (m.status === "saved" || m.status === "unchanged") &&
			m.generation > (latest?.checkpoint?.generation ?? -1)) latest = row;
		if (m.name !== (name ?? "") || m.generation !== generation) continue;
		if (row.status === "running" && (row.stage === "compacting" || m.compaction?.status === "compacting")) compacting = row;
		if (saveFailed(row) && m.status === "failed") failed ??= row;
		if (row.status === "failed" || row.status === "cancelled") last ??= row;
	}
	if (!last && latest?.checkpoint?.generation === generation - 1) last = latest;
	const result = failed ? <>
		<strong role="alert">{saveFailureLabel}</strong>
		<p>Run {failed.id} could not save {name || "the conversation"}. Retry saving without repeating the agent’s work or compaction.</p>
		{failed.checkpoint?.compaction?.status === "compacted" && <p>{compactionResult(failed)}</p>}
		{retry(failed)}
	</> : last && last.stage === "checkpoint-compaction" ? <p role="alert">{compactionResult(last)}</p> : last && name && last.id !== pin?.runId && <p>Run {last.id} · {fileResult(last)}</p>;
	return <>
		{recoveryFirst && result}
		<strong>What carries over</strong>
		{compacting && <p role="status">Run {compacting.id} · {compactionResult(compacting)}</p>}
		{conversation && <p>{conversation}</p>}
		{last && item.continueConversation && !compacting && (last.status === "failed" || last.status === "cancelled") &&
			<p>Run {last.id} · Conversation unchanged.</p>}
		{chat && chat !== source && chat !== latest && view(chat)}
		{pin ? reader(pin) : <p role={item.checkpoint?.status === "missing" ? "alert" : undefined}>{nextFile(item)}</p>}
		{source && view(source)}
		{latest && <p>Latest successful run · {latest.id}</p>}
		{latest && latest !== source && view(latest)}
		{!recoveryFirst && result}
		{reset}
		{limit && name && <p>{filePolicy(name, limit)}</p>}
		<p>{reportsPolicy}</p>
	</>;
}
