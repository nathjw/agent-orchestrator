export type PullRequestRef = { number: number; title?: string; url?: string };

export type FailedCheck = { name: string; state: string; url?: string; log?: string };
export type ReviewComment = { path?: string; line?: number; author: string; body: string; url?: string };

export type PullRequestAutomation =
	| { kind: "ciFailing"; pr: PullRequestRef; checks: FailedCheck[] }
	| { kind: "reviewComments"; pr: PullRequestRef; comments: ReviewComment[] }
	| { kind: "changesRequested"; pr: PullRequestRef; author?: string; reviewURL?: string; body: string }
	| { kind: "reviewFeedback"; events: ReviewFeedbackEvent[] }
	| { kind: "reviewSnapshot"; pr: PullRequestRef; body: string }
	| { kind: "mergeConflict"; pr: PullRequestRef };

type ReviewFeedbackEvent = Extract<PullRequestAutomation, { kind: "reviewComments" | "changesRequested" | "reviewSnapshot" }>;

const maxEntries = 256;
export const maxPullRequestText = 256 * 1024;

type Source = {
	origin?: unknown;
	text?: unknown;
	authoredByUser?: unknown;
	senderSessionId?: unknown;
	senderProjectId?: unknown;
	senderDisplayName?: unknown;
	messageMetadata?: unknown;
};
type TimelineItem = (
	| (Source & { kind: "message"; role: string })
	| { kind: "activity"; activityKind: string; detail?: Source & { event?: unknown; sourceTurnId?: unknown } }
) & { desktopDetails?: boolean; presentation?: { metadata?: unknown } };

// Check provenance before inspecting the template. In particular, a promoted
// reply and automation from another session can both appear as system steers.
export function pullRequestText(item: TimelineItem): string | undefined {
	const source = item.kind === "message" ? item : item.detail;
	if (item.desktopDetails || !source || source.authoredByUser || source.senderSessionId || source.senderProjectId || source.senderDisplayName) return;
	if (item.kind === "message") {
		if (item.role !== "user" || (item.origin !== "automation" && item.origin !== "daemon")) return;
	} else {
		// A promoted user-authored automation retains its source turn ID,
		// but neither the steer nor its Android summary retains authoredByUser.
		if (item.activityKind !== "system" || item.detail?.event !== "steer" ||
			item.detail.sourceTurnId || source.origin !== "automation") return;
	}
	// Typed coordination posts have a distinct producer even without a sender label.
	if (item.presentation?.metadata || source.messageMetadata) return;
	if (typeof source.text !== "string" || /^\s*\[from /.test(source.text.slice(0, 128))) return;
	return source.text;
}

export function readPullRequestAutomation(text: string): PullRequestAutomation | null {
	if (text.length > maxPullRequestText) return null;
	const trimmed = text.trim();
	return readReviewFeedback(trimmed) ?? readPullRequestNudge(trimmed);
}

// Only a known envelope or a check list warrants a literal recovery view.
// Leave ordinary conversation (including unfamiliar automation) alone.
export function hasPullRequestEnvelope(text: string, clipped = false): boolean {
	const prefix = text.slice(0, 4096).trimStart();
	return /^Orchestrator review feedback \(v\d+\):/.test(prefix) ||
		clipped && /^(?:CI is failing on (?:PR #\d+|your PR)|\[AO reviewer\] AO's internal code reviewer submitted (?:a review\.|1 review\(s\) requesting changes\.))/.test(prefix) ||
		/^CI is failing on (?:PR #\d+|your PR).*\.\n\n(?:Failed:|Cancelled job in a failed workflow:)/.test(prefix) ||
		/^The following \d+ unresolved review comment\(s\) are on PR #\d+/.test(prefix) ||
		/^This feedback snapshot contains \d+ unresolved review comment\(s\) for your PR\./.test(prefix) ||
		/^A changes-requested review from @.+ is on (?:PR #\d+|your PR\.)/.test(prefix);
}

// `PR #12 "title" (source → target)`, as lifecycle's prIdentity writes it.
const PR_IDENTITY = /PR #(\d+)(?: ("(?:[^"\\\n]|\\.)*"))?/;
const PR_LINE = /\nPR: (\S+)\s*$/;
// A GitHub or GitLab login, or the daemon's stand-in.
const LOGIN = String.raw`[\w.-]+(?:\[bot\])?|unknown reviewer`;

function pullRequest(text: string, url?: string): PullRequestRef | undefined {
	const heading = text.split("\n", 1)[0]!;
	const match = PR_IDENTITY.exec(heading);
	if (!match) return url && heading.includes("your PR.") ? feedbackPullRequest(url) ?? undefined : undefined;
	if (!Number.isSafeInteger(Number(match[1])) || Number(match[1]) < 1) return undefined;
	let title: string | undefined;
	if (match[2]) {
		try {
			title = JSON.parse(match[2]) as string;
		} catch {
			title = match[2].slice(1, -1);
		}
	}
	return { number: Number(match[1]), title, url };
}

// lifecycle.formatCIFailureMessage emits a blank line before each check
// and a fence longer than any backtick run in its log. Consume whole lines
// so even a quoted "Failed:" or a nested code block stays inside the tail.
function failedChecks(text: string): FailedCheck[] | null {
	const lines = text.replace(PR_LINE, "").split("\n");
	const footer = lines.pop();
	const checks: FailedCheck[] = [];
	let i = 1;
	while (i < lines.length) {
		if (lines[i++] !== "") return null;
		if (i === lines.length) break;
		if (checks.length >= maxEntries) return null;
		const heading = lines[i++]!;
		const failed = /^Failed: (.+) \(([^()]+)\)$/.exec(heading);
		const cancelled = /^Cancelled job in a failed workflow: (.+)$/.exec(heading);
		if (!failed && !cancelled) return null;
		const check: FailedCheck = { name: (failed ?? cancelled)![1]!, state: failed?.[2] ?? "cancelled" };
		const url = (failed ? /^Failure URL: (\S+)$/ : /^Job URL: (\S+)$/).exec(lines[i] ?? "");
		if (url) {
			check.url = url[1];
			i++;
		}
		if (lines[i] === "" && /^Log tail \(last \d+ lines?\):$/.test(lines[i + 1] ?? "")) {
			const fence = lines[i + 2];
			if (!fence || !/^`{3,}$/.test(fence)) return null;
			const end = lines.indexOf(fence, i + 3);
			if (end < 0) return null;
			check.log = lines.slice(i + 3, end).join("\n");
			i = end + 1;
		}
		checks.push(check);
	}
	const guidance = checks.some(check => check.state === "cancelled")
		? "Inspect the workflow and job annotations for the cancellation reason. Check whether a rerun is appropriate before changing code."
		: "Use the included log tail and failure URL first; fetch full CI logs only if you need additional context. Fix the issues and push again.";
	return checks.length && footer === guidance ? checks : null;
}

// Comment bodies are free text, so a body line can look like the next comment's
// heading. Headings must number 1..N for the N the message announces; anything
// else is not read as comments.
function reviewComments(text: string, announced: number): ReviewComment[] | null {
	const closing = text.lastIndexOf("\n\nAddress each comment and push fixes.");
	const headings = [...text.matchAll(new RegExp(String.raw`\n\n(\d+)\. ([^\n]+) \(@(${LOGIN})\):\n`, "g"))];
	if (closing < 0 || !announced || announced > maxEntries || headings.length !== announced || headings.some((heading, index) => Number(heading[1]) !== index + 1)) return null;
	return headings.map((heading, index) => {
		const end = headings[index + 1]?.index ?? closing;
		const lines = text.slice(heading.index! + heading[0].length, end).trimEnd().split("\n");
		if (/^   Thread ID: /.test(lines.at(-1)!)) lines.pop();
		const url = /^   (https?:\/\/\S+)$/.exec(lines.at(-1) ?? "")?.[1];
		if (url) lines.pop();
		const at = heading[2] === "(general)" ? undefined : /^(.*?)(?::(\d+))?$/.exec(heading[2]!);
		return { url, path: at?.[1] || undefined, line: at?.[2] ? Number(at[2]) : undefined, author: heading[3]!, body: lines.join("\n").trim() };
	});
}

// Read from the end: the review URL and ID follow the free-text body.
function changesRequested(text: string): { body: string; url?: string } | null {
	const closing = text.lastIndexOf("\n\nAddress the requested changes and push.");
	if (closing < 0) return null;
	let rest = text.slice(0, closing);
	const id = /\nReview ID: [^\n]*$/.exec(rest);
	if (id) rest = rest.slice(0, id.index);
	const url = /\n\nReview URL: (\S+)$/.exec(rest);
	if (url) rest = rest.slice(0, url.index);
	const bodyAt = rest.indexOf("\n\nReview body:\n");
	return { body: bodyAt < 0 ? "" : rest.slice(bodyAt + "\n\nReview body:\n".length).trim(), url: url?.[1] };
}

// New batches separate authored bodies from metadata in JSON fields. Persisted
// prose batches retain their original text beneath a neutral PR heading.
function readReviewFeedback(text: string): Extract<PullRequestAutomation, { kind: "reviewFeedback" }> | null {
	const structured = /^Orchestrator review feedback \(v1\):\n([^\n]+)\n\nAddress the entire feedback set, including any feedback received while working\.[\s\S]*$/.exec(text);
	if (structured) {
		try {
			const payload: unknown = JSON.parse(structured[1]!);
			if (!feedbackObject(payload) || typeof payload.pr !== "string" || !Array.isArray(payload.comments) || !Array.isArray(payload.reviews)
				|| payload.comments.length + payload.reviews.length > maxEntries) return null;
			const pr = feedbackPullRequest(payload.pr);
			if (!pr) return null;
			const comments: ReviewComment[] = [];
			const events: ReviewFeedbackEvent[] = [];
			for (const comment of payload.comments) {
				if (!feedbackObject(comment) || typeof comment.author !== "string" || typeof comment.body !== "string"
					|| (comment.url !== undefined && typeof comment.url !== "string")
					|| (comment.path !== undefined && typeof comment.path !== "string")
					|| (comment.line !== undefined && (typeof comment.line !== "number" || !Number.isSafeInteger(comment.line) || comment.line < 0))) return null;
				comments.push({
					author: comment.author, body: comment.body, url: comment.url as string | undefined,
					path: comment.path as string | undefined, line: comment.line as number | undefined,
				});
			}
			if (comments.length) events.push({ kind: "reviewComments", pr, comments });
			for (const review of payload.reviews) {
				if (!feedbackObject(review) || typeof review.author !== "string" || typeof review.body !== "string"
					|| (review.url !== undefined && typeof review.url !== "string")) return null;
				events.push({ kind: "changesRequested", pr, reviewURL: review.url as string | undefined, author: review.author, body: review.body });
			}
			return events.length ? { kind: "reviewFeedback", events } : null;
		} catch {
			return null;
		}
	}
	const footerAt = text.lastIndexOf("\nPR: ");
	const footer = /^\nPR: (https?:\/\/\S+)\n\nAddress the entire feedback set, including any feedback received while working\.[\s\S]*$/.exec(text.slice(footerAt));
	if (!footer) return null;
	const pr = feedbackPullRequest(footer[1]!);
	if (!pr) return null;
	const body = text.slice(0, footerAt).trimEnd();
	const announced = /^This feedback snapshot contains (\d+) unresolved review comment\(s\) for your PR\. The complete selected set is included in this single input\.\n/.exec(body);
	const reviewer = new RegExp(String.raw`^A changes-requested review from @(${LOGIN}) is on your PR\.(?:\n|$)`).exec(body);
	if (!announced && !reviewer) return null;
	// Prose metadata is indistinguishable from authored body lines. Preserve
	// old payloads intact instead of inferring identities or stripping text.
	return { kind: "reviewFeedback", events: [{ kind: "reviewSnapshot", pr, body }] };
}

function feedbackObject(value: unknown): value is Record<string, unknown> {
	return Boolean(value && typeof value === "object" && !Array.isArray(value));
}

function feedbackPullRequest(url: string): PullRequestRef | null {
	try {
		const parsed = new URL(url);
		const number = Number(/\/(?:pull|merge_requests)\/(\d+)\/?$/.exec(parsed.pathname)?.[1]);
		return /^https?:$/.test(parsed.protocol) && Number.isSafeInteger(number) && number > 0 ? { number, url } : null;
	} catch {
		return null;
	}
}

function readPullRequestNudge(text: string): PullRequestAutomation | null {
	const prURL = PR_LINE.exec(text)?.[1];
	if (/^There are merge conflicts on (?:PR #\d+|your PR).*\. Rebase onto the base branch and resolve them\.(?:\nPR: \S+)?$/.test(text)) {
		const pr = pullRequest(text, prURL);
		return pr ? { kind: "mergeConflict", pr } : null;
	}
	if (/^CI is failing on (?:PR #\d+|your PR).*\.\n/.test(text)) {
		const pr = pullRequest(text, prURL);
		const checks = pr ? failedChecks(text) : null;
		return pr && checks ? { kind: "ciFailing", pr, checks } : null;
	}
	const announced = /^The following (\d+) unresolved review comment\(s\) are on /.exec(text);
	if (announced) {
		const pr = pullRequest(text, prURL);
		const comments = pr ? reviewComments(text, Number(announced[1])) : null;
		return pr && comments ? { kind: "reviewComments", pr, comments } : null;
	}
	const reviewer = new RegExp(String.raw`^A changes-requested review from @(${LOGIN}) is on `).exec(text);
	if (reviewer) {
		const review = changesRequested(text.replace(PR_LINE, ""));
		const pr = review ? pullRequest(text, review.url ?? prURL) : undefined;
		return pr && review ? { kind: "changesRequested", pr, author: reviewer[1], body: review.body } : null;
	}
	// Historical review bodies are unescaped and may quote section headings.
	// Only translate a single review. Leave multi-PR and ambiguous batches
	// intact so a later body cannot be attributed to an earlier PR.
	if (text.startsWith("[AO reviewer] ")) {
		const header = /^\[AO reviewer\] AO's internal code reviewer submitted (?:a review\.|1 review\(s\) requesting changes\.\n\nReview 1)\n+PR: (\S+)\nVerdict: changes_requested/.exec(text);
		if (!header) return null;
		const pr = feedbackPullRequest(header[1]!);
		if (!pr) return null;
		const [metadata, body = "", extra] = text.slice(header[0].length).split("\n\nReview body:\n", 3);
		if (extra !== undefined || /^(?:Review \d+|PR: \S+)$/m.test(body)) return null;
		if (!/^(?:\nHead commit: [^\n]+)?(?:\nGitHub review: [^\n]+\n\n?Once you have addressed it, [^\n]+)?$/.test(metadata!)) return null;
		return { kind: "changesRequested", pr, body: body.trim() };
	}
	return null;
}

// The forges AO reads PRs from. A URL in the message's text is a link only to
// these, so a message that merely looks like AO's cannot send the user elsewhere.
const FORGE_HOSTS = new Set(["github.com", "gitlab.com"]);

export function forgeURL(url: string | undefined): string | undefined {
	if (!url || /\s/.test(url)) return undefined;
	try {
		const { protocol, hostname, username, password } = new URL(url);
		return !username && !password && protocol === "https:" && FORGE_HOSTS.has(hostname) ? url : undefined;
	} catch {
		return undefined;
	}
}
