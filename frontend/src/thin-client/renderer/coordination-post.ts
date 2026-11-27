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
