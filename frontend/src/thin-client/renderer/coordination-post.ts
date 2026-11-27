export interface CompletionPost {
	requestId: string;
	sessionId: string;
	outcome: string;
	joined: boolean;
	body: string;
	artifacts: string;
	issue?: string;
	childIssues: string[];
}

interface QueuePost {
	label: string;
	explanation: string;
	body: string;
	attention?: boolean;
	leadSessionId?: string;
}

const queueStartEnd = "Use this executable even if your PATH contains an older ao. The daemon supplies its saved prompt and agent settings. Return after the command succeeds. Do not inspect APIs, rewrite the brief, spawn a separate lead, poll, sleep, or manually report completion. A failed command must be reported, not bypassed.";
const queueAttentionEnd = "Use --delivery steer only for an active Chat correction. Every message has a completion callback. Inspect the saved completion target and honour human restrictions. For a closed PR, explicit restrictions or a permanent permission/model/review blocker, report it to the human instead of reopening, relaxing permissions or repeatedly retrying. If the item is complete, stopped or cancelled, do not send work. Do not poll, sleep, spawn another lead or merely summarize the incomplete result.";

/** Keep executable paths and delivery commands out of the user's reading flow. */
export function readQueuePost(text: string): QueuePost | undefined {
	const lines = text.split("\n");
	if (lines.length === 3 && lines[0] === "[AO project work queue] Start the saved work item by running this exact command once:" && /^[^\n]+ work-queue launch \S+ --attempt \S+$/.test(lines[1]!) && lines[2] === queueStartEnd) {
		return {
			label: "Queued task start requested", explanation: "",
			body: "The orchestrator was asked to launch a saved work item with its saved prompt and agent settings. This notice does not confirm the task has started.",
		};
	}
	if (lines.length !== 7 || lines[0] !== "[AO project work queue: needs attention]" || lines[2] !== "A completed prompt is not a completed queue workflow. Use this executable even if PATH has an older ao:" || lines[4] !== "Then guide this lead with:" || lines[6] !== queueAttentionEnd) return undefined;
	const item = /^Item (\S+), existing lead (\S+): (.+)$/.exec(lines[1]!);
	const inspect = /^(.+) work-queue inspect (\S+)$/.exec(lines[3]!);
	const guide = /^(.+) work-queue message (\S+) --request-id followup-(\S+) --message '<next concrete step>' --delivery queue$/.exec(lines[5]!);
	if (!item || !inspect || !guide || inspect[1] !== guide[1] || inspect[2] !== item[1] || guide[2] !== item[1]) return undefined;
	const reason = item[3]!.replace(/^Queue workflow needs attention: /, "");
	return {
		label: "Queued task needs attention", explanation: "The orchestrator was asked to follow up on the existing task.",
		body: reason.charAt(0).toUpperCase() + reason.slice(1), attention: true, leadSessionId: item[2],
	};
}

const completionNote = "This records the requested turn ending, not completion of the wider task or PR.";
const joinNote = "Inspect the result for child failures; this does not assert PR/task lifecycle completion.";
const footer = "\nNo acknowledgement or status check is needed. This callback queues behind active work. Normal send wakes the model even with --notify none; send only actionable new work.";

/** Read only the known daemon envelope; unfamiliar versions remain ordinary prose. */
export function readCompletionPost(text: string): CompletionPost | undefined {
	const direct = /^\[AO completion\] Request (\S+)\nAgent\/session: (\S+)\nRequested turn outcome: ([\w_]+)\. /.exec(text);
	const joined = /^\[AO assignment result\] Join (\S+)\nLead\/session: (\S+)\nThe selected child requests and this requested synthesis turn have ended\. Synthesis outcome: ([\w_]+)\. /.exec(text);
	const header = direct ?? joined;
	if (!header) return undefined;
	const note = joined ? joinNote : completionNote;
	if (!text.startsWith(note, header[0].length) || !text.endsWith(footer)) return undefined;
	const resultMarker = `\nRead exact final result: ao work result ${header[1]}`;
	const end = text.lastIndexOf(resultMarker);
	if (end < header[0].length + note.length) return undefined;
	const tail = text.slice(end + resultMarker.length, -footer.length);
	// Don't discard unexpected fields in an evolved envelope.
	if (tail && !/^(?:\nArtifact: [^\n]+)+$/.test(tail)) return undefined;
	let content = text.slice(header[0].length + note.length, end);
	const childIssues: string[] = [];
	while (content.startsWith("\nChild ")) {
		const line = /^\nChild [^\n]+/.exec(content)![0];
		childIssues.push(line.trim());
		content = content.slice(line.length);
	}
	const excerpt = "\nResponse excerpt:\n";
	const excerptAt = content.indexOf(excerpt);
	const prefix = excerptAt >= 0 ? content.slice(0, excerptAt) : content;
	if (prefix && !prefix.startsWith("\nDetails: ")) return undefined;
	return {
		requestId: header[1]!, sessionId: header[2]!, outcome: header[3]!, joined: Boolean(joined),
		body: excerptAt >= 0 ? content.slice(excerptAt + excerpt.length).trim() : "",
		issue: prefix.startsWith("\nDetails: ") ? prefix.slice("\nDetails: ".length).trim() : undefined,
		childIssues,
		artifacts: tail.replace(/^\nArtifact: /gm, "\n").trim(),
	};
}

export const postOutcomes: Record<string, { label: string; explanation: string; attention?: boolean }> = {
	completed: { label: "Response finished", explanation: "This response has ended. The wider task or pull request may still need work." },
	failed: { label: "Response failed", explanation: "The agent could not finish this response. Check the details below.", attention: true },
	interrupted: { label: "Response interrupted", explanation: "The agent stopped before finishing this response.", attention: true },
	cancelled: { label: "Request cancelled", explanation: "This request was cancelled.", attention: true },
	delivery_unknown: { label: "Delivery unconfirmed", explanation: "The request may have reached the agent. Its outcome is unknown.", attention: true },
};

export const reportStates: Record<string, { label: string; explanation: string; attention?: boolean }> = {
	done: { label: "Task reported complete", explanation: "The agent reports its assignment is complete. Review its result below." },
	needs_input: { label: "Needs your input", explanation: "The agent needs a decision or information to continue.", attention: true },
	stuck: { label: "Blocked", explanation: "The agent cannot continue. Its report explains what is blocking it.", attention: true },
	checkpoint: { label: "Progress update", explanation: "An update on the agent’s work." },
	information: { label: "Agent update", explanation: "An update from this agent." },
};
