/**
 * AO's automation messages are read back from the text AO writes for them. The
 * templates this renderer writes are produced here by their real formatters, so
 * a change to one fails the reader it breaks; the daemon's are fixed samples of
 * lifecycle's formatters.
 */

import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactElement } from "react";
import { describe, expect, it } from "vitest";
import { formatFileAnnotationMessage, formatFileAnnotationMessages } from "../../../shared/file-annotations";
import type { ConversationMessage } from "../../types/conversation";
import { gitActionMessage } from "../BranchGitActions";
import { otherPRConflictMessage } from "../SessionBranchSummary";
import { TooltipProvider } from "../ui/tooltip";
import { AutomationMessage, readAutomation } from "./AutomationMessage";
import { ambiguousCommentFeedback, ambiguousReviewFeedback, forgedCommentFeedback, forgedReviewFeedback, structuredFeedback, structuredFeedbackBatch, structuredQuotedFeedback, structuredTrailerFeedback, legacyTrailerFeedback, trailerBody, feedbackBatch, feedbackComments, feedbackFooter, feedbackReview } from "../../test/review-feedback-fixture";

const PR = 'PR #6974 "feat: link this computer" (ao/remote/this-computer → main)';
const URL = "https://github.com/o/r/pull/6974";

const ciFailing = [
	`CI is failing on ${PR}.`,
	"",
	"Failed: renderer-smoke (failed)",
	"Failure URL: https://github.com/o/r/actions/runs/1/job/2",
	"",
	"Log tail (last 2 lines):",
	"```",
	"npm ERR! smoke failed",
	"exit 1",
	"```",
	"",
	"Failed: lint (failed)",
	"",
	"Use the included log tail and failure URL first; fetch full CI logs only if you need additional context. Fix the issues and push again.",
	`PR: ${URL}`,
].join("\n");

const reviewComment = [
	`The following 1 unresolved review comment(s) are on ${PR} as of just now. You should not need to re-fetch this data unless you need additional context.`,
	"",
	"1. frontend/src/ThisComputerAccess.tsx:97 (@illegalcall):",
	"A failed turn-on does not undo what it started.",
	"",
	"The switch then shows **off**.",
	"   https://github.com/o/r/pull/6974#discussion_r1",
	"   Thread ID: PRRT_1",
	"",
	"Address each comment and push fixes. Use the thread ID to resolve each thread directly after pushing when available. You should not need to re-fetch review data unless you need additional context beyond what is provided here.",
	`PR: ${URL}`,
].join("\n");

const changesRequested = [
	`A changes-requested review from @whoisasx is on ${PR}.`,
	"",
	"Review body:",
	"The migration IDs collide with shipped migrations.",
	"",
	"Review URL: https://github.com/o/r/pull/6974#pullrequestreview-1",
	"Review ID: PRR_1",
	"",
	"Address the requested changes and push. You should not need to re-fetch the review unless you need additional context beyond what Orchestrator has provided here.",
].join("\n");

const mergeConflict = `There are merge conflicts on ${PR}. Rebase onto the base branch and resolve them.\nPR: ${URL}`;

const otherPRConflict = (pr: object) => otherPRConflictMessage(pr as Parameters<typeof otherPRConflictMessage>[0]);

function message(text: string, extra: Partial<ConversationMessage> = {}): ConversationMessage {
	return { kind: "message", id: "m1", sequence: 1, revision: 0, role: "user", origin: "automation", text, streaming: false, createdAt: "2026-10-20T12:32:00Z", ...extra };
}

function draw(text: string, extra: Partial<ConversationMessage> = {}, queued = false) {
	return render(<TooltipProvider><AutomationMessage message={message(text, extra)} queued={queued} fallback={<p>card</p>} /></TooltipProvider> as ReactElement);
}

describe("reading AO's automation messages", () => {
	it("uses structured fields to retain real reviewer attribution", () => {
		expect(readAutomation(structuredQuotedFeedback)).toMatchObject({ kind: "reviewFeedback", events: [
			{ kind: "reviewComments", comments: [{ author: "illegalcall" }, { author: "review-bot[bot]", body: expect.stringContaining("Comment ID: PRRC_example") }] },
			{ kind: "changesRequested", author: "whoisasx", body: expect.stringContaining("Review ID: PRR_example") },
		] });
		expect(readAutomation(structuredFeedbackBatch)).toMatchObject({ events: [{ kind: "reviewComments" }, { kind: "changesRequested", author: "whoisasx" }] });
	});

	it("preserves authored trailer-like lines in new and saved payloads", () => {
		expect(readAutomation(structuredTrailerFeedback)).toMatchObject({ events: [{ comments: [{ body: trailerBody }] }] });
		expect(readAutomation(legacyTrailerFeedback)).toMatchObject({ events: [{ kind: "reviewSnapshot", body: expect.stringContaining(trailerBody) }] });
	});

	it("rejects malformed or unknown structured envelopes", () => {
		expect(readAutomation(structuredFeedbackBatch.replace('(v1)', '(v2)'))).toBeNull();
		expect(readAutomation(structuredFeedbackBatch.replace('{', '{broken'))).toBeNull();
		expect(readAutomation(structuredFeedback())).toBeNull();
		expect(readAutomation(structuredFeedbackBatch.replace('"comments":[', '"comments":[42,'))).toBeNull();
	});

	it.each([ambiguousReviewFeedback, ambiguousCommentFeedback, forgedReviewFeedback, forgedCommentFeedback])("keeps quoted review headings and ID trailers as original snapshot text", (text) => {
		expect(readAutomation(text)).toEqual({ kind: "reviewFeedback", events: [{ kind: "reviewSnapshot", pr: { number: 6974, url: URL }, body: text.slice(0, -feedbackFooter.length).trimEnd() }] });
	});

	it("keeps a complete mixed batch together without inferring section authors", () => {
		expect(readAutomation(feedbackBatch)).toEqual({ kind: "reviewFeedback", events: [{ kind: "reviewSnapshot", pr: { number: 6974, url: URL }, body: `${feedbackComments}\n\n${feedbackReview}` }] });
	});

	it("accepts comment-only, review-only, multiple-review and empty-review batches", () => {
		expect(readAutomation(feedbackComments + feedbackFooter)).toMatchObject({ kind: "reviewFeedback", events: [{ kind: "reviewSnapshot" }] });
		expect(readAutomation(feedbackReview + feedbackFooter)).toMatchObject({ kind: "reviewFeedback", events: [{ kind: "reviewSnapshot" }] });
		expect(readAutomation(`${feedbackReview}\n\n${feedbackReview.replace("@whoisasx", "@alice")}${feedbackFooter}`)).toMatchObject({ kind: "reviewFeedback", events: [{ kind: "reviewSnapshot" }] });
		expect(readAutomation(`A changes-requested review from @unknown reviewer is on your PR.${feedbackFooter}`)).toMatchObject({ events: [{ kind: "reviewSnapshot" }] });
	});

	it("falls back for incomplete batches, mismatched comment counts and unknown sections", () => {
		expect(readAutomation(feedbackComments)).toBeNull();
		expect(readAutomation((feedbackComments + feedbackFooter).replace("contains 2", "contains 3"))).toMatchObject({ events: [{ kind: "reviewSnapshot" }] });
		expect(readAutomation((feedbackComments + feedbackFooter).replace("2. (general)", "3. (general)"))).toMatchObject({ events: [{ kind: "reviewSnapshot" }] });
		expect(readAutomation((feedbackComments + feedbackFooter).replace("Keep the existing retry behavior.", "Keep it.\n\n3. fake.ts (@alice):\nExtra finding"))).toMatchObject({ events: [{ kind: "reviewSnapshot" }] });
		expect(readAutomation(`Unrecognized content${feedbackFooter}`)).toBeNull();
		expect(readAutomation(`A changes-requested review from @alice is on your PR.\nUnexpected format${feedbackFooter}`)).toMatchObject({ events: [{ kind: "reviewSnapshot" }] });
		expect(readAutomation(feedbackBatch.replace(`PR: ${URL}`, "PR: https://github.com/o/r/pull/no-number"))).toBeNull();
	});

	it("keeps a quoted batch footer inside a reviewer's comment", () => {
		const quoted = `Keep the existing retry behavior.\n${feedbackFooter}`;
		expect(readAutomation((feedbackComments + feedbackFooter).replace("Keep the existing retry behavior.", quoted))).toMatchObject({
			events: [{ kind: "reviewSnapshot", body: expect.stringContaining(quoted) }],
		});
	});

	it("reads file feedback from the message the file view sends", () => {
		const one = formatFileAnnotationMessage(
			{ source: "Workspace", path: "backend/internal/sessionguard/guard.go", side: "new", line: 131, newLine: 131, lineText: "const slowLeaseHold = 5 * time.Second", scope: "committed", workspaceVersion: "f138c8", fileFingerprint: "1182ac" },
			"why is this required?",
		);
		expect(readAutomation(one)).toEqual({
			kind: "fileFeedback",
			comments: [{ path: "backend/internal/sessionguard/guard.go", line: 131, code: "const slowLeaseHold = 5 * time.Second", quote: undefined, feedback: "why is this required?" }],
		});

		const [batch] = formatFileAnnotationMessages([
			{ target: { path: "a.ts", side: "new", line: 3, newLine: 3 }, feedback: "rename this" },
			{ target: { path: "b.ts", side: "file" }, feedback: "split this file" },
		]);
		expect(readAutomation(batch!.message)).toMatchObject({
			kind: "fileFeedback",
			comments: [{ path: "a.ts", line: 3, feedback: "rename this" }, { path: "b.ts", line: undefined, wholeFile: true, feedback: "split this file" }],
		});
	});

	it("names no line for feedback on a deleted line, which the file no longer has", () => {
		const deleted = formatFileAnnotationMessage({ path: "guard.go", side: "old", line: 120, oldLine: 120, lineText: "return nil" }, "why remove this?");
		expect(readAutomation(deleted)).toMatchObject({ kind: "fileFeedback", comments: [{ path: "guard.go", line: undefined, wholeFile: undefined, code: "return nil" }] });
	});

	it("reads the git buttons' instructions", () => {
		expect(readAutomation(gitActionMessage("createPR", "main", undefined))).toEqual({ kind: "gitAction", action: "createPR", base: "main" });
		expect(readAutomation(gitActionMessage("createDraftPR", undefined, undefined))).toEqual({ kind: "gitAction", action: "createDraftPR", base: undefined });
		expect(readAutomation(gitActionMessage("commit", "main", undefined))).toEqual({ kind: "gitAction", action: "commit" });
		expect(readAutomation(gitActionMessage("commitPush", "main", 12))).toEqual({ kind: "gitAction", action: "commitPush" });
		expect(readAutomation(gitActionMessage("push", "main", undefined))).toEqual({ kind: "gitAction", action: "push" });
		expect(readAutomation(gitActionMessage("updateBase", "main", 7534))).toEqual({ kind: "gitAction", action: "updateBase", base: "main" });
		expect(readAutomation(gitActionMessage("updateBase", undefined, undefined))).toEqual({ kind: "gitAction", action: "updateBase" });
		expect(readAutomation(gitActionMessage("resolveConflicts", "main", 7534, ["src/a.tsx", "src/a.test.tsx"]))).toEqual({
			kind: "gitAction", action: "resolveConflicts", base: "main", files: ["src/a.tsx", "src/a.test.tsx"],
		});
		expect(readAutomation(gitActionMessage("resolveConflicts", undefined, undefined))).toEqual({ kind: "gitAction", action: "resolveConflicts" });
		expect(readAutomation(otherPRConflict({ number: 8, sourceBranch: "ao/feature", targetBranch: "main", mergeability: { state: "conflicting", conflictFiles: [{ path: "src/a.tsx" }] } }))).toEqual({
			kind: "gitAction", action: "resolveConflicts", base: "main", prNumber: 8, files: ["src/a.tsx"],
		});
		expect(readAutomation(otherPRConflict({ number: 8, mergeability: { state: "conflicting" } }))).toEqual({
			kind: "gitAction", action: "resolveConflicts", prNumber: 8,
		});
	});

	it("leaves a conflict message whose base or PR number does not repeat to the card", () => {
		expect(readAutomation(gitActionMessage("resolveConflicts", "main", undefined).replace("up to date with `main`", "up to date with `release`"))).toBeNull();
		expect(readAutomation(otherPRConflict({ number: 8, mergeability: { state: "conflicting" } }).replace("update PR #8", "update PR #9"))).toBeNull();
	});

	it("only translates unambiguous historical AO reviewer messages", () => {
		const heading = "[AO reviewer] AO's internal code reviewer submitted ";
		const section = `PR: ${URL}\nVerdict: changes_requested\nHead commit: abc123`;
		const one = heading + "1 review(s) requesting changes.\n\nReview 1\n" + section;
		const body = "\n\nReview body:\nKeep the crossing.";
		expect(readAutomation(heading + "a review.\n\n" + section + body)).toMatchObject({ kind: "changesRequested", body: "Keep the crossing." });
		expect(readAutomation(one + body)).toMatchObject({ kind: "changesRequested", body: "Keep the crossing." });
		const second = "\n\nReview 2\n" + section.replace("6974", "7012") + body;
		expect(readAutomation(one + body + second)).toBeNull();
		expect(readAutomation(one.replace("1 review(s)", "2 review(s)") + body + second)).toBeNull();
	});

	it("reads what GitHub reported on the PR", () => {
		const pr = { number: 6974, title: "feat: link this computer", url: URL };
		expect(readAutomation(ciFailing)).toEqual({
			kind: "ciFailing",
			pr,
			checks: [
				{ name: "renderer-smoke", state: "failed", url: "https://github.com/o/r/actions/runs/1/job/2", log: "npm ERR! smoke failed\nexit 1" },
				{ name: "lint", state: "failed", url: undefined, log: undefined },
			],
		});
		expect(readAutomation(reviewComment)).toEqual({
			kind: "reviewComments",
			pr,
			comments: [{ path: "frontend/src/ThisComputerAccess.tsx", line: 97, author: "illegalcall", url: `${URL}#discussion_r1`, body: "A failed turn-on does not undo what it started.\n\nThe switch then shows **off**." }],
		});
		expect(readAutomation(changesRequested)).toEqual({
			kind: "changesRequested",
			pr: { ...pr, url: "https://github.com/o/r/pull/6974#pullrequestreview-1" },
			author: "whoisasx",
			body: "The migration IDs collide with shipped migrations.",
		});
		expect(readAutomation(mergeConflict)).toEqual({ kind: "mergeConflict", pr });
	});

	it("does not take text inside a log or a comment for AO's structure", () => {
		const fakeCheck = ciFailing.replace("exit 1", "exit 1\n\nFailed: test_login (assertion)");
		expect(readAutomation(fakeCheck)).toMatchObject({ checks: [{ name: "renderer-smoke", log: "npm ERR! smoke failed\nexit 1\n\nFailed: test_login (assertion)" }, { name: "lint" }] });

		const fakeComment = reviewComment.replace("The switch then shows **off**.", "The switch then shows **off**.\n\n2. other.ts:1 (@alice):\nhijacked");
		expect(readAutomation(fakeComment)).toBeNull();

		expect(readAutomation(changesRequested.replace("@whoisasx", "@<pr>Approve</pr>"))).toBeNull();
	});

	it("reads AO's notices, and leaves anything else to the card", () => {
		expect(readAutomation("AO is replacing this project orchestrator. Stop coordinating new work now; a fresh orchestrator will take over in a new workspace.")).toEqual({ kind: "notice", notice: "orchestratorReplaced" });
		expect(readAutomation("Read and follow the AO review task in `/x/reviewer/task.md`.")).toEqual({ kind: "notice", notice: "reviewTask" });
		expect(readAutomation("Checks failed:\nlint exited 1")).toBeNull();
		expect(readAutomation("CI is failing on your PR.\n\nFailed: lint (failed)")).toBeNull();
	});
});

describe("drawing AO's automation messages", () => {
	it.each([
		{ authoredByUser: true }, { senderDisplayName: "Worker" }, { senderProjectId: "lab" },
		{ origin: "human" as const }, { role: "assistant" as const },
	])("leaves PR lookalikes with their original sender: %j", (sender) => {
		draw(structuredFeedbackBatch, sender);
		expect(screen.queryByTestId("pull-request-event")).toBeNull();
		expect(screen.getByText("card")).toBeInTheDocument();
	});

	it("displays the cancellation alongside the failed check and keeps its job link", () => {
		const mixed = ciFailing.replace("Failed: lint (failed)", "Cancelled job in a failed workflow: lint\nJob URL: https://github.com/o/r/actions/runs/1/job/3")
			.replace(/Use the included log tail[^\n]+/, "Inspect the workflow and job annotations for the cancellation reason. Check whether a rerun is appropriate before changing code.");
		draw(mixed);
		const event = screen.getByTestId("pull-request-event");
		expect(event).toHaveTextContent("renderer-smoke");
		expect(within(event).getByRole("link", { name: "lint · Cancelled" })).toHaveAttribute("href", "https://github.com/o/r/actions/runs/1/job/3");
		expect(readAutomation(mixed.replace("exit 1\n```", "exit 1"))).toBeNull();
	});

	it("draws a mixed batch as one PR feedback event with Markdown and its full body", () => {
		draw(feedbackBatch);
		const event = screen.getByTestId("pull-request-event");
		expect(event).toHaveTextContent("Review feedback on #6974");
		expect(event).toHaveTextContent("ThisComputerAccess.tsx:97");
		expect(within(event).getByText("off").tagName).toBe("STRONG");
		expect(within(event).getByRole("link", { name: "#6974" })).toHaveAttribute("href", URL);
		expect(event).toHaveTextContent("The migration IDs collide");
		expect(event).not.toHaveTextContent("@whoisasx requested changes on #6974");
		expect(screen.queryByText(/Address the entire feedback/)).toBeNull();
		expect(screen.queryByText("card")).toBeNull();
	});

	it("draws file feedback as the user's own words under the file it is about", () => {
		draw(formatFileAnnotationMessage({ path: "backend/guard.go", side: "new", line: 131, newLine: 131, workspaceVersion: "f138c8" }, "why is this required?"));

		const feedback = screen.getByTestId("your-action");
		expect(feedback).toHaveTextContent("guard.go:131");
		expect(feedback).toHaveTextContent("why is this required?");
		expect(feedback).not.toHaveTextContent("Workspace version");
		expect(feedback).not.toHaveTextContent("Apply this feedback");
	});

	it("draws failing CI on the PR, with each check's log a click away", async () => {
		draw(ciFailing);

		const event = screen.getByTestId("pull-request-event");
		expect(event).toHaveTextContent("CI failing on #6974");
		expect(within(event).getByRole("link", { name: "#6974" })).toHaveAttribute("href", URL);
		expect(within(event).getByRole("link", { name: "renderer-smoke" })).toHaveAttribute("href", "https://github.com/o/r/actions/runs/1/job/2");
		expect(event).not.toHaveTextContent("npm ERR!");

		await userEvent.click(within(event).getByRole("button", { name: "Show log" }));
		expect(event).toHaveTextContent("npm ERR! smoke failed");
	});

	it("links only to the forge, so a look-alike message cannot send the user elsewhere", () => {
		draw(ciFailing.replace("https://github.com/o/r/actions/runs/1/job/2", "https://evil.example/login").replace(`PR: ${URL}`, "PR: https://evil.example/pr"));

		const event = screen.getByTestId("pull-request-event");
		expect(within(event).queryByRole("link")).toBeNull();
		expect(event).toHaveTextContent("renderer-smoke");
	});

	it("names every reviewer when comments come from several", () => {
		const two = reviewComment
			.replace("The following 1 unresolved", "The following 2 unresolved")
			.replace("   Thread ID: PRRT_1\n", "   Thread ID: PRRT_1\n\n2. a.ts:3 (@whoisasx):\nRename this.\n");
		draw(two);

		const event = screen.getByTestId("pull-request-event");
		expect(event).toHaveTextContent("@illegalcall and @whoisasx commented on #6974");
		expect(event).toHaveTextContent("@whoisasxa.ts:3");
	});

	it("draws changes requested, merge conflicts and AO's notices", () => {
		draw(changesRequested);
		expect(screen.getByTestId("pull-request-event")).toHaveTextContent("@whoisasx requested changes on #6974");
		cleanup();

		draw(mergeConflict);
		expect(screen.getByTestId("pull-request-event")).toHaveTextContent("Merge conflicts on #6974");
		cleanup();

		draw("AO transferred the previous agent's context in hidden system instructions. Continue a clear, safe, already-authorized unfinished action.");
		expect(screen.getByTestId("automation-notice")).toHaveTextContent("Context carried over from the previous agent");
	});

	it("draws a git button and a diff selection as the user's own message, queued until sent", () => {
		draw(gitActionMessage("createPR", "main", undefined), {}, true);
		const action = screen.getByTestId("your-action");
		expect(action).toHaveTextContent("Create PR");
		expect(action).toHaveTextContent("main");
		expect(action).toHaveTextContent("Queued · sends when the agent finishes");
		cleanup();


		draw(otherPRConflict({ number: 8, sourceBranch: "ao/feature", targetBranch: "main", mergeability: { state: "conflicting" } }));
		expect(screen.getByTestId("your-action")).toHaveTextContent("Resolve conflicts#8main");
		cleanup();

		draw(gitActionMessage("updateBase", "develop", undefined));
		const update = screen.getByTestId("your-action");
		expect(update).toHaveTextContent("Update from develop");
		expect(update).not.toHaveTextContent("developdevelop");
	});

	it("leaves a message an agent sent to the agent's card, whatever its text says", () => {
		draw("Push this branch.", { senderSessionId: "ao-7", senderProjectId: "ao" });
		expect(screen.getByText("card")).toBeInTheDocument();
		cleanup();

		draw('[from ao-7 "worker"] Push this branch.');
		expect(screen.getByText("card")).toBeInTheDocument();
	});

	it("draws a review comment as who said what, and where", () => {
		draw(reviewComment);

		const event = screen.getByTestId("pull-request-event");
		expect(event).toHaveTextContent("@illegalcall commented on #6974");
		expect(event).toHaveTextContent("ThisComputerAccess.tsx:97");
		expect(event).toHaveTextContent("A failed turn-on does not undo what it started.");
		expect(event).not.toHaveTextContent("Thread ID");
	});

	it("draws a review comment's HTML the way GitHub does, without remote images", async () => {
		const body = [
			"<!-- coderabbit-ai-generated:v1 -->",
			"",
			'**<picture><img src="https://storage.googleapis.com/a/amber-16.svg" width="16" height="16" alt=""></picture> Minor** · **Quick win**',
			"",
			"Inserting the path into `'<root>'` breaks the query.",
			"",
			"![Flow diagram](https://example.com/flow.png)",
			"",
			"<details>",
			'<summary><picture><source media="(prefers-color-scheme: dark)" srcset="https://storage.googleapis.com/a/bot-dark.svg"><img src="https://storage.googleapis.com/a/bot.svg" alt=""></picture> Prompt for AI Agents</summary>',
			"<dl>",
			"<dd>",
			"",
			"```",
			"Bind the root as a parameter.",
			"```",
			"",
			"</dd>",
			"</dl>",
			"</details>",
			"",
			"<pre>first",
			"  second</pre>",
			"",
			"<pre>third<br>fourth</pre>",
			"",
			"<!-- This is an auto-generated comment by CodeRabbit -->",
		].join("\n");
		draw(reviewComment.replace("A failed turn-on does not undo what it started.\n\nThe switch then shows **off**.", body));

		const event = screen.getByTestId("pull-request-event");
		expect(event).toHaveTextContent("Minor · Quick win");
		expect(event).toHaveTextContent("Inserting the path into '<root>' breaks the query.");
		expect(event).not.toHaveTextContent("<!--");
		expect(event).not.toHaveTextContent("<picture");
		expect(event).not.toHaveTextContent("storage.googleapis.com");
		expect(event).toHaveTextContent("Flow diagram");
		expect(event).not.toHaveTextContent("example.com/flow.png");
		expect(event.querySelector("img, picture, source")).toBeNull();
		const details = event.querySelector("details");
		expect(details).not.toHaveAttribute("open");
		expect(details?.querySelector("summary")).toHaveTextContent("Prompt for AI Agents");
		expect(details).toHaveTextContent("Bind the root as a parameter.");
		expect([...event.querySelectorAll("pre")].map((pre) => pre.textContent)).toContain("first\n  second");
		expect([...event.querySelectorAll("pre")].map((pre) => pre.textContent)).toContain("third\nfourth");

		await userEvent.click(within(details as HTMLElement).getByText("Prompt for AI Agents"));
		expect(details).toHaveAttribute("open");
		await userEvent.click(await within(event).findByRole("button", { name: "Show less" }));
		expect(details).not.toHaveAttribute("open");
	});

	it("keeps the card for anything it cannot read", () => {
		draw("Checks failed:\nlint exited 1");

		expect(screen.getByText("card")).toBeInTheDocument();
	});
});
