import type { ReactNode } from "react";
import { filePolicy, fileResult, nextFile, pinLabel, readablePin, reportsPolicy, saveFailed, saveFailureLabel, selectedFile, type FilePin } from "./schedule-file";

type Run = Parameters<typeof fileResult>[0];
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

export function ScheduleContext<T extends Run>({ item, rows, reader, view, retry, reset, limit }: {
	item: Parameters<typeof selectedFile>[0]; rows: T[]; reader: FileReader; view: (run: T) => ReactNode;
	retry: (run: T) => ReactNode; reset?: ReactNode; limit?: number;
}) {
	const name = item.checkpointName;
	const pin = selectedFile(item);
	const source = rows.find(row => row.id === pin?.runId);
	// History is ordered by scheduled time. A released occurrence can commit
	// after a newer manual run. Each successful commit advances the generation.
	const generation = item.checkpointGeneration ?? 0;
	let latest: T | undefined;
	let failed: T | undefined;
	let last: T | undefined;
	for (const row of rows) {
		const m = row.checkpoint;
		if (!m) continue;
		if (row.status === "completed" && (m.status === "saved" || m.status === "unchanged") &&
			m.generation > (latest?.checkpoint?.generation ?? -1)) latest = row;
		if (m.name !== (name ?? "") || m.generation !== generation) continue;
		if (saveFailed(row) && m.status === "failed") failed ??= row;
		if (row.status === "failed" || row.status === "cancelled") last ??= row;
	}
	if (!last && latest?.checkpoint?.generation === generation - 1) last = latest;
	return <>
		<strong>What carries over</strong>
		{pin ? reader(pin) : <p role={item.checkpoint?.status === "missing" ? "alert" : undefined}>{nextFile(item)}</p>}
		{source && view(source)}
		{latest && <p>Latest successful run · {latest.id}</p>}
		{latest && latest !== source && view(latest)}
		{failed ? <>
			<strong role="alert">{saveFailureLabel}</strong>
			<p>Run {failed.id} could not save {name || "the conversation"}. Retry saving without repeating the agent’s work.</p>
			{retry(failed)}
		</> : last && name && last.id !== pin?.runId && <p>Run {last.id} · {fileResult(last)}</p>}
		{reset}
		{limit && name && <p>{filePolicy(name, limit)}</p>}
		<p>{reportsPolicy}</p>
	</>;
}
