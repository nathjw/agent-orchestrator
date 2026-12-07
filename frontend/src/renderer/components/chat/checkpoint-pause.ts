export interface CheckpointPause {
	id: string;
	state: string;
	checkpoint: string;
	reason: string;
	leadSessionId?: string;
	continuation?: string;
}

/** Recognize only the daemon's bounded, correlated protocol envelope. */
export function readCheckpointPause(text: string): CheckpointPause | undefined {
	const lines = text.split("\n");
	const header = /^\[AO (pause requested|paused|resume|pause cancelled): ([A-Za-z0-9_-]{1,96})\]$/.exec(lines[0] ?? "");
	if (!header || !lines[1]?.startsWith("Checkpoint: ") || !lines[2]?.startsWith("Reason: ")) return undefined;
	const state = { "pause requested": "requested", paused: "paused", resume: "resumed", "pause cancelled": "cancelled" }[header[1]!];
	if (!state) return undefined;
	return { id: header[2]!, state, checkpoint: lines[1].slice(12), reason: lines[2].slice(8), leadSessionId: lines.find((line) => line.startsWith("Lead: "))?.slice(6), continuation: state === "resumed" ? lines.find((line) => line.startsWith("Continue from this checkpoint."))?.slice(30).trim() : undefined };
}
