import { dshCompactionFocus, serveDSHCompaction, verifyDSHCompaction } from "./dsh-compaction-fixture.mjs";
import { chatTimelineFocus, chatTimelineConversation, verifyChatTimeline } from "./chat-timeline-fixture.mjs";
import { memoryManagerFixture, verifyMemoryManager } from "./memory-manager-fixture.mjs";
import { verifyAgentMemories } from "./agent-memory-fixture.mjs";
import { promptGuidanceDefaults, verifyPromptGuidance } from "./prompt-guidance-fixture.mjs";
import { memoryReadFocus, memoryReadConversation, serveMemoryReadFixture, verifyMemoryReads } from "./memory-read-fixture.mjs";
import { guideReadFocus, guideReadConversation, verifyGuideReads } from "./guide-read-fixture.mjs";
import { verifyMemories } from "./memory-fixture.mjs";
import { verifyWorkItemEditor } from "./work-item-editor-fixture.mjs";
import { reviewerCompactFocus, serveReviewerCompact, reviewerCompactActivities, verifyReviewerCompact } from "./reviewer-compact-fixture.mjs";
import { bulkArchiveFixture, verifyBulkArchive } from "./bulk-archive-fixture.mjs";
import { chatTimestampsConversation, verifyChatTimestamps } from "./chat-timestamps-fixture.mjs";
import { taskGroupFixture, verifyTaskGroups } from "./task-groups-fixture.mjs";
import { taskHoldFixture, verifyTaskHold } from "./task-hold-fixture.mjs";
import { taskPresentationFixture, verifyTaskPresentation } from "./task-presentation-fixture.mjs";
import { taskWorkflowTypes, verifyTaskWorkflows } from "./task-workflow-fixture.mjs";
import { presentationFiles, presentationConversation, servePresentationFixture, verifyArtifactPresentations } from "./artifact-presentation-fixture.mjs";
import { referencePaths, referenceMarkdown, serveReferenceFixture, verifyArtifactReferences } from "./artifact-reference-fixture.mjs";
import { handleTaskAutoMergeFixture, verifyTaskAutoMerge } from "./task-auto-merge-fixture.mjs";
import { costFixture, handleTaskCostFixture, verifyChatCostLimit, verifyTaskCosts } from "./task-cost-fixture.mjs";
import { verifyNarrowArtifactEditor } from "./artifact-editor-fixture.mjs";
import { verifyArtifactDownloads } from "./artifact-download-fixture.mjs";
import { messageHistoryConversation, verifyMessageHistory } from "./message-history-fixture.mjs";
import { messageIntentsConversation, verifyMessageIntents } from "./message-intents-fixture.mjs";
import { messageRowsConversation, verifyMessageRows } from "./message-rows-fixture.mjs";
import { feedbackBatch, structuredFeedbackBatch } from "../src/renderer/test/review-feedback-fixture.ts";
import { createRequire } from "node:module";
import { createServer } from "node:http";
import { createSocket } from "node:dgram";
import { execFileSync } from "node:child_process";
import { mkdir, mkdtemp, readFile, writeFile } from "node:fs/promises";
import { resolve, join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { tmpdir } from "node:os";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
// Run after thin:package in an isolated worktree. Only disposable fixture data is used.
const frontend = resolve(process.argv[2] ?? fileURLToPath(new URL("../", import.meta.url)));
const chatCostLimit = process.env.AO_THIN_SMOKE_CHAT_COST_ONLY === "1";
if (chatCostLimit) Object.assign(costFixture, { maxCostUsd: 5, reached: true });
const promptGuidanceFocus = process.env.AO_THIN_SMOKE_PROMPT_GUIDANCE_ONLY === "1";
let promptGuidance = {};
const evidence = process.env.AO_THIN_SMOKE_EVIDENCE_DIR || await mkdtemp(join(tmpdir(), "ao-thin-smoke-evidence-"));
await mkdir(evidence, { recursive: true });
const memoryDefaultsFocus = process.env.AO_THIN_SMOKE_MEMORY_DEFAULTS_ONLY === "1";
const agentMemoryFocus = process.env.AO_THIN_SMOKE_AGENT_MEMORIES_ONLY === "1";
const memoryFocus = agentMemoryFocus || memoryDefaultsFocus || process.env.AO_THIN_SMOKE_MEMORIES_ONLY === "1";
const memoryManagerFocus = process.env.AO_THIN_SMOKE_MEMORY_MANAGER_ONLY === "1";
const memoryManagement = memoryManagerFixture();
let memoryDirectory = agentMemoryFocus || memoryDefaultsFocus || memoryManagerFocus ? "/host/memories" : "";
const reviewerSettingsFocus = agentMemoryFocus || process.env.AO_THIN_SMOKE_REVIEWER_SETTINGS_ONLY === "1";
const conversationTransfer = process.env.AO_THIN_SMOKE_CONVERSATION_TRANSFER === "1";
const transferBaseline = process.env.AO_THIN_SMOKE_TRANSFER_BASELINE === "1";
const deepseekReviewer = process.env.AO_THIN_SMOKE_DEEPSEEK_REVIEWER === "1";
const deepseekQueue = process.env.AO_THIN_SMOKE_DEEPSEEK_QUEUE === "1";
const deepseekQueueBaseline = process.env.AO_THIN_SMOKE_DEEPSEEK_QUEUE_BASELINE === "1";
const deepseekBaseline = process.env.AO_THIN_SMOKE_DEEPSEEK_BASELINE === "1";
const reviewerAdditions = process.env.AO_THIN_SMOKE_REVIEWER_ADDITIONS === "1";
const reviewerSettingsBaseline = process.env.AO_THIN_SMOKE_REVIEWER_SETTINGS_BASELINE === "1";
const reviewerSettingsRunning = process.env.AO_THIN_SMOKE_REVIEWER_SETTINGS_RUNNING === "1";
let taskReviewerSettings;
const feedbackFocus = process.env.AO_THIN_SMOKE_FEEDBACK_ONLY === "1";
const feedbackBaseline = process.env.AO_THIN_SMOKE_FEEDBACK_BASELINE === "1";
let feedbackSteer = false;
function feedbackConversation() {
	const createdAt = "2026-11-30T00:00:00Z";
	const turnId = "feedback-turn";
	const source = { id: "feedback-input", turnId, sequence: 2, revision: 0, createdAt };
	return {
		conversationId: "feedback-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "ready", latestSequence: 3, activeBranchId: "root",
		turns: [{ id: turnId, state: "completed", requestedAt: createdAt, startedAt: createdAt, completedAt: createdAt }],
		messages: [
			{ id: "feedback-prompt", turnId, sequence: 1, role: "user", origin: "human", text: "Address the PR feedback", createdAt },
			...(!feedbackSteer ? [{ ...source, role: "user", origin: "automation", text: feedbackBaseline ? feedbackBatch : structuredFeedbackBatch }] : []),
			{ id: "feedback-answer", turnId, sequence: 3, role: "assistant", text: "I’ll address the findings and verify the affected checks.", createdAt },
		],
		activities: feedbackSteer ? [{ ...source, activityKind: "system", status: "completed", summary: "Steered", detail: { event: "steer", origin: "automation", text: feedbackBaseline ? feedbackBatch : structuredFeedbackBatch } }] : [],
		settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" },
	};
}
const prStacksFocus = process.env.AO_THIN_SMOKE_PR_STACKS_ONLY === "1";
const prStacksBaseline = process.env.AO_THIN_SMOKE_PR_STACKS_BASELINE === "1";
const stackPR = (number, state = "open", repo = "repo") => ({
	url: number === 90 ? "https://api.github.com/repos/fixture/repo/pulls/90" : `https://github.com/fixture/${repo}/pull/${number}`, htmlUrl: number === 90 ? "https://github.com/fixture/repo/pull/90" : undefined, number, title: ({ 12: "Foundation", 7: "Shared dependency", 3: "API layer", 20: "Client integration", 90: "Independent fix", 40: "Build tooling", 41: "Tooling follow-up" })[number] ?? "Reference only",
	state, provider: "github", repo: `fixture/${repo}`, author: "fixture", sourceBranch: `layer-${number}`, targetBranch: "main", headSha: "a".repeat(40), additions: 1, deletions: 0, changedFiles: 1, labels: [], requestedReviewers: [], commits: [], commitCount: 0,
	ci: { state: "passing", autoInjectCI: false, failingChecks: [], checks: [] }, review: { decision: "none", hasUnresolvedHumanComments: [20, 90].includes(number), unresolvedBy: [20, 90].includes(number) ? [{ reviewerId: number === 20 ? "ada" : "lin", count: number === 20 ? 2 : 3, links: [], isBot: false }] : [] }, mergeability: { state: "mergeable", reasons: [], prUrl: "" }, updatedAt: "2026-11-28T00:00:00Z",
});
const stackPRs = [stackPR(90), stackPR(20), stackPR(3, "draft"), stackPR(12, "merged"), stackPR(40, "open", "tools")];
const stackReferences = [stackPR(41, "open", "tools"), stackPR(91)].map(({ url, number, provider, repo }) => ({ url, number, provider, repo, host: "github.com" }));
const fixtureStack = (repo, prs) => ({ number: 7, url: `https://github.com/fixture/${repo}/stack/7`, baseBranch: "main", open: true, layers: prs.map((pr) => ({ number: pr.number, url: pr.url, title: pr.title, state: pr.state, headBranch: pr.sourceBranch, headSha: pr.headSha })) });
const fixtureStacks = [fixtureStack("repo", [stackPR(12, "merged"), stackPR(7), stackPR(3, "draft"), stackPR(20)]), fixtureStack("tools", [stackPR(40, "open", "tools"), stackPR(41, "open", "tools")])];
const queuedMessagesFocus = process.env.AO_THIN_SMOKE_QUEUED_MESSAGES_ONLY === "1";
const queuedMessagesBaseline = process.env.AO_THIN_SMOKE_QUEUED_MESSAGES_BASELINE === "1";
const queuedTranscriptBaseline = process.env.AO_THIN_SMOKE_QUEUED_TRANSCRIPT_BASELINE === "1";
let queuedPrompts = ["a", "b", "c"];
let queuedPromotion;
function queuedMessagesConversation() {
	const at = "2026-11-28T00:00:00Z";
	const carried = queuedPromotion?.sources.slice(0, -1) ?? [];
	const providerInput = queuedPromotion?.sources.length > 1
		? "Orchestrator pending messages in enqueue order. Each JSON item is one complete message; kind steer identifies active-turn guidance. Content blocks follow the same item order, using contentStart and contentCount indices.\n" + JSON.stringify(queuedPromotion.sources.map(text => ({ kind: "message", text, origin: "human" })))
		: queuedPromotion?.selected;
	return {
		conversationId: "queued-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "busy", capabilities: ["steer"], latestSequence: queuedPromotion ? 6 : 4, activeBranchId: "root",
		turns: [{ id: "active-turn", providerTurnId: "active-provider", state: "running", requestedAt: at, startedAt: at }, ...queuedPrompts.map(id => ({ id, state: "queued", requestedAt: at }))],
		messages: [
			{ id: "active-prompt", turnId: "active-turn", role: "user", origin: "human", text: "Continue the current request", sequence: 1, createdAt: at },
			...[...carried, ...queuedPrompts].map(id => ({ id: `message-${id}`, turnId: id, clientMessageId: `queued-${id}`, role: "user", origin: "human", text: id, sequence: ["a", "b", "c"].indexOf(id) + 2, revision: 0, createdAt: at })),
			...(queuedPromotion ? [{ id: "work-before-steer", turnId: "active-turn", role: "assistant", text: "Work before steering", sequence: 5, createdAt: at }] : []),
		],
		activities: queuedPromotion ? [{ id: "queued-steer", turnId: "active-turn", sequence: 6, revision: 0, activityKind: "system", status: "completed", summary: queuedPromotion.selected, providerItemId: `steer:queued-${queuedPromotion.selected}`, detail: { event: "steer", origin: "human", text: queuedPromotion.selected, clientMessageId: `queued-${queuedPromotion.selected}`, sourceTurnId: queuedPromotion.selected, providerInputCaptured: true, providerInputText: providerInput, providerInputContent: null, providerInputSourceTurnIds: queuedPromotion.sources, providerInputStoredOnTurn: false }, createdAt: at }] : [],
		batchedDeliveries: carried.map(turnId => ({ turnId, deliveredWithTurnId: "active-turn", steerActivityId: "queued-steer" })),
		settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" },
	};
}
const noticesFocus = chatTimelineFocus || memoryReadFocus || guideReadFocus || process.env.AO_THIN_SMOKE_NOTICES_ONLY === "1";
const noticesBaseline = process.env.AO_THIN_SMOKE_NOTICES_BASELINE === "1";
function noticesConversation() {
	if (chatTimelineFocus) return chatTimelineConversation();
	if (memoryReadFocus) return memoryReadConversation();
 if (guideReadFocus) return guideReadConversation();
	const turnId = "notices-turn";
	const createdAt = "2026-11-28T00:00:00Z";
	const row = (id, sequence, activityKind, status, summary, detail) => ({ id, sequence, turnId, activityKind, status, summary, detail, revision: 0, createdAt });
	return {
		conversationId: "notices-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "ready", latestSequence: 11, activeBranchId: "root",
		turns: [{ id: turnId, state: "completed", requestedAt: createdAt, startedAt: createdAt, completedAt: "2026-11-28T00:00:05Z" }],
		messages: [
			{ id: "notices-prompt", turnId, role: "user", origin: "human", text: "Continue after compacting the conversation", sequence: 1, createdAt },
			{ id: "notices-answer", turnId, role: "assistant", text: "The task is complete. Review the recorded outcomes above.", sequence: 11, createdAt },
		],
		activities: [
			row("routine-before", 2, "command", "completed", "Read implementation", { command: "cat implementation.ts" }),
			row("compaction", 3, "system", "completed", "Compacted history", { event: "compaction", tokensReclaimed: 11018, tokensAfter: 4632, contextWindow: 258400 }),
			row("approval", 4, "approval", "resolved", "Build permission", { command: "npm run build", decision: "allow_always" }),
			row("pr-action", 5, "ao_action", "completed", "Created pull request", { action: "pull_request.created", prNumber: 12, prTitle: "Chat notices", href: "https://github.com/fixture/repo/pull/12" }),
			row("failed-command", 6, "command", "failed", "npm run check", { command: "npm run check", exitCode: 2, output: "Fixture check failed" }),
			row("stopped-command", 7, "command", "cancelled", "npm run watch", { command: "npm run watch" }),
			row("failed-agent", 8, "reasoning", "failed", "Cross check", { providerToolName: "Agent", input: { description: "Cross check", subagent_type: "Explore" }, output: "Fixture subagent launch failed" }),
			row("spawn-command", 9, "command", "completed", "ao spawn", { command: "ao spawn --name 'Cross check'", output: 'spawned session cross-check "Cross check" (idle)' }),
			row("routine-after", 10, "command", "completed", "Read notes", { command: "cat notes.md" }),
		],
		settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" },
	};
}
const navigationFocus = process.env.AO_THIN_SMOKE_NAVIGATION_ONLY === "1";
const navigationBaseline = process.env.AO_THIN_SMOKE_NAVIGATION_BASELINE === "1";
if (navigationFocus) console.log("Navigation fixture evidence:", evidence);
const notificationsRecoveryFocus = process.env.AO_THIN_SMOKE_NOTIFICATIONS_RECOVERY_ONLY === "1";
const notificationsRecoveryBaseline = process.env.AO_THIN_SMOKE_NOTIFICATIONS_RECOVERY_BASELINE === "1";
let notificationUnreadPageError = false;
const notificationsReviewFocus = process.env.AO_THIN_SMOKE_NOTIFICATIONS_REVIEW_ONLY === "1";
const notificationsReviewBaseline = process.env.AO_THIN_SMOKE_NOTIFICATIONS_REVIEW_BASELINE === "1";
let notificationWorkerOverride = {};
const notificationPageRequests = [];
const notificationsFocus = process.env.AO_THIN_SMOKE_NOTIFICATIONS_ONLY === "1";
const notificationsBaseline = process.env.AO_THIN_SMOKE_NOTIFICATIONS_BASELINE === "1";
let notificationLoadError = false;
const markdownFocus = process.env.AO_THIN_SMOKE_MARKDOWN_ONLY === "1";
const markdownBaseline = process.env.AO_THIN_SMOKE_MARKDOWN_BASELINE === "1";
const pagedHtmlFocus = process.env.AO_THIN_SMOKE_PAGED_HTML_ONLY === "1";
const pagedHtmlBaseline = process.env.AO_THIN_SMOKE_PAGED_HTML_BASELINE === "1";
const largeHtmlFocus = process.env.AO_THIN_SMOKE_LARGE_HTML_ONLY === "1" || pagedHtmlFocus;
const largeHtmlBaseline = process.env.AO_THIN_SMOKE_LARGE_HTML_BASELINE === "1";
const largeHtmlRefreshBaseline = process.env.AO_THIN_SMOKE_LARGE_HTML_REFRESH_BASELINE === "1";
const artifactPath = largeHtmlFocus ? "large-report.html" : "tldr-synthesis.md";
const artifactPresentationsFocus = process.env.AO_THIN_SMOKE_ARTIFACT_PRESENTATIONS_ONLY === "1";
const artifactReferencesFocus = process.env.AO_THIN_SMOKE_ARTIFACT_REFERENCES_ONLY === "1";
const artifactImagesFocus = process.env.AO_THIN_SMOKE_ARTIFACT_IMAGES_ONLY === "1";
const artifactImagesBaseline = process.env.AO_THIN_SMOKE_ARTIFACT_IMAGES_BASELINE === "1";
const chatImagesFocus = process.env.AO_THIN_SMOKE_CHAT_IMAGES_ONLY === "1" || artifactImagesFocus;
const chatImagesBaseline = process.env.AO_THIN_SMOKE_CHAT_IMAGES_BASELINE === "1";
const renderSourceBytes = Number(process.env.AO_THIN_SMOKE_RENDER_SOURCE_BYTES ?? 0);
assert.ok(renderSourceBytes === 0 || (renderSourceBytes >= 10000 && renderSourceBytes <= 5 * 1024 * 1024));
const renderPreviewFocus = process.env.AO_THIN_SMOKE_RENDER_PREVIEW_ONLY === "1" || renderSourceBytes > 0;
function renderSourceFixture() {
	const svg = (label, color) => `<svg xmlns="http://www.w3.org/2000/svg" width="640" height="180"><rect width="640" height="180" fill="${color}"/><text x="24" y="90" fill="white" font-size="28">${label}</text><!--${"x".repeat(Math.floor(renderSourceBytes / 3))}--></svg>`;
	const image = (label, color) => `<figure><figcaption>${label}</figcaption><img alt="${label}" style="width:100%" src="data:image/svg+xml;base64,${Buffer.from(svg(label, color)).toString("base64")}"></figure>`;
	const html = `<!doctype html><html><body style="font-family:sans-serif;background:#17212b;color:#fff"><h1>Synthetic comparison · ${renderSourceBytes.toLocaleString("en-US")} bytes</h1><div style="display:flex">${image("Before", "#444e65")}${image("After", "#276759")}</div><label>Preview notes <input aria-label="Preview notes"></label><script>document.body.dataset.scriptRan='yes';fetch('https://render-capacity.invalid/probe').then(()=>document.body.dataset.network='allowed',()=>document.body.dataset.network='blocked');</script></body></html>`;
	return html + "<!--" + "x".repeat(renderSourceBytes - Buffer.byteLength(html) - 7) + "-->";
}
const renderSourceHTML = renderSourceBytes ? renderSourceFixture() : undefined;
const renderPreviewBaseline = process.env.AO_THIN_SMOKE_RENDER_PREVIEW_BASELINE === "1";
const renderPreviewRunning = renderPreviewFocus && !renderPreviewBaseline;
const chatLinksFocus = process.env.AO_THIN_SMOKE_CHAT_LINKS_ONLY === "1";
const chatLinksBaseline = process.env.AO_THIN_SMOKE_CHAT_LINKS_BASELINE === "1";
const orchestratorContextFocus = process.env.AO_THIN_SMOKE_ORCHESTRATOR_CONTEXT_ONLY === "1";
const orchestratorContextBaseline = process.env.AO_THIN_SMOKE_ORCHESTRATOR_CONTEXT_BASELINE === "1";
let orchestratorReset = false;
const reviewerInspectionFocus = process.env.AO_THIN_SMOKE_REVIEWER_INSPECTION_ONLY === "1";
const reviewerInspectionBaseline = process.env.AO_THIN_SMOKE_REVIEWER_INSPECTION_BASELINE === "1";
const reviewWorkflowFocus = process.env.AO_THIN_SMOKE_REVIEW_WORKFLOW_ONLY === "1" || reviewerInspectionFocus || reviewerCompactFocus;
const reviewWorkflowBaseline = process.env.AO_THIN_SMOKE_REVIEW_WORKFLOW_BASELINE === "1";
let reviewWorkflowSynthesis = false;
const multiReviewFocus = process.env.AO_THIN_SMOKE_MULTI_REVIEW_ONLY === "1";
const multiReviewBaseline = process.env.AO_THIN_SMOKE_MULTI_REVIEW_BASELINE === "1";

const workItemDefaultsFocus = process.env.AO_THIN_SMOKE_WORK_ITEM_DEFAULTS_ONLY === "1";
const workItemDefaultsBaseline = process.env.AO_THIN_SMOKE_WORK_ITEM_DEFAULTS_BASELINE === "1";
const projectPendingFocus = process.env.AO_THIN_SMOKE_PROJECT_PENDING_ONLY === "1";
const projectPendingBaseline = process.env.AO_THIN_SMOKE_PROJECT_PENDING_BASELINE === "1";
let releaseProjectRegistration;
let holdProjectRegistration = true;
const projectRegistrations = [];
let projectClones = 0;
const keptProjectClones = [];
const cloneCheckout = "/clones/pending-project";
const cloneRemote = "https://example.test/pending-project.git";
const globalSettingsFocus = process.env.AO_THIN_SMOKE_SETTINGS_ONLY === "1";
const projectMenuFocus = process.env.AO_THIN_SMOKE_PROJECT_MENU_ONLY === "1";
const taskActivityFocus = process.env.AO_THIN_SMOKE_TASK_ACTIVITY_ONLY === "1";
const taskActivityBaseline = process.env.AO_THIN_SMOKE_TASK_ACTIVITY_BASELINE === "1";
const sessionAgentsFocus = process.env.AO_THIN_SMOKE_SESSION_AGENTS_ONLY === "1";
const sessionAgentsBaseline = process.env.AO_THIN_SMOKE_SESSION_AGENTS_BASELINE === "1";
const goalFocus = process.env.AO_THIN_SMOKE_GOAL_ONLY === "1";
const goalBaseline = process.env.AO_THIN_SMOKE_GOAL_BASELINE === "1";
const pauseFocus = process.env.AO_THIN_SMOKE_PAUSE_ONLY === "1";
const pauseBaseline = process.env.AO_THIN_SMOKE_PAUSE_BASELINE === "1";
let pausePhase = 0;
function pauseConversation() {
 const at = "2026-11-28T00:00:00Z";
 const checkpoint = "After focused checks, before publication";
 const reason = "Wait for the orchestrator’s requested decision";
 const states = ["requested", "requested", "paused", "paused", "resumed", "resumed", "cancelled", "cancelled", "resumed"];
 const state = states[pausePhase];
 const markers = {requested:"pause requested", paused:"paused", resumed:"resume", cancelled:"pause cancelled"};
 const text = `[AO ${markers[state]}: publication-checkpoint]\nCheckpoint: ${checkpoint}\nReason: ${reason}\nLead: smoke-child\n` + (state === "requested" ? "At this checkpoint run `ao work pause ack publication-checkpoint`, then end the turn. Wait for the correlated resume; do not poll." : state === "paused" ? "The lead acknowledged this checkpoint and its turn ended. Resume with `ao work pause resume publication-checkpoint` when it can continue. No acknowledgement is needed." : state === "resumed" ? "Continue from this checkpoint. Publish the validated change." : "This pause request was withdrawn. Continue the existing task subject to human Stop and queue controls.");
 const passive = pausePhase % 2 === 1;
 return {conversationId:"pause-conversation", sessionId:"smoke-session", harness:"codex", mode:"chat", controller:"ready", latestSequence:3, activeBranchId:"root", turns:[...(pausePhase===8?[{id:"prior-turn",state:"completed",requestedAt:at,completedAt:at}]:[]),{id:"pause-turn",state:pausePhase===8?"queued":"completed",requestedAt:at,...(pausePhase===8?{}:{completedAt:at})}],
 messages:passive?[]:[...(pausePhase===8?[{id:"prior-user",turnId:"prior-turn",role:"user",origin:"human",sequence:1,text:"Run the focused checks before publication.",createdAt:at},{id:"prior-response",turnId:"prior-turn",role:"assistant",sequence:2,text:"Focused checks passed. Paused at the requested checkpoint.",createdAt:at}]:[]),{id:"pause-message",turnId:"pause-turn",role:"user",origin:"automation",sequence:pausePhase===8?3:2,text,senderSessionId:"smoke-child",senderProjectId:"smoke-project",senderDisplayName:pausePhase===2?"Task lead":"Orchestrator",createdAt:at}],
 activities:passive?[{id:"pause-notice",activityKind:"system",status:"completed",sequence:3,revision:0,summary:`Checkpoint pause: ${state}`,detail:{event:"agent.pause",pauseId:"publication-checkpoint",pauseState:state,checkpoint,pauseReason:reason,pauseLeadSessionId:"smoke-child",pauseLeadProjectId:"smoke-project",senderDisplayName:"Checkpoint task"},createdAt:at}]:[],settings:{model:"fixture-model",approvalMode:"bypass-permissions",reasoningEffort:"low"}};
}
const messageHistoryFocus = process.env.AO_THIN_SMOKE_MESSAGE_HISTORY_ONLY === "1";
const messageHistoryBaseline = process.env.AO_THIN_SMOKE_MESSAGE_HISTORY_BASELINE === "1";
const messageIntentsFocus = process.env.AO_THIN_SMOKE_MESSAGE_INTENTS_ONLY === "1";
const messageIntentsBaseline = process.env.AO_THIN_SMOKE_MESSAGE_INTENTS_BASELINE === "1";
const messageRowsFocus = process.env.AO_THIN_SMOKE_MESSAGE_ROWS_ONLY === "1";
const messageRowsBaseline = process.env.AO_THIN_SMOKE_MESSAGE_ROWS_BASELINE === "1";
const chatTimestampsFocus = process.env.AO_THIN_SMOKE_CHAT_TIMESTAMPS_ONLY === "1";
const chatTimestampsBaseline = process.env.AO_THIN_SMOKE_CHAT_TIMESTAMPS_BASELINE === "1";
const coordinationFocus = chatTimestampsFocus || messageHistoryFocus || messageIntentsFocus || messageRowsFocus || process.env.AO_THIN_SMOKE_COORDINATION_ONLY === "1";
const coordinationBaseline = process.env.AO_THIN_SMOKE_COORDINATION_BASELINE === "1";
let coordinationPhase = 0;
function coordinationConversation() {
 if (chatTimestampsFocus) return chatTimestampsConversation(coordinationPhase);
 if (messageHistoryFocus) return messageHistoryConversation(coordinationPhase);
 if (messageIntentsFocus) return messageIntentsConversation(coordinationPhase);
	if (messageRowsFocus) return messageRowsConversation(coordinationPhase);
	const request = "smoke-parent-accessibility-review-3e134c71-86fa-469a-b23b-f6b46bd3c155";
	const joined = coordinationPhase === 2;
	const outcome = coordinationPhase === 1 ? "failed" : "completed";
	const sender = { senderSessionId: "smoke-child", senderProjectId: "smoke-project", senderDisplayName: coordinationPhase === 4 ? "Orchestrator" : "Accessibility review" };
	const queueStart = "[AO project work queue] Start the saved work item by running this exact command once:\n'/home/daemon build/ao' work-queue launch wq-smoke-123456 --attempt attempt-smoke-123456\nUse this executable even if your PATH contains an older ao. The daemon supplies its saved prompt and agent settings. Return after the command succeeds. Do not inspect APIs, rewrite the brief, spawn a separate lead, poll, sleep, or manually report completion. A failed command must be reported, not bypassed.";
	const queueAttention = "[AO project work queue: needs attention]\nItem wq-smoke-123456, existing lead smoke-child: Queue workflow needs attention: review feedback still needs addressing.\nA completed prompt is not a completed queue workflow. Use this executable even if PATH has an older ao:\n'/home/daemon build/ao' work-queue inspect wq-smoke-123456\nThen guide this lead with:\n'/home/daemon build/ao' work-queue message wq-smoke-123456 --request-id followup-smoke-boundary --message '<next concrete step>' --delivery queue\nUse --delivery steer only for an active Chat correction. Every message has a completion callback. Inspect the saved completion target and honour human restrictions. For a closed PR, explicit restrictions or a permanent permission/model/review blocker, report it to the human instead of reopening, relaxing permissions or repeatedly retrying. If the item is complete, stopped or cancelled, do not send work. Do not poll, sleep, spawn another lead or merely summarize the incomplete result.";
	const receipt = [joined ? `[AO assignment result] Join ${request}\nLead/session: smoke-child\nThe selected child requests and this requested synthesis turn have ended. Synthesis outcome: ${outcome}. Inspect the result for child failures; this does not assert PR/task lifecycle completion.` : `[AO completion] Request ${request}\nAgent/session: smoke-child\nRequested turn outcome: ${outcome}. This records the requested turn ending, not completion of the wider task or PR.`,
		...(joined ? ["Child child-review-132ed9cb: failed (smoke-other-agent)"] : []),
		...(outcome === "failed" ? ["Details: The provider disconnected before the review finished."] : []),
		"Response excerpt:", "The keyboard navigation review is complete. Focus moves through the sidebar, chat and composer in a predictable order.\n\nThe report includes two follow-up suggestions for the settings dialog.",
		`Read exact final result: ao work result ${request}`,
		"Artifact: [Keyboard review](ao://sessions/smoke-project/smoke-session/artifacts/tldr-synthesis.md)",
		"No acknowledgement or status check is needed. This callback queues behind active work. Normal send wakes the model even with --notify none; send only actionable new work."].join("\n");
	const message = { id: "coordination-message", turnId: "coordination-turn", role: "user", origin: "automation", sequence: 2, text: coordinationPhase === 7 ? queueStart : coordinationPhase === 8 ? queueAttention : coordinationPhase === 4 ? "Please review the two keyboard-navigation suggestions before we publish the change." : coordinationPhase === 6 ? "Reports since your previous turn:\n\n[needs_input] [Accessibility review](ao://sessions/smoke-project/smoke-child)\nShould the settings dialog keep the previous keyboard shortcut? I need your decision before updating the final tests." : receipt, ...(coordinationPhase >= 6 ? {} : sender), createdAt: "2026-11-27T00:00:00Z" };
	const activity = { id: "coordination-activity", ...(coordinationPhase === 5 ? {turnId:"coordination-turn"} : {}), activityKind: "system", status: "completed", sequence: 3, revision: 0, summary: "Agent update", detail: { event: coordinationPhase === 5 ? "steer" : "agent.progress", text: coordinationPhase === 5 ? "Please include the settings dialog in the keyboard review." : "The keyboard checks passed. I’m preparing the report and follow-up suggestions.", ...sender }, createdAt: "2026-11-27T00:00:00Z" };
	return { conversationId: "coordination-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "ready", latestSequence: 3, activeBranchId: "root", turns: [{id:"coordination-turn",state:"completed",requestedAt:"2026-11-27T00:00:00Z",completedAt:"2026-11-27T00:00:05Z"}], messages: [3,5].includes(coordinationPhase) ? [] : [message], activities: [3,5].includes(coordinationPhase) ? [activity] : [], settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" } };
}
let fixtureGoal = goalFocus ? { objective: "Ship the chat goal panel and verify provider status updates", status: "active", tokensUsed: 12340, tokenBudget: 100000, timeUsedSeconds: 125 } : undefined;
const monitorFocus = process.env.AO_THIN_SMOKE_MONITOR_ONLY === "1";
const monitorBaseline = process.env.AO_THIN_SMOKE_MONITOR_BASELINE === "1";
let monitorPhase = monitorFocus ? 1 : 0;
const require = createRequire(join(frontend, "package.json"));
const executablePath = require("electron");
if (process.platform === "linux") {
	execFileSync("bash", [join(frontend, "../scripts/prepare-thin-sandbox.sh"), dirname(executablePath)], {
		stdio: "inherit",
	});
}
const { _electron, expect: nativeExpect } = require("@playwright/test");
// Cold Electron reloads also reconnect the authenticated loopback proxy. Keep
// the ordinary assertions intact without imposing a unit-test startup deadline.
const expect = nativeExpect.configure({ timeout: 15000 });
const { WebSocketServer } = require("ws");
const terminalInputs = [];
let terminalOpened = false;
let showReviewerFixture = reviewWorkflowFocus || reviewerSettingsFocus && reviewerSettingsRunning;
let showCostFixture = false;
let showLiveCostFixture = false;
let liveCostAmount = 0.03;
let showLinkedWorktreeFixture = false;
let showStandaloneRecordedFixture = false;
let showRichOutputFixture = false;
let showLibraryFixture = artifactReferencesFocus || artifactPresentationsFocus;
let showLiveThinkingFixture = false;
let showRunningCommandsFixture = false;
let firstCommandComplete = false;
let shellOutput = "Building the fixture…";
let shellStartedAt = new Date().toISOString();
let backgroundWaitPhase = 0;
let showRenderFixture = renderPreviewFocus;
let showLeadWorkingFixture = false;
let showPassiveProgressFixture = false;
let artifactDeleted = false;
let artifactText = "# TLDR synthesis\n\nTwo task agents agree.\n\n![Evidence](images/evidence.png)\n";
if (markdownFocus) artifactText = "# TLDR synthesis\n\n" + "The document preview follows the reading width selected for conversations. Review the evidence, compare the implementation and keep the full context in view. ".repeat(4) + "\n\n![Evidence](images/evidence.png)\n";
if (largeHtmlFocus) artifactText = '<!doctype html>\n<html lang="en">\n<body>\n<h1>Large HTML report</h1>\n' + '<p>Report data</p>\n'.repeat(20_000) + '<p>End of report</p>\n</body>\n</html>\n';
if (pagedHtmlFocus) artifactText = Array.from({ length: 20 }, (_, index) => (`<p>Section ${index + 1} source data</p>\n` + '<p>Bounded source row</p>\n'.repeat(3000)).slice(0, 64 * 1024).padEnd(64 * 1024, " ")).join("") + '<p>End of report</p>\n';
const originalArtifactText = artifactText;
const artifactWrites = [];
const artifactRestores = [];
const htmlRanges = [];
let htmlRangeGate;
let htmlUnsatisfiedRanges = 0;
const artifactFingerprint = text => createHash("sha256").update(text).digest("hex");
const nativeArtifactUrl = (sessionId,file) => {
 const alphabet="abcdefghijklmnopqrstuvwxyz234567";let bits=0,value=0,encoded="";
 for(const byte of Buffer.from(sessionId)){value=(value<<8)|byte;bits+=8;while(bits>=5)encoded+=alphabet[(value>>>(bits-=5))&31];}
 if(bits)encoded+=alphabet[(value<<(5-bits))&31];
 return `http://ao-preview-artifact.${encoded.match(/.{1,50}/g).join(".")}.localhost:3001/${file}?raw=true`;
};
const artifactNativeUrl=nativeArtifactUrl("smoke-session",artifactPath);
const libraryArtifact=(id,file)=>({id:`artifact-${id}`,name:file,path:file,kind:"markdown",size:30,updatedAt:"2026-11-22T00:00:00Z",registered:true,rawUrl:nativeArtifactUrl(id,file)});
const libraryChild={id:"smoke-library-child",projectId:"smoke-project",taskParentId:"smoke-session",harness:"opencode-v2",kind:"task_agent",mode:"chat",displayName:"Archived research agent",isTerminated:true,taskAgentArchived:true,status:"exited",statusReadiness:"ready",activity:{state:"exited"},createdAt:"2026-11-22T00:00:00Z",updatedAt:"2026-11-22T00:00:00Z",artifactFiles:[libraryArtifact("smoke-library-child","archived-report.md")]};

if (artifactPresentationsFocus) libraryChild.artifactFiles = presentationFiles(libraryChild.id, nativeArtifactUrl);
if (artifactReferencesFocus) libraryChild.artifactFiles = referencePaths.map(path => ({ ...libraryArtifact(libraryChild.id, path), id: `fixture-${path}`, kind: "file", rawUrl: nativeArtifactUrl(libraryChild.id, encodeURIComponent(path)) }));

const artifactVersion = (version, text, source = "agent") => ({ version, size: Buffer.byteLength(text), source, harness: "codex", fileFingerprint: artifactFingerprint(text), createdAt: version === 1 ? "2026-11-21T00:00:00Z" : "2026-11-22T00:00:00Z" });
const requests = [];
const launches = [];
let notifications = [];
const notificationStreams = new Set();
const notificationCdcStreams = new Set();
const notifyReviewDependency = (type, payload) => {
	for (const stream of notificationCdcStreams) stream.write(`event: ${type}\ndata: ${JSON.stringify({type,sessionId:"smoke-session",payload})}\n\n`);
};
const notificationAcknowledgements = [];
const notify = (event) => {
	for (const stream of notificationStreams) stream.write(`event: ${event}\ndata: {}\n\n`);
};
let sentinelHits = 0;
const sentinel = createServer((_req, res) => {
	sentinelHits++;
	res.end("unexpected");
});
await new Promise((r) => sentinel.listen(0, "127.0.0.1", r));
const rtcSentinel = createSocket("udp4");
let rtcPackets = 0;
rtcSentinel.on("message", () => rtcPackets++);
await new Promise((resolve) => rtcSentinel.bind(0, "127.0.0.1", resolve));
let generalAgents = [{ name: "Cross check", harness: "codex", agentConfig: { model: "fixture-model", effort: "low", permissions: "auto" } }];
let defaultInterface = "chat";
let projectArchived = false;
const taskAgents = taskActivityFocus ? [{
	id: "smoke-extra-1", taskParentId: "smoke-session", projectId: "smoke-project",
	harness: "codex", mode: "chat", kind: "task_agent", displayName: "Cross check",
	status: "working", statusReadiness: "ready", activity: { state: "active" },
	isTerminated: false, workspacePublished: true, createdAt: "2026-11-21T00:00:00Z", updatedAt: "2026-11-21T00:00:00Z",
}] : [];
const archivedSessionIds = new Set();
let projectConfig = {
	worker: { agent: "codex", agentConfig: { model: "fixture-model", effort: "low", permissions: "auto" } },
	orchestrator: { agent: "codex", agentConfig: { model: "fixture-model", effort: "low", permissions: "auto" } },
	reviewers: [{ harness: "codex", agentConfig: { model: "fixture-model", effort: "low", permissions: "auto" } }],
};
const readiness = {
	agents: [
        ...(deepseekReviewer || conversationTransfer ? [{id:"deepseek-harness",label:"DeepSeek",effectiveReadiness:"ready",installation:{state:"installed",freshness:"fresh"},authentication:{state:"authorized",freshness:"fresh"},usageCount:0}] : []),
        ...(reviewerAdditions || conversationTransfer ? [{id:"claude-code",label:"Claude Code",effectiveReadiness:"ready",installation:{state:"installed",freshness:"fresh"},authentication:{state:"authorized",freshness:"fresh"},usageCount:0}] : []),
		{
			id: "codex",
			label: "Codex",
			effectiveReadiness: "ready",
			installation: { state: "installed", freshness: "fresh" },
			authentication: { state: "authorized", freshness: "fresh" },
			usageCount: 0,
		},
		{
			id: "opencode-v2", label: "OpenCode 2", effectiveReadiness: "ready",
			installation: { state: "installed", freshness: "fresh" },
			authentication: { state: "authorized", freshness: "fresh" }, usageCount: 0,
		},
		{
			id: "opencode", label: "OpenCode", effectiveReadiness: "not_ready",
			installation: { state: "not_installed", freshness: "fresh" },
			authentication: { state: "unknown", freshness: "fresh" }, usageCount: 0,
		},
		{
			id: "unreal-agent", label: "Unreal Agent", effectiveReadiness: "not_ready",
			installation: { state: "installed", freshness: "fresh" },
			authentication: { state: "unauthorized", freshness: "fresh" }, usageCount: 0,
		},
	],
};
const readBody = async (req) => {
	let data = "";
	for await (const chunk of req) data += chunk;
	return JSON.parse(data || "{}");
};
const inspectionEpoch = Date.now() - 34 * 60 * 1000;
const inspectionTime = (seconds) => new Date(inspectionEpoch + seconds * 1000).toISOString();
const inspectionBase = {status:"completed", truncated:false};
const inspectionSystem="## Workspace instructions\n\nReview the **changed files** before editing.\n\n- Preserve existing behavior.\n- Run focused tests.\n\n| Check | Status |\n| --- | --- |\n| Scope | Confirmed |\n\n```sh\ngit status --short\n```";
const inspectionTool={name:"Read",description:"Read a file",input_schema:{type:"object",properties:{file_path:{type:"string"}}}};
const inspectionThinking={type:"thinking",thinking:"Compare input and results."};
const inspectionCall={type:"tool_use",id:"inspect-call",name:"shell",input:{command:"git status"}};
const inspectionResult={type:"tool_result",tool_use_id:"inspect-call",content:[{type:"text",text:"working tree clean"}]};
const inspectionSources=[
 {id:"system",kind:"system_prompt",role:"system",title:"System prompt",text:inspectionSystem,raw:[{type:"text",text:inspectionSystem}]},
 {id:"read-tool",kind:"tool_definition",role:"system",title:"Read",text:JSON.stringify(inspectionTool,null,2),raw:inspectionTool},
 {id:"request",kind:"user_request",role:"user",title:"User request",text:"Retained native message: review the changes.",raw:{role:"user",content:"Retained native message: review the changes."}},
 {id:"thinking",kind:"thinking",role:"assistant",title:"Thinking",text:inspectionThinking.thinking,raw:inspectionThinking},
 {id:"call",kind:"tool_call",role:"assistant",title:"git status",text:JSON.stringify(inspectionCall.input,null,2),raw:inspectionCall},
 {id:"result",kind:"tool_result",role:"tool",title:"Tool result · shell",text:"working tree clean",raw:inspectionResult},
 {id:"response",kind:"assistant_response",role:"assistant",title:"Assistant response",text:"The review is complete.",raw:{role:"assistant",content:"The review is complete."}},
].map(s=>({...s,bytes:Buffer.byteLength(s.text),rawSource:"native",truncated:false}));
const inspectionItems = [
 {...inspectionBase,id:"inspect-request",kind:"request",title:"Review the workspace changes",raw:{prompt:"Review the workspace changes"},rawSource:"native",startedAt:inspectionTime(0),endedAt:inspectionTime(1980)},
 {...inspectionBase,id:"inspect-user",parentId:"inspect-request",kind:"user_request",role:"user",title:"User request",text:"Review the workspace changes and cross-check with a native agent.",raw:inspectionSources[2].raw,rawSource:"native",startedAt:inspectionTime(0),endedAt:inspectionTime(0)},
 {...inspectionBase,id:"inspect-model",parentId:"inspect-request",kind:"model_request",title:"Model request",raw:{model:"fixture-model",system:inspectionSystem,tools:[inspectionTool],messages:[inspectionSources[2].raw]},rawSource:"provider-request-body",startedAt:inspectionTime(50),endedAt:inspectionTime(1980)},
 {...inspectionBase,id:"inspect-system",parentId:"inspect-model",kind:"system_prompt",role:"system",title:"System prompt",text:inspectionSystem,raw:inspectionSources[0].raw,rawSource:"native",startedAt:inspectionTime(50),endedAt:inspectionTime(50)},
 {...inspectionBase,id:"inspect-definition",parentId:"inspect-model",kind:"tool_definition",role:"system",title:"Read",text:JSON.stringify(inspectionTool,null,2),raw:inspectionTool,rawSource:"native",startedAt:inspectionTime(50),endedAt:inspectionTime(50)},
 {...inspectionBase,id:"inspect-thinking",parentId:"inspect-model",kind:"thinking",role:"assistant",title:"Thinking",text:inspectionThinking.thinking,raw:inspectionThinking,rawSource:"native",startedAt:inspectionTime(55),endedAt:inspectionTime(70)},
 {...inspectionBase,id:"inspect-agent",parentId:"inspect-model",kind:"subagent",title:"Independent review",startedAt:inspectionTime(100),endedAt:inspectionTime(700),detail:{prompt:"Check the edge cases"}},
 {...inspectionBase,id:"inspect-native-request",parentId:"inspect-agent",kind:"request",title:"Check the edge cases",startedAt:inspectionTime(101),endedAt:inspectionTime(690)},
 {...inspectionBase,id:"inspect-native-tool",parentId:"inspect-native-request",kind:"tool_call",title:"Read the changed files",startedAt:inspectionTime(130),endedAt:inspectionTime(180),detail:{path:"src/main.go"}},
 ...Array.from({length:28},(_,i)=>({...inspectionBase,id:`inspect-tool-${i}`,parentId:"inspect-model",kind:"tool_call",role:"assistant",title:i===0?"git status":"Inspect workspace",text:JSON.stringify({command:i===0?"git status":"go test ./..."}),detail:{command:i===0?"git status":"go test ./..."},raw:i===0?inspectionCall:{type:"tool_use",name:"shell",input:{command:"go test ./..."}},rawSource:"native",startedAt:inspectionTime(710+i*40),endedAt:inspectionTime(730+i*40)})),
 {...inspectionBase,id:"inspect-result",parentId:"inspect-tool-0",kind:"tool_result",role:"tool",title:"Tool result · shell",text:"working tree clean",raw:inspectionResult,rawSource:"native",startedAt:inspectionTime(730),endedAt:inspectionTime(730)},
 {...inspectionBase,id:"inspect-response",parentId:"inspect-model",kind:"assistant_response",role:"assistant",title:"Assistant response",text:"The review is complete. No regressions found.",raw:{role:"assistant",content:"The review is complete. No regressions found."},rawSource:"native",startedAt:inspectionTime(1970),endedAt:inspectionTime(1980)},
];
const queueSettingsFixture={lead:{agent:"codex",agentConfig:{model:"fixture-model",effort:"low",permissions:"auto"}},taskAgents:[],reviewer:{harness:"codex",agentConfig:{model:"fixture-model",effort:"low",permissions:"auto"}},autoReview:false,mode:"chat"};
if(deepseekQueue){queueSettingsFixture.autoReview=true;delete queueSettingsFixture.reviewer.agentConfig.permissions;}
const queueFixture={queue:{projectId:"smoke-project",running:false,generation:0,revision:1,completionRule:"ready",createdAt:new Date().toISOString(),updatedAt:new Date().toISOString()},defaults:queueSettingsFixture,lanes:[{id:"queue-lane-a",projectId:"smoke-project",name:"Main lane",paused:false,position:1024,createdAt:new Date().toISOString()}],items:[],hasMore:false};
const queueBriefs=new Map();
const queueDependenciesFocus=process.env.AO_THIN_SMOKE_QUEUE_DEPENDENCIES_ONLY === "1";
const queueDependenciesBaseline=process.env.AO_THIN_SMOKE_QUEUE_DEPENDENCIES_BASELINE === "1";
if(queueDependenciesFocus){
 queueFixture.lanes.push({id:"queue-lane-b",projectId:"smoke-project",name:"Foundation",paused:false,position:2048,createdAt:"2026-11-27T10:00:00Z"});
 for(const [index,id,title,laneId] of [[0,"dependent","Build the dashboard","queue-lane-a"],[1,"ready","Fix the help text","queue-lane-a"],[2,"foundation","Add the reporting API","queue-lane-b"]]){
  const item={id,projectId:"smoke-project",laneId,position:(index+1)*1024,title,category:"feature",prompt:`${title}. Preserve existing behavior.`,settings:queueSettingsFixture,state:"pending",phase:"pending",revision:1,cancelRequested:false,createdAt:"2026-11-27T10:00:00Z",updatedAt:"2026-11-27T10:00:00Z"};
  queueBriefs.set(id,item);
 }
 const ref=item=>({id:item.id,title:item.title,laneId:item.laneId,state:item.state});
 queueBriefs.get("dependent").dependencyIds=["foundation"];
 queueBriefs.get("dependent").dependencies=[ref(queueBriefs.get("foundation"))];
 queueBriefs.get("foundation").dependents=[ref(queueBriefs.get("dependent"))];
 queueFixture.items=[...queueBriefs.values()].map(item=>({...item,promptPreview:item.prompt,lead:item.settings.lead,reviewer:item.settings.reviewer,taskAgentCount:0,autoReview:false,autoMerge:false,mode:item.settings.mode}));
}

if(process.env.AO_THIN_SMOKE_TASK_COST_ONLY === "1") {
 const settings={...queueSettingsFixture,maxCostUsd:50,autoReview:true,autoMerge:true};
 const item={id:"cost-card",projectId:"smoke-project",laneId:"queue-lane-a",position:1024,title:"Review the workspace",prompt:"Check the changes and report findings.",settings,state:"pending",phase:"pending",revision:1,cancelRequested:false,createdAt:new Date().toISOString(),updatedAt:new Date().toISOString()};
 queueBriefs.set(item.id,item);
 queueFixture.items.push({...item,promptPreview:item.prompt,lead:settings.lead,reviewer:settings.reviewer,taskAgentCount:0,autoReview:true,autoMerge:true,mode:settings.mode,maxCostUsd:50});
}
let queueSubmissionGate;
let defaultsSaveGate;
const groupNavigation = process.env.AO_THIN_SMOKE_GROUP_NAVIGATION === "1";
const taskGroups = groupNavigation || process.env.AO_THIN_SMOKE_TASK_GROUPS_ONLY === "1" ? taskGroupFixture(groupNavigation) : undefined;
const taskHold = process.env.AO_THIN_SMOKE_TASK_HOLD_ONLY === "1" ? taskHoldFixture() : undefined;
const taskPresentation = process.env.AO_THIN_SMOKE_TASK_PRESENTATION_ONLY === "1" ? taskPresentationFixture() : undefined;
const bulkArchive = process.env.AO_THIN_SMOKE_BULK_ARCHIVE_ONLY === "1" ? bulkArchiveFixture() : undefined;
let daemonRestarting = false;
let lostPolicyRequest;
const blockerFocus = process.env.AO_THIN_SMOKE_DAEMON_BLOCKERS_ONLY === "1";
const daemonUpdates = (blockerFocus || process.env.AO_THIN_SMOKE_DAEMON_UPDATE_ONLY === "1") && {
	hostId: "smoke-asb", installedTag: "v1.0.0", offeredTag: "v2.0.0", mode: "systemd",
	checkState: "idle", nextCheckAt: Date.now() + 1_800_000, checkedAt: Date.now(), finishedAt: 0, phase: "idle", automatic: false, autoUpdateWhenIdle: true,
};
if (blockerFocus) {
	const evaluatedAt = Date.parse("2026-12-15T10:10:58+10:00");
	const owner = { projectId: "smoke-project", sessionState: "exited", terminated: true, evaluatedAt };
	Object.assign(daemonUpdates, {
		requestId: "manual", phase: "deferred", forceToken: "waiting", reason: "Review in progress", autoUpdateWhenIdle: false,
		checkedAt: evaluatedAt - 1_862_000, waitingSince: evaluatedAt - 1_800_000, decisionAt: evaluatedAt - 90_000,
		idleCheckedAt: evaluatedAt, hostTime: evaluatedAt, nextCheckAt: undefined,
		blockers: [
			{ ...owner, kind: "reviewer", sessionId: "smoke-82", lifecycle: "archived", harness: "deepseek-harness", reviewId: "review-82", reviewerState: "active" },
			...Array.from({ length: 7 }, (_, i) => ({ ...owner, kind: "queue-attention", sessionId: "smoke-47", state: "running",
				id: `queue-attention-smoke-54-${i}`, turnId: `turn-${i}`, turnState: "completed", itemId: "wq-smoke-54", itemState: "cancelled" })),
			{ kind: "provider", sessionId: "smoke-120", harness: "opencode-v2", probe: "unsupported", evaluatedAt },
		],
	});
}
const server = createServer(async (req, res) => {
	const path = new URL(req.url, "http://host").pathname;
	requests.push([req.method, path]);
	const send = (body, status = 200) => {
		res.writeHead(status, { "content-type": "application/json" });
		res.end(JSON.stringify(body));
	};
	if (taskHold && await taskHold.handle(req,path,send)) return;
	if (taskPresentation?.handle(req,path,send)) return;
	if (path === "/api/v1/task-types") return send({types:taskWorkflowTypes});
 if (path === "/api/v1/identity") return send({ hostId: "smoke-asb", apiVersion: 1 });
	if (
		path === "/api/v1/remote-host/devices" &&
		req.method === "POST" &&
		req.headers.authorization === "Bearer smoke-code"
	)
		return send({ hostId: "smoke-asb", token: "aod_smoke-device", credential: "pairing-code" });
	if (req.headers.authorization !== "Bearer aod_smoke-device") return send({ code: "BAD_PASSWORD" }, 401);
	if (daemonRestarting && path === "/healthz") return send({}, 503);
	if (daemonUpdates && path === "/api/v1/daemon-update") {
		assert.equal(req.headers["x-ao-expected-host-id"], daemonUpdates.hostId);
		if (req.method === "POST") {
			const { hostId, action, offeredTag, requestId, forceToken } = await readBody(req);
			assert.equal(hostId, daemonUpdates.hostId);
			assert.ok(requestId);
			if (action === "check") {
				assert.equal(offeredTag, "");
				daemonUpdates.checkState = "checking";
				delete daemonUpdates.nextCheckAt;
				return send(daemonUpdates);
			}
			assert.equal(offeredTag, daemonUpdates.offeredTag);
			if (action === "force") {
				assert.equal(forceToken, "waiting");
				assert.equal(daemonUpdates.requestId, "manual");
				Object.assign(daemonUpdates, { requestId, forced: true, forceToken: undefined, phase: "pending", reason: "" });
				return send(daemonUpdates);
			}
			if (action === "disable-auto") {
				if (!lostPolicyRequest) {
					lostPolicyRequest = requestId;
					return res.destroy();
				}
				assert.equal(requestId, lostPolicyRequest);
				daemonUpdates.autoUpdateWhenIdle = false;
			} else if (action === "apply") {
				assert.equal(daemonUpdates.autoUpdateWhenIdle, false);
				if (offeredTag === "v2.0.0") {
					daemonUpdates.offeredTag = "v2.1.0";
					return send({ code: "UPDATE_CONFLICT" }, 409);
				}
				Object.assign(daemonUpdates, { requestId, phase: "pending" });
			} else {
				assert.equal(action, "enable-auto");
				Object.assign(daemonUpdates, { autoUpdateWhenIdle: true, automatic: true,
					requestId: "automatic", phase: "deferred", offeredTag: "v3.0.0", reason: "Busy terminal" });
			}
		}
		return send(daemonUpdates);
	}
	if (serveDSHCompaction(req, path, send)) return;
	if ((memoryReadFocus || chatTimelineFocus) && serveMemoryReadFixture(path,send)) return;
	if (bulkArchive && await bulkArchive.handle(req,res,path,send)) return;
	if (artifactPresentationsFocus && servePresentationFixture(path, res)) return;
	if (artifactReferencesFocus && serveReferenceFixture(path, res, req.url)) return;
	if (await handleTaskAutoMergeFixture(req,path,send)) return;
	if (taskGroups && await taskGroups.handle(req,path,send)) return;
	if (req.method === "GET" && path === "/api/v1/projects/smoke-project/task-groups") return send({ groups: [] });
	if (req.method === "GET" && path === "/api/v1/projects/smoke-project/task-groups/costs") return send({ projectId: "smoke-project", groups: [] });
 if (await handleTaskCostFixture(req,path,send)) return;
	if (prStacksFocus && path === "/api/v1/sessions/smoke-session/pr") return send({ sessionId: "smoke-session", prs: stackPRs, linkedPrs: stackReferences });
	if (prStacksFocus && /^\/api\/v1\/prs\/\d+\/stack$/.test(path)) {
		const url = new URL(req.url, "http://host").searchParams.get("prUrl");
		return send({ stack: fixtureStacks.find((stack) => stack.layers.some((layer) => layer.url === url)) });
	}
	if (showLibraryFixture && req.method === "GET" && path === "/api/v1/sessions/smoke-library-child") return send({ session: libraryChild });

	if (orchestratorContextFocus && path === "/api/v1/orchestrators/smoke-orchestrator/remind" && req.method === "POST") {
		res.writeHead(204); return res.end();
	}
	if (orchestratorContextFocus && path === "/api/v1/orchestrators" && req.method === "POST") {
		const body = await readBody(req);
		assert.equal(body.projectId, "smoke-project"); assert.equal(body.clean, true);
		orchestratorReset = true;
		return send({orchestrator:{id:"smoke-orchestrator-new",projectId:"smoke-project"}},201);
	}
 if(path==="/api/v1/projects/smoke-project/work-queue"){
  if(req.method==="PUT"){const body=await readBody(req);assert.equal(body.revision,queueFixture.queue.revision);queueFixture.queue.running=body.running;queueFixture.queue.generation++;queueFixture.queue.revision++;return send({queue:queueFixture.queue});}
  return send({...queueFixture,defaults:projectConfig.workQueueDefaults??{...queueFixture.defaults,...(agentMemoryFocus?{taskAgents:generalAgents,additionalReviewers:[{harness:"codex",agentConfig:{model:"fixture-model",effort:"low"}}]}:{}),...(memoryFocus?{useMemories:process.env.AO_THIN_SMOKE_MEMORY_DEFAULTS_BASELINE!=="1"&&Boolean(projectConfig.memoryDirectory||memoryDirectory)}:{})}});
 }
 if(path.startsWith("/api/v1/projects/smoke-project/work-queue/lanes/")&&path.endsWith("/paused")&&req.method==="PUT"){
  const body=await readBody(req);assert.equal(typeof body.paused,"boolean");
  const lane=queueFixture.lanes.find(lane=>lane.id===path.split("/").at(-2));assert.ok(lane);lane.paused=body.paused;return send({ok:true});
 }
 if(path==="/api/v1/projects/smoke-project/work-queue/lanes"&&req.method==="POST"){
  const body=await readBody(req);const lane={id:`queue-lane-${queueFixture.lanes.length}`,projectId:"smoke-project",name:body.name,paused:false,position:(queueFixture.lanes.length+1)*1024,createdAt:new Date().toISOString()};queueFixture.lanes.push(lane);return send({lane});
 }
 if(path==="/api/v1/projects/smoke-project/work-queue/items"&&req.method==="POST"){
  const body=await readBody(req);if(queueSubmissionGate)await queueSubmissionGate;const item={id:`wq-${body.clientRequestId}`,projectId:"smoke-project",laneId:body.laneId,position:(queueFixture.items.length+1)*1024,title:body.title??"",category:body.category??"other",draft:Boolean(body.draft),attachments:(body.attachments??[]).map((a,index)=>({path:`attachment-fixture-${index}.txt`,name:a.name,mimeType:a.mimeType,bytes:Buffer.from(a.data,"base64").length})),prompt:body.prompt,settings:body.settings,state:"pending",phase:"pending",revision:1,cancelRequested:false,createdAt:new Date().toISOString(),updatedAt:new Date().toISOString()};queueBriefs.set(item.id,item);queueFixture.items.push({...item,promptPreview:item.prompt,lead:item.settings.lead,taskAgentCount:item.settings.taskAgents.length,autoReview:item.settings.autoReview,autoMerge:item.settings.autoMerge,mode:item.settings.mode});return send({item});
 }
 if(path.startsWith("/api/v1/projects/smoke-project/work-queue/items/")&&req.method==="GET"){return send({item:queueBriefs.get(path.split("/").pop())});}
 if(path.startsWith("/api/v1/projects/smoke-project/work-queue/items/")&&["PUT","DELETE"].includes(req.method)){
  const item=queueBriefs.get(path.split("/").pop());
  if(!item||item.state!=="pending")return send({message:"The queue changed. Refresh and try again."},409);
  if(req.method==="DELETE"){
   assert.equal(Number(new URL(req.url,"http://host").searchParams.get("revision")),item.revision);
   queueBriefs.delete(item.id);queueFixture.items=queueFixture.items.filter(row=>row.id!==item.id);return send({ok:true});
  }
  const body=await readBody(req);assert.equal(body.revision,item.revision);
  Object.assign(item,{category:body.category??item.category,attachments:body.attachments?.map(a=>item.attachments.find(saved=>saved.path===a.path))??item.attachments,title:body.title??"",prompt:body.prompt,laneId:body.laneId,settings:body.settings,draft:body.draft??item.draft,revision:item.revision+1});
  Object.assign(queueFixture.items.find(row=>row.id===item.id),item,{promptPreview:item.prompt});return send({item});
 }
 if (reviewerInspectionFocus && /^\/api\/v1\/reviews\/[^/]+\/(context|timeline)$/.test(path)) {
  const id=path.split("/")[4];
  if (path.endsWith("/context")) return send({sessionId:id,live:false,usage:{contextUsed:42000,contextWindow:200000},text:{source:"recorded-conversation",complete:false,sources:[{id:"review-instructions",kind:"user_request",role:"user",title:`Review request for ${id}`,text:`Inspect only the PR assigned to ${id}.`,raw:{role:"user",content:`Inspect only the PR assigned to ${id}.`},rawSource:"ao",bytes:60,truncated:false}],warnings:[]},warnings:[]});
  return send({sessionId:id,items:[{id:"review-turn",kind:"request",title:`Review timeline for ${id}`,status:"completed",startedAt:inspectionTime(0),endedAt:inspectionTime(1000),text:`Review completed by ${id}.`,truncated:false}],usage:[],oldestSequence:1,hasMore:false,warnings:[]});
 }
 if (/^\/api\/v1\/sessions\/[^/]+\/context$/.test(path)) return send({sessionId:"smoke-session",live:true,observedAt:inspectionTime(1980),usage:{contextUsed:156000,contextWindow:1000000,inputTokens:1000,outputTokens:200,cachedTokens:0,totalTokens:1200},allocation:{categories:[{name:"Messages",tokens:102000},{name:"System prompt",tokens:32000},{name:"Tools",tokens:22000},{name:"Free space",tokens:844000}],memoryFiles:[{path:"AGENTS.md",tokens:840}],systemTools:[{name:"Read",tokens:240},{name:"Bash",tokens:340}]},text:{source:"claude-native-request",modelId:"claude-opus-5-5",observedAt:inspectionTime(1970),complete:true,sources:inspectionSources,warnings:[]},warnings:[]});
 if (/^\/api\/v1\/sessions\/[^/]+\/timeline$/.test(path)) return send({sessionId:"smoke-session",items:inspectionItems,usage:Array.from({length:5},(_,i)=>({at:inspectionTime(200+i*400),turnId:"inspect-request",contextUsed:40000+i*29000,contextWindow:1000000,contextReported:true,cost:.25+i*.45,currency:"USD",sourceEpoch:"claude-sdk:fixture",epochKnown:true})),oldestSequence:1,hasMore:false,warnings:[]});
 if (path === "/api/v1/usage/tasks") return send({tasks:[{sessionId:"smoke-session",agents:4,tokens:1560000,cost:2.05,currency:"USD",incomplete:false,costIncomplete:true}]});
	if ((path === "/api/v1/sessions" || path === "/api/v1/orchestrators/delegate") && req.method === "POST") {
		const body = await readBody(req);
		launches.push({ path, body });
        if (body.taskParentId) {
            const agent = { id: `smoke-extra-${taskAgents.length + 1}`, projectId:body.taskParentId === "smoke-standalone" ? null : "smoke-project", taskParentId:body.taskParentId,
                harness:body.harness, mode:body.mode ?? defaultInterface, kind:"task_agent", displayName:body.displayName,
                status:"idle",statusReadiness:"ready",isTerminated:false,workspacePublished:true,activity:{state:"idle"},
                taskAgentLocked:false,taskAgentArchived:false,createdAt:new Date().toISOString(),updatedAt:new Date().toISOString(),
                ...(body.mode === "tui" ? {terminalHandleId:"smoke-extra-pty",terminalGeneration:"smoke-extra-generation"} : {}) };
            taskAgents.push(agent);
            return send({session:agent,promptBytes:body.prompt?.length ?? 0,systemPromptBytes:1});
        }

		const id = (body.mode ?? defaultInterface) === "tui" ? "smoke-terminal" : "smoke-session";
		return send(path === "/api/v1/sessions" ? { session: { id } } : { workerId: id });
	}

    if (path === "/api/v1/sessions/smoke-session/task-agents") return send({agents:showLibraryFixture?[...taskAgents,libraryChild]:taskAgents});
    if (path === "/api/v1/sessions/smoke-standalone/task-agents") return sessionAgentsBaseline
        ? send({code:"TASK_REQUIRED",message:"Choose a project task"},400)
        : send({agents:taskAgents.filter(agent=>agent.taskParentId === "smoke-standalone")});
    const extra = taskAgents.find(agent => path === `/api/v1/sessions/${agent.id}` || path.startsWith(`/api/v1/sessions/${agent.id}/`));
    if (extra) {
        const recorded = showStandaloneRecordedFixture && extra.projectId === null;
        const changePath = recorded ? "/host/child-owned.ts" : "/data/fixture-worktree/src/linked.ts";
        if (recorded && path.endsWith("/workspace/resolve")) return send({sessionId:extra.id,kind:"recorded_change",path:changePath});
        if (recorded && path.endsWith("/workspace/file")) return send({sessionId:extra.id,path:changePath,status:"modified",content:"const childRecorded = true;\n",diff:"@@ -1 +1 @@\n-before\n+const childRecorded = true;\n",historical:true,editable:false,workspaceVersion:"recorded:child-edit",fileFingerprint:"child-recorded",additions:1,deletions:1,size:28,binary:false,contentTruncated:false});
        if (recorded && path.endsWith("/workspace/file/revision")) return send({sessionId:extra.id,path:changePath,content:"const childRecorded = true;\n",exists:true,workspaceVersion:"recorded:child-edit",binary:false,truncated:false});
        if (path.endsWith("/task-agent") && req.method === "PATCH") {
            const body = await readBody(req);
            if (body.action === "rename") extra.displayName = body.name;
            else {
                if (body.action === "lock") extra.taskAgentLocked = true;
                if (body.action === "unlock") extra.taskAgentLocked = false;
                if (body.action === "archive") extra.taskAgentArchived = true;
                if (body.action === "restore") extra.taskAgentArchived = false;
                extra.activity = {state:"exited"};
            }
            extra.updatedAt = new Date().toISOString();
            return send({session:extra});
        }
        if (path.endsWith("/fork-options")) return send({allowed:!extra.taskAgentLocked && !extra.taskAgentArchived,suggestedName:`Fork of ${extra.displayName}`,anyTurn:false,forks:[]});
        if (path.endsWith("/fork") && req.method === "POST") {
            await readBody(req);
            const copy={...extra,id:`smoke-extra-${taskAgents.length+1}`,displayName:`Fork of ${extra.displayName}`,activity:{state:"idle"},taskAgentLocked:false,taskAgentArchived:false};
            delete copy._transition;
            taskAgents.push(copy);
            return send({sessionId:copy.id,displayName:copy.displayName},201);
        }
        if (path.endsWith("/interface-transition")) {
            if(req.method === "POST") {
                const body=await readBody(req); const sourceMode=extra.mode; extra.mode=body.targetMode;
                if(extra.mode === "tui") {extra.terminalHandleId=`${extra.id}-pty`;extra.terminalGeneration=`${extra.id}-generation`;}
                else {delete extra.terminalHandleId;delete extra.terminalGeneration;}
                extra._transition={id:`transition-${Date.now()}`,sessionId:extra.id,sourceMode,targetMode:extra.mode,phase:"completed",policy:"drain",createdAt:new Date().toISOString(),updatedAt:new Date().toISOString()};
                return send({transition:extra._transition},202);
            }
            return send({supported:!extra.taskAgentLocked && !extra.taskAgentArchived,currentMode:extra.mode,targetMode:extra.mode==="chat"?"tui":"chat",transition:extra._transition});
        }
        if (path.endsWith("/resume-agent") && req.method === "POST") { extra.activity={state:"idle"}; return send({session:extra,restoreMode:"native"}); }
        if (path.endsWith("/task-agent/terminal-history")) return send({output:"Saved task-agent terminal output"});
        if (path.endsWith("/conversation")) return send({conversationId:`extra-conversation-${extra.id}`,sessionId:extra.id,harness:extra.harness,mode:"chat",controller:extra.activity.state==="exited"?"stopped":"ready",latestSequence:2,activeBranchId:"root",turns:(showLinkedWorktreeFixture || recorded)?[{id:"linked-turn",state:"completed",requestedAt:"2026-11-24T00:00:00Z",completedAt:"2026-11-24T00:00:05Z",diff:{files:[{path:changePath,status:"modified",additions:1,deletions:1}]}}]:[],messages:[{id:`${extra.id}-prompt`,...((showLinkedWorktreeFixture || recorded)?{turnId:"linked-turn"}:{}),role:"user",origin:"human",text:"Independent instructions",sequence:1},{id:`${extra.id}-answer`,...((showLinkedWorktreeFixture || recorded)?{turnId:"linked-turn"}:{}),role:"assistant",text:"Independent review history",sequence:2}],activities:[],settings:{model:"fixture-model",approvalMode:"bypass-permissions",reasoningEffort:"low"}});
        if(path === `/api/v1/sessions/${extra.id}`) return send({session:extra});
    }
	if (path === "/healthz") return send({ status: "ok", service: "agent-orchestrator-daemon", pid: 123 });
	if (path === "/api/v1/projects/archived") return send({ projects: projectArchived ? [{ id: "smoke-project", name: "Smoke project", kind: "single_repo", path: "/asb/smoke-project", archivedAt: "2026-11-22T00:00:00Z" }] : [] });
	if (path === "/api/v1/projects/smoke-project/restore" && req.method === "POST") { projectArchived = false; return send({ project: { id: "smoke-project", name: "Smoke project" } }); }
	if (projectPendingFocus) {
		if (path === "/api/v1/projects/clone/check") return send({ remoteUrl: cloneRemote, path: cloneCheckout, exists: false, canUseExisting: false });
		if (path === "/api/v1/projects/clone/prepare/stream") {
			projectClones++;
			res.writeHead(200, { "content-type": "text/event-stream" });
			return res.end(`data: ${JSON.stringify({ result: { remoteUrl: cloneRemote, path: cloneCheckout, preparationId: "pending-clone" } })}\n\n`);
		}
		if (path === "/api/v1/projects/clone/prepare") {
			projectClones++;
			return send({ remoteUrl: cloneRemote, path: cloneCheckout, preparationId: "pending-clone" });
		}
		if (path === "/api/v1/projects/clone/cleanup") {
			keptProjectClones.push(await readBody(req));
			return send({});
		}
		if (path === "/api/v1/imports/validate") return send({
			importKind: "project", isValid: true, blockingErrors: [], nextStep: "continue", childRepos: [],
			root: { repoPath: cloneCheckout, isRepo: true, hasCommit: true, hasOrigin: true, isEmptyFolder: false, needsGitInit: false, requiredActions: [], blockingErrors: [] },
		});
		if (path === "/api/v1/projects" && req.method === "POST") {
			projectRegistrations.push(await readBody(req));
			if (holdProjectRegistration) await new Promise((resolve) => { releaseProjectRegistration = () => { holdProjectRegistration = false; resolve(); }; });
			return send({ error: "invalid", code: "INVALID_PROJECT_CONFIG", message: "Registration needs attention." }, 400);
		}
	}
	if (path === "/api/v1/projects")
		return send({
			projects: projectArchived ? [] : [{ id: "smoke-project", name: "Smoke project", kind: "single_repo", path: "/asb/smoke-project" }],
		});
	if (path === "/api/v1/agents/readiness" || path === "/api/v1/agents/readiness/ensure") return send(readiness);
	if (path === "/api/v1/sessions/smoke-session/restore" && req.method === "POST") { archivedSessionIds.delete("smoke-session"); return send({ sessionId: "smoke-session", restoreMode: "native" }); }
	if (path === "/api/v1/agents/chat/unavailable") return send({ agents: [] });
	if (path.endsWith("/provider-switch") && req.method === "POST") {
		const body = await readBody(req);
		assert.equal(body.targetHarness, "opencode-v2");
		assert.equal(body.model, "fixture-model");
		assert.equal(body.effort, "low");
		return send({ error: "conflict", code: "PROVIDER_SWITCH_fixture", message: "Fixture switch refused; the previous agent is still available.", requestId: "fixture-switch-123", details: { reasonCode: "fixture_preflight", retryable: true } }, 409);
	}
	if (path === "/api/v1/agents/installers") return send({ agents: [] });
	if (path === "/api/v1/agents/install-jobs") return send({ jobs: [] });
	if (path === "/api/v1/agents/auth-plans") return send({ plans: [
		{ agentId: "unreal-agent", action: "setup", launchMode: "documentation", available: true },
	] });
	if (/^\/api\/v1\/agents\/[^/]+\/models/.test(path))
		return send({
			agentId: "codex",
			selectionMode: "model",
			models: [
				{
					id: "fixture-model",
					label: "Fixture model",
					isDefault: true,
					efforts: ["low", "high"],
					defaultEffort: "low",
				},
				{ id: "fixture-alternate", label: "Fixture alternate", efforts: ["low", "high"], defaultEffort: "low" },
			],
			fetchedAt: "2026-11-22T00:00:00Z",
			source: "fixture",
			stale: false,
		});
	if (memoryManagerFocus && path.startsWith("/api/v1/memories")) return memoryManagement.serve({req,path,send,readBody,hostDirectory:memoryDirectory,projectDirectory:projectConfig.memoryDirectory});
	if ((memoryFocus || memoryManagerFocus) && path === "/api/v1/settings/memory-directory" && req.method === "PATCH") { memoryDirectory=(await readBody(req)).memoryDirectory; return send({memoryDirectory}); }
	if (promptGuidanceFocus && path === "/api/v1/settings/prompt-guidance" && req.method === "PUT") { promptGuidance = (await readBody(req)).promptGuidance; return send({ promptGuidance, promptGuidanceDefaults }); }
	if (path === "/api/v1/settings/general-agents" && req.method === "PUT") {
		generalAgents = (await readBody(req)).generalAgents;
		return send({ generalAgents, defaultSessionMode: defaultInterface });
	}
	if (path === "/api/v1/settings/session-interface" && req.method === "PATCH") {
		defaultInterface = (await readBody(req)).defaultSessionMode;
		return send({ defaultSessionMode: defaultInterface });
	}
	if (
		(path === "/api/v1/projects/smoke-project" || path === "/api/v1/projects/smoke-project/config") &&
		req.method === "PUT"
	) {
		const body = await readBody(req);
		projectConfig = body.config;
		if (defaultsSaveGate) await defaultsSaveGate;
		return send({
			status: "ok",
			project: {
				id: "smoke-project",
				name: body.name ?? "Smoke project",
				kind: "single_repo",
				path: "/asb/smoke-project",
				repo: "/asb/smoke-project",
				config: projectConfig,
			},
		});
	}
	if (path === "/api/v1/projects/smoke-project" && req.method === "DELETE") {
		projectArchived = true;
		for (const id of ["smoke-session", "smoke-terminal", "smoke-orchestrator", "smoke-pinned", "smoke-completed", "smoke-merged"]) archivedSessionIds.add(id);
		return send({ status: "ok" });
	}
	if (path === "/api/v1/projects/smoke-project")
		return send({
			status: "ok",
			project: {
				id: "smoke-project",
				name: "Smoke project",
				kind: "single_repo",
				path: "/asb/smoke-project",
				repo: "/asb/smoke-project",
				config: projectConfig,
			},
		});

 if(path === "/api/v1/sessions/smoke-session/renders/smoke-render"){
  res.writeHead(200,{"content-type":"text/html","content-security-policy":"sandbox allow-scripts allow-forms; worker-src 'none'"});
  return res.end(renderSourceHTML ?? "<!doctype html><html><body><h1>Remote page works</h1><label>Preview notes <input aria-label='Preview notes'></label><script>document.body.dataset.scriptRan='yes';</script></body></html>");
 }
 if(path.startsWith("/api/v1/sessions/smoke-library-child/preview/files/") || path.startsWith("/api/v1/sessions/smoke-standalone/preview/files/")){
  res.writeHead(200,{"content-type":"text/markdown"});return res.end(path.includes("smoke-library-child")?"# Archived research output\nRetained artifact.":"# Standalone artifact output\nRetained scratch artifact.");
 }
 if (chatImagesFocus && (path === "/api/v1/sessions/smoke-session/workspace/file/blob" || (artifactImagesFocus && path.endsWith("/preview/files/chart.svg")))) {
  const name = path.endsWith("/chart.svg") ? "images/second.png" : new URL(req.url, "http://host").searchParams.get("path");
  const index = ["images/first.png", "images/second.png", "images/third.png"].indexOf(name);
  assert.ok(index >= 0);
  res.writeHead(200, { "content-type": "image/svg+xml" });
  return res.end(`<svg xmlns="http://www.w3.org/2000/svg" width="1600" height="900" viewBox="0 0 1600 900"><rect width="1600" height="900" fill="${["#16364d", "#254c46", "#40335c"][index]}"/><g fill="#e6f5ff" font-family="sans-serif"><text x="100" y="160" font-size="64">${["First", "Second", "Third"][index]} image</text><text x="100" y="245" font-size="32">Chat image gallery · ${index + 1} of 3</text></g><rect x="100" y="330" width="420" height="400" rx="24" fill="#ffffff22"/><rect x="590" y="330" width="420" height="400" rx="24" fill="#ffffff33"/><rect x="1080" y="330" width="420" height="400" rx="24" fill="#ffffff44"/></svg>`);
 }
 if (path.startsWith("/api/v1/sessions/smoke-session/preview/files/")) {
  const query = new URL(req.url, "http://host").searchParams;
  assert.equal(query.get("source"), "artifact"); assert.equal(query.get("raw"), "true");
  if (pagedHtmlFocus) {
   const bytes = Buffer.from(artifactText), range = /^bytes=(\d+)-(\d+)$/.exec(req.headers.range ?? "");
   const start = range ? Number(range[1]) : 0, end = range ? Math.min(Number(range[2]), bytes.length - 1) : bytes.length - 1;
   if (range) htmlRanges.push([start, end]);
   if (range && htmlRangeGate) await htmlRangeGate;
   if (start >= bytes.length) {
    htmlUnsatisfiedRanges++;
    res.writeHead(416, { "content-range": `bytes */${bytes.length}` });
    return res.end();
   }
   res.writeHead(range ? 206 : 200, {"content-type":"text/html; charset=utf-8", "content-length":String(end-start+1), "cache-control":"no-store", "access-control-expose-headers":"ETag", ...(range ? {"content-range":`bytes ${start}-${end}/${bytes.length}`} : {})});
   return res.end(bytes.subarray(start,end+1));
  }
  if (path.endsWith("/images/evidence.png")) {
   if (markdownFocus) {
    res.writeHead(200, {"content-type":"image/svg+xml"});
    return res.end('<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="400" viewBox="0 0 1200 400"><rect width="1200" height="400" rx="16" fill="#152334"/><text x="60" y="85" fill="#e3edf8" font-family="sans-serif" font-size="32">Markdown image evidence</text><rect x="60" y="140" width="300" height="170" rx="12" fill="#295664"/><rect x="450" y="140" width="300" height="170" rx="12" fill="#35496c"/><rect x="840" y="140" width="300" height="170" rx="12" fill="#4e486a"/><g fill="white" font-family="sans-serif" font-size="26"><text x="100" y="235">Read document</text><text x="490" y="235">Open image</text><text x="880" y="235">Inspect detail</text></g><path d="M370 225h65m325 0h65" stroke="#7bd3c3" stroke-width="6"/></svg>');
   }
   res.writeHead(200, {"content-type":"image/png"});
   return res.end(Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aZ1kAAAAASUVORK5CYII=", "base64"));
  }
  res.writeHead(200, {"content-type":"text/markdown; charset=utf-8"});
  return res.end(query.get("artifactVersion") === "1" ? originalArtifactText : artifactText);
 }
 if (path === "/api/v1/sessions/smoke-session/artifact-files") {
  if (req.method === "PUT") {
   const body = await readBody(req);
   assert.equal(body.path, "tldr-synthesis.md"); assert.equal(body.expectedFileFingerprint, artifactFingerprint(artifactText));
   artifactWrites.push(body); artifactText = body.content;
   return send({path:body.path, size:Buffer.byteLength(artifactText), fileFingerprint:artifactFingerprint(artifactText)});
  }
  if (req.method === "DELETE") { assert.equal(new URL(req.url,"http://host").searchParams.get("path"), "tldr-synthesis.md"); artifactDeleted = true; return send({}); }
 }
 if (path === "/api/v1/sessions/smoke-session/artifact-versions/restore") {
  const body = await readBody(req); assert.equal(body.version, 1); artifactRestores.push(body); artifactText = originalArtifactText;
  return send({...artifactVersion(3,artifactText,"user"),path:body.path,content:artifactText,truncated:false});
 }
 if (path === "/api/v1/sessions/smoke-session/artifact-versions/1") return send({...artifactVersion(1,originalArtifactText),path:"tldr-synthesis.md",content:originalArtifactText,truncated:false});
 if (path === "/api/v1/sessions/smoke-session/artifact-versions" || path === "/api/v1/sessions/smoke-session/artifact-versions/sync") {
  if(req.method === "POST") await readBody(req);
  return send({path:"tldr-synthesis.md",mediaVersions:true,versions:[artifactVersion(2,artifactText,"user"),artifactVersion(1,originalArtifactText)]});
 }
	const smokeSession = {
  ...taskGroups?.membership,
		id: "smoke-session",
		artifactFiles: artifactPresentationsFocus ? presentationFiles("smoke-session", nativeArtifactUrl) : artifactImagesFocus ? [{ ...libraryArtifact("smoke-session", "chart.svg"), kind: "file" }] : artifactDeleted ? [] : [{id:"smoke-artifact",name:artifactPath,path:artifactPath,kind:largeHtmlFocus?"html":"markdown",size:Buffer.byteLength(artifactText),updatedAt:"2026-11-22T00:00:00Z",registered:true,rawUrl:artifactNativeUrl}],
		projectId: "smoke-project",
		harness: showCostFixture || monitorPhase || conversationTransfer ? "claude-code" : "codex",
		kind: pauseFocus || coordinationFocus || noticesFocus ? "orchestrator" : "worker",
		mode: "chat",
		status: "idle",
		kanbanColumn: "building",
		displayStatus: "Ready",
		statusReadiness: "ready",
		isTerminated: archivedSessionIds.has("smoke-session"),
		displayName: "Smoke agent",
		createdAt: "2026-11-21T00:00:00Z",
		updatedAt: "2026-11-21T00:00:00Z",
		prs: prStacksFocus ? stackPRs : showReviewerFixture ? [{ url: "https://github.com/fixture/repo/pull/1", htmlUrl: "https://github.com/fixture/repo/pull/1", number: 1, title: "Fixture change", state: "open", headSha: "fixture-sha", baseBranch: "main", checks: [] }] : [],
		...(showReviewerFixture ? { reviewerHarness: "opencode-v2" } : {}),
		activity: { state: showLeadWorkingFixture ? "active" : "idle" },
		...(notificationsReviewFocus ? { autoInjectReview: true, ...notificationWorkerOverride } : {}),
	};
	if (path === "/api/v1/sessions" && Number(new URL(req.url,"http://host").searchParams.get("limit")) > 200) return send({message:"limit must be an integer from 1 to 200"},400);
	if (path === "/api/v1/sessions")
		return send({
			sessions: projectArchived ? [] : groupNavigation ? taskGroups.rows(smokeSession) : [
                ...(showLibraryFixture || sessionAgentsFocus ? [{...smokeSession,id:"smoke-standalone",projectId:null,displayName:"Scratch artifact session",artifactFiles:showLibraryFixture?[libraryArtifact("smoke-standalone","scratch-report.md")]:[]}] : []),
				chatCostLimit ? { ...smokeSession, activity: { state: "exited" }, status: "exited", displayStatus: "Stopped", taskCostLimitReached: costFixture.reached } : smokeSession,
				...(projectMenuFocus ? [
					{ ...smokeSession, id: "smoke-recent", displayName: "Smoke recently active", activity: { state: "active", lastActivityAt: "2026-11-26T00:00:00Z" } },
					{ ...smokeSession, id: "smoke-validating", displayName: "Smoke validating", kanbanColumn: "validating", displayStatus: "AO review" },
					{ ...smokeSession, id: "smoke-review", displayName: "Smoke in review", kanbanColumn: "needs_review", displayStatus: "Review pending" },
				] : []),
				{ ...smokeSession, id: orchestratorReset ? "smoke-orchestrator-new" : "smoke-orchestrator", kind: "orchestrator", displayName: "default-1" },
				{ ...smokeSession, id: "smoke-pinned", isPinned: true, pinnedAt: "2026-11-22T00:00:00Z", displayName: "Smoke pinned" },
				{ ...smokeSession, id: "smoke-completed", status: "mergeable", displayStatus: "Mergeable", kanbanColumn: "ready", displayName: "Smoke ready" },
				{ ...smokeSession, id: "smoke-merged", taskLifecycle: "completed", status: "exited", scmStatus: "merged", displayStatus: "Merged", activity: { state: "exited" }, kanbanColumn: "ready", displayName: "Smoke merged" },
				{
					...smokeSession,
					id: "smoke-terminal",
					mode: "tui",
					terminalHandleId: "smoke-pty",
					displayName: "Smoke terminal",
				},
			].map((session) => ({ ...session, hasActiveTaskAgent: taskAgents.some(agent => agent.taskParentId === session.id && !agent.isTerminated && !agent.taskAgentArchived && agent.activity?.state === "active"), artifactFiles: ["smoke-session","smoke-standalone"].includes(session.id) ? session.artifactFiles : [], prs: session.id === "smoke-session" ? session.prs : [], isTerminated: archivedSessionIds.has(session.id) })),
		});
	if (path === "/api/v1/sessions/smoke-terminal")
		return send({
			session: {
				...smokeSession,
                artifactFiles: [],
				id: "smoke-terminal",
				mode: "tui",
				terminalHandleId: "smoke-pty",
				displayName: "Smoke terminal",
			},
		});
	if (orchestratorContextFocus && /^\/api\/v1\/sessions\/smoke-orchestrator(?:-new)?$/.test(path)) return send({session:{...smokeSession,id:path.split("/").pop(),kind:"orchestrator",displayName:"default-1"}});
	if (path === "/api/v1/sessions/smoke-session") return send({ session: smokeSession });
	if (path === "/api/v1/sessions/smoke-standalone") return send({session:{...smokeSession,id:"smoke-standalone",projectId:null,displayName:"Scratch artifact session",artifactFiles:[]}});
	const manifest = path.match(/^\/api\/v1\/sessions\/([^/]+)\/workspace\/manifest$/);
	if (manifest && req.method === "GET") return send({
		sessionId: manifest[1], workspaceVersion: "smoke", files: [],
		sections: { committed: [], staged: [], unstaged: [], untracked: [], uncommitted: [] },
		summary: { files: 0, additions: 0, deletions: 0 },
		degraded: false, refreshing: false, stale: false, truncated: false,
	});
	if (path === "/api/v1/sessions/smoke-session/workspace/resolve") {
		const file = new URL(req.url, "http://host").searchParams.get("path");
		return send({sessionId:"smoke-session",kind:file?.startsWith("/data/fixture-worktree/")?"linked_worktree":"workspace",path:file});
	}
	if (path === "/api/v1/sessions/smoke-session/workspace/linked-worktree") return send({branch:"fixture-worktree",manifest:{sessionId:"smoke-session",workspaceVersion:"linked-manifest",files:[{path:"/data/fixture-worktree/src/linked.ts",status:"modified",additions:1,deletions:1}],sections:{},summary:{files:1,additions:1,deletions:1},truncated:false}});
	if (path === "/api/v1/sessions/smoke-session/workspace/file") {
		const file = new URL(req.url,"http://host").searchParams.get("path");
		assert.equal(file,"/data/fixture-worktree/src/linked.ts");
		return send({sessionId:"smoke-session",path:file,status:"modified",content:"export const linked = true;\n",diff:"diff --git a/src/linked.ts b/src/linked.ts\n--- a/src/linked.ts\n+++ b/src/linked.ts\n@@ -1 +1 @@\n-old\n+export const linked = true;\n",additions:1,deletions:1,size:28,binary:false,contentTruncated:false,editable:false,fileFingerprint:"linked-file",workspaceVersion:"linked-file-version"});
	}
	if (path === "/api/v1/sessions/smoke-session/workspace/file/revision") {
		const query = new URL(req.url,"http://host").searchParams;
		const content = query.get("side")==="before"?"old\n":"export const linked = true;\n";
		return send({sessionId:"smoke-session",path:query.get("path"),side:query.get("side"),exists:true,binary:false,truncated:false,content,size:Buffer.byteLength(content),encoding:"utf-8"});
	}
	if (path === "/api/v1/sessions/smoke-session/cost") return send({
		supported: true, amount: showLiveCostFixture ? liveCostAmount : 12.34, currency: "USD", source: showLiveCostFixture ? "transcript" : "status-line",
		incomplete: true, subscriptionAmount: 2.5, subscriptionMetered: true,
		warnings: ["Some models have no published price; their cost is excluded."],
	});
    if (path === "/api/v1/sessions/smoke-session/reviews/settings") {
        taskReviewerSettings ??= {reviewers:[{id:"primary",harness:showReviewerFixture?"opencode-v2":"codex",agentConfig:{model:"fixture-model",effort:"low"},disabled:false},...(reviewerSettingsFocus?[{id:"additional-1",harness:"codex",agentConfig:{model:"fixture-model"},disabled:false}]:[])]};
        if(req.method==="PUT") taskReviewerSettings=await readBody(req);
        return send(taskReviewerSettings);
    }
    if(reviewerSettingsFocus && reviewerSettingsRunning && path === "/api/v1/sessions/smoke-session/reviews") return send({reviewerHandleId:"",reviewerHarness:"opencode-v2",reviewerSurface:{mode:"chat",reviewId:"smoke-review",harness:"opencode-v2"},activeReviewers:[],runs:[],reviews:[{prUrl:"https://github.com/fixture/repo/pull/1",prNumber:1,targetSha:"fixture-sha",title:"Fixture change",status:"running",latestRun:{id:"running-review",reviewId:"smoke-review",sessionId:"smoke-session",harness:"opencode-v2",status:"running",verdict:"",body:"",createdAt:"2026-11-21T00:00:00Z"}}]});
	if (serveReviewerCompact(req, path, send)) return;
	if (reviewWorkflowFocus && path === "/api/v1/sessions/smoke-session/reviews") return send({reviewerHandleId:"", reviewerHarness:"opencode-v2", reviewerSurface:{mode:"chat",reviewId:"smoke-review",harness:"opencode-v2"}, reviews:[],runs:[],activeReviewers:["smoke-review","support-a","support-b"].map(reviewId=>({mode:"chat",reviewId,harness:"opencode-v2"}))});
	if (reviewWorkflowFocus && /^\/api\/v1\/reviews\/[^/]+\/conversation$/.test(path)) {
		const id = path.split("/")[4];
		const primary = id === "smoke-review";
		const text = primary ? (reviewWorkflowSynthesis ? "I received reports from both additional reviewers. I compared them with my independent draft, verified the changed lines, combined duplicate findings and rejected an unsupported claim. The overall review is ready to post." : "My independent draft is complete. I am waiting for the two additional reviewer reports before checking their findings and posting the overall review.") : `Independent report from ${id}: verified the exact PR head and checked the dispatch boundary. This report is internal evidence for the primary reviewer.`;
		return send({...(reviewerInspectionFocus && primary ? {usage:{contextUsed:42000,contextWindow:200000}} : {}),conversationId:`conversation-${id}`,sessionId:id,harness:"opencode-v2",mode:"chat",controller:"ready",latestSequence:2,activeBranchId:"root",turns:[],messages:[{id:`prompt-${id}`,role:"user",origin:"daemon",text:primary?"Review independently, then synthesize the panel reports before publishing.":"Independently inspect this PR and submit an internal report.",sequence:1},{id:`answer-${id}`,role:"assistant",text,sequence:2}],capabilities:["compaction"],activities:reviewerCompactActivities(id),settings:{model:"fixture-model",approvalMode:"bypass-permissions",reasoningEffort:"low"}});
	}
	if (path === "/api/v1/sessions/smoke-session/reviews") return send({ reviewerHandleId: "", reviewerHarness: "opencode-v2", reviews: [], runs: [], ...(showReviewerFixture ? { reviewerSurface: { mode: "chat", reviewId: "smoke-review", harness: "opencode-v2" }, activeReviewers: [{ mode: "chat", reviewId: "smoke-review", harness: "opencode-v2" }] } : { activeReviewers: [] }) });
	if (path === "/api/v1/reviews/smoke-review/conversation") return send({
		sessionId: "smoke-session", harness: "opencode-v2", mode: "chat", controller: "ready", latestSequence: 2,
		activeBranchId: "root", turns: [], messages: [
			{ id: "review-prompt", role: "user", origin: "human", text: "Review the fixture", sequence: 1 },
			{ id: "review-answer", role: "assistant", text: "OpenCode reviewer Chat is connected.", sequence: 2 },
		], activities: [], settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" },
	});
	if (artifactPresentationsFocus && path === "/api/v1/sessions/smoke-session/conversation") return send(presentationConversation());
	if (artifactReferencesFocus && path === "/api/v1/sessions/smoke-session/conversation") return send({
		conversationId: "reference-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "ready", latestSequence: 2, activeBranchId: "root",
		turns: [{ id: "reference-turn", state: "completed", requestedAt: "2026-12-01T00:00:00Z", completedAt: "2026-12-01T00:00:01Z" }],
		messages: [{ id: "reference-prompt", turnId: "reference-turn", role: "user", origin: "human", text: "Show the archived child’s images.", sequence: 1 }, { id: "reference-answer", turnId: "reference-turn", role: "assistant", text: referenceMarkdown, sequence: 2 }],
		activities: [], settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" },
	});
	if (chatImagesFocus && path.endsWith("/conversation")) return send({
		conversationId: "image-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "ready", latestSequence: 3, activeBranchId: "root",
		turns: [{ ...(artifactImagesFocus ? { artifacts: { files: [{ path: "chart.svg", status: "added" }] } } : {}), id: "image-turn", state: "completed", requestedAt: "2026-11-27T00:00:00Z", completedAt: "2026-11-27T00:00:05Z" }],
		messages: [
			{ id: "image-prompt", turnId: "image-turn", role: "user", origin: "human", text: "Compare the three image previews.", sequence: 1 },
			{ id: "image-reply", turnId: "image-turn", role: "assistant", text: "Here are the images to review.\n\n![First image](images/first.png) ![Second image](images/second.png) ![Third image](images/third.png)", sequence: 2 },
		], activities: [], settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" },
	});
	if (queuedMessagesFocus && path.endsWith("/conversation")) return send(queuedMessagesConversation());
	if (queuedMessagesFocus && req.method === "POST" && /\/conversation\/turns\/[^/]+\/(steer|cancel)$/.test(path)) {
		const id = path.split("/").at(-2);
		if (path.endsWith("/steer")) {
			const index = queuedPrompts.indexOf(id);
			queuedPromotion = { selected: id, sources: queuedMessagesBaseline ? [id] : queuedPrompts.slice(0, index + 1) };
			queuedPrompts = queuedMessagesBaseline ? queuedPrompts.filter(value => value !== id) : queuedPrompts.slice(index + 1);
			return send({ sourceTurnId: id, providerTurnId: "active-provider", activityId: "queued-steer" }, 202);
		}
		queuedPrompts = queuedPrompts.filter(value => value !== id);
		res.writeHead(204); res.end(); return;
	}
	if (feedbackFocus && path.endsWith("/conversation")) return send(feedbackConversation());
	if (noticesFocus && path.endsWith("/conversation")) return send(noticesConversation());
	if (pauseFocus && path.endsWith("/conversation")) return send(pauseConversation());
	if (coordinationFocus && path.endsWith("/conversation")) return send(coordinationConversation());
	if (path.endsWith("/conversation"))
		return send({
			conversationId: "smoke-conversation",
			goal: fixtureGoal,
			sessionId: path.split("/")[4],
			harness: showCostFixture || monitorPhase || conversationTransfer ? "claude-code" : "codex",
			mode: "chat",
			controller: chatCostLimit ? "stopped" : showRunningCommandsFixture || backgroundWaitPhase || renderPreviewRunning ? "busy" : "ready",
			latestSequence: monitorPhase ? (monitorPhase > 1 ? 30 : 29) : backgroundWaitPhase ? 33 : showRunningCommandsFixture ? 30 : showLiveThinkingFixture || showRenderFixture ? 28 : 26,
			activeBranchId: "root",
			turns: [...(showLiveCostFixture?[]:[{ id: "smoke-old-turn", state: "completed", requestedAt: "2026-11-21T00:00:00Z", completedAt: "2026-11-21T00:00:05Z" }]), { id: "smoke-thought-turn", state: showLiveCostFixture || showLiveThinkingFixture || showRunningCommandsFixture || backgroundWaitPhase || renderPreviewRunning ? "running" : "completed", requestedAt: "2026-11-22T00:00:00Z", startedAt: "2026-11-22T00:00:00Z", completedAt: showLiveCostFixture || showLiveThinkingFixture || showRunningCommandsFixture || backgroundWaitPhase || renderPreviewRunning ? undefined : "2026-11-22T00:00:05Z" }],
			usage: { contextUsed: 156000, contextWindow: 1000000, inputTokens: 0, outputTokens: 0, cachedTokens: 0, totalTokens: 0 },
			messages: [
				{ id: "smoke-old-prompt", turnId: "smoke-old-turn", role: "user", origin: "human", text: "Earlier remote prompt", sequence: 1 },
				{ id: "smoke-old-reply", turnId: "smoke-old-turn", role: "assistant", text: "Earlier response passage. ".repeat(150), sequence: 2 },
				{ id: "smoke-prompt", turnId: "smoke-thought-turn", role: "user", origin: "human", text: "Remote smoke request", sequence: 3 },
				{ id: "smoke-progress", turnId: "smoke-thought-turn", role: "assistant", text: "Checking the remote implementation", sequence: 14 },
				{ id: "smoke-message", turnId: "smoke-thought-turn", role: "assistant", text: `Remote smoke reply\n\n[Read TLDR report](ao://sessions/smoke-project/smoke-session/artifacts/${artifactPath})` + (showLibraryFixture ? "\n\n[Read archived agent report](ao://sessions/smoke-project/smoke-library-child/artifacts/archived-report.md)" : "") + (chatLinksFocus ? "\n\n[Open documentation](https://example.test/documentation)" : "") + (showRichOutputFixture ? "\n\n```math\nx^2 + 1/2\n```\n\n```mermaid\nflowchart LR\n A[Updated renderers] --> B[Ready]\n```" : ""), sequence: 26 },
			],
			activities: [
				...(monitorPhase ? [
					{id:"smoke-monitor-launch",turnId:"smoke-thought-turn",activityKind:"mcp_tool",status:"completed",sequence:29,revision:0,summary:"Watch CI checks",detail:{providerToolName:"Monitor",input:{command:"gh pr checks 42 --watch",persistent:true,cwd:"/asb/smoke-project"},content:[{type:"content",content:{type:"text",text:"Monitor started (task watch-smoke, persistent — runs until TaskStop or session end). You will be notified on each event."}}]},createdAt:shellStartedAt},
					...(monitorPhase > 1 ? [{id:"smoke-monitor-output",activityKind:"system",status:"completed",sequence:30,revision:0,summary:"Background task",detail:{event:"claude.background_task",backgroundTask:{id:"watch-smoke",status:monitorPhase===4?"stopped":""},output:"Checks: 2 passed, 1 pending",text:"Checks: 2 passed, 1 pending"},createdAt:shellStartedAt}] : []),
				] : []),
				...(showPassiveProgressFixture ? [{ id:"smoke-passive-progress", activityKind:"system", status:"completed", sequence:36, revision:0, summary:"Agent progress", detail:{event:"agent.progress",text:"Cross-check finished; preparing the synthesis",senderSessionId:"smoke-child",senderDisplayName:"DeepSeek review"},createdAt:"2026-11-24T00:00:00Z" }] : []),
				...Array.from({ length: 20 }, (_, index) => ({ id: `smoke-thought-${index}`, turnId: "smoke-thought-turn", activityKind: "reasoning", status: "completed", sequence: index + (index < 10 ? 4 : 6), revision: 0, summary: "Reasoning", detail: { text: `Remote model thinking trace ${index + 1}` }, createdAt: "2026-11-22T00:00:00Z" })),
                ...(showLiveThinkingFixture?[{id:"smoke-live-thought",turnId:"smoke-thought-turn",activityKind:"reasoning",status:"running",sequence:27,revision:0,summary:"Reasoning",detail:{text:"Streaming private thinking"},createdAt:"2026-11-22T00:00:00Z"}]:[]),
                ...(showRenderFixture?[{id:"smoke-render-activity",turnId:"smoke-thought-turn",activityKind:"system",status:"completed",sequence:28,revision:0,summary:"Rendered page",detail:{event:"render",render:{id:"smoke-render",title:"Remote rendered page",height:300,path:"/api/v1/sessions/smoke-session/renders/smoke-render"}},createdAt:"2026-11-22T00:00:00Z"}]:[]),
                ...(showRunningCommandsFixture?[
                 {id:"smoke-running-command",turnId:"smoke-thought-turn",activityKind:"command",status:firstCommandComplete?"completed":"running",sequence:29,revision:firstCommandComplete?1:0,summary:"Run tests",detail:{command:"npm run check:smoke",cwd:"/asb/smoke-project",processId:"process-7",...(firstCommandComplete?{exitCode:0}:{})},createdAt:shellStartedAt},
                 {id:"smoke-running-mcp",turnId:"smoke-thought-turn",activityKind:"mcp_tool",status:"pending",sequence:30,revision:0,summary:"Build fixture",detail:{toolName:"bash",input:{command:"make build",workdir:"/asb/smoke-project"},output:shellOutput},createdAt:shellStartedAt}
                ]:[]),
				...(backgroundWaitPhase ? [
					{id:"smoke-background-launch",turnId:"smoke-thought-turn",activityKind:"mcp_tool",status:"completed",sequence:31,revision:0,summary:"bash",detail:{input:{command:"sleep 30; echo finished",run_in_background:true,workdir:"/asb/smoke-project"},output:"",content:[{type:"content",content:{type:"text",text:"started background job bash-smoke-background"}}]},createdAt:shellStartedAt},
					{id:"smoke-background-read",turnId:"smoke-thought-turn",activityKind:"mcp_tool",status:"completed",sequence:32,revision:0,summary:"job_output",detail:{input:{job_id:"bash-smoke-background"},output:"",content:[{type:"content",content:{type:"text",text:"Background fixture started\n[status: running]"}}]},createdAt:shellStartedAt},
					{id:"smoke-background-wait",turnId:"smoke-thought-turn",activityKind:"mcp_tool",status:backgroundWaitPhase===3?"completed":backgroundWaitPhase===2?"running":"pending",sequence:33,revision:backgroundWaitPhase,summary:"job_output",detail:{input:{job_id:"bash-smoke-background",wait:true,timeout_ms:40000},output:"",...(backgroundWaitPhase>1?{content:[{type:"content",content:{type:"text",text:backgroundWaitPhase===3?"finished\n[status: completed, exit code: 0]":"Background check still running…"}}]}:{})},createdAt:shellStartedAt},
				] : []),
				{ id: "smoke-command", turnId: "smoke-thought-turn", activityKind: "command", status: "completed", sequence: 15, revision: 0, summary: "Read implementation", detail: { command: "cat implementation.ts" }, createdAt: "2026-11-22T00:00:00Z" },
			],
		});
	if (path.endsWith("/conversation/messages")) return send({ state: "accepted", turnId: "smoke-turn" }, 202);
	if (path === "/api/v1/settings")
		return send({
 ...(promptGuidanceFocus ? { promptGuidance, promptGuidanceDefaults } : {}),
 memoryDirectory,
			generalAgents,
			defaultSessionMode: defaultInterface,
			chatHarnesses: ["codex"],
			localEnabled: true,
			cloudEnabled: true,
			cloudControlPlaneUrl: "https://should-not-be-used.invalid",
		});
	if (path === "/api/v1/notifications/stream") {
		res.writeHead(200, { "content-type": "text/event-stream" });
		res.write("event: ready\ndata: {}\n\n");
		notificationStreams.add(res);
		res.on("close", () => notificationStreams.delete(res));
		return;
	}
	if (notificationsReviewFocus && path === "/api/v1/events") {
		res.writeHead(200, { "content-type": "text/event-stream" });
		res.write("event: cursor\ndata: {}\n\n");
		notificationCdcStreams.add(res);
		res.on("close", () => notificationCdcStreams.delete(res));
		return;
	}
	if (path.endsWith("/events") || path.endsWith("/stream")) {
		res.writeHead(200, { "content-type": "text/event-stream" });
		res.write(": smoke\n\n");
		return;
	}
	if (path === "/api/v1/notifications/read-all" && req.method === "POST") {
		const { ids } = await readBody(req);
		notificationAcknowledgements.push(...ids);
		let updatedCount = 0;
		notifications = notifications.map((item) => {
			if (!ids.includes(item.id) || item.status !== "unread") return item;
			updatedCount++;
			return { ...item, status: "read" };
		});
		return send({ updatedCount });
	}
	if (path === "/api/v1/notifications" && req.method === "DELETE") {
		const clearedCount = notifications.length;
		notifications = [];
		return send({ clearedCount });
	}
	if (path.startsWith("/api/v1/notifications/") && req.method === "DELETE") {
		const notification = notifications.find((item) => item.id === path.split("/").at(-1));
		notifications = notifications.filter((item) => item !== notification);
		return send({ notification });
	}
	if (path === "/api/v1/notifications") {
		if (notificationLoadError) return send({ error: { code: "UNAVAILABLE", message: "Fixture inbox unavailable" } }, 503);
		const unread = notifications.filter((item) => item.status === "unread");
		const query = new URL(req.url, "http://host").searchParams;
		const status = query.get("status");
		const items = status === "unread" ? unread : notifications;
		const offset = Number(query.get("cursor") || 0);
		const limit = Number(query.get("limit") || 100);
		notificationPageRequests.push({status,cursor:query.get("cursor")});
		if (notificationUnreadPageError && status === "unread" && offset > 0)
			return send({ error: { code: "UNAVAILABLE", message: "Fixture unread page unavailable" } }, 503);
		return send({ notifications: items.slice(offset,offset+limit), nextCursor: offset+limit < items.length ? String(offset+limit) : undefined, unreadCount: unread.length, unresolvedCount: 0 });
	}
	return send({});
});
const wsServer = new WebSocketServer({ noServer: true });
server.on("upgrade", (req, socket, head) => {
	if (req.headers.authorization !== "Bearer aod_smoke-device") {
		socket.destroy();
		return;
	}
	wsServer.handleUpgrade(req, socket, head, (ws) => {
		ws.on("message", (raw) => {
			const frame = JSON.parse(raw.toString());
			if (frame.ch === "terminal" && frame.type === "open") {
				terminalOpened = true;
				ws.send(JSON.stringify({ ch: "terminal", type: "opened", id: frame.id }));
				ws.send(
					JSON.stringify({
						ch: "terminal",
						type: "data",
						id: frame.id,
						data: Buffer.from("ASB remote terminal ready\r\n$ ").toString("base64"),
					}),
				);
			}
			if (frame.ch === "terminal" && frame.type === "data") {
				terminalInputs.push(Buffer.from(frame.data, "base64").toString());
				ws.send(raw.toString());
			}
		});
	});
});
await new Promise((r) => server.listen(0, "127.0.0.1", r));
// A second authenticated fixture deliberately reuses project/session IDs so the
// host tree must preserve ownership even while the first host remains selected.
const hostSettingsFocus = process.env.AO_THIN_SMOKE_HOST_SETTINGS_ONLY === "1";
const hostProjectsFocus = process.env.AO_THIN_SMOKE_HOST_PROJECTS_ONLY === "1";
const hostProjectsBaseline = process.env.AO_THIN_SMOKE_HOST_PROJECTS_BASELINE === "1";
let secondProjectsEmpty = false;
const hostTreeFocus = hostSettingsFocus || hostProjectsFocus || projectPendingFocus || process.env.AO_THIN_SMOKE_HOST_TREE_ONLY === "1";
const secondRequests = [];
const secondServer = hostTreeFocus ? createServer((req, res) => {
	secondRequests.push([req.method, new URL(req.url, "http://host").pathname]);
	const end = res.end.bind(res);
	res.end = (body, ...args) => end(typeof body === "string" ? body
		.replaceAll("smoke-asb", "smoke-second")
		.replaceAll("Smoke project", "Second project")
		.replaceAll("Smoke agent", "Second agent")
		.replaceAll("Scratch artifact session", "Second general session") : body, ...args);
	if (secondProjectsEmpty && new URL(req.url, "http://host").pathname === "/api/v1/projects" && req.method === "GET" && req.headers.authorization === "Bearer aod_smoke-device") {
		res.writeHead(200, { "content-type": "application/json" });
		return res.end(JSON.stringify({ projects: [] }));
	}
	if (req.url.startsWith("/api/v1/fs/dirs") && req.headers.authorization === "Bearer aod_smoke-device") {
		res.writeHead(200, { "content-type": "application/json" });
		return res.end(JSON.stringify({ path: "/remote/second", parent: "/remote", entries: [] }));
	}
	server.emit("request", req, res);
}) : undefined;
if (secondServer) await new Promise((resolve) => secondServer.listen(0, "127.0.0.1", resolve));
const state = await mkdtemp(join(tmpdir(), "ao-thin-desktop-data-"));
let app;
let clipboardSaved=false;
const artifactFocus = process.env.AO_THIN_SMOKE_ARTIFACTS_ONLY === "1";
const progressFocus = process.env.AO_THIN_SMOKE_PROGRESS_ONLY === "1";
const harnessMenuFocus = process.env.AO_THIN_SMOKE_HARNESS_MENU_ONLY === "1";
const startupFailureFocus = process.env.AO_THIN_SMOKE_START_FAILURE_ONLY === "1";
const startupFailureBaseline = process.env.AO_THIN_SMOKE_START_FAILURE_BASELINE === "1";
const queueOriginFocus = process.env.AO_THIN_SMOKE_QUEUE_ORIGIN_ONLY === "1";
const queueOriginBaseline = process.env.AO_THIN_SMOKE_QUEUE_ORIGIN_BASELINE === "1";
if(queueOriginFocus){
 const item={id:"wq-agent-proposal",projectId:"smoke-project",laneId:"queue-lane-a",position:1024,title:"Keep the selected host after reconnect",category:"bug",draft:true,prompt:"Reconnect to the selected host and preserve the current project and task.",attachments:[],settings:queueSettingsFixture,state:"pending",phase:"pending",revision:1,cancelRequested:false,createdAt:"2026-11-27T10:00:00Z",updatedAt:"2026-11-27T10:00:00Z",raisedByAgent:{sessionId:"smoke-session",name:"Discovery agent"}};
 queueBriefs.set(item.id,item);
 queueFixture.items.push({...item,promptPreview:item.prompt,lead:item.settings.lead,taskAgentCount:0,autoReview:item.settings.autoReview,autoMerge:item.settings.autoMerge,mode:item.settings.mode});
}
const queueCompletedFocus = process.env.AO_THIN_SMOKE_QUEUE_COMPLETED_ONLY === "1";
const queueCompletedBaseline = process.env.AO_THIN_SMOKE_QUEUE_COMPLETED_BASELINE === "1";
if (queueCompletedFocus) {
 queueFixture.lanes.push({id:"queue-lane-b",projectId:"smoke-project",name:"Next up",paused:false,position:2048,createdAt:"2026-11-27T10:00:00Z"});
 for (const [index,title] of ["Fix reconnect behavior", "Improve queue cancellation"].entries()) {
  const item={id:`completed-${index}`,projectId:"smoke-project",laneId:queueCompletedBaseline?"queue-lane-a":"completed-system",position:(index+1)*1024,title,category:index?"feature":"bug",prompt:`${title}. Preserve task history and saved settings.`,settings:queueSettingsFixture,state:"completed",phase:"completed",outcome:"completed",revision:2,cancelRequested:false,leadSessionId:"smoke-session",createdAt:"2026-11-27T10:00:00Z",updatedAt:`2026-11-28T1${index}:00:00Z`,completedAt:`2026-11-28T1${index}:00:00Z`};
  queueBriefs.set(item.id,item);
  queueFixture.items.push({...item,promptPreview:item.prompt,lead:item.settings.lead,taskAgentCount:0,autoReview:false,autoMerge:false,mode:item.settings.mode});
 }
}
const workItemEditorFocus = process.env.AO_THIN_SMOKE_WORK_ITEM_EDITOR_ONLY === "1";
const queueFocus = process.env.AO_THIN_SMOKE_QUEUE_ONLY === "1";
if(queueFocus||workItemEditorFocus)Object.assign(queueSettingsFixture,{autoReview:true,autoMerge:true});
const queueDraftFocus = process.env.AO_THIN_SMOKE_QUEUE_DRAFTS_ONLY === "1";
const queueDraftBaseline = process.env.AO_THIN_SMOKE_QUEUE_DRAFTS_BASELINE === "1";
const inspectionFocus = process.env.AO_THIN_SMOKE_INSPECTION_ONLY === "1";
async function verifyCollapsedNavigation(page, app, initialWidth) {
	await page.getByRole("button", { name: "Collapse sidebar", exact: true }).click();
	const collapsed = page.getByRole("complementary", { name: "Collapsed navigation", exact: true });
	await expect(collapsed).toBeVisible();
	const railBox = await collapsed.boundingBox();
	assert.ok(railBox && railBox.width === 48);
	await expect.poll(() => page.getByRole("main").evaluate((element) => element.getBoundingClientRect().left)).toBe(56);
	const controls = await Promise.all(["Expand sidebar", "Go back", "Go forward"].map((name) => collapsed.getByRole("button", { name, exact: true }).boundingBox()));
	assert.ok(controls.every((box) => box && box.x >= railBox.x && box.x + box.width <= railBox.x + railBox.width));
	assert.ok(controls[0].y + controls[0].height <= controls[1].y && controls[1].y + controls[1].height <= controls[2].y);
	const beforeBack = page.url();
	await collapsed.getByRole("button", { name: "Go back", exact: true }).click();
	await expect(page).not.toHaveURL(beforeBack);
	await expect(collapsed.getByRole("button", { name: "Go forward", exact: true })).toBeEnabled();
	await collapsed.getByRole("button", { name: "Go forward", exact: true }).click();
	await expect(page).toHaveURL(beforeBack);
	await page.screenshot({ path: join(evidence, "collapsed-navigation.png") });
	// Expansion must start at the reserved rail width, without first removing a
	// separate 48px column and then growing a second layout placeholder from zero.
	await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].focus());
	await page.evaluate((expectedWidth) => {
		window.__thinExpansion = { samples: [], done: false };
		// Arm on the actual gesture: Playwright's actionability checks may take
		// longer than the animation window before dispatching the click.
		document.querySelector('[data-thin-collapsed-sidebar] [aria-label="Expand sidebar"]').addEventListener("click", () => {
			const started = performance.now();
			const measure = () => {
				const left = document.querySelector("main").getBoundingClientRect().left;
				window.__thinExpansion.samples.push(left);
				const elapsed = performance.now() - started;
				if (elapsed < 5000 && (elapsed < 700 || Math.abs(left - expectedWidth) >= 1)) setTimeout(measure, 16);
				else window.__thinExpansion.done = true;
			};
			measure();
		}, { once: true, capture: true });
	}, initialWidth);
	await collapsed.getByRole("button", { name: "Expand sidebar", exact: true }).click();
	await expect(collapsed).toHaveCount(0);
	await expect.poll(() => page.evaluate(() => window.__thinExpansion.done), { timeout: 10000 }).toBe(true);
	const expansion = await page.evaluate(() => window.__thinExpansion.samples);
	assert.ok(expansion.length >= 2, `Expansion was not sampled: ${expansion}`);
	assert.ok(Math.min(...expansion) >= 55, `Expansion moved backwards: ${expansion}`);
	assert.ok(Math.abs(expansion.at(-1) - initialWidth) < 1);
}
async function runSmoke() {
try {
	const env = { ...process.env, AO_DATA_DIR: state, ELECTRON_ENABLE_LOGGING: "1" };
	delete env.CHROME_DEVEL_SANDBOX;
	const launchApp = () => _electron.launch({
		executablePath,
		recordVideo: dshCompactionFocus || chatTimelineFocus || memoryManagerFocus || memoryReadFocus || workItemEditorFocus || taskActivityFocus || bulkArchive || reviewerCompactFocus || chatTimestampsFocus || taskHold || taskGroups || artifactPresentationsFocus || reviewerAdditions || messageHistoryFocus || messageIntentsFocus || messageRowsFocus || prStacksFocus || queuedMessagesFocus || reviewerInspectionFocus || navigationFocus || markdownFocus || chatImagesFocus || renderPreviewFocus || startupFailureFocus || chatLinksFocus ? { dir: evidence, size: { width: 1600, height: 1000 } } : undefined,
		chromiumSandbox: true, // Playwright otherwise adds --no-sandbox on Linux.
		// Fixture credentials are disposable. Avoid a desktop keyring prompt during
		// automation; the real launcher retains the OS credential-store default.
		// Native focus/geometry assertions need Xwayland: Wayland deliberately
		// refuses programmatic activation without a user's compositor gesture.
		// This changes only the fixture launch, never the product's focus guards.
		args: [frontend, ...(process.platform === "linux" ? ["--password-store=basic", "--ozone-platform=x11"] : [])],
		env,
		timeout: 30000,
		...(notificationsFocus || notificationsReviewFocus || notificationsRecoveryFocus
			? { recordVideo: { dir: evidence, size: { width: 1600, height: 1000 } } }
			: {}),
	});
	app = await launchApp();
	let page = await app.firstWindow();
	// The global inbox belongs to the visible sidebar; its accessible name adds
	// unread/attention state. Keep the locator stable and assert that state below.
	const notificationTrigger = () => page.getByRole("complementary", { name: /^(Navigation|Collapsed navigation)$/ })
		.getByRole("button", { name: /^Notifications(?:,|$)/ });
	const hostSections = ["Project defaults", "Work item defaults", "Session defaults", "Harnesses"];
	const selectHostSection = async (name, host = "ASB smoke") => {
		const dialog = page.getByRole("dialog").filter({ hasText: "Host settings" });
		const section = dialog.getByRole("button", { name, exact: true });
		await section.click();
		await expect(section).toHaveAttribute("aria-current", "page");
		await expect(dialog).toHaveAccessibleName(`${name}· ${host}`);
	};
	const openHostPanel = async (name, host = "ASB smoke") => {
		await page.getByRole("complementary", { name: "Navigation", exact: true })
			.getByRole("button", { name: `Host settings for ${host}`, exact: true }).click();
		const section = hostSections.includes(name);
		await page.getByRole("menuitem", { name: section ? "Host settings" : name, exact: true }).click();
		await expect(page.getByRole("menu")).toHaveCount(0);
		if (section) await selectHostSection(name, host);
	};
	const openSettings = async (section = "Appearance") => {
		await expect(page.locator('[role="menu"]')).toHaveCount(0);
		if (!await page.getByRole("dialog", { name: /^(Appearance|Remote hosts)$/ }).count())
			await page.getByRole("button", { name: "Settings", exact: true }).click();
		await page.getByRole("dialog").getByRole("button", { name: section, exact: true }).click();
		await expect(page.getByRole("dialog", { name: section, exact: true })).toBeVisible();
	};
	const closeSettings = async () => {
		await page.getByRole("dialog").getByRole("button", { name: "Close settings", exact: true }).click();
		await expect(page.locator('[role="dialog"]')).toHaveCount(0);
	};
	const checkEmptyHostSetupNavigation = async () => {
		if (await page.getByRole("dialog", { name: "Remote hosts", exact: true }).count()) await closeSettings();
		await expect(page.getByRole("heading", { name: "Connect to a remote host", exact: true })).toBeVisible();
		await openSettings();
		await page.screenshot({ path: join(evidence, "empty-host-appearance.png") });
		if (daemonUpdates && !blockerFocus && process.env.AO_THIN_SMOKE_DAEMON_UPDATE_BASELINE !== "1") {
			await openSettings("Client updates");
			await expect(page.getByText(/Unmanaged installation/)).toBeVisible();
			await expect(page.getByRole("button", { name: "Check for updates now" })).toBeDisabled();
			await page.screenshot({ path: join(evidence, "client-settings-after.png") });
			// Exercise the live Settings subscription with fixture events only.
			// The test package stays unmanaged and never contacts GitHub.
			const report = status => app.evaluate(({ BrowserWindow }, value) => {
				BrowserWindow.getAllWindows()[0].webContents.send("thin:update:statusChanged", value);
			}, { mode: "managed", installedTag: "v0.1.1", ...status });
			await report({ error: "login", nextCheckAt: Date.now() + 60_000 });
			await expect(page.getByText(/gh auth login/)).toBeVisible();
			await page.screenshot({ path: join(evidence, "client-login-after.png") });
			await report({ checking: true });
			await expect(page.getByText("Checking for updates…")).toBeVisible();
			await page.screenshot({ path: join(evidence, "client-checking-after.png") });
			await report({ checkedAt: Date.now(), nextCheckAt: Date.now() + 1_800_000, offeredTag: "v0.1.2" });
			await expect(page.getByText(/Available v0.1.2/)).toBeVisible();
			await page.screenshot({ path: join(evidence, "client-available-after.png") });
		}
		await page.getByRole("dialog").getByRole("button", { name: "Remote hosts", exact: true }).click();
		await expect(page.getByRole("dialog", { name: "Remote hosts", exact: true })).toBeVisible();
		await expect(page.getByRole("textbox", { name: "Name", exact: true })).toHaveCount(0);
		await expect(page.getByRole("button", { name: "Add host", exact: true })).toBeVisible();
	};
	const pairHost = async (name, port) => {
		const add = page.getByRole("dialog", { name: "Remote hosts", exact: true }).getByRole("button", { name: "Add host", exact: true });
		await add.click();
		const editor = page.getByRole("dialog", { name: "Add remote host", exact: true });
		await expect(editor.getByLabel("Name", { exact: true })).toBeFocused();
		await editor.getByLabel("Name", { exact: true }).fill(name);
		await editor.getByLabel("Address", { exact: true }).fill(`http://127.0.0.1:${port}`);
		await editor.getByLabel("Pairing code or password", { exact: true }).fill("smoke-code");
		await editor.getByRole("button", { name: "Add host", exact: true }).click();
		await expect(add).toBeFocused();
	};
	const forgetFirstHost = async (remaining) => {
		const settings = page.getByRole("dialog", { name: "Remote hosts", exact: true });
		const actions = settings.getByRole("button", { name: /^Actions for / });
		await actions.first().click();
		page.once("dialog", (dialog) => dialog.accept());
		await page.getByRole("menuitem", { name: "Forget host", exact: true }).click();
		await expect(actions).toHaveCount(remaining);
	};
	const sandbox = await app.evaluate(({ BrowserWindow }) => {
		const contents = BrowserWindow.getAllWindows()[0].webContents;
		// The fixture can be covered while the owner uses their desktop. Keep
		// animation sampling active; this changes only the disposable test window.
		contents.setBackgroundThrottling(false);
		return {
			argv: process.argv,
			rendererPid: contents.getOSProcessId(),
			enabled: contents.getLastWebPreferences().sandbox,
		};
	});
	assert.equal(sandbox.enabled, true);
	assert.equal(sandbox.argv.includes("--no-sandbox"), false);
	if (process.platform === "linux") {
		const status = await readFile(`/proc/${sandbox.rendererPid}/status`, "utf8");
		assert.match(status, /^NoNewPrivs:\s+1$/m);
		assert.match(status, /^Seccomp:\s+2$/m);
		const pids = status
			.match(/^NSpid:\s+(.+)$/m)?.[1]
			.trim()
			.split(/\s+/);
		assert.ok(pids?.length > 1, "The renderer must have its own PID namespace");
	}
	const errors = [];
	const watchErrors = (page) => {
		page.on("pageerror", (e) => errors.push(e.message));
		page.on("console", (m) => {
			if (
				m.type() === "error" &&
				!m.text().includes("ERR_BLOCKED_BY_CLIENT") &&
				!m.text().includes("ERR_INCOMPLETE_CHUNKED_ENCODING")
			)
				console.log("renderer-error:", m.text().slice(0, 400));
		});
	};
	watchErrors(page);
	await expect(page.getByRole("heading", { name: "Connect to a remote host", exact: true })).toBeVisible({ timeout: 30000 });
	await page.screenshot({ path: join(evidence, "empty-host-settings.png") });
	await page.getByRole("button", { name: "Add remote host", exact: true }).click();
	await expect(page.getByRole("dialog", { name: "Add remote host", exact: true })).toBeVisible();
	await expect(page.getByLabel("Name", { exact: true })).toBeFocused();
	await expect(page).toHaveTitle("Agent Orchestrator");
	assert.equal(await app.evaluate(({ app }) => app.getName()), "Agent Orchestrator");
	await expect(page.locator("[data-sidebar-brand] img")).toBeVisible();
	await expect(page.locator("[data-sidebar-brand]")).toHaveText("Agent Orchestrator");
	if (process.platform === "darwin") {
		await expect(page.locator("html")).not.toHaveAttribute("data-window-translucent", "true");
		const label = page.locator("[data-brand-label]");
		await expect(label).toBeVisible();
		await page.evaluate(() => document.fonts.ready);
		await expect.poll(() => label.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
	}
	await page.screenshot({ path: join(evidence, "empty.png") });
	assert.deepEqual(
		await page.evaluate(() => ({
			node: typeof window.require,
			daemon: typeof window.ao.daemon,
			cloud: typeof window.ao.cloud,
			telemetry: typeof window.ao.telemetry,
		})),
		{ node: "undefined", daemon: "undefined", cloud: "undefined", telemetry: "undefined" },
	);
	await page.keyboard.press("Escape");
	await expect(page.getByRole("button", { name: "Add remote host", exact: true })).toBeFocused();
	await checkEmptyHostSetupNavigation();
	await pairHost("ASB smoke", server.address().port);
	await closeSettings();
	if (daemonUpdates) {
		const baseline = process.env.AO_THIN_SMOKE_DAEMON_UPDATE_BASELINE === "1";
		const capture = name => page.screenshot({ path: join(evidence, `daemon-${name}-${baseline ? "before" : "after"}.png`) });
		await expect(page.getByRole("button", { name: "Host settings for ASB smoke" })).toBeVisible();
		if (blockerFocus) {
			const manage = page.getByRole("button", { name: "Manage", exact: true });
			await expect(manage).toBeVisible();
			await capture("waiting");
			if (!baseline) {
				const notice = page.getByRole("status").filter({ has: manage });
				await expect(notice).toContainText("v2.0.0 has waited 30 min");
				await notice.getByRole("button", { name: "Update now" }).click();
				const confirmation = page.getByRole("dialog", { name: "Update now on ASB smoke?" });
				await confirmation.getByRole("button", { name: "Cancel" }).click();
				await notice.getByRole("button", { name: "Keep waiting" }).click();
				await expect(manage).toHaveCount(0);
				assert.equal(daemonUpdates.requestId, "manual");
				await capture("kept-waiting");
				await openSettings("Remote hosts");
			} else await manage.click();
			const dialog = page.getByRole("dialog", { name: "Remote hosts" });
			await expect(dialog).toContainText("Review in progress");
			await dialog.evaluate(element => Promise.all(element.getAnimations().map(animation => animation.finished)));
			await capture("blockers");
			if (!baseline) {
				await dialog.getByText(/Queue attention/).click();
				await expect(dialog.getByText(/Turn turn-6/)).toBeVisible();
				await capture("expanded");
				daemonUpdates.blockers = [];
				await dialog.getByRole("button", { name: "Refresh status" }).click();
				await expect(dialog).toContainText("No blockers found");
				await capture("retry");
				const force = dialog.getByRole("button", { name: "Update now", exact: true });
				await force.click();
				const confirm = page.getByRole("dialog", { name: "Update now on ASB smoke?" });
				await expect(confirm).toContainText("v2.0.0");
				await confirm.evaluate(element => Promise.all(element.getAnimations().map(animation => animation.finished)));
				await capture("confirmation");
				await confirm.getByRole("button", { name: "Cancel" }).click();
				assert.equal(daemonUpdates.requestId, "manual");
				await force.click();
				await confirm.getByRole("button", { name: "Update now" }).click();
				await expect(dialog).toContainText("without waiting for idle");
				assert.equal(daemonUpdates.autoUpdateWhenIdle, false);
				await capture("forced");
			}
			assert.deepEqual(errors, []);
			console.log(JSON.stringify({ scope: "daemon blockers", baseline, evidence, osSandbox: sandbox.enabled }));
			return;
		}
		if (!baseline) await expect(page.getByRole("status").filter({ hasText: "ASB smoke · Daemon v2.0.0 available" })).toBeVisible();
		await capture("notice");
		if (baseline) await openSettings("Remote hosts");
		else await page.getByRole("button", { name: "Manage", exact: true }).click();
		const dialog = page.getByRole("dialog", { name: "Remote hosts" });
		await expect(dialog).toBeVisible();
		await dialog.evaluate(element => Promise.all(element.getAnimations().map(animation => animation.finished)));
		await capture("settings");
		if (!baseline) {
			const check = dialog.getByRole("button", { name: "Check for updates now" });
			await check.click();
			await expect(dialog).toContainText("Checking for updates on the daemon host");
			await expect(check).toBeDisabled();
			await capture("checking");
			assert.equal(daemonUpdates.autoUpdateWhenIdle, true);
			assert.equal(daemonUpdates.phase, "idle");
			Object.assign(daemonUpdates, { checkState: "idle", checkedAt: Date.now(), nextCheckAt: Date.now() + 1_800_000 });
			await dialog.getByRole("button", { name: "Refresh" }).click();
			await expect(check).toBeEnabled();
			const policy = dialog.getByRole("switch", { name: "Auto-update when idle" });
			const manage = page.getByRole("button", { name: "Manage", exact: true });
			await policy.click();
			await dialog.getByRole("button", { name: "Refresh" }).click();
			await expect(dialog).toContainText("Request to disable auto-update unconfirmed");
			await closeSettings();
			await expect(page.getByText(/Use the switch in Manage to retry/)).toBeVisible();
			await expect(page.getByRole("button", { name: "Update when idle" })).toHaveCount(0);
			await capture("policy-retry");
			await manage.click();
			await policy.click();
			await expect(policy).not.toBeChecked();
			await dialog.getByRole("button", { name: "Update when idle" }).click();
			await expect(dialog).toContainText("Request rejected");
			await closeSettings();
			await expect(page.getByText(/Daemon v2.1.0 available.*Request rejected/)).toBeVisible();
			await capture("conflict");
			await page.getByRole("button", { name: "Update when idle" }).click();
			await manage.click();
			await expect(dialog).toContainText("Preparing to install");
			await capture("pending");
			await closeSettings();
			await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
			const composer = page.getByRole("combobox", { name: "Message the agent" });
			await composer.fill("Unsent restart draft");
			const transcript = page.getByRole("log", { name: "Conversation", exact: true });
			await expect.poll(() => transcript.evaluate(element => element.scrollHeight - element.clientHeight)).toBeGreaterThan(500);
			await transcript.evaluate(element => { element.scrollTop = 250; });
			Object.assign(daemonUpdates, { phase: "switching" });
			await expect(page.getByText(/Restart requested for v2/)).toBeVisible();
			await capture("switching");
			daemonRestarting = true;
			await page.evaluate(() => window.dispatchEvent(new Event("online")));
			await expect(page.getByText(/Reconnecting after requested restart/)).toBeVisible({ timeout: 25000 });
			await expect(page.getByTestId("host-offline")).toHaveCount(0);
			await capture("reconnect");
			Object.assign(daemonUpdates, { phase: "idle", installedTag: "v2.1.0", offeredTag: "",
				lastTag: "v2.1.0", lastResult: "ready", finishedAt: Date.now() });
			daemonRestarting = false;
			await page.evaluate(() => window.dispatchEvent(new Event("online")));
			await expect(page.getByText(/Verified daemon v2.1.0 is running/)).toBeVisible({ timeout: 25000 });
			await expect(composer).toContainText("Unsent restart draft");
			await expect.poll(() => transcript.evaluate(element => element.scrollTop)).toBe(250);
			assert.ok(page.url().endsWith("/session/smoke-session"));
			await openSettings("Remote hosts");
			await expect(dialog).toContainText("Verified daemon v2.1.0 is running");
			await capture("verified");
			await policy.click();
			await expect(dialog).toContainText("Busy terminal");
			await capture("automatic");
		}
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "daemon updates", baseline, evidence, osSandbox: sandbox.enabled }));
		return;
	}
 if (inspectionFocus) {
  await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
  await verifyInspection();
  return;
 }
	const pairSecondHost = async () => {
		await openSettings("Remote hosts");
		await pairHost("Second host", secondServer.address().port);
		await closeSettings();
	};
	if (hostSettingsFocus) {
		await pairSecondHost();
		await page.getByRole("button", { name: "Board in Smoke project on ASB smoke", exact: true }).click();
		const toggle = page.getByRole("button", { name: "Toggle Second host", exact: true });
		await toggle.click();
		await page.getByRole("button", { name: "Host settings for Second host", exact: true }).click();
		await page.screenshot({ path: join(evidence, "host-settings-menu.png") });
		await page.getByRole("menuitem", { name: "Host settings", exact: true }).click();
		await expect(page.getByRole("dialog", { name: /Project defaults.*Second host/ })).toBeVisible();
		for (const section of hostSections) {
			await selectHostSection(section, "Second host");
			const body = page.locator(".settings-dialog-body");
			await expect(body).toHaveJSProperty("scrollTop", 0);
			if (section === "Harnesses") await expect(body.getByText("Show all harnesses")).toBeVisible();
			else await expect(body.getByText(/Second host/)).toBeVisible();
			await page.screenshot({ path: join(evidence, `host-${section}.png`) });
			if (section === "Work item defaults") {
				await body.getByRole("combobox", { name: "Lead interface" }).selectOption("tui");
			}
			if (section === "Session defaults") {
				await expect.poll(() => page.evaluate(() =>
					JSON.parse(localStorage.getItem("ao.thin.work-item-defaults.smoke-second"))?.mode,
				)).toBe("tui");
				assert.equal(await page.evaluate(() => localStorage.getItem("ao.thin.work-item-defaults.smoke-asb")), null);
			}
			await body.evaluate(node => { node.scrollTop = node.scrollHeight; });
		}
		await closeSettings();
		await expect(toggle).toHaveAttribute("aria-expanded", "false");
		await expect(page).toHaveURL(/host\/smoke-asb\/project\/smoke-project/);
		await openHostPanel("Archive", "Second host");
		await expect(page.getByText("Archived work on Second host.", { exact: true })).toBeVisible();
		await page.getByRole("button", { name: "Back to sessions", exact: true }).click();
		assert.ok(secondRequests.some(([, path]) => path === "/api/v1/projects/archived"));
		assert.ok(secondRequests.some(([, path]) => path === "/api/v1/agents/readiness"));
		await openSettings("Remote hosts");
		for (const remaining of [1, 0]) await forgetFirstHost(remaining);
		await checkEmptyHostSetupNavigation();
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "host settings dialog", ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
 if(memoryManagerFocus){await verifyMemoryManager({page,app,expect,evidence,openHostPanel,closeSettings,fixture:memoryManagement,projectConfig:()=>projectConfig});assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"memory management",ok:true,osSandbox:sandbox.enabled,evidence,errors}));return;}
 if (promptGuidanceFocus) {
  await verifyPromptGuidance({page,app,expect,evidence,openHostPanel,closeSettings,baseline:process.env.AO_THIN_SMOKE_PROMPT_GUIDANCE_BASELINE==="1",hostGuidance:()=>promptGuidance,projectConfig:()=>projectConfig,launches});
  assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"prompt guidance",ok:true,osSandbox:sandbox.enabled,evidence,errors}));return;
 }
 if(agentMemoryFocus){await verifyAgentMemories({page,app,expect,evidence,openHostPanel,closeSettings,baseline:process.env.AO_THIN_SMOKE_AGENT_MEMORIES_BASELINE==="1",projectConfig:()=>projectConfig,queueBriefs,launches});assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"agent memories",ok:true,osSandbox:sandbox.enabled,evidence,errors}));return;}
 if(memoryFocus){await verifyMemories({page,app,expect,evidence,openHostPanel,closeSettings,baseline:process.env.AO_THIN_SMOKE_MEMORIES_BASELINE==="1",projectConfig:()=>projectConfig,queueBriefs,launches});assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"memories",ok:true,osSandbox:sandbox.enabled,evidence,errors}));return;}
 if (workItemEditorFocus) {
  await verifyWorkItemEditor({page,app,expect,evidence,queueFixture,queueBriefs,baseline:process.env.AO_THIN_SMOKE_WORK_ITEM_EDITOR_BASELINE === "1"});
  assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"work item editor",ok:true,osSandbox:sandbox.enabled,noAgentStarted:true,evidence,errors}));return;
 }
 if (taskActivityFocus) {
  await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
  const row = page.getByRole("complementary").getByRole("button", { name: "Smoke agent", exact: true });
  const child = page.getByRole("tab", { name: "Cross check", exact: true });
  await expect(child.getByLabel("Agent working")).toBeVisible();
  await expect(row.locator("[data-session-spinner]")).toHaveCount(taskActivityBaseline ? 0 : 1);
  await expect(page.getByRole("complementary").locator("[data-session-spinner]")).toHaveCount(taskActivityBaseline ? 0 : 1);
  await page.screenshot({ path: join(evidence, `task-activity-${taskActivityBaseline ? "before" : "after"}.png`) });
  if (!taskActivityBaseline) {
   taskAgents[0].activity = { state: "idle" };
   await expect(child.getByLabel("Agent working")).toHaveCount(0);
   await expect(row.locator("[data-session-spinner]")).toHaveCount(0, { timeout: 25000 });
   await expect(row.locator("[data-session-status]")).toHaveClass(/rounded-full/);
   await page.screenshot({ path: join(evidence, "task-activity-idle.png") });
  }
  assert.deepEqual(errors, []);
  console.log(JSON.stringify({ scope: "Task agent sidebar activity", baseline: taskActivityBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
  return;
 }
 if(queueDependenciesFocus){
  await page.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
  await expect(page.getByRole("heading",{name:/Work queue/})).toBeVisible();
  if(!queueDependenciesBaseline){
   await expect(page.getByText("Waiting for dependencies",{exact:true})).toBeVisible();
   await expect(page.getByText(/Add the reporting API \(Pending\)/)).toBeVisible();
   await expect(page.getByText(/Build the dashboard \(Pending\)/)).toBeVisible();
  }
  await page.screenshot({path:join(evidence,`queue-dependencies-board-${queueDependenciesBaseline?"before":"after"}.png`)});
  await page.getByRole("button",{name:/Build the dashboard Build the dashboard/}).click();
  const editor=page.getByRole("dialog",{name:"Work item",exact:true});
  await expect(editor).toBeVisible();
  if(!queueDependenciesBaseline){
   await expect(editor.getByText("Add the reporting API · Pending")).toBeVisible();
   await editor.getByRole("combobox",{name:"Add dependency"}).selectOption("ready");
   await expect(editor.getByText("Fix the help text · Pending")).toBeVisible();
   await editor.getByRole("button",{name:"Remove dependency Fix the help text"}).click();
  }
  await page.screenshot({path:join(evidence,`queue-dependencies-editor-${queueDependenciesBaseline?"before":"after"}.png`)});
  await editor.getByRole("button",{name:"Cancel",exact:true}).click();
  await page.getByRole("button",{name:/Add the reporting API Add the reporting API/}).click();
  await expect(page.getByRole("dialog",{name:"Work item",exact:true})).toBeVisible();
  if(!queueDependenciesBaseline)await expect(page.getByRole("dialog").getByText(/Build the dashboard \(Pending\)/)).toBeVisible();
  await page.screenshot({path:join(evidence,`queue-dependencies-reverse-${queueDependenciesBaseline?"before":"after"}.png`)});
  assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"work queue dependencies",baseline:queueDependenciesBaseline,ok:true,osSandbox:sandbox.enabled,evidence,errors}));return;
 }
 if(conversationTransfer){
  await page.evaluate(()=>{window.location.hash="/host/smoke-asb/session/smoke-session";});
  await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1200,900));
  await page.getByRole("button",{name:"Agent, model and reasoning effort for the next message",exact:true}).click();
  await page.getByRole("menuitem",{name:/^Agent Claude Code$/}).hover();
  await page.getByRole("menuitemradio",{name:"DeepSeek",exact:true}).click();
  await page.keyboard.press("Escape");
  const defaultTransfer = transferBaseline ? "Summarized handoff" : "Full retained history";
  await expect(page.getByRole("radio",{name:defaultTransfer,exact:true})).toBeChecked();
  await page.screenshot({path:join(evidence,`transfer-${transferBaseline?"before":"after"}.png`)});
  if(!transferBaseline){
   await page.getByRole("radio",{name:"Summarized handoff",exact:true}).check();
   await expect(page.getByText("Automatic compaction remains off",{exact:false})).toBeVisible();
   await page.screenshot({path:join(evidence,"transfer-summarized.png")});
  }
  assert.deepEqual(errors,[]);
  console.log(JSON.stringify({scope:"Claude to DSH transfer choice",baseline:transferBaseline,evidence,sandbox:sandbox.enabled,errors}));return;
 }
 if(deepseekQueue){
  await page.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
  await page.getByRole("button",{name:"Work item",exact:true}).click();
  const editor=page.getByRole("dialog",{name:"New work item"});
  await editor.getByRole("textbox",{name:"Work item title"}).fill("Review fixture target");
  await editor.getByRole("textbox",{name:"Work item prompt"}).fill("Review this disposable fixture target");
  await editor.getByRole("button",{name:"Reviewer harness",exact:true}).click();
  await page.getByRole("menuitem",{name:"DeepSeek",exact:true}).click();
  await expect(editor.getByRole("button",{name:"Reviewer approval",exact:true})).toHaveText(deepseekQueueBaseline?"Auto":"Read-only (default)");
  await editor.getByRole("button",{name:"Reviewer approval",exact:true}).scrollIntoViewIfNeeded();
  await page.screenshot({path:join(evidence,`deepseek-queue-${deepseekQueueBaseline?"before":"after"}.png`)});
  await expect(editor.getByRole("button",{name:"Add to queue",exact:true})).toBeEnabled();
  await editor.getByRole("button",{name:"Add to queue",exact:true}).click();
  await expect.poll(()=>queueBriefs.size).toBe(1);
  const saved=[...queueBriefs.values()][0].settings.reviewer;
  assert.equal(saved.harness,"deepseek-harness");
  assert.equal(saved.agentConfig.permissions,deepseekQueueBaseline?"auto":undefined);
  assert.deepEqual(errors,[]);
  console.log(JSON.stringify({scope:"DeepSeek primary queue reviewer",baseline:deepseekQueueBaseline,saved,osSandbox:sandbox.enabled,evidence,errors}));return;
 }
    if (taskGroups) {
      await verifyTaskGroups({app,page,expect,evidence,groupNavigation:groupNavigation ? taskGroups : undefined,baseline:process.env.AO_THIN_SMOKE_TASK_GROUPS_BASELINE==="1"});
      assert.deepEqual(errors,[]);
      console.log(JSON.stringify({scope:"task groups",evidence,sandbox:sandbox.enabled,errors}));
      return;
    }
    if(taskHold){
      await verifyTaskHold({page,expect,evidence,requests,baseline:process.env.AO_THIN_SMOKE_TASK_HOLD_BASELINE==="1"});
      assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"task hold",evidence,sandbox:sandbox.enabled,errors}));return;
    }
    if(bulkArchive){
      await verifyBulkArchive({page,expect,evidence,fixture:bulkArchive,baseline:process.env.AO_THIN_SMOKE_BULK_ARCHIVE_BASELINE==="1"});
      assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"bulk archive",evidence,sandbox:sandbox.enabled,errors}));return;
    }
    if(taskPresentation){
      await verifyTaskPresentation({page,expect,evidence,fixture:taskPresentation,requests,baseline:process.env.AO_THIN_SMOKE_TASK_PRESENTATION_BASELINE==="1"});
      assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"task presentation",evidence,sandbox:sandbox.enabled,errors}));return;
    }
    if (artifactPresentationsFocus) {
        await verifyArtifactPresentations({ page, app, expect, evidence, baseline: process.env.AO_THIN_SMOKE_ARTIFACT_PRESENTATIONS_BASELINE === "1", requests });
        assert.deepEqual(errors, []);
        console.log(JSON.stringify({ scope: "contextual artifact presentations", evidence, sandbox: sandbox.enabled, errors }));
        return;
    }
    if (artifactReferencesFocus) {
        await verifyArtifactReferences({ page, app, expect, evidence, baseline: process.env.AO_THIN_SMOKE_ARTIFACT_REFERENCES_BASELINE === "1", requests });
        assert.deepEqual(errors, []);
        console.log(JSON.stringify({ scope: "canonical artifact references", evidence, sandbox: sandbox.enabled, errors }));
        return;
    }
    if (process.env.AO_THIN_SMOKE_ARTIFACT_DOWNLOADS_ONLY === "1") {
        showLibraryFixture = true;
        await verifyArtifactDownloads({ page, app, expect, evidence, baseline: process.env.AO_THIN_SMOKE_ARTIFACT_DOWNLOADS_BASELINE === "1", artifactText });
        assert.deepEqual(errors, []);
        console.log(JSON.stringify({ scope: "artifact downloads", evidence, sandbox: sandbox.enabled, errors }));
        return;
    }
    if(process.env.AO_THIN_SMOKE_TASK_WORKFLOWS_ONLY==="1"){
      await verifyTaskWorkflows({page,expect,evidence,launches,baseline:process.env.AO_THIN_SMOKE_TASK_WORKFLOWS_BASELINE==="1"});
      assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"task workflows",evidence,sandbox:sandbox.enabled,errors}));return;
    }
    if(process.env.AO_THIN_SMOKE_TASK_AUTO_MERGE_ONLY==="1"){
      await verifyTaskAutoMerge({page,expect,evidence,baseline:process.env.AO_THIN_SMOKE_TASK_AUTO_MERGE_BASELINE==="1"});
      assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"task daemon Auto Merge",evidence,sandbox:sandbox.enabled,errors}));return;
    }
    if (chatCostLimit) {
      await verifyChatCostLimit({page, expect, evidence, baseline:process.env.AO_THIN_SMOKE_CHAT_COST_BASELINE==="1"});
      assert.deepEqual(errors, []);
      console.log(JSON.stringify({scope:"chat cost limit", evidence, sandbox:sandbox.enabled, errors}));
      return;
    }
    if(process.env.AO_THIN_SMOKE_TASK_COST_ONLY==="1"){
      await verifyTaskCosts({page,expect,evidence,openHostPanel,baseline:process.env.AO_THIN_SMOKE_TASK_COST_BASELINE==="1"});
      assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"task costs",evidence,sandbox:sandbox.enabled,errors}));return;
    }
    if (reviewerSettingsFocus) {
        await page.evaluate(()=>{window.location.hash="/host/smoke-asb/project/smoke-project/session/smoke-session";});
        await expect(page.getByRole("combobox",{name:"Message the agent",exact:true})).toBeVisible();
        const openInspector=page.getByRole("button",{name:"Open inspector panel",exact:true});
        if(await openInspector.count()) await openInspector.click();
        const reviews=page.getByRole("tab",{name:"Reviews",exact:true});
        if(reviewerSettingsBaseline && !reviewerSettingsRunning) await expect(reviews).toHaveCount(0);
        else {
            await reviews.click();
            if(reviewerSettingsBaseline) await expect(page.getByRole("button",{name:"Select reviewer agent",exact:true})).toBeDisabled();
            else {
                await expect(page.getByRole("button",{name:"Main reviewer harness and model",exact:true})).toBeEnabled();
                await expect(page.getByRole("button",{name:"Skip supporting reviewer 1",exact:true})).toBeEnabled();
                await expect(page.getByRole("button",{name:/Skip.*main/i})).toHaveCount(0);
            }
        }
        const phase=reviewerSettingsRunning?"running":"before-pr";
        await page.screenshot({path:join(evidence,`reviewer-settings-${phase}-${reviewerSettingsBaseline?"before":"after"}.png`)});
        if(!reviewerSettingsBaseline) {
            await page.getByRole("button",{name:"Skip supporting reviewer 1",exact:true}).click();
            await expect(page.getByText("Supporting reviewer 1 · skipped",{exact:true})).toBeVisible();
            assert.equal(taskReviewerSettings.reviewers[1].disabled,true);
            await page.screenshot({path:join(evidence,`reviewer-settings-${phase}-skipped.png`)});
            await page.getByRole("button",{name:"Require supporting reviewer 1",exact:true}).click();
            await expect(page.getByRole("button",{name:"Skip supporting reviewer 1",exact:true})).toBeEnabled();
        }
        if (reviewerAdditions) {
            await expect(page.getByRole("button", {name:"Main reviewer approval",exact:true})).toHaveText("Read-only (default)");
            const add = page.getByRole("button", {name:"Add reviewer",exact:true});
            await add.click();
            await expect(page.getByRole("button", {name:"New reviewer approval",exact:true})).toHaveText("Read-only (default)");
            await page.getByRole("button", {name:"New reviewer harness and model",exact:true}).click();
            await page.getByRole("menuitem", {name:/^Agent/}).hover();
            if (deepseekReviewer) {
                await expect(page.getByRole("menuitemradio", {name:"DeepSeek",exact:true})).toHaveCount(deepseekBaseline ? 0 : 1);
                await page.screenshot({path:join(evidence,`deepseek-selector-${deepseekBaseline?"before":"after"}.png`)});
                if (deepseekBaseline) { console.log(JSON.stringify({scope:"DeepSeek reviewer baseline",evidence,osSandbox:sandbox.enabled})); return; }
            }
            await page.getByRole("menuitemradio", {name:deepseekReviewer?"DeepSeek":"OpenCode 2",exact:true}).click();
            await page.getByRole("menuitem", {name:/^Model/}).click();
            await page.getByRole("menuitemradio", {name:"Fixture alternate",exact:true}).click();
            await page.getByRole("menuitem", {name:/^Effort/}).click();
            await page.getByRole("menuitemradio", {name:"High",exact:true}).click();
            await page.keyboard.press("Escape");
            await page.getByRole("button", {name:"New reviewer approval",exact:true}).click();
            await page.getByRole("menuitem", {name:"Accept edits",exact:true}).press("Enter");
            await page.screenshot({path:join(evidence,`reviewer-addition-${phase}-draft.png`)});
            await add.click();
            await expect(page.getByRole("button", {name:"Supporting reviewer 2 harness and model",exact:true})).toBeVisible();
            assert.equal(taskReviewerSettings.reviewers.length,3);
            assert.deepEqual(taskReviewerSettings.reviewers[2].agentConfig,{model:"fixture-alternate",mode:"",effort:"high",permissions:"accept-edits"});
            assert.equal(taskReviewerSettings.reviewers[2].harness,deepseekReviewer?"deepseek-harness":"opencode-v2");
            assert.equal(new Set(taskReviewerSettings.reviewers.map(r=>r.id)).size,3);
            await page.screenshot({path:join(evidence,`reviewer-addition-${phase}-saved.png`)});
            await page.getByRole("button", {name:"Supporting reviewer 2 approval",exact:true}).click();
            await page.getByRole("menuitem", {name:"Read-only (default)",exact:true}).press("Enter");
            await expect(page.getByRole("button", {name:"Supporting reviewer 2 approval",exact:true})).toHaveText("Read-only (default)");
            assert.equal(taskReviewerSettings.reviewers[2].agentConfig.permissions,"default");
            await page.screenshot({path:join(evidence,`reviewer-default-${phase}.png`)});
            await page.getByRole("button", {name:"Supporting reviewer 2 harness and model",exact:true}).click();
            await page.getByRole("menuitem", {name:/^Agent/}).hover();
            await page.getByRole("menuitemradio", {name:"Claude Code",exact:true}).click();
            await expect(page.getByLabel("Supporting reviewer 2 approval",{exact:true})).toHaveText("Fixed reviewer policy");
            await expect(page.getByRole("button", {name:"Supporting reviewer 2 approval",exact:true})).toHaveCount(0);
            assert.equal(taskReviewerSettings.reviewers[2].harness,"claude-code");
            assert.deepEqual(taskReviewerSettings.reviewers[2].agentConfig,{});
            await page.screenshot({path:join(evidence,`reviewer-fixed-${phase}.png`)});
        }
        assert.equal(errors.filter(error=>/TypeError|ReferenceError/.test(error)).length,0,errors.join("\n"));
        console.log(JSON.stringify({scope:"task reviewer settings",phase,baseline:reviewerSettingsBaseline,osSandbox:sandbox.enabled,evidence}));
        return;
    }
	if (prStacksFocus) {
		const verifyOrder = async (scope) => {
			const lists = scope.getByRole("list", { name: "Stack #7 merge order", exact: true });
			await expect(lists).toHaveCount(2);
			assert.deepEqual(await lists.nth(0).getByRole("listitem").evaluateAll((items) => items.map((item) => item.querySelector("a,button").textContent.trim().match(/^#\d+/)[0])), ["#12", "#7", "#3", "#20"]);
			assert.deepEqual(await lists.nth(1).getByRole("listitem").evaluateAll((items) => items.map((item) => item.querySelector("a,button").textContent.trim().match(/^#\d+/)[0])), ["#40", "#41"]);
			await expect(scope.getByRole("list", { name: "Other pull requests" }).getByText("#90", { exact: true })).toBeVisible();
			await expect(scope.getByRole("list", { name: "Other pull requests" }).getByText("#91", { exact: true })).toBeVisible();
		};
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project"; });
		const card = page.getByTestId("board-session-card").filter({ has: page.getByRole("button", { name: "Smoke agent", exact: true }) });
		await expect(card).toBeVisible();
		if (!prStacksBaseline) await verifyOrder(card);
		assert.equal(await card.getByText("#90", { exact: true }).evaluate((node) => node.closest("a")?.href), "https://github.com/fixture/repo/pull/90", "Tracked API URLs open their browser page");
		await expect(card.getByRole("link", { name: prStacksBaseline ? "2 comments on PR #20" : "Comments on PR #20: 2", exact: true })).toBeVisible();
		await expect(card.getByRole("link", { name: prStacksBaseline ? "3 comments on PR #90" : "Comments on PR #90: 3", exact: true })).toBeVisible();
		await expect(card.getByText("A", { exact: true })).toBeVisible();
		await expect(card.getByText("L", { exact: true })).toBeVisible();
		if (!prStacksBaseline) assert.equal(requests.filter(([method, path]) => method === "GET" && /^\/api\/v1\/prs\/\d+\/stack$/.test(path)).length, 3, "Two stacks and one standalone PR need three complete reads");
		await page.screenshot({ path: join(evidence, `pr-stacks-board-${prStacksBaseline ? "before" : "after"}.png`) });
		await card.getByText("Smoke agent", { exact: true }).click();
		await expect(page.getByRole("combobox", { name: "Message the agent", exact: true })).toBeVisible();
		const openInspector = page.getByRole("button", { name: "Open inspector panel", exact: true });
		if (await openInspector.count()) await openInspector.click();
		await expect(page.getByRole("button", { name: "Close inspector panel", exact: true })).toBeVisible();
		await expect(page.getByText("Independent fix", { exact: true }).first()).toBeVisible();
		if (!prStacksBaseline) await verifyOrder(page.getByTestId("task-pr-stacks"));
		await page.screenshot({ path: join(evidence, `pr-stacks-inspector-${prStacksBaseline ? "before" : "after"}.png`) });
		assert.equal(errors.filter((error) => /Invalid hook call|TypeError|ReferenceError/.test(error)).length, 0, errors.join("\n"));
		console.log("PR stack fixture evidence:", evidence);
		return;
	}
	if (reviewerCompactFocus) {
		await verifyReviewerCompact({ page, expect, evidence, requests, errors });
		return;
	}
	if (reviewerInspectionFocus) {
  await page.evaluate(()=>{window.location.hash="/host/smoke-asb/project/smoke-project/session/smoke-session";});
  await page.getByRole("tab",{name:"Reviewer",exact:true}).click();
  await expect(page.getByText(/^My independent draft is complete/)).toBeVisible();
  await page.screenshot({path:join(evidence,`reviewer-context-${reviewerInspectionBaseline?"before":"after"}.png`)});
  const inspect=()=>page.getByRole("button",{name:"Inspect context",exact:true});
  if (reviewerInspectionBaseline) { await expect(inspect()).toHaveCount(0); }
  else {
   const panel=page.getByRole("region",{name:"Session inspection"});
   for (const id of ["smoke-review","support-a"]) {
    if(id==="support-a") await page.getByRole("tab",{name:"Reviewer 2 · opencode-v2",exact:true}).click();
    await inspect().click();
    await expect(panel.getByRole("button",{name:"Raw JSON",exact:true})).toHaveAttribute("aria-pressed","true");
    await expect(panel.getByText(`"Inspect only the PR assigned to ${id}."`,{exact:false})).toBeVisible();
    await page.screenshot({path:join(evidence,`${id}-context-after.png`)});
    await panel.getByRole("button",{name:"Timeline",exact:true}).click();
    await expect(panel.getByRole("button",{name:`Review timeline for ${id}`,exact:true})).toBeVisible();
    await page.screenshot({path:join(evidence,`${id}-timeline-after.png`)});
    await panel.getByRole("button",{name:"Back to conversation",exact:true}).click();
   }
   assert.ok(requests.some(([method,path])=>method==="GET"&&path==="/api/v1/reviews/smoke-review/context"));
   assert.ok(requests.some(([method,path])=>method==="GET"&&path==="/api/v1/reviews/support-a/timeline"));
   assert.equal(requests.some(([,path])=>/^\/api\/v1\/sessions\/[^/]+\/(context|timeline)$/.test(path)),false);
  }
  assert.equal(requests.some(([method,path])=>method==="POST"&&path.includes("/conversation/messages")),false);
  assert.deepEqual(errors,[]);
  console.log(JSON.stringify({scope:"reviewer context and timeline",baseline:reviewerInspectionBaseline,ok:true,osSandbox:sandbox.enabled,noPromptSubmitted:true,evidence,errors}));return;
 }
	if (reviewWorkflowFocus) {
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
		const primary = () => page.getByRole("tab", {name:"Reviewer",exact:true});
		await expect(primary()).toBeVisible({timeout:30000});
		await primary().click();
		await expect(page.getByText(/^My independent draft is complete/)).toBeVisible();
		const capture = name => page.screenshot({path:join(evidence,`review-workflow-${name}-${reviewWorkflowBaseline?"before":"after"}.png`)});
		await capture("waiting");
		if (reviewWorkflowBaseline) {
			await expect(page.getByRole("tab",{name:/Reviewer [23] ·/})).toHaveCount(0);
		} else {
			for (const [number,id] of [[2,"support-a"],[3,"support-b"]]) {
				await page.getByRole("tab",{name:`Reviewer ${number} · opencode-v2`,exact:true}).click();
				await expect(page.getByText(new RegExp(`^Independent report from ${id}:`))).toBeVisible();
				await capture(id);
			}
			reviewWorkflowSynthesis = true;
			await page.reload();
			await primary().click();
			await expect(page.getByText(/^I received reports from both additional reviewers/)).toBeVisible();
			await capture("synthesis");
		}
		assert.deepEqual(errors,[]);
		console.log(JSON.stringify({scope:"review panel tabs and synthesis chat",baseline:reviewWorkflowBaseline,ok:true,osSandbox:sandbox.enabled,noAgentStarted:true,evidence,errors}));
		return;
	}
	if (notificationsRecoveryFocus) {
		await expect(page.getByRole("button", { name: "Smoke project", exact: true })).toBeVisible({ timeout: 20000 });
		assert.equal((await page.evaluate(() => window.ao.remotes.list()))[0].password, undefined);
		const nav=page.getByRole("complementary",{name:"Navigation",exact:true});
		await nav.getByRole("button",{name:"Board in Smoke project on ASB smoke",exact:true}).click();
		const trigger=()=>nav.getByRole("button",{name:/^Notifications/});
		const notice=(id,status="unread",type="pr_merged")=>({id,type,title:id,body:"Recovery fixture",status,createdAt:status==="read"?"2026-11-27T01:00:00Z":"2026-11-27T00:00:00Z",sessionId:"smoke-session",projectId:"smoke-project",prUrl:"",target:{kind:"session",sessionId:"smoke-session"}});
		notifications=[...Array.from({length:100},(_,i)=>notice(`recent-read-${i}`,"read")),...Array.from({length:100},(_,i)=>notice(`older-unread-${i}`)),notice("older-decision","unread","needs_input")];
		notificationUnreadPageError=true;await page.reload();
		await expect(trigger()).toHaveAccessibleName("Notifications, Could not load notifications");
		await expect.poll(()=>notificationStreams.size).toBe(1);
		const snapshot=name=>page.screenshot({path:join(evidence,`notification-recovery-${name}-${notificationsRecoveryBaseline?"before":"after"}.png`)});
		await snapshot("error");
		await trigger().click();
		const inbox=page.getByRole("dialog",{name:"Notifications",exact:true});
		await expect(inbox.getByText("recent-read-0",{exact:true})).toBeVisible();
		await expect(inbox.getByRole("listitem")).toHaveCount(100);
		assert.equal(notificationAcknowledgements.length,0);
		await snapshot("read-history");
		await trigger().click();await expect(inbox).toHaveCount(0);
		notificationUnreadPageError=false;
		for(const stream of notificationStreams)stream.write("event: heartbeat\ndata: {}\n\n");
		if(notificationsRecoveryBaseline){
			await new Promise(resolve=>setTimeout(resolve,3500));
			await expect(trigger()).toHaveAccessibleName("Notifications, Could not load notifications");
		}else{
			await expect(trigger()).toHaveAccessibleName("Notifications, 101 unread, 1 item needs your attention");
			await expect(trigger()).toHaveAttribute("data-notification-attention","true");
		}
		assert.equal(notificationAcknowledgements.length,0);
		await expect.poll(()=>notificationStreams.size).toBe(1);
		await snapshot("restored");
		assert.deepEqual(errors,[]);
		console.log(JSON.stringify({scope:"Unread snapshot recovery",baseline:notificationsRecoveryBaseline,ok:true,osSandbox:sandbox.enabled,noAcknowledgements:notificationAcknowledgements.length===0,evidence,errors}));return;
	}
	if (notificationsReviewFocus) {
		await expect(page.getByRole("button", { name: "Smoke project", exact: true })).toBeVisible({ timeout: 20000 });
		assert.equal((await page.evaluate(() => window.ao.remotes.list()))[0].password, undefined);
		const nav=page.getByRole("complementary",{name:"Navigation",exact:true});
		await nav.getByRole("button",{name:"Board in Smoke project on ASB smoke",exact:true}).click();
		const trigger=()=>nav.getByRole("button",{name:/^Notifications/});
		const snapshot=name=>page.screenshot({path:join(evidence,`notification-review-${name}-${notificationsReviewBaseline ? "before" : "after"}.png`)});
		const notice=(id,type="pr_merged",extra={})=>({id,type,reviewAutoInject:type==="review_changes_requested"?true:undefined,title:type==="needs_input"?"Your decision is needed":id,body:"Recorded fixture notification",target:{kind:"session",sessionId:"smoke-session"},sessionId:"smoke-session",projectId:"smoke-project",prUrl:"",status:"unread",createdAt:"2026-11-27T00:00:00Z",...extra});
		const recent=Array.from({length:100},(_,i)=>notice(`routine-${i}`));
		for(const type of ["needs_input","ready_to_merge","review_changes_requested"]){
			notifications=[...recent,notice(`older-${type}`,type)];notificationPageRequests.length=0;
			await page.reload();
			const attention = !notificationsReviewBaseline && type !== "review_changes_requested";
			await expect(trigger()).toHaveAccessibleName(attention ? "Notifications, 101 unread, 1 item needs your attention" : "Notifications, 101 unread");
			if(!attention) {
				await expect(trigger()).not.toHaveAttribute("data-notification-attention");
				await expect(trigger().getByText("Needs attention",{exact:true})).toHaveCount(0);
				await expect.poll(()=>trigger().locator("svg").evaluate(el=>getComputedStyle(el).animationName)).toBe("none");
			}
			else {
				await expect(trigger()).toHaveAttribute("data-notification-attention","true");
				await expect(trigger().getByText("Needs attention",{exact:true})).toHaveCount(0);
				await expect.poll(()=>trigger().locator("svg").evaluate(el=>getComputedStyle(el).animationName)).not.toBe("none");
				assert.ok(notificationPageRequests.some(req=>req.status==="unread"&&req.cursor==="100"));
			}
			await snapshot(`page-two-${type}`);
		}
		if(!notificationsReviewBaseline){
			await expect.poll(()=>notificationCdcStreams.size).toBe(1);
			await expect.poll(()=>notificationStreams.size).toBe(1);
			const mountedCdc=[...notificationCdcStreams][0], mountedNotifications=[...notificationStreams][0];
			await page.evaluate(()=>{window.notificationMountMarker="retained-notification-page";});
			const delayedResult=notice("Delayed provider feedback","review_changes_requested");
			notifications=[delayedResult,notice("Unchanged automatic control","review_changes_requested")];notify("notification_created");
			await expect(trigger()).toHaveAccessibleName("Notifications, 2 unread");
			await snapshot("mounted-initial-automatic");
			notificationWorkerOverride={autoInjectReview:false};notifyReviewDependency("session_updated",{autoInjectReview:false});
			await expect(trigger()).toHaveAccessibleName("Notifications, 2 unread, 2 items need your attention");
			// No new notification event: provider observation changes only saved eligibility.
			notifications=[{...delayedResult,reviewAutoInject:false},notifications[1]];
			notifyReviewDependency("pr_updated",{id:"observed-provider-feedback"});
			notificationWorkerOverride={autoInjectReview:true};notifyReviewDependency("session_updated",{autoInjectReview:true});
			await expect(trigger()).toHaveAccessibleName("Notifications, 2 unread, 1 item needs your attention");
			assert.equal(await page.evaluate(()=>window.notificationMountMarker),"retained-notification-page");
			assert.ok(notificationCdcStreams.has(mountedCdc));assert.ok(notificationStreams.has(mountedNotifications));
			await snapshot("mounted-delayed-manual-after-enable");
			const manualResult=notice("Feedback captured while disabled","review_changes_requested",{reviewAutoInject:false});
			notificationWorkerOverride={autoInjectReview:false};notifications=[manualResult];await page.reload();
			await expect(trigger()).toHaveAccessibleName("Notifications, 1 unread, 1 item needs your attention");
			await snapshot("saved-manual-feedback-off");
			notificationWorkerOverride={autoInjectReview:true};await page.reload();
			await expect(nav.getByRole("button",{name:"Smoke agent",exact:true})).toBeVisible();
			await expect(trigger()).toHaveAccessibleName("Notifications, 1 unread, 1 item needs your attention");
			await snapshot("saved-manual-feedback-on");
			notifications=[manualResult,notice("Later automatic result","review_changes_requested")];await page.reload();
			await expect(trigger()).toHaveAccessibleName("Notifications, 2 unread, 1 item needs your attention");
			await snapshot("saved-manual-with-later-automatic");
			notifications=[notice("Unknown result policy","review_changes_requested",{reviewAutoInject:undefined})];await page.reload();
			await expect(trigger()).toHaveAccessibleName("Notifications, 1 unread, 1 item needs your attention");
			await snapshot("unknown-result-policy");
			for(const [name,override] of [["manual",{autoInjectReview:false}],["blocked",{activity:{state:"blocked"}}],["stopped",{displayStatus:"Interrupted"}]]){
				notificationWorkerOverride=override;
				notifications=[notice("review-findings","review_changes_requested")];await page.reload();
				await expect(trigger()).toHaveAccessibleName("Notifications, 1 unread, 1 item needs your attention");
				await snapshot(`review-${name}`);
			}
			notificationWorkerOverride={};
			notifications=[notice("review-findings","review_changes_requested"),notice("input-request","needs_input")];await page.reload();
			await expect(trigger()).toHaveAccessibleName("Notifications, 2 unread, 1 item needs your attention");
			await snapshot("review-with-input");
			notifications=[notice("Review found changes","review_changes_requested")];await page.reload();
			await expect(trigger()).toHaveAccessibleName("Notifications, 1 unread");
			await page.getByRole("button",{name:"Collapse sidebar",exact:true}).click();
			const collapsed=page.getByRole("complementary",{name:"Collapsed navigation"});
			await expect(collapsed.getByRole("button",{name:"Notifications, 1 unread"})).not.toHaveAttribute("data-notification-attention");
			await expect.poll(()=>page.getByRole("main").evaluate(element=>element.getBoundingClientRect().left)).toBe(56);
			await snapshot("review-collapsed");
			await page.getByRole("button",{name:"Expand sidebar",exact:true}).click();
			await trigger().click();
			const reviewInbox=page.getByRole("dialog",{name:"Notifications",exact:true});
			await expect(reviewInbox.getByText("Review found changes",{exact:true})).toBeVisible();
			await snapshot("review-inbox");
			await trigger().click();await expect(reviewInbox).toHaveCount(0);
			notificationAcknowledgements.length=0;
		}
		for(const [name,last] of [["resolved",notice("older-resolved","needs_input",{resolvedAt:"2026-11-27T01:00:00Z"})],["routine",notice("older-routine")]]){
			notifications=[...recent,last];notificationPageRequests.length=0;await page.reload();
			await expect(trigger()).toHaveAccessibleName("Notifications, 101 unread");
			await expect(trigger()).not.toHaveAttribute("data-notification-attention");
			await expect(trigger().getByText("99+",{exact:true})).toBeVisible();
			if(!notificationsReviewBaseline)assert.ok(notificationPageRequests.some(req=>req.status==="unread"&&req.cursor==="100"));
			await snapshot(`page-two-${name}`);
		}
		notifications=[notice("needs-your-answer","needs_input"),notice("routine")];notify("notification_created");
		await expect(trigger()).toHaveAccessibleName("Notifications, 2 unread, 1 item needs your attention");
		await nav.getByRole("button",{name:"Smoke terminal",exact:true}).click();
		// Cold session chunks can take longer than the ordinary control timeout.
		const terminal=page.locator(".xterm-screen").first();await expect(terminal).toBeVisible({timeout:45000});
		await terminal.click({button:"right"});
		await page.getByRole("menuitem",{name:"Fullscreen terminal",exact:true}).click();
		await expect.poll(()=>page.evaluate(()=>Boolean(document.fullscreenElement))).toBe(true);
		const fullscreen=page.locator(":fullscreen");
		const bell=fullscreen.getByTestId("session-action-region").getByRole("button",{name:/notifications/i});
		await expect(bell).toHaveCount(notificationsReviewBaseline?0:1);
		await snapshot("fullscreen");
		if(!notificationsReviewBaseline){
			await expect(bell).toHaveAccessibleName("2 unread notifications");
			await bell.click();
			const inbox=fullscreen.getByRole("dialog",{name:"Notifications",exact:true});
			await expect(inbox.getByText("Your decision is needed",{exact:true})).toBeVisible();
			await snapshot("fullscreen-inbox");
			await expect.poll(()=>notificationAcknowledgements.length).toBe(2);
			await bell.click();await expect(inbox).toHaveCount(0);
		}else await snapshot("fullscreen-inbox");
		await page.evaluate(()=>document.exitFullscreen());
		await expect.poll(()=>page.evaluate(()=>Boolean(document.fullscreenElement))).toBe(false);
		assert.equal(requests.some(([method,path])=>method==="POST"&&path.endsWith("/conversation/messages")),false);
		assert.deepEqual(errors,[]);
		console.log(JSON.stringify({scope:"Notification review fixes",baseline:notificationsReviewBaseline,ok:true,osSandbox:sandbox.enabled,evidence,errors}));return;
	}
	if (notificationsFocus) {
		await expect(page.getByRole("button", { name: "Smoke project", exact: true })).toBeVisible({ timeout: 20000 });
		assert.equal((await page.evaluate(() => window.ao.remotes.list()))[0].password, undefined);
		const nav = page.getByRole("complementary", { name: "Navigation", exact: true });
		await nav.getByRole("button", { name: "Board in Smoke project on ASB smoke", exact: true }).click();
		const trigger = () => notificationsBaseline ? page.getByTestId("panel-topbar-controls").getByRole("button", { name: /notifications/i }) : notificationTrigger();
		const snapshot = name => page.screenshot({ path: join(evidence, `notifications-${name}-${notificationsBaseline ? "before" : "after"}.png`) });
		const item = (type, extra = {}) => ({ id: `notice-${type}`, type, title: type === "needs_input" ? "Your decision is needed" : "Pull request merged", body: type === "needs_input" ? "The agent needs your answer before continuing." : "The change is now available.", target: { kind: "session", sessionId: "smoke-session" }, sessionId: "smoke-session", projectId: "smoke-project", prUrl: "", status: "unread", createdAt: "2026-11-27T00:00:00Z", ...extra });
		const refresh = async rows => { notifications = rows; notify("notification_created"); };
		await expect(trigger()).toBeVisible();
		await expect.poll(() => notificationStreams.size).toBe(1);
		await snapshot("empty");
		await refresh([item("pr_merged")]);
		await expect(trigger()).toHaveAccessibleName(notificationsBaseline ? "1 unread notifications" : "Notifications, 1 unread");
		if (!notificationsBaseline) await expect(trigger()).not.toHaveAttribute("data-notification-attention");
		await snapshot("routine");
		await refresh([item("pr_merged"), item("needs_input")]);
		await expect(trigger()).toHaveAccessibleName(notificationsBaseline ? "2 unread notifications" : "Notifications, 2 unread, 1 item needs your attention");
		if (!notificationsBaseline) {
			await expect(trigger()).toHaveAttribute("data-notification-attention", "true");
			await expect(page.getByTestId("panel-topbar-controls").getByRole("button", {name:/notifications/i})).toHaveCount(0);
			await page.emulateMedia({ reducedMotion: "reduce" });
			assert.equal(await trigger().locator("svg").evaluate(el => getComputedStyle(el).animationName), "none");
			await page.emulateMedia({ reducedMotion: "no-preference" });
			await expect.poll(() => trigger().locator("svg").evaluate(el => getComputedStyle(el).animationName)).not.toBe("none");
		}
		await snapshot("attention");
		await trigger().focus();
		await page.keyboard.press("Enter");
		const inbox = page.getByRole("dialog", { name: "Notifications", exact: true });
		await expect(inbox.getByText("Your decision is needed", {exact:true})).toBeVisible();
		await expect.poll(() => notificationAcknowledgements.length).toBe(2);
		await snapshot("inbox");
		await page.keyboard.press("Escape");
		await expect(inbox).toHaveCount(0);
		await expect(trigger()).toBeFocused();
		await expect(trigger()).toHaveAccessibleName("Notifications");
		await refresh([item("needs_input", {resolvedAt:"2026-11-27T01:00:00Z"})]);
		await expect(trigger()).toHaveAccessibleName(notificationsBaseline ? "1 unread notifications" : "Notifications, 1 unread");
		if (!notificationsBaseline) await expect(trigger()).not.toHaveAttribute("data-notification-attention");
		await snapshot("resolved");
		await refresh([item("needs_input")]);
		await expect(trigger()).toHaveAccessibleName(notificationsBaseline ? "1 unread notifications" : "Notifications, 1 unread, 1 item needs your attention");
		await page.getByRole("button", {name:"Collapse sidebar",exact:true}).click();
		if (!notificationsBaseline) await expect(page.getByRole("complementary",{name:"Collapsed navigation"}).getByRole("button",{name:/^Notifications/})).toHaveAttribute("data-notification-attention", "true");
		await snapshot("collapsed");
		await page.getByRole("button",{name:"Expand sidebar",exact:true}).click();
		await expect(trigger()).toBeVisible();
		notificationLoadError = true;
		notify("notification_created");
		if (!notificationsBaseline) await expect(trigger()).toHaveAccessibleName("Notifications, Could not load notifications");
		else await expect(trigger()).toHaveAccessibleName("Notifications");
		await snapshot("load-error");
		notificationLoadError = false;
		notify("notification_created");
		await expect(trigger()).toHaveAccessibleName(notificationsBaseline ? "1 unread notifications" : "Notifications, 1 unread, 1 item needs your attention");
		await nav.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
		await snapshot("queue");
		await openHostPanel("Archive");
		await snapshot("archive");
		if (notificationsBaseline) {
			await nav.getByRole("button",{name:"Smoke agent",exact:true}).click();
			await expect(page.getByRole("combobox",{name:"Message the agent",exact:true})).toBeVisible();
			await snapshot("session");
		} else {
			await expect(trigger()).toBeVisible();
			await expect(trigger()).toBeVisible();

			await trigger().click();
			await expect(inbox.getByText("Your decision is needed",{exact:true})).toBeVisible();
			await inbox.getByRole("button",{name:/Your decision is needed/}).first().click();
			await expect(page).toHaveURL(/host\/smoke-asb\/project\/smoke-project\/session\/smoke-session$/);
			await expect(inbox).toHaveCount(0);
			await expect(page.getByRole("combobox",{name:"Message the agent",exact:true})).toBeVisible();
			await snapshot("session");
			await expect(trigger()).toBeVisible();
			await trigger().click();
			await inbox.getByRole("button",{name:"Clear all",exact:true}).click();
			await expect.poll(()=>notifications.length).toBe(0);
		}
		assert.equal(requests.some(([method,path])=>method === "POST" && path.endsWith("/conversation/messages")),false);
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({scope:"Notifications navigation",baseline:notificationsBaseline,ok:true,osSandbox:sandbox.enabled,evidence,errors}));
		return;
	}
	await expect(page.getByRole("button", { name: "Smoke project", exact: true })).toBeVisible({ timeout: 20000 });
	assert.equal((await page.evaluate(() => window.ao.remotes.list()))[0].password, undefined);
	if (startupFailureFocus) {
		const failure = "Orchestrator ended without starting this item. Retry to start it again. Provider unavailable.";
		queueFixture.queue.running = true;
		queueFixture.items = [{ id: "wq-failed", projectId: "smoke-project", laneId: "queue-lane-a", position: 1024,
			title: "Fix login", category: "bug", promptPreview: "Repair the login flow", state: "pending", phase: "pending",
			error: failure, revision: 2, lead: queueSettingsFixture.lead, mode: "chat", taskAgentCount: 0,
			autoReview: false, cancelRequested: false, createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(),
		}];
		await page.getByRole("button", { name: "Work queue in Smoke project on ASB smoke", exact: true }).click();
		await expect(page.getByText(failure, { exact: true })).toBeVisible();
		await page.getByRole("button", { name: "Smoke agent", exact: true }).click();
		await expect(page.getByText("Remote smoke reply", { exact: true })).toBeVisible({ timeout: 45000 });
		if (!startupFailureBaseline) await openHostPanel("Archive");
		const topbar = startupFailureBaseline ? page.getByTestId("panel-topbar-controls") : page.getByRole("complementary", { name: "Navigation", exact: true });
		await expect.poll(() => notificationStreams.size).toBe(1);
		if (!startupFailureBaseline) {
			notifications = [{ id: "startup-failed", sessionId: "", projectId: "smoke-project", prUrl: "",
				type: "work_queue_start_failed", title: "Work item failed to start: Fix login", body: failure,
				status: "unread", createdAt: new Date().toISOString(), target: { kind: "work_queue", sessionId: "" },
			}];
			notify("notification_created");
			await expect(topbar.getByRole("button", { name: /^Notifications, 1 unread/i })).toHaveAttribute("data-notification-attention", "true");
		}
		await topbar.getByRole("button", { name: startupFailureBaseline ? "Notifications" : /^Notifications, 1 unread/i }).click();
		const inbox = page.getByRole("dialog", { name: "Notifications", exact: true });
		if (!startupFailureBaseline) await expect(inbox.getByText(failure, { exact: true })).toBeVisible();
		await page.screenshot({ path: join(evidence, `startup-failure-${startupFailureBaseline ? "before" : "after"}.png`) });
		if (!startupFailureBaseline) {
			await inbox.getByTitle("Open work queue").click();
			await expect(inbox).toHaveCount(0);
			await expect(page).toHaveURL(/host\/smoke-asb\/project\/smoke-project\/queue/);
			await expect(page.getByText(failure, { exact: true })).toBeVisible();
			await page.reload();
			await expect(page.getByText(failure, { exact: true })).toBeVisible();
			await topbar.getByRole("button", { name: "Notifications", exact: true }).click();
			await expect(inbox.getByText("Work item failed to start: Fix login", { exact: true })).toHaveCount(1);
			await expect.poll(() => notificationAcknowledgements.includes("startup-failed")).toBe(true);
		}
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "work item startup failure notifications", baseline: startupFailureBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	if (chatLinksFocus) {
		// Observe the final OS handoff without launching a real browser or visiting an external site.
		await app.evaluate(({ shell, BrowserWindow }) => {
			globalThis.__chatLinkExternalUrls = [];
			shell.openExternal = async (url) => { globalThis.__chatLinkExternalUrls.push(url); };
			BrowserWindow.getAllWindows()[0].setSize(1600, 1000);
		});
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
		const link = page.getByRole("link", { name: "Open documentation", exact: true });
		await expect(link).toBeVisible({ timeout: 45000 });
		const previewRequests = () => requests.filter(([method, path]) => method === "POST" && path === "/api/v1/sessions/smoke-session/preview").length;
		const externalUrls = () => app.evaluate(() => globalThis.__chatLinkExternalUrls);
		await page.screenshot({ path: join(evidence, "chat-links-initial.png") });
		await link.click();
		if (chatLinksBaseline) {
			await expect.poll(previewRequests).toBe(1);
			assert.deepEqual(await externalUrls(), []);
		} else {
			await expect.poll(externalUrls).toEqual(["https://example.test/documentation"]);
			assert.equal(previewRequests(), 0);
			await link.focus();
			await page.keyboard.press("Enter");
			await link.click({ button: "middle" });
			await expect.poll(externalUrls).toEqual(Array(3).fill("https://example.test/documentation"));
			assert.equal(previewRequests(), 0);
		}
		await page.screenshot({ path: join(evidence, `chat-links-${chatLinksBaseline ? "before" : "after"}.png`) });
		await link.click({ button: "right" });
		if (chatLinksBaseline) {
			await page.getByRole("menuitem", { name: "Open in Orchestrator Browser", exact: true }).click();
			await expect.poll(previewRequests).toBe(2);
		} else {
			await page.getByRole("menuitem", { name: "Open in external browser", exact: true }).click();
			await expect.poll(externalUrls).toEqual(Array(4).fill("https://example.test/documentation"));
			assert.equal(previewRequests(), 0);
		}
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "Chat external browser default", baseline: chatLinksBaseline, ok: true, osSandbox: sandbox.enabled, externalUrls: await externalUrls(), previewRequests: previewRequests(), evidence, errors }));
		return;
	}
	if (queuedMessagesFocus) {
		await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1000));
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
		const dock = page.getByTestId("queued-message-dock");
		await expect(dock).toBeVisible();
		await expect(dock.getByRole("button", { name: "Delete queued message" })).toHaveCount(3);
		await page.screenshot({ path: join(evidence, "queued-messages-initial.png") });
		await page.getByTestId("queued-message-b").getByRole("button", { name: "Steer this queued message into the running turn" }).click();
		await expect.poll(() => queuedPrompts).toEqual(queuedMessagesBaseline ? ["a", "c"] : ["c"]);
		await expect(page.getByTestId("queued-message-b")).toHaveCount(0);
		if (!queuedMessagesBaseline) await expect(page.getByTestId("queued-message-a")).toHaveCount(0);
		await expect(page.getByTestId("queued-message-c")).toBeVisible();
		const assertPersistedOrder = async () => {
			if (queuedMessagesBaseline) return;
			const first = page.getByText("a", { exact: true });
			const selected = page.getByText("b", { exact: true });
			await expect(first).toBeVisible();
			await expect(selected).toBeVisible();
			await expect.poll(async () => page.getByText("Work before steering", { exact: true }).evaluate((node, other) => Boolean(node.compareDocumentPosition(other) & Node.DOCUMENT_POSITION_FOLLOWING), await first.elementHandle())).toBe(true);
			await expect.poll(async () => first.evaluate((node, other) => Boolean(node.compareDocumentPosition(other) & Node.DOCUMENT_POSITION_FOLLOWING), await selected.elementHandle())).toBe(!queuedTranscriptBaseline);
		};
		await assertPersistedOrder();
		await page.reload();
		await expect(page.getByTestId("queued-message-c")).toBeVisible();
		await assertPersistedOrder();
		await page.screenshot({ path: join(evidence, "queued-messages-steered.png") });
		await page.getByTestId("queued-message-c").getByRole("button", { name: "Delete queued message" }).click();
		await expect(page.getByTestId("queued-message-c")).toHaveCount(0);
		await page.reload();
		await expect(page.getByTestId("queued-message-c")).toHaveCount(0);
		await assertPersistedOrder();
		assert.equal(requests.filter(([method, path]) => method === "POST" && path.endsWith("/turns/b/steer")).length, 1);
		assert.equal(requests.filter(([method, path]) => method === "POST" && path.endsWith("/turns/c/cancel")).length, 1);
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "queued Chat steering and removal", baseline: queuedMessagesBaseline, transcriptBaseline: queuedTranscriptBaseline, persistedTranscriptOrder: !queuedMessagesBaseline && !queuedTranscriptBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	if (dshCompactionFocus) {
		await verifyDSHCompaction({ app, page, expect, evidence, requests, base: `http://127.0.0.1:${server.address().port}` });
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "DSH compaction controls", ok: true, osSandbox: sandbox.enabled, evidence }));
		return;
	}
	if (chatTimelineFocus) {
		await verifyChatTimeline({app,page,expect,evidence});
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({scope:"chronological work disclosure",ok:true,osSandbox:sandbox.enabled,evidence}));
		return;
	}
	if (memoryReadFocus) {
		await verifyMemoryReads({app,page,expect,evidence});
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({scope:"memory read requests",ok:true,osSandbox:sandbox.enabled,evidence}));
		return;
	}
	if (guideReadFocus) {
		await verifyGuideReads({app,page,expect,evidence});
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({scope:"Orchestrator guide requests",ok:true,osSandbox:sandbox.enabled,evidence}));
		return;
	}
	if (noticesFocus) {
		await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1000));
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
		await expect(page.getByText("The task is complete. Review the recorded outcomes above.", { exact: true })).toBeVisible();
		const worked = page.getByRole("button", { name: /Worked for/ });
		await expect(worked).toHaveAttribute("aria-expanded", "false");
		const compaction = page.getByText("The conversation history was compacted", { exact: true });
		const approval = page.getByText("Approved and remembered", { exact: true });
		const pr = page.getByRole("button", { name: /Created a pull request/ });
		const failed = page.getByText("exit 2", { exact: true });
		const stopped = page.getByText("stopped", { exact: true });
		const team = page.getByTestId("subagent-team");
		const spawned = page.getByRole("button", { name: "Spawned 1 agent", exact: true });
		for (const notice of [compaction, approval, pr, failed, stopped, team, spawned]) {
			if (noticesBaseline) await expect(notice).toHaveCount(0);
			else await expect(notice).toBeVisible();
		}
		if (!noticesBaseline) {
			await expect(spawned).toHaveAttribute("aria-expanded", "true");
			await expect(page.getByText("Status unavailable", { exact: true })).toBeVisible();
		}
		await expect(page.locator('[data-chat-activity-id="routine-before"]')).toHaveCount(0);
		await page.screenshot({ path: join(evidence, `notices-${noticesBaseline ? "before" : "after"}.png`) });
		await worked.click();
		await expect(worked).toHaveAttribute("aria-expanded", "true");
		await expect(compaction).toHaveCount(1);
		await expect(compaction).toBeVisible();
		await expect(page.getByText("−11.0k · 2% full", { exact: true })).toBeVisible();
		await expect(page.locator('[data-chat-activity-id="routine-before"]')).toHaveCount(1);
		if (!noticesBaseline) {
			await pr.click();
			await expect(page.getByRole("link", { name: "Open pull request", exact: true })).toHaveAttribute("href", "https://github.com/fixture/repo/pull/12");
			await pr.click();
			await worked.click();
			await expect(compaction).toBeVisible();
			await expect(team).toBeVisible();
			await page.reload();
			await expect(compaction).toBeVisible();
			await expect(worked).toHaveAttribute("aria-expanded", "false");
		}
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "Chat notice visibility", baseline: noticesBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
 if (pauseFocus) {
  await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
  const labels = ["Pause requested", "Pause requested", "Paused at checkpoint", "Paused at checkpoint", "Resumed", "Resumed", "Pause cancelled", "Pause cancelled", "Resume queued"];
  for (let phase=0;phase<labels.length;phase++) {
   pausePhase=phase;await page.reload();
   if (pauseBaseline) {await expect(page.getByTestId("checkpoint-pause")).toHaveCount(0);await expect(page.getByText(phase%2===1?/^Checkpoint pause:/:/After focused checks/).first()).toBeVisible();}
   else {
    const card=page.getByTestId("checkpoint-pause");await expect(card).toBeVisible();await expect(card.getByText(labels[phase],{exact:true})).toBeVisible();if ([1,5,7].includes(phase)) await expect(card.getByText("Checkpoint task",{exact:true})).toBeVisible();await expect(card.locator("pre")).not.toBeVisible();
   }
   await page.screenshot({path:join(evidence,`pause-${phase}-${pauseBaseline?"before":"after"}.png`)});
   if (!pauseBaseline&&phase===0) {await page.getByText("Pause details",{exact:true}).click();await expect(page.getByTestId("checkpoint-pause").locator("pre")).toContainText("ao work pause ack publication-checkpoint");await page.screenshot({path:join(evidence,"pause-details-after.png")});}
  }
  assert.equal(requests.some(([method,path])=>method==="POST"&&path.endsWith("/conversation/messages")),false);assert.deepEqual(errors,[]);
  console.log(JSON.stringify({scope:"Cooperative checkpoint pause Chat notices",baseline:pauseBaseline,ok:true,osSandbox:sandbox.enabled,evidence,errors}));return;
 }

	if (feedbackFocus) {
		await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1400, 1000));
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
		for (const steer of [false, true]) {
			feedbackSteer = steer;
			await page.reload();
			await expect(page.getByText("I’ll address the findings and verify the affected checks.", { exact: true })).toBeVisible();
			await expect(page.getByTestId("pull-request-event")).toHaveCount(feedbackBaseline ? 0 : 2);
			if (!feedbackBaseline) {
				await expect(page.getByText("Keep the existing retry behavior.", { exact: true })).toBeVisible();
				await expect(page.getByText("The migration IDs collide with shipped migrations.", { exact: true })).toBeVisible();
				await expect(page.getByText(/Address the entire feedback set/)).toHaveCount(0);
			}
			await page.screenshot({ path: join(evidence, `feedback-${steer ? "steer" : "message"}-${feedbackBaseline ? "before" : "after"}.png`) });
		}
		assert.equal(requests.some(([method, path]) => method === "POST" && /\/conversation\/(messages|steer)$/.test(path)), false);
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "Batched PR feedback", baseline: feedbackBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	if (chatTimestampsFocus) {
		await verifyChatTimestamps({ page, app, expect, evidence, join, baseline: chatTimestampsBaseline, setPhase: phase => { coordinationPhase = phase; } });
		assert.equal(requests.some(([method, path]) => method === "POST" && /\/conversation\/(messages|steer)$/.test(path)), false);
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "Chat timestamp rail", baseline: chatTimestampsBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	if (messageHistoryFocus) {
		await verifyMessageHistory({ page, app, expect, evidence, join, baseline: messageHistoryBaseline, setPhase: phase => { coordinationPhase = phase; } });
		assert.equal(requests.some(([method,path]) => method === "POST" && path.endsWith("/conversation/messages")), false);
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "Message history transitions", baseline: messageHistoryBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	if (messageRowsFocus) {
		await verifyMessageRows({ page, app, expect, evidence, join, baseline: messageRowsBaseline, setPhase: phase => { coordinationPhase = phase; } });
		assert.equal(requests.some(([method,path]) => method === "POST" && path.endsWith("/conversation/messages")), false);
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "Compact message rows", baseline: messageRowsBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
 if (messageIntentsFocus) {
  await verifyMessageIntents({ page, app, expect, evidence, join, baseline: messageIntentsBaseline, setPhase: phase => { coordinationPhase = phase; } });
  if (errors.length) throw new Error(JSON.stringify(errors));
  console.log(JSON.stringify({ scope: "message intents", evidence, baseline: messageIntentsBaseline, errors }));
  return;
 }
	if (coordinationFocus) {
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
		for (const [phase, name] of ["completion", "failure", "combined-result", "progress", "message", "steer", "report", "queue-start", "queue-attention"].entries()) {
			coordinationPhase = phase;
			await page.reload();
			if (phase === 6) {
				const reports = page.getByTestId("worker-reports");
				await expect(reports).toBeVisible();
				await reports.getByRole("button").first().click();
			}
			if (coordinationBaseline) {
				await expect(page.getByTestId("coordination-post")).toHaveCount(0);
				const row = page.getByTestId("worker-update");
				if (await row.count()) await row.getByRole("button").first().click();
				await expect(page.getByText(phase >= 7 ? /\[AO project work queue/ : phase === 3 ? "Recorded without waking the agent" : phase === 5 ? /Please include the settings dialog/ : phase === 6 ? /Should the settings dialog/ : phase === 4 ? /Please review the two/ : /\[AO (completion|assignment result)\]/).first()).toBeVisible();
			} else {
				const card = page.getByTestId([3, 4, 5].includes(phase) ? "message-row" : "coordination-post");
				await expect(card).toBeVisible();
				const labels = ["Response finished", "Response failed", "Combined result · Response finished", "Recorded", "Delivery unknown", "Delivery unknown", "Needs your input", "Queued task start requested", "Queued task needs attention"];
				await expect(card.getByText(labels[phase], {exact:true})).toBeVisible();
				await expect(card.locator("pre").first()).not.toBeVisible();
				if (phase === 2) await expect(card.getByText(/1 contributing request did not finish successfully/)).toBeVisible();
			}
			await page.screenshot({path:join(evidence,`coordination-${name}-${coordinationBaseline ? "before" : "after"}.png`)});
			if (!coordinationBaseline && phase === 0) {
				await page.getByText("Technical details",{exact:true}).click();
				await expect(page.getByTestId("coordination-post").locator("pre")).toContainText("smoke-parent-accessibility-review-3e134c71-86fa-469a-b23b-f6b46bd3c155");
				await page.screenshot({path:join(evidence,"coordination-details-after.png")});
			}
		}
		assert.equal(requests.some(([method,path])=>method === "POST" && path.endsWith("/conversation/messages")),false);
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({scope:"Readable coordination posts", baseline:coordinationBaseline, ok:true, osSandbox:sandbox.enabled, evidence, errors}));
		return;
	}
	if (navigationFocus) {
		console.log("Navigation fixture: connected host, opening Markdown");
		await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1000));
		const openSession = async () => {
			await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
			await expect(page.getByRole("link", { name: "Read TLDR report", exact: true })).toBeVisible({ timeout: 45000 });
		};
		// Native Chromium side-button input, including a point outside the dialog.
		const input = await page.context().newCDPSession(page);
		const sideButton = async (button, x = 10, y = 10) => {
			await input.send("Input.dispatchMouseEvent", { type: "mousePressed", x, y, button, buttons: button === "back" ? 8 : 16, clickCount: 1 });
			await input.send("Input.dispatchMouseEvent", { type: "mouseReleased", x, y, button, buttons: 0, clickCount: 1 });
		};
		const mouseBack = () => sideButton("back");
		const mouseForward = () => sideButton("forward");
		await openSession();
		const sessionUrl = page.url();
		await page.getByRole("link", { name: "Read TLDR report", exact: true }).click();
		await expect(page.getByRole("heading", { name: "TLDR synthesis", exact: true })).toBeVisible();
		await page.getByRole("button", { name: "Maximize", exact: true }).click();
		await page.screenshot({ path: join(evidence, "navigation-markdown-expanded.png") });
		await page.getByRole("button", { name: "Open image: Evidence", exact: true }).click();
		await expect(page.getByRole("dialog", { name: "Evidence", exact: true })).toBeVisible();
		await page.screenshot({ path: join(evidence, "navigation-image-expanded.png") });
		await mouseBack();
		if (navigationBaseline) {
			await expect(page).not.toHaveURL(sessionUrl);
			await page.screenshot({ path: join(evidence, "navigation-image-result.png") });
			await openSession();
			await page.getByRole("link", { name: "Read TLDR report", exact: true }).click();
			await expect(page.getByRole("heading", { name: "TLDR synthesis", exact: true })).toBeVisible();
			await page.getByRole("button", { name: "Maximize", exact: true }).click();
		} else {
			await expect(page.getByRole("dialog", { name: "Evidence", exact: true })).toHaveCount(0);
			await expect(page.getByRole("button", { name: "Return to panel", exact: true })).toBeVisible();
			await expect(page).toHaveURL(sessionUrl);
			await page.screenshot({ path: join(evidence, "navigation-image-result.png") });
		}
		await mouseBack();
		if (navigationBaseline) {
			await expect(page).not.toHaveURL(sessionUrl);
		} else {
			await expect(page.getByRole("button", { name: "Return to panel", exact: true })).toHaveCount(0);
			await expect(page.getByRole("heading", { name: "TLDR synthesis", exact: true })).toBeVisible();
			await expect(page).toHaveURL(sessionUrl);
			await page.screenshot({ path: join(evidence, "navigation-markdown-back.png") });
			await mouseBack();
			await expect(page.getByRole("heading", { name: "TLDR synthesis", exact: true })).toHaveCount(0);
			await expect(page).toHaveURL(sessionUrl);
			await mouseBack();
			await expect(page).not.toHaveURL(sessionUrl);
			await mouseForward();
			await expect(page).toHaveURL(sessionUrl);
		}
		await page.screenshot({ path: join(evidence, "navigation-markdown-result.png") });
		console.log("Navigation fixture: Markdown checked, opening work queue details");
		await openSession();
		await page.getByRole("button", { name: "Work queue in Smoke project on ASB smoke", exact: true }).click();
		await expect(page.getByRole("heading", { name: /Work queue/ })).toBeVisible();
		const queueUrl = page.url();
		await page.getByRole("button", { name: "Work item", exact: true }).click();
		await page.getByRole("textbox", { name: "Work item title", exact: true }).fill("Navigation fixture");
		await page.getByRole("textbox", { name: "Work item prompt", exact: true }).fill("Verify one-step Back navigation");
		await page.getByRole("button", { name: "Add to queue", exact: true }).click();
		await expect(page.getByRole("dialog", { name: "New work item", exact: true })).toHaveCount(0);
		await page.getByRole("button", { name: /^Navigation fixture Verify one-step Back navigation$/ }).click();
		const detail = page.getByRole("dialog", { name: "Work item", exact: true });
		await expect(detail.getByRole("button", { name: "Save changes", exact: true })).toBeEnabled();
		await page.screenshot({ path: join(evidence, "navigation-queue-details.png") });
		await mouseBack();
		if (navigationBaseline) await expect(page).not.toHaveURL(queueUrl);
		else {
			await expect(detail).toHaveCount(0);
			await expect(page).toHaveURL(queueUrl);
			await expect(page.getByRole("heading", { name: /Work queue/ })).toBeVisible();
			await page.screenshot({ path: join(evidence, "navigation-queue-back.png") });
			await mouseBack();
			await expect(page).toHaveURL(sessionUrl);
			await mouseForward();
			await expect(page).toHaveURL(queueUrl);
			await expect(detail).toHaveCount(0);
			// Native history actions (for example OS gestures) use the same guard.
			await page.getByRole("button", { name: /^Navigation fixture Verify one-step Back navigation$/ }).click();
			await expect(detail.getByRole("button", { name: "Save changes", exact: true })).toBeEnabled();
			await page.evaluate(() => window.history.back());
			await expect(detail).toHaveCount(0);
			await expect(page).toHaveURL(queueUrl);
			await page.getByRole("button", { name: /^Navigation fixture Verify one-step Back navigation$/ }).click();
			await expect(detail.getByRole("button", { name: "Save changes", exact: true })).toBeEnabled();
			await page.keyboard.press(process.platform === "darwin" ? "Meta+BracketLeft" : "Alt+ArrowLeft");
			await expect(detail).toHaveCount(0);
			await expect(page).toHaveURL(queueUrl);
			await openSettings();
			await expect(page.getByRole("dialog", { name: "Appearance", exact: true })).toBeVisible();
			await mouseBack();
			await expect(page.getByRole("dialog", { name: "Appearance", exact: true })).toHaveCount(0);
			await expect(page).toHaveURL(queueUrl);
			await openHostPanel("Archive");
			await expect(page.getByRole("button", { name: "Back to sessions", exact: true })).toBeVisible();
			await mouseBack();
			await expect(page.getByRole("button", { name: "Back to sessions", exact: true })).toHaveCount(0);
			await expect(page).toHaveURL(queueUrl);
			// Simulate the macOS renderer binding. The Linux runner cannot perform
			// native macOS caret movement, so verify that editing stays unconsumed.
			await page.getByRole("button", { name: "Work item", exact: true }).click();
			const prompt = page.getByRole("textbox", { name: "Work item prompt", exact: true });
			await prompt.fill("Retain this unfinished draft and its attachment");
			await page.getByLabel("Work item attachments", { exact: true }).setInputFiles({ name: "back-review-spec.txt", mimeType: "text/plain", buffer: Buffer.from("retained specification") });
			await expect(page.getByRole("button", { name: "Remove back-review-spec.txt", exact: true })).toBeVisible();
			for (const panel of ["Archive", "Work item defaults"]) {
				await openHostPanel(panel);
				if (panel === "Archive") await expect(page.getByRole("heading", { name: panel, exact: true })).toBeVisible();
				await mouseBack();
				await expect(page.getByRole("button", { name: "Back to sessions", exact: true })).toHaveCount(0);
				await expect(page.getByRole("dialog", { name: "New work item", exact: true })).toBeVisible();
				await expect(prompt).toHaveValue("Retain this unfinished draft and its attachment");
				await expect(page.getByRole("button", { name: "Remove back-review-spec.txt", exact: true })).toBeVisible();
				await expect(page).toHaveURL(queueUrl);
				await page.screenshot({ path: join(evidence, `navigation-covered-${panel === "Archive" ? "archive" : "defaults"}-draft.png`) });
			}
			await page.evaluate(() => {
				window.__reviewPlatform = { platform: Object.getOwnPropertyDescriptor(navigator, "platform"), userAgent: Object.getOwnPropertyDescriptor(navigator, "userAgent") };
				Object.defineProperty(navigator, "platform", { configurable: true, get: () => "MacIntel" });
				Object.defineProperty(navigator, "userAgent", { configurable: true, get: () => "Macintosh" });
			});
			try {
				await prompt.focus();
				for (const metaKey of [false, true]) {
					const consumed = await prompt.evaluate((element, metaKey) => {
						const key = new KeyboardEvent("keydown", { key: "ArrowLeft", code: "ArrowLeft", altKey: true, metaKey, bubbles: true, cancelable: true });
						element.dispatchEvent(key); return key.defaultPrevented;
					}, metaKey);
					assert.equal(consumed, false);
					await expect(prompt).toBeFocused();
					await expect(prompt).toHaveValue("Retain this unfinished draft and its attachment");
					await expect(page.getByRole("button", { name: "Remove back-review-spec.txt", exact: true })).toBeVisible();
				}
				await page.screenshot({ path: join(evidence, "navigation-mac-option-draft.png") });
				await prompt.evaluate(element => element.dispatchEvent(new KeyboardEvent("keydown", { key: "[", code: "BracketLeft", metaKey: true, bubbles: true, cancelable: true })));
				await expect(page.getByRole("dialog", { name: "New work item", exact: true })).toHaveCount(0);
			} finally {
				await page.evaluate(() => {
					for (const name of ["platform", "userAgent"]) {
						const original = window.__reviewPlatform[name];
						if (original) Object.defineProperty(navigator, name, original); else delete navigator[name];
					}
					delete window.__reviewPlatform;
				});
			}
			await page.getByRole("button", { name: "Work item", exact: true }).click();
			await expect(prompt).toHaveValue("");
			await expect(page.getByRole("button", { name: "Remove back-review-spec.txt", exact: true })).toHaveCount(0);
			await page.getByRole("button", { name: "Cancel", exact: true }).click();

			showLibraryFixture = true; showRenderFixture = true; await page.reload();
			await page.getByRole("button", { name: "Artifacts in Smoke project on ASB smoke", exact: true }).click();
			await expect(page).toHaveURL(/project\/smoke-project\/artifacts$/);
			const libraryUrl = page.url();
			const libraryIndex = await page.evaluate(() => history.state.__TSR_index);
			const timeOrigin = await page.evaluate(() => performance.timeOrigin);
			assert.ok(libraryIndex > 0);
			await page.getByRole("heading", { name: "Smoke agent", exact: true }).getByRole("button").click();
			await page.getByRole("button", { name: /^tldr-synthesis\.md/ }).first().click();
			await expect(page.getByRole("heading", { name: "TLDR synthesis", exact: true })).toBeVisible();
			await page.getByRole("link", { name: "View transcript for Smoke agent", exact: true }).click();
			await expect(page).toHaveURL(sessionUrl);
			await expect.poll(() => page.evaluate(() => history.state.__TSR_index)).toBe(libraryIndex + 1);
			await page.getByRole("button", { name: "Expand preview", exact: true }).click();
			const html = page.getByRole("dialog", { name: "Remote rendered page", exact: true });
			const notes = page.frameLocator('iframe[title="Remote rendered page"]').getByRole("textbox", { name: "Preview notes", exact: true });
			await notes.fill("Retained after indexed transcript navigation");
			await sideButton("back", 500, 350);
			await expect(html).toHaveCount(0);
			await expect(page).toHaveURL(sessionUrl);
			await expect(notes).toHaveValue("Retained after indexed transcript navigation");
			await expect.poll(() => page.evaluate(() => history.state.__TSR_index)).toBe(libraryIndex + 1);
			await mouseBack();
			await expect(page).toHaveURL(libraryUrl);
			await expect.poll(() => page.evaluate(() => history.state.__TSR_index)).toBe(libraryIndex);
			await mouseForward();
			await expect(page).toHaveURL(sessionUrl);
			await page.getByRole("link", { name: "Read TLDR report", exact: true }).click();
			await expect(page.getByRole("heading", { name: "TLDR synthesis", exact: true })).toBeVisible();
			await page.getByRole("link", { name: "Read archived agent report", exact: true }).click();
			await expect(page).toHaveURL(/session\/smoke-session\?agent=smoke-library-child$/);
			await expect(page.getByTestId("task-agent-surface")).toBeVisible();
			await expect(page.getByRole("heading", { name: "Archived research output", exact: true })).toBeVisible();
			await expect.poll(() => page.evaluate(() => history.state.__TSR_index)).toBe(libraryIndex + 2);
			await page.screenshot({ path: join(evidence, "navigation-indexed-agent-artifact.png") });
			await mouseBack();
			await expect(page.getByRole("heading", { name: "Archived research output", exact: true })).toHaveCount(0);
			await mouseBack();
			await expect(page.getByRole("tab", { name: /^Smoke agent ·/, selected: true })).toBeVisible();
			await mouseBack();
			await expect(page).toHaveURL(sessionUrl);
			assert.equal(await page.evaluate(() => performance.timeOrigin), timeOrigin, "Indexed hash navigation must not reload through an incorrect rollback");
		}
		await page.screenshot({ path: join(evidence, "navigation-queue-result.png") });
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "Mouse Back navigation", baseline: navigationBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	if (renderPreviewFocus) {
		await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1000));
		await page.getByRole("complementary", { name: "Navigation", exact: true }).getByRole("button", { name: "Smoke agent", exact: true }).click();
		// CDP key dispatch bypasses Electron/browser modal Escape handling.
		const pressEscape = () => app.evaluate(({ BrowserWindow }) => {
			const window = BrowserWindow.getAllWindows()[0];
			window.focus();
			window.webContents.sendInputEvent({ type: "keyDown", keyCode: "Escape" });
			window.webContents.sendInputEvent({ type: "keyUp", keyCode: "Escape" });
		});
		const frame = page.locator('iframe[title="Remote rendered page"]');
		const notes = page.frameLocator('iframe[title="Remote rendered page"]').getByRole("textbox", { name: "Preview notes" });
		await expect(notes).toBeVisible({ timeout: 45000 });
		if (renderSourceBytes) {
			assert.equal(Buffer.byteLength(renderSourceHTML), renderSourceBytes);
			const body = page.frameLocator('iframe[title="Remote rendered page"]').locator("body");
			await expect(body).toHaveAttribute("data-script-ran", "yes");
			await expect(body).toHaveAttribute("data-network", "blocked");
			await expect.poll(() => page.frameLocator('iframe[title="Remote rendered page"]').locator("img").evaluateAll(images => images.every(image => image.complete && image.naturalWidth > 0))).toBe(true);
			assert.equal(await frame.getAttribute("sandbox"), "allow-scripts");
		}
		await notes.fill("Kept preview state");
		if (process.env.AO_THIN_SMOKE_ARTIFACT_REFERENCE_REVIEW === "1") {
			const originalFrame = await frame.elementHandle();
			for (let check = 0; check < 2; check++) {
				const probes = requests.filter(([method, path]) => method === "GET" && path === "/healthz").length;
				await page.evaluate(() => window.dispatchEvent(new Event("ao:remote-host-check")));
				await expect.poll(() => requests.filter(([method, path]) => method === "GET" && path === "/healthz").length).toBeGreaterThan(probes);
				await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
				assert.equal(await originalFrame.evaluate(element => element.isConnected), true);
				await expect(notes).toHaveValue("Kept preview state");
			}
		}

		await page.screenshot({ path: join(evidence, `render-preview-inline-${renderPreviewBaseline ? "before" : "after"}.png`) });
		if (process.env.AO_THIN_SMOKE_ARTIFACT_REFERENCE_REVIEW === "1") {
			assert.deepEqual(errors, []);
			console.log(JSON.stringify({ scope: "Host checks retain iframe state", checks: 2, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
			return;
		}
		await page.getByRole("button", { name: "Expand preview", exact: true }).click();
		await page.getByRole("button", { name: "Reduce preview", exact: true }).scrollIntoViewIfNeeded();
		await page.screenshot({ path: join(evidence, `render-preview-expanded-${renderPreviewBaseline ? "before" : "after"}.png`) });
		if (!renderPreviewBaseline) {
			const dialog = page.getByRole("dialog", { name: "Remote rendered page", exact: true });
			const checkSize = async () => {
				const bounds = await dialog.boundingBox();
				const viewport = await page.evaluate(() => ({ width: innerWidth, height: innerHeight }));
				assert.ok(Math.abs(bounds.x) < 1 && Math.abs(bounds.y) < 1 && Math.abs(bounds.width - viewport.width) < 1 && Math.abs(bounds.height - viewport.height) < 1, "HTML preview must fill the app window");
			};
			await checkSize();
			assert.equal(await page.evaluate(() => document.fullscreenElement !== null), false);
			await expect(notes).toHaveValue("Kept preview state");
			if (renderSourceBytes) {
				await page.getByRole("button", { name: "Reduce preview", exact: true }).click();
				await expect(dialog).toHaveCount(0);
				await expect(notes).toHaveValue("Kept preview state");
				await page.getByRole("button", { name: "Expand preview", exact: true }).focus();
				await page.keyboard.press("Enter");
				await checkSize();
				await expect(notes).toHaveValue("Kept preview state");
				assert.deepEqual(errors, []);
				console.log(JSON.stringify({ scope: "Large render source", sourceBytes: renderSourceBytes, ok: true, osSandbox: sandbox.enabled, network: "blocked", evidence, errors }));
				return;
			}
			const previewUrl = page.url();
			const input = await page.context().newCDPSession(page);
			await input.send("Input.dispatchMouseEvent", { type: "mousePressed", x: 10, y: 10, button: "back", buttons: 8, clickCount: 1 });
			await input.send("Input.dispatchMouseEvent", { type: "mouseReleased", x: 10, y: 10, button: "back", buttons: 0, clickCount: 1 });
			await expect(dialog).toHaveCount(0);
			await expect(page).toHaveURL(previewUrl);
			await expect(notes).toHaveValue("Kept preview state");
			await page.getByRole("button", { name: "Expand preview", exact: true }).click();
			// Input inside the opaque iframe cannot bubble to the renderer listener.
			await input.send("Input.dispatchMouseEvent", { type: "mousePressed", x: 500, y: 350, button: "back", buttons: 8, clickCount: 1 });
			await input.send("Input.dispatchMouseEvent", { type: "mouseReleased", x: 500, y: 350, button: "back", buttons: 0, clickCount: 1 });
			await expect(dialog).toHaveCount(0);
			await expect(page).toHaveURL(previewUrl);
			await expect(notes).toHaveValue("Kept preview state");
			await page.getByRole("button", { name: "Expand preview", exact: true }).click();
			await notes.click();
			await pressEscape();
			await expect(dialog).toHaveCount(0);
			await expect(notes).toBeVisible();
			await expect(notes).toHaveValue("Kept preview state");
			await page.screenshot({ path: join(evidence, "render-preview-escape-after.png") });
			await page.getByRole("button", { name: "Expand preview", exact: true }).focus();
			await page.keyboard.press("Enter");
			await expect(dialog).toBeVisible();
			await dialog.getByRole("button", { name: "Reduce preview", exact: true }).focus();
			await pressEscape();
			await expect(dialog).toHaveCount(0);
			await expect(notes).toBeVisible();
			await page.screenshot({ path: join(evidence, "render-preview-header-escape-after.png") });
			await page.getByRole("button", { name: "Expand preview", exact: true }).click();
			await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1100, 750));
			await checkSize();
			await page.screenshot({ path: join(evidence, "render-preview-resized-after.png") });
			await page.getByRole("button", { name: "Reduce preview", exact: true }).click();
			await expect(dialog).toHaveCount(0);
			await expect(notes).toBeVisible();
			await expect(notes).toHaveValue("Kept preview state");
			assert.equal(await frame.evaluate(element => element.style.height), "300px");
		} else {
			await notes.click();
			await pressEscape();
			await expect(page.getByRole("button", { name: "Reduce preview", exact: true })).toBeVisible();
			await page.screenshot({ path: join(evidence, "render-preview-escape-before.png") });
		}
		assert.equal(requests.some(([method, path]) => method === "POST" && path.endsWith("/conversation/interrupt")), false, "Closing an HTML preview must not interrupt the running agent");
		assert.deepEqual(errors, []);
		assert.equal(requests.some(([method, path]) => method === "POST" && path.endsWith("/conversation/messages")), false);
		console.log(JSON.stringify({ scope: "Full-app HTML preview", sourceBytes: renderSourceBytes, baseline: renderPreviewBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	if (artifactImagesFocus) {
		await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1000));
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
		const card = page.getByRole("button", { name: "Open chart.svg, created in this turn", exact: true });
		await expect(card).toBeVisible();
		await card.click();
		if (artifactImagesBaseline) {
			await expect(page.getByRole("button", { name: "Maximize", exact: true })).toBeVisible();
			await page.screenshot({ path: join(evidence, "artifact-chat-before.png") });
			await page.getByRole("button", { name: "Back to artifacts", exact: true }).click();
		} else {
			const dialog = page.getByRole("dialog", { name: "chart.svg", exact: true });
			await expect(dialog).toBeVisible();
			await expect.poll(() => dialog.getByRole("img").evaluate(img => img.naturalWidth)).toBeGreaterThan(0);
			await expect(dialog).toContainText("4 / 4");
			await page.screenshot({ path: join(evidence, "artifact-chat-after.png") });
			await page.keyboard.press("ArrowLeft");
			await expect(page.getByRole("dialog")).toContainText("3 / 4");
			await page.keyboard.press("ArrowLeft");
			await page.keyboard.press("ArrowLeft");
			await expect(page.getByRole("dialog")).toContainText("1 / 4");
			await page.keyboard.press("ArrowRight");
			await expect(page.getByRole("dialog")).toContainText("2 / 4");
			await page.keyboard.press("Escape");
			await expect(page.getByRole("dialog")).toHaveCount(0);
			await expect(card).toBeFocused();
			const openInspector = page.getByRole("button", { name: "Open inspector panel", exact: true });
			if (await openInspector.count()) await openInspector.click();
			await page.getByRole("tab", { name: "Artifacts", exact: true }).click({ timeout: 15000 });
		}
		const assetCard = page.getByRole("button", { name: /^chart\.svg/ });
		await expect(assetCard).toBeVisible();
		await assetCard.click();
		if (artifactImagesBaseline) {
			await expect(page.getByRole("button", { name: "Maximize", exact: true })).toBeVisible();
			await page.screenshot({ path: join(evidence, "artifact-assets-before.png") });
		} else {
			const dialog = page.getByRole("dialog", { name: "chart.svg", exact: true });
			await expect(dialog).toBeVisible();
			await page.screenshot({ path: join(evidence, "artifact-assets-after.png") });
			const fullImage = dialog.getByRole("img");
			await dialog.getByRole("button", { name: "Zoom in", exact: true }).click();
			await expect(fullImage).toHaveCSS("transform", /matrix\(1\.1,/);
			await page.keyboard.press(process.platform === "darwin" ? "Meta+=" : "Control+=");
			await expect(dialog.getByRole("button", { name: "Reset zoom", exact: true })).toHaveText("125%");
			await page.mouse.move(800, 500);
			const beforePan = await fullImage.getAttribute("style");
			await page.mouse.down();
			await page.mouse.move(850, 540, { steps: 5 });
			await page.mouse.up();
			await expect.poll(() => fullImage.getAttribute("style")).not.toBe(beforePan);
			await fullImage.evaluate(image => image.dispatchEvent(new WheelEvent("wheel", { bubbles: true, cancelable: true, ctrlKey: true, deltaY: -25, clientX: 800, clientY: 500 })));
			await expect(dialog.getByRole("button", { name: "Reset zoom", exact: true })).not.toHaveText("125%");
			await page.screenshot({ path: join(evidence, "artifact-assets-zoom-after.png") });
			await dialog.getByRole("button", { name: "Reset zoom", exact: true }).click();
			await expect(fullImage).toHaveCSS("transform", "none");
			await page.keyboard.press("Escape");
			await expect(dialog).toHaveCount(0);
			await expect(assetCard).toBeFocused();
		}
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "Direct expanded artifact images", baseline: artifactImagesBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	if (chatImagesFocus) {
		await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1000));
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
		const thumbnail = page.getByRole("button", { name: "Open image: Second image", exact: true });
		await expect(thumbnail).toBeVisible();
		await expect.poll(() => thumbnail.locator("img").evaluate((img) => img.naturalWidth)).toBeGreaterThan(0);
		await page.screenshot({ path: join(evidence, `chat-images-thumbnails-${chatImagesBaseline ? "before" : "after"}.png`) });
		await thumbnail.click();
		const dialog = page.getByRole("dialog");
		await expect(dialog).toBeVisible();
		await expect(dialog.getByRole("img")).toHaveAttribute("alt", "Second image");
		await page.screenshot({ path: join(evidence, `chat-images-open-${chatImagesBaseline ? "before" : "after"}.png`) });
		if (chatImagesBaseline) {
			await expect(dialog.getByRole("button", { name: "Next image", exact: true })).toHaveCount(0);
		} else {
			const bounds = await dialog.boundingBox();
			const viewport = await page.evaluate(() => ({ width: innerWidth, height: innerHeight }));
			assert.ok(Math.abs(bounds.width - viewport.width) < 1 && Math.abs(bounds.height - viewport.height) < 1, "Image viewer must fill the app window");
			await expect(dialog).toContainText("2 / 3");
			await page.keyboard.press("ArrowRight");
			await expect(dialog.getByRole("img")).toHaveAttribute("alt", "Third image");
			await expect(dialog.getByRole("button", { name: "Next image", exact: true })).toBeDisabled();
			await page.screenshot({ path: join(evidence, "chat-images-next-after.png") });
			await page.keyboard.press("ArrowRight");
			await expect(dialog).toContainText("3 / 3");
			await dialog.getByRole("button", { name: "Previous image", exact: true }).click();
			await page.keyboard.press("ArrowLeft");
			await expect(dialog.getByRole("img")).toHaveAttribute("alt", "First image");
			await expect(dialog.getByRole("button", { name: "Previous image", exact: true })).toBeDisabled();
			await page.screenshot({ path: join(evidence, "chat-images-previous-after.png") });
			await dialog.getByRole("button", { name: "Next image", exact: true }).click();
			await expect(dialog.getByRole("img")).toHaveAttribute("alt", "Second image");
		}
		await page.keyboard.press("Escape");
		await expect(dialog).toHaveCount(0);
		if (!chatImagesBaseline) await expect(thumbnail).toBeFocused();
		await thumbnail.click();
		await page.getByRole("dialog").getByRole("button", { name: "Close", exact: true }).click();
		await expect(dialog).toHaveCount(0);
		assert.deepEqual(errors, []);
		assert.equal(requests.some(([method, path]) => method === "POST" && path.endsWith("/conversation/messages")), false);
		console.log(JSON.stringify({ scope: "Maximized chat image gallery", baseline: chatImagesBaseline, ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	if (largeHtmlFocus) {
		await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1000));
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
		if (pagedHtmlFocus && !pagedHtmlBaseline) {
			await page.evaluate(() => {
				window.__htmlParseSizes = [];
				const parse = DOMParser.prototype.parseFromString;
				DOMParser.prototype.parseFromString = function(input, type) { if (type === "text/html") window.__htmlParseSizes.push(String(input).length); return parse.call(this, input, type); };
			});
			await page.getByRole("link", { name: "Read TLDR report", exact: true }).hover();
			await expect.poll(() => page.evaluate(() => window.__htmlParseSizes.length)).toBeGreaterThan(0);
			assert.ok((await page.evaluate(() => window.__htmlParseSizes)).every(size => size <= 64 * 1024));
		}
		await page.getByRole("link", { name: "Read TLDR report", exact: true }).click();
		await page.getByRole("button", { name: "Maximize", exact: true }).click();
		if (pagedHtmlBaseline) {
			await expect(page.getByText(/File is too large to preview/)).toBeVisible();
			await page.screenshot({ path: join(evidence, "large-html-sections-before.png") });
			assert.deepEqual(errors, []);
			console.log(JSON.stringify({ scope: "Large HTML before sectioned source", ok: true, bytes: Buffer.byteLength(artifactText), osSandbox: sandbox.enabled, evidence, errors }));
			return;
		}
		if (pagedHtmlFocus) {
			const source = page.locator('pre[aria-label="large-report.html"]');
			await expect(source).toContainText("Section 1 source data");
			await expect(page.getByText(/File is too large to preview/)).toHaveCount(0);
			await expect(page.locator("diffs-container")).toHaveCount(0);
			await page.getByRole("button", { name: "Next section", exact: true }).click();
			await expect(source).toContainText("Section 2 source data");
			await page.getByRole("button", { name: "Previous section", exact: true }).click();
			await expect(source).toContainText("Section 1 source data");
			await page.screenshot({ path: join(evidence, "large-html-sections.png") });
			// Keep a real scroll position and selection through a slow unchanged
			// background range read, after the shared query becomes stale.
			await page.waitForTimeout(10_100);
			await source.evaluate(element => {
				let scroller = element.parentElement;
				while (scroller && !(scroller.scrollHeight > scroller.clientHeight + 1500 && /auto|scroll/.test(getComputedStyle(scroller).overflowY))) scroller = scroller.parentElement;
				if (!scroller) throw new Error("No source scroll container");
				scroller.scrollTop = 1200;
				const selection = getSelection(), range = document.createRange();
				range.setStart(element.firstChild, 2000); range.setEnd(element.firstChild, 2020);
				selection.removeAllRanges(); selection.addRange(range);
				window.__htmlSourceRefresh = { element, scroller, scrollTop: scroller.scrollTop, selected: selection.toString() };
			});
			const assertRetainedSource = async () => {
				await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
				assert.deepEqual(await page.evaluate(() => {
					const state = window.__htmlSourceRefresh;
					return { mounted: state.element.isConnected, scroll: state.scroller.scrollTop === state.scrollTop && state.scrollTop > 0, selection: getSelection().toString() === state.selected && state.selected.length > 0 };
				}), { mounted: true, scroll: true, selection: true });
			};
			let releaseRange;
			htmlRangeGate = new Promise(resolve => { releaseRange = resolve; });
			const rangesBefore = htmlRanges.length;
			const unchangedResponse = page.waitForResponse(response => response.status() === 206 && new URL(response.url()).pathname.endsWith(`/${artifactPath}`), { timeout: 15000 });
			try {
				await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
				await expect.poll(() => htmlRanges.length).toBeGreaterThan(rangesBefore);
				await assertRetainedSource();
				console.log("HTML sections: source, scroll and selection retained during delayed read");
				await page.screenshot({ path: join(evidence, "large-html-background-refresh.png") });
			} finally { htmlRangeGate = undefined; releaseRange(); }
			await (await unchangedResponse).finished();
			await assertRetainedSource();
			console.log("HTML sections: unchanged background refresh complete");
			for (let section = 2; section <= 21; section++) {
				await page.getByRole("button", { name: "Next section", exact: true }).click();
				await expect(source).toContainText(section === 21 ? "End of report" : `Section ${section} source data`);
				assert.ok((await source.textContent()).length <= 64 * 1024 + 3);
			}
			await expect(page.getByRole("button", { name: "Next section", exact: true })).toBeDisabled();
			artifactText = artifactText.replace("End of report", "New of report");
			assert.equal(Buffer.byteLength(artifactText), Buffer.byteLength(originalArtifactText));
			await page.waitForTimeout(10_100);
			await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
			await expect(source).toContainText("New of report");
			await page.getByRole("button", { name: artifactPath, exact: true }).press("ArrowDown");
			await expect(page.getByRole("menu").last()).toBeVisible();
			await expect(page.getByRole("menuitem", { name: "Edit file", exact: true })).toHaveCount(0);
			await page.keyboard.press("Escape");
			assert.ok(htmlRanges.every(([start,end]) => end-start+1 <= 64 * 1024 + 3));
			await page.screenshot({ path: join(evidence, "large-html-final-section.png") });
			// A shorter rewrite still needs sections, but no longer has section 21.
			artifactText = artifactText.slice(0, 18 * 64 * 1024).replace("Section 1 source data", "Shorter report source");
			assert.ok(Buffer.byteLength(artifactText) > 1024 * 1024);
			await page.waitForTimeout(10_100);
			await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
			await expect(source).toContainText("Shorter report source");
			await expect(page.getByRole("button", { name: "Previous section", exact: true })).toBeDisabled();
			await expect(page.getByRole("button", { name: "Next section", exact: true })).toBeEnabled();
			assert.equal(htmlUnsatisfiedRanges, 1);
			await page.screenshot({ path: join(evidence, "large-html-shorter-report.png") });
			assert.deepEqual(errors, []);
			console.log(JSON.stringify({ scope: "Bounded large HTML source", ok: true, osSandbox: sandbox.enabled, bytes: Buffer.byteLength(originalArtifactText), shorterBytes: Buffer.byteLength(artifactText), sections: 21, boundedHover: true, retainedScrollAndSelection: true, shrinkRecovery: true, ranges: htmlRanges.length, evidence, errors }));
			return;
		}
		if (largeHtmlBaseline) await expect(page.getByText(/File is too large to preview/)).toBeVisible();
		else {
			await expect(page.locator("diffs-container")).toBeVisible();
			await expect.poll(() => page.locator("diffs-container").evaluate(element => element.shadowRoot?.textContent?.includes("End of report"))).toBe(true);
			await expect(page.getByText(/File is too large to preview/)).toHaveCount(0);
			const mountedSource = await page.locator("diffs-container").elementHandle();
			const contains = text => page.locator("diffs-container").evaluate((element, text) => element.shadowRoot?.textContent?.includes(text), text);
			const checkReadOnly = async () => {
				await page.getByRole("button", { name: artifactPath, exact: true }).press("ArrowDown");
				await expect(page.getByRole("menu").last()).toBeVisible();
				await expect(page.getByRole("menuitem", { name: "Edit file", exact: true })).toHaveCount(0);
				await page.keyboard.press("Escape");
				await expect(page.getByRole("menu")).toHaveCount(0);
			};
			const refresh = async () => {
				// Exercise the app's focus-refetch listener after normal staleness;
				// retain the viewer instead of reloading or navigating away.
				await page.waitForTimeout(10_100);
				const response = page.waitForResponse(response => new URL(response.url()).pathname.endsWith(`/${artifactPath}`) && response.request().method() === "GET");
				await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
				await (await response).finished();
				await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
			};
			await refresh();
			await expect.poll(() => contains("Large HTML report")).toBe(true);
			artifactText = artifactText.replace("Large HTML report", "Fresh HTML report");
			assert.equal(Buffer.byteLength(artifactText), Buffer.byteLength(originalArtifactText));
			await refresh();
			await expect.poll(() => contains(largeHtmlRefreshBaseline ? "Large HTML report" : "Fresh HTML report")).toBe(true);
			await expect.poll(() => contains(largeHtmlRefreshBaseline ? "Fresh HTML report" : "Large HTML report")).toBe(false);
			assert.equal(await page.locator("diffs-container").evaluate((element, mounted) => element === mounted, mountedSource), true);
			await checkReadOnly();
		}
		await page.screenshot({ path: join(evidence, `large-html-${largeHtmlBaseline ? "before" : "after"}.png`) });
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "Large HTML artifact preview", baseline: largeHtmlBaseline, refreshBaseline: largeHtmlRefreshBaseline, mountedRefresh: !largeHtmlBaseline, unchangedControl: !largeHtmlBaseline, bytes: Buffer.byteLength(artifactText), ok: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	if (markdownFocus) {
		await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1000));
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
		await page.getByRole("link", { name: "Read TLDR report", exact: true }).click();
		await expect(page.getByRole("heading", { name: "TLDR synthesis", exact: true })).toBeVisible();
		await page.getByRole("button", { name: "Maximize", exact: true }).click();
		const documentBody = page.locator(".markdown-body.ao-markdown");
		await expect(page.getByRole("img", { name: "Evidence", exact: true })).toBeVisible();
		const width = () => documentBody.evaluate(element => ({ width: element.getBoundingClientRect().width, maxWidth: getComputedStyle(element).maxWidth }));
		assert.equal((await width()).maxWidth, markdownBaseline ? "832px" : "1280px");
		// Exercise the real saved preference while retaining the expanded preview.
		for (const [preset, expected] of [["normal", "768px"], ["wide", "1024px"], ["wider", "1280px"], ["full", "none"]]) {
			await page.evaluate(value => { localStorage.setItem("ao.thin.chat-width.v1", value); window.dispatchEvent(new Event("ao:thin-chat-width")); }, preset);
			await expect.poll(async () => (await width()).maxWidth).toBe(markdownBaseline ? "832px" : expected);
			await page.screenshot({ path: join(evidence, `markdown-expanded-${preset}.png`) });
		}
		const full = await width();
		if (!markdownBaseline) assert.ok(full.width > 1300, `Full document too narrow: ${full.width}`);
		if (markdownBaseline) {
			await page.getByRole("img", { name: "Evidence", exact: true }).click();
			await expect(page.getByRole("dialog", { name: "Evidence", exact: true })).toHaveCount(0);
			await page.screenshot({ path: join(evidence, "markdown-image-click.png") });
		} else {
			const opener = page.getByRole("button", { name: "Open image: Evidence", exact: true });
			await opener.click();
			const imageDialog = page.getByRole("dialog", { name: "Evidence", exact: true });
			await expect(imageDialog).toBeVisible();
			await expect.poll(() => imageDialog.getByRole("img").evaluate(image => image.complete && image.naturalWidth > 0)).toBe(true);
			await page.screenshot({ path: join(evidence, "markdown-image-click.png") });
			await page.keyboard.press("Escape");
			await expect(imageDialog).toHaveCount(0);
			await expect(page.getByRole("button", { name: "Return to panel", exact: true })).toBeVisible();
			await opener.focus();
			await page.keyboard.press("Enter");
			await expect(imageDialog).toBeVisible();
			await imageDialog.getByRole("button", { name: "Close", exact: true }).click();
			await expect(imageDialog).toHaveCount(0);
			await expect(page.getByRole("heading", { name: "TLDR synthesis", exact: true })).toBeVisible();
			await page.getByRole("button", { name: "Return to panel", exact: true }).click();
			await openSettings();
			await page.getByRole("radio", { name: "Wide", exact: true }).check();
			await page.getByRole("button", { name: "Close settings", exact: true }).press("Enter");
			await expect(page.getByRole("dialog", { name: "Appearance", exact: true })).toHaveCount(0);
			await page.getByRole("button", { name: "Maximize", exact: true }).click();
			await expect.poll(async () => (await width()).maxWidth).toBe("1024px");
			await page.reload();
			await page.getByRole("link", { name: "Read TLDR report", exact: true }).click();
			await page.getByRole("button", { name: "Maximize", exact: true }).click();
			await expect.poll(async () => (await width()).maxWidth).toBe("1024px");
		}
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "Expanded Markdown and images", baseline: markdownBaseline, ok: true, osSandbox: sandbox.enabled, full, evidence, errors }));
		return;
	}
	if (goalFocus) {
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
		await expect(page.getByText("Remote smoke reply", {exact:false}).first()).toBeVisible();
		const panel = page.getByRole("region", {name:"Goal", exact:true});
		if (goalBaseline) {
			await expect(panel).toHaveCount(0);
			await page.screenshot({path:join(evidence,"goal-before.png")});
		} else {
			await expect(panel.getByRole("status")).toHaveText("Active");
			await page.screenshot({path:join(evidence,"goal-active-collapsed.png")});
			await panel.locator("summary").click();
			await expect(panel.getByText("12,340 of 100,000 tokens · 2m 5s elapsed")).toBeVisible();
			await page.screenshot({path:join(evidence,"goal-active.png")});
			for (const [status,label] of [["paused","Paused"],["blocked","Blocked"],["usageLimited","Usage limited"],["budgetLimited","Budget limited"],["complete","Complete"]]) {
				fixtureGoal = {...fixtureGoal, status, reason:status === "blocked" ? "Waiting for repository access" : undefined};
				await expect(panel.getByRole("status")).toHaveText(label);
				await page.screenshot({path:join(evidence,`goal-${status}.png`)});
			}
			await page.reload();
			await expect(panel.getByRole("status")).toHaveText("Complete");
			fixtureGoal = {objective:"Verify the dsh continuation",status:"active",rounds:3,maxRounds:12,activation:"disarmed"};
			await expect(panel.getByRole("status")).toHaveText("Active");
			await panel.locator("summary").click();
			await expect(panel.getByText("3 of 12 rounds")).toBeVisible();
			await expect(panel.getByText(/Automatic continuation disarmed/)).toBeVisible();
			await page.screenshot({path:join(evidence,"goal-dsh.png")});
			fixtureGoal = undefined;
			await expect(panel).toHaveCount(0);
			await page.screenshot({path:join(evidence,"goal-cleared.png")});
		}
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({scope:"Goal status", baseline:goalBaseline, ok:true, osSandbox:sandbox.enabled, evidence, errors}));
		return;
	}
	if (orchestratorContextFocus) {
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-orchestrator"; });
		await expect(page.getByText("Remote smoke reply",{exact:true})).toBeVisible();
		const menu = async () => {
			await expect(page.getByRole("menu")).toHaveCount(0);
			await page.getByRole("button",{name:"Session actions",exact:true}).click();
			await expect(page.getByRole("menu")).toBeVisible();
		};
		await menu();
		if (orchestratorContextBaseline) {
			await expect(page.getByRole("menuitem",{name:"Remind orchestrator",exact:true})).toHaveCount(0);
			await page.screenshot({path:join(evidence,"orchestrator-menu-before.png")});
		} else {
			await expect(page.getByRole("menuitem",{name:"Remind orchestrator",exact:true})).toBeVisible();
			await expect(page.getByRole("menuitem",{name:"Reset orchestrator…",exact:true})).toBeVisible();
			await page.screenshot({path:join(evidence,"orchestrator-menu-after.png")});
			await page.getByRole("menuitem",{name:"Remind orchestrator",exact:true}).click();
			await expect(page.getByText("Orchestrator reminder sent",{exact:true})).toBeVisible();
			assert.equal(requests.filter(([method,path])=>method==="POST"&&path.endsWith("/remind")).length,1);
			await menu(); await page.getByRole("menuitem",{name:"Reset orchestrator…",exact:true}).click();
			await expect(page.getByRole("dialog")).toBeVisible();
			await page.screenshot({path:join(evidence,"orchestrator-reset-confirmation.png")});
			await page.getByRole("button",{name:"Cancel",exact:true}).click();
			assert.equal(orchestratorReset,false);
			const field=page.getByRole("combobox",{name:"Message the agent",exact:true});
			await field.fill("/clear");await field.press("Enter");
			await expect(page.getByText(/cannot be used in Chat/)).toBeVisible();
			await expect(field).toHaveText("/clear");
			await page.screenshot({path:join(evidence,"orchestrator-clear-blocked.png")});
			await field.fill("");
			await menu(); await page.getByRole("menuitem",{name:"Reset orchestrator…",exact:true}).click();
			await page.getByRole("button",{name:"Reset orchestrator",exact:true}).click();
			await expect(page).toHaveURL(/session\/smoke-orchestrator-new$/);
			await expect(page.getByRole("dialog")).toHaveCount(0);
			assert.equal(orchestratorReset,true);
			await page.screenshot({path:join(evidence,"orchestrator-reset-complete.png")});
		}
		assert.deepEqual(errors,[]);
		console.log(JSON.stringify({scope:"orchestrator context",baseline:orchestratorContextBaseline,ok:true,osSandbox:sandbox.enabled,evidence,errors}));
		return;
	}
	if (monitorFocus) {
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
		await expect(page.getByText("Remote smoke reply", {exact:false}).first()).toBeVisible();
		const panel=page.getByRole("region",{name:"Commands in progress",exact:true});
		if (monitorBaseline) {
			await expect(panel).toHaveCount(0);
			await page.screenshot({path:join(evidence,"claude-monitor-before.png")});
			monitorPhase=2;await page.reload();await expect(panel).toHaveCount(0);
			await page.screenshot({path:join(evidence,"claude-monitor-output-before.png")});
			monitorPhase=4;await page.reload();await expect(panel).toHaveCount(0);
			await page.screenshot({path:join(evidence,"claude-monitor-stopped-before.png")});
		} else {
			await panel.getByText("1 command in progress",{exact:true}).click();
			await expect(panel.getByText("Background command · Job watch-smoke",{exact:true})).toBeVisible();
			await expect(panel.getByText("gh pr checks 42 --watch",{exact:true}).last()).toBeVisible();
			await expect(panel.getByText("No output yet. Waiting for the command to finish…",{exact:true})).toBeVisible();
			await page.screenshot({path:join(evidence,"claude-monitor-after.png")});
			monitorPhase=2;await page.reload();
			await panel.getByText("1 command in progress",{exact:true}).click();
			await expect(panel.getByText("Checks: 2 passed, 1 pending",{exact:true})).toBeVisible();
			await page.screenshot({path:join(evidence,"claude-monitor-output.png")});
			monitorPhase=4;await page.reload();await expect(panel).toHaveCount(0);
			await page.screenshot({path:join(evidence,"claude-monitor-stopped.png")});
		}
		assert.deepEqual(errors,[]);
		console.log(JSON.stringify({scope:"Claude Monitor background command",baseline:monitorBaseline,ok:true,osSandbox:sandbox.enabled,evidence,errors}));
		return;
	}
	if (sessionAgentsFocus) {
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-standalone"; });
		await expect(page.getByText("Remote smoke reply", { exact: true })).toBeVisible();
		await expect.poll(() => requests.some(([,path]) => path === "/api/v1/sessions/smoke-standalone/task-agents")).toBe(true);
		if (sessionAgentsBaseline) {
			await expect(page.getByRole("button", { name: "Add task agent", exact: true })).toHaveCount(0);
			await page.screenshot({path:join(evidence,"session-agents-before.png")});
		} else {
			const surface = page.getByTestId("task-agent-surface");
			const action = async (name, label) => {
				await page.getByRole("button",{name:`Actions for ${name}`,exact:true}).click();
				await page.getByRole("menuitem",{name:label,exact:true}).click();
				await expect(page.getByRole("menu")).toHaveCount(0);
			};
			for (const [name, mode] of [["Research", "Chat UI"], ["Terminal check", "Terminal UI"]]) {
				await page.getByRole("button",{name:"Add task agent",exact:true}).click();
				await surface.getByLabel("Agent name",{exact:true}).fill(name);
				await surface.getByRole("button",{name:"Session interface",exact:true}).click();
				await page.getByRole("menuitem",{name:mode,exact:true}).click();
				await expect(page.getByRole("menu")).toHaveCount(0);
				await surface.getByRole("button",{name:"Start empty",exact:true}).click();
				await expect(page.getByRole("tab",{name,exact:true})).toBeVisible();
				if (mode === "Chat UI") await expect(surface.getByText("Independent review history",{exact:true})).toBeVisible();
				else await expect(surface.locator(".xterm-helper-textarea")).toBeVisible();
				assert.equal(launches.at(-1).body.taskParentId,"smoke-standalone");
				assert.equal(taskAgents.at(-1).projectId,null);
			}
			await page.getByRole("tab",{name:"Research",exact:true}).click();
			await page.screenshot({path:join(evidence,"session-agents-after.png")});
			await action("Research","Fork agent");
			await expect(page.getByRole("tab",{name:"Fork of Research",exact:true})).toBeVisible();
			await action("Fork of Research","Lock");
			await expect(surface.getByRole("combobox",{name:"Message the agent"})).toHaveCount(0);
			await expect(page.getByText(/^Locked · History only/)).toBeVisible();
			const resumesBefore = requests.filter(([method,path])=>method === "POST" && path.endsWith("/resume-agent")).length;
			await action("Fork of Research","Unlock");
			await action("Fork of Research","Archive");
			await page.getByRole("button",{name:"Archived (1)",exact:true}).click();
			await page.getByRole("tab",{name:/Fork of Research.*archived/}).click();
			await action("Fork of Research","Restore");
			assert.equal(requests.filter(([method,path])=>method === "POST" && path.endsWith("/resume-agent")).length,resumesBefore);
			await page.reload();
			await expect(page.getByRole("tab",{name:"Research",exact:true})).toBeVisible();
			await page.getByRole("tab",{name:"Terminal check",exact:true}).click();
			await action("Terminal check","Lock");
			await expect(page.getByText("Saved task-agent terminal output",{exact:true})).toBeVisible();
			await page.screenshot({path:join(evidence,"session-agents-terminal-history.png")});
			const extraId = taskAgents.find(agent=>agent.displayName === "Terminal check").id;
			await page.evaluate(id=>{window.location.hash=`/host/smoke-asb/session/${id}`;},extraId);
			await expect.poll(()=>page.url().includes(`/session/smoke-standalone?agent=${extraId}`)).toBe(true);
			await expect(page.getByText("Saved task-agent terminal output",{exact:true})).toBeVisible();
			await page.getByRole("tab",{name:"Research",exact:true}).click();
			await expect(surface.getByText("Independent review history",{exact:true})).toBeVisible();
			await expect(page.getByRole("complementary").getByRole("button",{name:"Research",exact:true})).toHaveCount(0);
			showStandaloneRecordedFixture=true;
			await page.reload();
			await page.getByRole("tab",{name:"Research",exact:true}).click();
			const fileRequestsStart=requests.length;
			await surface.getByRole("button",{name:/Open .*child-owned.ts in Files/}).click();
			await expect(page.getByText(/^Recorded change ·/)).toBeVisible();
			await expect(page.getByRole("main")).toContainText("childRecorded");
			const recordedOwner=taskAgents.find(agent=>agent.displayName === "Research").id;
			assert.ok(requests.slice(fileRequestsStart).some(([method,path])=>method==="GET" && path===`/api/v1/sessions/${recordedOwner}/workspace/file`));
			assert.equal(requests.slice(fileRequestsStart).some(([,path])=>path==="/api/v1/sessions/smoke-standalone/workspace/file"),false);
			await page.screenshot({path:join(evidence,"session-agent-recorded-edit.png")});
			taskAgents.find(agent=>agent.displayName === "Research").artifactFiles=[libraryArtifact(taskAgents[0].id,"research-report.md")];
			await page.evaluate(()=>{window.location.hash="/host/smoke-asb/project/__standalone__/artifacts";});
			await expect(page.getByRole("button",{name:"research-report.md",exact:true})).toBeVisible();
			await expect(page.getByRole("heading",{name:"Research",exact:true})).toBeVisible();
			await page.screenshot({path:join(evidence,"session-agent-artifacts.png")});
		}
		assert.deepEqual(errors,[]);
		console.log(JSON.stringify({scope:"standalone session agent tabs",baseline:sessionAgentsBaseline,ok:true,osSandbox:sandbox.enabled,evidence,errors}));
		return;
	}
 if (multiReviewFocus) {
  await page.getByRole("button", {name:"Board in Smoke project on ASB smoke",exact:true}).click();
  await page.getByRole("button", {name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
  await page.getByRole("button", {name:"Work item",exact:true}).click();
  const editor=page.getByRole("dialog",{name:"New work item"});
  await editor.getByRole("textbox",{name:"Work item title"}).fill("Review cancellation");
  await editor.getByRole("textbox",{name:"Work item prompt"}).fill("Review cancellation and restart handling");
  await editor.getByRole("checkbox",{name:"Automatic review",exact:true}).check();
  await editor.getByRole("button",{name:"Reviewer model",exact:true}).scrollIntoViewIfNeeded();
  if (multiReviewBaseline) {
   await expect(editor.getByRole("button",{name:"Add adversarial reviewer",exact:true})).toHaveCount(0);
   await page.screenshot({path:join(evidence,"multi-review-before.png")});
  } else {
   const additionalReviewers=editor.locator("summary").filter({hasText:"Additional reviewers"});
   if(await additionalReviewers.count())await additionalReviewers.click();
   for (const number of [1,2]) {
    await editor.getByRole("button",{name:"Add adversarial reviewer",exact:true}).click();
    await editor.getByRole("button",{name:`Additional reviewer ${number} harness`,exact:true}).click();
    await page.getByRole("menuitem",{name:"OpenCode 2",exact:true}).click();
    await expect(editor.getByRole("button",{name:`Additional reviewer ${number} model`,exact:true})).toHaveText("Fixture model");
   }
   await editor.getByRole("button",{name:"Additional reviewer 2 model",exact:true}).click();
   await page.getByRole("menuitem",{name:"Fixture alternate",exact:true}).click();
   await editor.getByRole("button",{name:"Additional reviewer 1 model",exact:true}).scrollIntoViewIfNeeded();
   await page.screenshot({path:join(evidence,"multi-review-after.png")});
   await editor.getByRole("button",{name:"Add to queue",exact:true}).click();
   await expect(editor).toHaveCount(0);
   const saved=queueBriefs.get(queueFixture.items[0].id);
   assert.equal(saved.settings.additionalReviewers.length,2);
   assert.deepEqual(saved.settings.additionalReviewers.map(r=>[r.harness,r.agentConfig.model]),[["opencode-v2","fixture-model"],["opencode-v2","fixture-alternate"]]);
   await page.reload();
   await page.getByRole("button",{name:"Review cancellation and restart handling",exact:true}).click();
   const restored=page.getByRole("dialog",{name:"Work item",exact:true});
   await expect(restored.getByRole("button",{name:"Additional reviewer 2 model",exact:true})).toHaveText("Fixture alternate");
   await restored.getByRole("button",{name:"Remove additional reviewer 1",exact:true}).click();
   await restored.getByRole("button",{name:"Save changes",exact:true}).click();
   await expect(restored).toHaveCount(0);
   assert.equal(saved.settings.additionalReviewers.length,1);
  }
  if (multiReviewBaseline) await editor.getByRole("button",{name:"Close work item",exact:true}).click();
  await page.getByRole("button",{name:"Actions for Smoke project on ASB smoke",exact:true}).click();
  await page.getByRole("menuitem",{name:"Project settings",exact:true}).click();
  const projectDialog=page.getByRole("dialog");
  await projectDialog.getByRole("button",{name:"Agents",exact:true}).click();
  await projectDialog.getByRole("button",{name:"Reviewer model",exact:true}).scrollIntoViewIfNeeded();
  if (multiReviewBaseline) {
   await expect(projectDialog.getByRole("button",{name:"Add adversarial reviewer",exact:true})).toHaveCount(0);
  } else {
   await projectDialog.getByRole("button",{name:"Add adversarial reviewer",exact:true}).click();
   await projectDialog.getByRole("button",{name:"Additional reviewer 1 harness",exact:true}).click();
   await page.getByRole("menuitem",{name:"OpenCode 2",exact:true}).click();
   await expect.poll(()=>projectConfig.additionalReviewers?.[0]?.harness).toBe("opencode-v2");
   await projectDialog.getByRole("button",{name:"Additional reviewer 1 model",exact:true}).scrollIntoViewIfNeeded();
  }
  await page.screenshot({path:join(evidence,multiReviewBaseline?"multi-review-project-before.png":"multi-review-project-after.png")});
  assert.deepEqual(errors,[]);
  console.log(JSON.stringify({scope:"adversarial reviewer settings",baseline:multiReviewBaseline,ok:true,osSandbox:sandbox.enabled,noAgentStarted:true,evidence,errors}));return;
 }
	if (await page.getByRole("button", { name: "Back to sessions", exact: true }).count())
		await page.getByRole("button", { name: "Back to sessions", exact: true }).click();
	await page.getByRole("button", { name: "Board in Smoke project on ASB smoke", exact: true }).click();
	await expect(page).toHaveURL(/host\/smoke-asb\/project\/smoke-project/);
	await expect(page.getByText("Loading project…", { exact: true })).toHaveCount(0, { timeout: 20000 });
	await expect(page.getByText("Task total", { exact: true })).toBeVisible();
	const taskUsage = page.getByLabel(/^Task total across 4 agents, including archived tabs and reviewers\./);
	await expect(taskUsage).toContainText("1.6M tok");
	await expect(taskUsage).toContainText("$2.05");
	await expect(page.getByRole("button", { name: "Board in Smoke project on ASB smoke", exact: true })).toHaveAttribute(
		"aria-current",
		"page",
	);
	await expect(page.getByRole("complementary").getByRole("button", { name: "Orchestrator", exact: true })).toBeVisible();
	const projectRows = page.getByRole("complementary").getByRole("button", { name: /^(Orchestrator|Smoke pinned|Smoke agent)$/ });
	await expect(projectRows).toHaveCount(3);
	assert.deepEqual(await projectRows.evaluateAll(rows => rows.map(row => row.getAttribute("aria-label"))),
		["Orchestrator", "Smoke pinned", "Smoke agent"]);
	const artifactRow = page.getByRole("button", { name: "Artifacts in Smoke project on ASB smoke", exact: true });
	assert.deepEqual(await artifactRow.evaluate(row => Array.from(row.closest("ul").querySelectorAll("button")).slice(0,4).map(button=>button.textContent)),["Board","Work queue","Artifacts","Orchestrator"]);
	const orchestratorRow = page.getByRole("complementary").getByRole("button", { name: "Orchestrator", exact: true });
	await expect(orchestratorRow.locator("[data-orchestrator-icon] img")).toBeVisible();
	const labelLeft = async (row,label) => row.evaluate((button,text)=>Array.from(button.querySelectorAll("span")).find(span=>span.textContent===text).getBoundingClientRect().left,label);
	const taskLabelLeft = await labelLeft(page.getByRole("complementary").getByRole("button",{name:"Smoke pinned",exact:true}),"Smoke pinned");
	assert.ok(Math.abs(await labelLeft(artifactRow,"Artifacts")-taskLabelLeft)<1);
	assert.ok(Math.abs(await labelLeft(orchestratorRow,"Orchestrator")-taskLabelLeft)<1);
	await expect(page.getByRole("complementary").getByRole("button", { name: "Smoke ready", exact: true })).toBeVisible();
	const projectLabel = page.getByRole("button", { name: "Smoke project", exact: true });
	const boardRow = page.getByRole("button", { name: "Board in Smoke project on ASB smoke", exact: true });
	await expect(projectLabel).not.toHaveAttribute("aria-current");
	await page.screenshot({ path: join(evidence, "board-navigation-after.png") });
	await page.getByRole("button", { name: "Work queue in Smoke project on ASB smoke", exact: true }).click();
	await expect(page).toHaveURL(/project\/smoke-project\/queue$/);
	const queueUrl = page.url();
	await projectLabel.click();
	await expect(page).toHaveURL(queueUrl);
	await expect(boardRow).not.toHaveAttribute("aria-current");
	await page.screenshot({ path: join(evidence, "board-navigation-queue-after.png") });
	await boardRow.click();
	await expect(page.getByText("Task total", { exact: true })).toBeVisible();
	await expect(boardRow).toHaveAttribute("aria-current", "page");
	await page.getByRole("button", { name: "Completed (1)", exact: true }).click();
	await expect(page.getByRole("complementary").getByRole("button", { name: "Smoke merged", exact: true })).toBeVisible();
 if(process.env.AO_THIN_SMOKE_QUEUE_CATEGORIES_ONLY === "1"){
  const baseline=process.env.AO_THIN_SMOKE_QUEUE_CATEGORIES_BASELINE === "1";
  await page.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
  await page.getByRole("button",{name:"Work item",exact:true}).click();
  let editor=page.getByRole("dialog",{name:"New work item",exact:true});
  await editor.getByRole("textbox",{name:"Work item title"}).fill("Add work item categories");
  await editor.getByRole("textbox",{name:"Work item prompt"}).fill("Choose Feature, Bug, Chore or Other and show the category on the board.");
  if(!baseline){
   const category=editor.getByRole("combobox",{name:"Work item category"});
   assert.deepEqual(await category.locator("option").allTextContents(),["Feature","Bug","Chore","Other"]);
   await category.selectOption("feature");
  }
  await page.screenshot({path:join(evidence,"category-editor.png")});
  if(!baseline){
   await page.getByRole("button",{name:"Board in Smoke project on ASB smoke",exact:true}).click();
   await page.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
   editor=page.getByRole("dialog",{name:"New work item",exact:true});
   await expect(editor.getByRole("combobox",{name:"Work item category"})).toHaveValue("feature");
  }
  await editor.getByRole("button",{name:"Add to queue",exact:true}).click();await expect(editor).toHaveCount(0);
  const saved=queueFixture.items[0];
  if(!baseline)assert.equal(saved.category,"feature");
  for(const [index,category] of ["bug","chore","other"].entries()){
   const item={...saved,id:`category-${category}`,title:{bug:"Fix queue refresh",chore:"Update queue documentation",other:"Explore the next project"}[category],category,state:index===1?"in_progress":index===2?"completed":"pending",phase:index===1?"running":index===2?"completed":"pending",position:2048+index*1024};
   queueFixture.items.push(item);queueBriefs.set(item.id,{...item,prompt:saved.promptPreview,settings:queueSettingsFixture});
  }
  await page.reload();await expect(page.getByRole("heading",{name:/Work queue/})).toBeVisible();
  await page.getByRole("button",{name:"Completed items, 1",exact:true}).click();
  if(!baseline)for(const category of ["Feature","Bug","Chore","Other"])await expect(page.getByLabel(`Category: ${category}`,{exact:true})).toBeVisible();
  await page.screenshot({path:join(evidence,"category-board.png")});
  if(!baseline){
   await page.getByRole("button",{name:/Add work item categories Choose Feature/}).click();
   const edit=page.getByRole("dialog",{name:"Work item",exact:true});
   await expect(edit.getByRole("combobox",{name:"Work item category"})).toHaveValue("feature");
   await edit.getByRole("combobox",{name:"Work item category"}).selectOption("chore");
   await edit.getByRole("button",{name:"Save changes",exact:true}).click();await expect(edit).toHaveCount(0);
   assert.equal(queueBriefs.get(saved.id).category,"chore");
   await page.getByRole("button",{name:/Update queue documentation Choose Feature/}).click();
   const readOnly=page.getByRole("dialog",{name:"Work item",exact:true});
   await expect(readOnly.getByRole("combobox",{name:"Work item category"})).toBeDisabled();
  }
  assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"queue categories",baseline,ok:true,osSandbox:sandbox.enabled,noAgentStarted:true,evidence,errors}));return;
 }
 if(process.env.AO_THIN_SMOKE_QUEUE_ATTACHMENTS_ONLY === "1"){
  const baseline=process.env.AO_THIN_SMOKE_QUEUE_ATTACHMENTS_BASELINE === "1";
  await page.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
  await page.getByRole("button",{name:"Work item",exact:true}).click();
  let editor=page.getByRole("dialog",{name:"New work item",exact:true});
  await editor.getByRole("textbox",{name:"Work item title"}).fill("Implement the attached specification");
  await editor.getByRole("textbox",{name:"Work item prompt"}).fill("Use the attached design and specification to implement the change.");
  await page.screenshot({path:join(evidence,"queue-attachments-editor.png")});
  if(!baseline){
   await editor.getByLabel("Work item attachments").setInputFiles([{name:"specification.txt",mimeType:"text/plain",buffer:Buffer.from("Implement safe queue attachments")},{name:"remove-me.txt",mimeType:"text/plain",buffer:Buffer.from("remove")}]);
   await expect(editor.getByRole("button",{name:"Remove specification.txt",exact:true})).toBeVisible();
   await editor.getByRole("button",{name:"Remove remove-me.txt",exact:true}).click();
   await page.screenshot({path:join(evidence,"queue-attachments-selected.png")});
   await editor.getByRole("button",{name:"Add to queue",exact:true}).click();
   await expect(editor).toHaveCount(0);
   let saved=queueBriefs.values().next().value;assert.equal(saved.attachments.length,1);assert.equal(saved.attachments[0].name,"specification.txt");
   await page.reload();await page.getByRole("button",{name:/^Implement the attached specification Use the attached/}).click();
   editor=page.getByRole("dialog",{name:"Work item",exact:true});
   await expect(editor.getByRole("button",{name:"Remove specification.txt",exact:true})).toBeVisible();
   await page.screenshot({path:join(evidence,"queue-attachments-saved.png")});
   await editor.getByRole("button",{name:"Remove specification.txt",exact:true}).click();
   await editor.getByRole("button",{name:"Save changes",exact:true}).click();await expect(editor).toHaveCount(0);
   assert.equal(queueBriefs.values().next().value.attachments.length,0);
   await page.getByRole("button",{name:"Work item",exact:true}).click();
   editor=page.getByRole("dialog",{name:"New work item",exact:true});
   await editor.getByRole("textbox",{name:"Work item title"}).fill("Retain attachment");
  await editor.getByRole("textbox",{name:"Work item prompt"}).fill("Keep this attachment when the host changes.");
   await editor.getByLabel("Work item attachments").setInputFiles({name:"retained-draft.txt",mimeType:"text/plain",buffer:Buffer.from("keep me")});
   await expect(editor.getByRole("button",{name:"Remove retained-draft.txt",exact:true})).toBeVisible();
   await page.getByRole("button",{name:"Board in Smoke project on ASB smoke",exact:true}).click();
   await page.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
   await expect(editor.getByRole("button",{name:"Remove retained-draft.txt",exact:true})).toBeVisible();
   await editor.getByRole("button",{name:"Remove retained-draft.txt",exact:true}).click();
   await expect(editor.getByRole("button",{name:"Add to queue",exact:true})).toBeEnabled();
   await editor.getByRole("button",{name:"Cancel",exact:true}).click();
  }
  assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"queue attachments",baseline,ok:true,osSandbox:sandbox.enabled,noAgentStarted:true,evidence,errors}));return;
 }
 if(workItemDefaultsFocus){
  await page.getByRole("button",{name:"Host settings for ASB smoke",exact:true}).click();
  await page.screenshot({path:join(evidence,"defaults-host-menu.png")});
  if(workItemDefaultsBaseline){await page.keyboard.press("Escape");}
  else{
   await page.getByRole("menuitem",{name:"Host settings",exact:true}).click();
   await selectHostSection("Work item defaults");
   await expect(page.getByRole("button",{name:"Lead model",exact:true})).toHaveText("Fixture model");
   await page.getByRole("checkbox",{name:"Auto merge",exact:true}).uncheck();
   await page.getByRole("button",{name:"Save defaults",exact:true}).click();
   await expect(page.getByRole("button",{name:"Save defaults",exact:true})).toBeDisabled();
   const stored=await page.evaluate(()=>JSON.parse(localStorage.getItem("ao.thin.work-item-defaults.smoke-asb")));
   assert.equal(stored.autoMerge,false);assert.equal(stored.autoReview,true);assert.equal(projectConfig.workQueueDefaults,undefined);
   await page.screenshot({path:join(evidence,"defaults-host-page.png")});
   await closeSettings();
   await openHostPanel("Work item defaults");
   await expect(page.getByRole("checkbox",{name:"Auto merge",exact:true})).not.toBeChecked();
   await closeSettings();
  }
  await page.getByRole("button",{name:"Actions for Smoke project on ASB smoke",exact:true}).click();
  await page.getByRole("menuitem",{name:"Project settings",exact:true}).click();
  if(!workItemDefaultsBaseline){
   await page.getByRole("button",{name:"Work items",exact:true}).click();
   await expect(page.getByRole("checkbox",{name:"Automatic review",exact:true})).not.toBeChecked();
   await page.getByRole("combobox",{name:"Lead interface",exact:true}).selectOption("tui");
   await page.getByRole("checkbox",{name:"Auto merge",exact:true}).check();
   await expect(page.getByRole("button",{name:"Save defaults",exact:true})).toHaveCount(0);
   await expect.poll(() => projectConfig.workQueueDefaults).toMatchObject({autoReview:false,autoMerge:true,mode:"tui"});
   await page.getByRole("dialog").getByRole("button",{name:"General",exact:true}).click();
   await page.getByRole("dialog").getByRole("button",{name:"Work items",exact:true}).click();
   await expect(page.getByRole("combobox",{name:"Lead interface",exact:true})).toHaveValue("tui");
   await expect(page.getByRole("checkbox",{name:"Auto merge",exact:true})).toBeChecked();
  }
  await page.screenshot({path:join(evidence,"defaults-project-page.png")});
  if(!workItemDefaultsBaseline){
   const unlimited = page.getByRole("checkbox",{name:"Unlimited",exact:true});
   const cost = page.getByRole("textbox",{name:"Maximum task cost (USD)",exact:true});
   let releaseSave;
   defaultsSaveGate = new Promise(resolve => { releaseSave = resolve; });
   try {
    await unlimited.uncheck();
    await cost.fill("12");
    await expect.poll(() => projectConfig.workQueueDefaults.maxCostUsd).toBe(12);
    await expect(cost).toBeFocused();
    await page.keyboard.type("3");
    await expect(cost).toHaveValue("123");
   } finally {
    releaseSave();
    defaultsSaveGate = undefined;
   }
   await expect.poll(() => projectConfig.workQueueDefaults.maxCostUsd).toBe(123);
   await expect(cost).toBeFocused();
   await unlimited.check();
   await expect.poll(() => projectConfig.workQueueDefaults.maxCostUsd).toBeUndefined();
  }
  await page.getByRole("dialog").getByRole("button",{name:"Close settings",exact:true}).click();
  await page.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
  await page.getByRole("button",{name:"Work item",exact:true}).click();
  const editor=page.getByRole("dialog",{name:"New work item",exact:true});
  if(!workItemDefaultsBaseline){
   await expect(editor.getByRole("checkbox",{name:"Automatic review",exact:true})).not.toBeChecked();
   await expect(editor.getByRole("checkbox",{name:"Auto merge",exact:true})).toBeChecked();
   await expect(editor.getByRole("combobox",{name:"Lead interface",exact:true})).toHaveValue("tui");
   await editor.getByRole("textbox",{name:"Work item title"}).fill("Use project defaults");
  await editor.getByRole("textbox",{name:"Work item prompt"}).fill("Use the saved project defaults");
  }
  await editor.getByRole("checkbox",{name:"Auto merge",exact:true}).scrollIntoViewIfNeeded();
  await page.screenshot({path:join(evidence,"defaults-new-item.png")});
  if(!workItemDefaultsBaseline){
   await editor.getByRole("button",{name:"Add to queue",exact:true}).click();
   await expect(editor).toHaveCount(0);
   assert.deepEqual(queueBriefs.values().next().value.settings,projectConfig.workQueueDefaults);
  }
  assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"work item defaults",baseline:workItemDefaultsBaseline,ok:true,osSandbox:sandbox.enabled,evidence,errors}));return;
 }
	if (projectMenuFocus) {
		await expect(page.getByRole("complementary").getByRole("button", { name: "Smoke merged", exact: true }).locator("[data-session-status]")).toHaveClass(/bg-status-merged/);
		await page.screenshot({ path: join(evidence, "project-menu-completed.png") });
	}
	await page.getByRole("button", { name: "Completed (1)", exact: true }).click();
	await page.screenshot({ path: join(evidence, "connected.png") });
	if (globalSettingsFocus) {
		const originalURL = page.url();
		await openSettings();
		await expect(page.getByRole("dialog", { name: "Appearance", exact: true })).toBeVisible();
		await expect(page.getByRole("radio", { name: "Dark", exact: true })).toBeChecked();
		await expect(page.getByRole("radio", { name: "Wider", exact: true })).toBeChecked();
		await page.screenshot({ path: join(evidence, "settings-appearance-after.png") });
		await page.getByRole("radio", { name: "Wide", exact: true }).check();
		await expect(page.getByRole("dialog", { name: "Appearance", exact: true })).toBeVisible();
		assert.equal(await page.evaluate(() => localStorage.getItem("ao.thin.chat-width.v1")), "wide");
		await page.keyboard.press("Escape");
		await expect(page.getByRole("dialog")).toHaveCount(0);
		await expect(page.getByRole("button", { name: "Settings", exact: true })).toBeFocused();
		assert.equal(page.url(), originalURL);
		await openSettings("Remote hosts");
		await page.screenshot({ path: join(evidence, "settings-hosts-after.png") });
		await closeSettings();
		await page.getByRole("button", { name: "Host settings for ASB smoke", exact: true }).click();
		await expect(page.getByRole("menuitem", { name: "Remote hosts", exact: true })).toHaveCount(0);
		await page.screenshot({ path: join(evidence, "settings-host-menu-after.png") });
		await page.keyboard.press("Escape");
		await expect(page.locator('[role="menu"]')).toHaveCount(0);
		await page.getByRole("button", { name: "Actions for Smoke project on ASB smoke", exact: true }).click();
		await page.getByRole("menuitem", { name: "Project settings", exact: true }).click();
		await page.getByRole("dialog").getByRole("button", { name: "Agents", exact: true }).click();
		await page.getByRole("dialog").getByRole("button", { name: "Worker agent", exact: true }).click();
		await page.getByRole("menuitem", { name: /Manage agents/ }).click();
		await expect(page.getByRole("dialog", { name: /Harnesses.*ASB smoke/ })).toBeVisible();
		await page.getByRole("button", { name: "Close settings", exact: true }).click();
		await expect(page.getByRole("dialog", { name: /Agents/ })).toBeVisible();
		await page.screenshot({ path: join(evidence, "settings-project-recovery.png") });
		await page.getByRole("dialog").getByRole("button", { name: "Close settings", exact: true }).click();
		await expect(page.locator('[role="dialog"]')).toHaveCount(0);
		await openSettings("Remote hosts");
		await page.getByRole("button", { name: "Edit ASB smoke", exact: true }).click();
		await expect(page.getByLabel("Name", { exact: true })).toHaveValue("ASB smoke");
		await page.getByRole("button", { name: "Cancel", exact: true }).click();
		await expect(page.getByRole("button", { name: "Edit ASB smoke", exact: true })).toBeFocused();
		await forgetFirstHost(0);
		await checkEmptyHostSetupNavigation();
		await closeSettings();
		await expect(page.getByRole("heading", { name: "Connect to a remote host", exact: true })).toBeVisible();
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "global settings dialog", ok: true, pairing: true, forgottenLastHost: true, preservedRoute: true, widthPicker: true, escapeFocus: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	if (process.env.AO_THIN_SMOKE_COMPOSER_ONLY === "1") {
		const resize = (width, height) => app.evaluate(({ BrowserWindow }, size) => {
			BrowserWindow.getAllWindows()[0].setSize(...size);
		}, [width, height]);
		await resize(1440, 1000);
		const editor = page.getByRole("combobox", { name: "Message the agent", exact: true });
		const height = async () => (await editor.boundingBox()).height;
		const prompt = Array.from({ length: 100 }, (_, i) => `Line ${i + 1}: Describe the task and its expected behavior.`).join("\n");
		const checkWelcomeFits = async () => {
			await expect.poll(() => editor.evaluate(field => {
				const dock = field.closest(".cursor-chat-composer-dock");
				const frame = dock.parentElement;
				const padding = getComputedStyle(frame);
				const dockRect = dock.getBoundingClientRect();
				const frameRect = frame.getBoundingClientRect();
				return dockRect.top >= frameRect.top + parseFloat(padding.paddingTop) &&
					dockRect.bottom <= frameRect.bottom - parseFloat(padding.paddingBottom);
			})).toBe(true);
		};
		await page.getByRole("button", { name: "New general session on ASB smoke", exact: true }).click();
		await expect(page.getByRole("heading", { name: "What do you want to work on?", exact: true })).toBeVisible();
		await expect.poll(height).toBe(72);
		// Exercise normal typing and soft wrapping before inserting a multiline draft.
		await editor.pressSequentially("A long task description with several details. ".repeat(15));
		await expect.poll(height).toBeGreaterThan(72);
		await editor.fill(prompt);
		await expect.poll(height).toBeGreaterThan(500);
		await checkWelcomeFits();
		const welcomeHeight = await height();
		await expect.poll(() => editor.evaluate(field => {
			const dock = field.closest(".cursor-chat-composer-dock");
			const frame = dock.parentElement;
			const padding = getComputedStyle(frame);
			return frame.clientHeight - parseFloat(padding.paddingTop) - parseFloat(padding.paddingBottom) - dock.offsetHeight;
		})).toBeLessThan(15);
		await page.screenshot({ path: join(evidence, "composer-welcome-long.png") });
		await resize(1000, 700);
		await expect.poll(height).toBeLessThan(welcomeHeight - 200);
		await checkWelcomeFits();
		await page.screenshot({ path: join(evidence, "composer-welcome-small-window.png") });
		await resize(1440, 1000);
		await expect.poll(height).toBe(welcomeHeight);
		await editor.fill("");
		await expect.poll(height).toBe(72);
		await editor.fill(prompt);
		await page.getByRole("complementary").getByRole("button", { name: "Smoke agent", exact: true }).click();
		await expect(page.getByText("Remote smoke reply", { exact: true })).toBeVisible();
		await expect.poll(height).toBe(72);
		await editor.fill(prompt.split("\n").slice(0, 8).join("\n"));
		await expect.poll(height).toBeGreaterThan(160);
		assert.ok(await height() < 320, "An active draft should grow only as far as its content needs");
		await editor.fill(prompt);
		await expect.poll(height).toBe(320);
		assert.ok(await editor.evaluate(field => field.scrollHeight > field.clientHeight), "Excess text must scroll inside the editor");
		await page.screenshot({ path: join(evidence, "composer-active-long.png") });
		await resize(1000, 700);
		await expect.poll(height).toBe(320);
		await expect(page.locator(".cursor-chat-timeline")).toBeVisible();
		await editor.fill("");
		await expect.poll(height).toBe(72);
		// A restored start-page draft gets its available-space cap again.
		await page.getByRole("button", { name: "New general session on ASB smoke", exact: true }).click();
		await expect(editor).toContainText("Line 100:");
		await checkWelcomeFits();
		await resize(1440, 1000);
		await expect.poll(height).toBe(welcomeHeight);
		assert.deepEqual(errors, []);
		assert.equal(launches.length, 0, "Editing a prompt must not launch an agent");
		console.log(JSON.stringify({ scope: "composer height", welcomeHeight, activeMaxHeight: 320, restoredDraft: true, resize: true, clear: true, evidence, errors }));
		return;
	}
	if (projectMenuFocus) {
		const nav = page.getByRole("complementary");
		const rows = await artifactRow.evaluate(row => Array.from(row.closest("ul").querySelectorAll("button")).map(button => button.textContent));
		assert.deepEqual(rows, ["Board", "Work queue", "Artifacts", "Orchestrator", "Smoke recently active", "Smoke pinned", "Smoke agent", "Smoke terminal", "Smoke validating", "Smoke in review", "Smoke ready", "Completed (1)"]);
		await expect(nav.getByRole("button", { name: "Smoke recently active", exact: true }).locator("[data-session-spinner]")).toBeVisible();
		for (const [label, color] of [["Smoke validating", "bg-status-validating"], ["Smoke in review", "bg-status-in-review"], ["Smoke ready", "bg-status-ready"]]) {
			await expect(nav.getByRole("button", { name: label, exact: true }).locator("[data-session-status]")).toHaveClass(new RegExp(color));
		}
		await expect(nav.getByRole("button", { name: "Smoke merged", exact: true })).toHaveCount(0);
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ evidence, projectMenu: true, errors }));
		return;
	}
	if (hostTreeFocus) {
		await pairSecondHost();
		const nav = page.getByRole("complementary", { name: "Navigation", exact: true });
		const first = nav.getByRole("region", { name: "ASB smoke", exact: true });
		const second = nav.getByRole("region", { name: "Second host", exact: true });
		await expect(first.getByRole("button", { name: "Smoke project", exact: true })).toBeVisible();
		await expect(second.getByRole("button", { name: "Second project", exact: true })).toBeVisible();
		await expect(first.getByRole("button", { name: "Second project", exact: true })).toHaveCount(0);
		await expect(second.getByRole("button", { name: "Smoke project", exact: true })).toHaveCount(0);
		showLibraryFixture = true;
		await page.reload();
		await expect(first.getByRole("button", { name: "Scratch artifact session", exact: true })).toBeVisible();
		await expect(second.getByRole("button", { name: "Second general session", exact: true })).toBeVisible();
		await first.getByRole("button", { name: "Board in Smoke project on ASB smoke", exact: true }).click();
		await page.screenshot({ path: join(evidence, "host-tree-expanded.png") });
		if (projectPendingFocus) {
			secondProjectsEmpty = true;
			await page.reload();
			const add = second.getByRole("button", { name: "Add project on Second host", exact: true });
			await expect(add).toBeVisible();
			await openHostPanel("New project", "ASB smoke");
			await page.getByRole("button", { name: "Clone a repo", exact: true }).click();
			await page.getByRole("textbox", { name: "Repository URL", exact: true }).fill(cloneRemote);
			await page.getByRole("textbox", { name: "Clone into", exact: true }).fill("/clones");
			await page.getByRole("button", { name: "Continue", exact: true }).click();
			await expect(page.getByText(`Repository cloned to ${cloneCheckout}. This step adds the project.`, { exact: true })).toBeVisible();
			await page.getByRole("button", { name: "Create and start", exact: true }).click();
			await expect.poll(() => projectRegistrations.length).toBe(1);
			await expect(page.getByRole("dialog")).toHaveCount(0);
			if (projectPendingBaseline) {
				await openHostPanel("New project", "Second host");
				await expect(page.getByRole("dialog", { name: "New project on Second host", exact: true })).toBeVisible();
				await page.screenshot({ path: join(evidence, "project-registration-replaced-before.png") });
			} else {
				await expect(add).toBeDisabled();
				await add.evaluate((button) => button.click());
				await second.getByRole("button", { name: "Host settings for Second host", exact: true }).click();
				const create = page.getByRole("menuitem", { name: "New project", exact: true });
				await expect(create).toHaveAttribute("aria-disabled", "true");
				await create.evaluate((item) => item.click());
				await page.screenshot({ path: join(evidence, "project-registration-pending-after.png") });
				await page.keyboard.press("Escape");
				await expect(page.getByRole("dialog", { name: "New project on Second host", exact: true })).toHaveCount(0);
			}
			releaseProjectRegistration();
			await expect(page.getByText(/Project setup failed. Your checkout is safe/).first()).toBeVisible();
			await expect(page.getByRole("button", { name: "Retry project setup", exact: true })).toBeVisible();
			await page.screenshot({ path: join(evidence, "project-registration-recovery-after.png") });
			await page.getByRole("button", { name: "Retry project setup", exact: true }).click();
			await expect.poll(() => projectRegistrations.length).toBe(2);
			await expect(page.getByRole("button", { name: "Keep checkout and close", exact: true })).toBeVisible();
			assert.equal(projectClones, 1);
			assert.deepEqual(projectRegistrations.map((body) => body.clonePreparationId), ["pending-clone", "pending-clone"]);
			await page.getByRole("button", { name: "Keep checkout and close", exact: true }).click();
			await expect(page.getByRole("dialog")).toHaveCount(0);
			assert.deepEqual(keptProjectClones, [{ path: cloneCheckout, preparationId: "pending-clone", keepCheckout: true }]);
			await expect(add).toBeEnabled();
			await add.click();
			await expect(page.getByRole("dialog", { name: "New project on Second host", exact: true })).toBeVisible();
			await page.keyboard.press("Escape");
			await openHostPanel("New project", "Second host");
			await expect(page.getByRole("dialog", { name: "New project on Second host", exact: true })).toBeVisible();
			assert.deepEqual(errors, []);
			console.log(JSON.stringify({ scope: "pending project registration", osSandbox: sandbox.enabled, evidence, dataDir: state, registrations: projectRegistrations.length, clones: projectClones, keptCheckouts: keptProjectClones.length, errors }));
			return;
		}
		if (hostProjectsFocus) {
			const side = hostProjectsBaseline ? "before" : "after";
			await page.screenshot({ path: join(evidence, `host-projects-${side}.png`) });
			await second.getByRole("button", { name: "Host settings for Second host", exact: true }).click();
			await page.screenshot({ path: join(evidence, `host-project-menu-${side}.png`) });
			if (!hostProjectsBaseline) {
				await expect(second.getByRole("button", { name: "Projects", exact: true })).toHaveCount(0);
				await expect(second.getByRole("button", { name: "Add project on Second host", exact: true })).toHaveCount(0);
				await page.getByRole("menuitem", { name: "New project", exact: true }).click();
				await expect(page.getByRole("menu")).toHaveCount(0);
				await expect(page.getByRole("dialog", { name: "New project on Second host", exact: true })).toBeVisible();
				await page.getByRole("button", { name: /Open a local folder/ }).click();
				await expect.poll(() => secondRequests.some(([method, path]) => method === "GET" && path === "/api/v1/fs/dirs")).toBe(true);
				await page.getByRole("button", { name: "Close folder picker", exact: true }).click();
				await page.getByRole("dialog", { name: "New project on Second host", exact: true }).press("Escape");
				await openHostPanel("New project", "Second host");
				await expect(page.getByRole("dialog", { name: "New project on Second host", exact: true })).toBeVisible();
				await page.keyboard.press("Escape");
			} else {
				await page.keyboard.press("Escape");
			}
			secondProjectsEmpty = true;
			await page.reload();
			await expect(second.getByRole("button", { name: "Second project", exact: true })).toHaveCount(0);
			await expect(second.getByRole("button", { name: "Second general session", exact: true })).toBeVisible();
			await page.screenshot({ path: join(evidence, `host-project-empty-${side}.png`) });
			if (!hostProjectsBaseline) {
				const add = second.getByRole("button", { name: "Add project on Second host", exact: true });
				const sessions = second.getByRole("region", { name: "Sessions on Second host", exact: true });
				assert.ok((await add.boundingBox()).y > (await sessions.boundingBox()).y);
				await add.click();
				await expect(page.getByRole("dialog", { name: "New project on Second host", exact: true })).toBeVisible();
				await page.keyboard.press("Escape");
				await second.getByRole("button", { name: "Toggle Second host", exact: true }).click();
				await expect(add).toHaveCount(0);
				await openHostPanel("New project", "Second host");
				await expect(page.getByRole("dialog", { name: "New project on Second host", exact: true })).toBeVisible();
				await page.keyboard.press("Escape");
			}
			assert.deepEqual(errors, []);
			console.log(JSON.stringify({ scope: "host project navigation", baseline: hostProjectsBaseline, osSandbox: sandbox.enabled, evidence, dataDir: state, errors }));
			return;
		}
		const sessions = first.getByRole("region", { name: "Sessions on ASB smoke", exact: true });
		const artifacts = sessions.getByRole("button", { name: "Standalone artifacts on ASB smoke", exact: true });
		const sessionToggle = sessions.getByRole("button", { name: "Sessions", exact: true });
		assert.ok((await artifacts.boundingBox()).x > (await sessionToggle.boundingBox()).x + 10, "Artifacts must be indented under Sessions");
		await sessionToggle.click();
		await expect(artifacts).toHaveCount(0);
		await expect(first.getByRole("button", { name: "Scratch artifact session", exact: true })).toHaveCount(0);
		await expect(second.getByRole("button", { name: "Standalone artifacts on Second host", exact: true })).toBeVisible();
		await page.screenshot({ path: join(evidence, "host-tree-sessions-collapsed.png") });
		await page.reload();
		await expect(sessionToggle).toHaveAttribute("aria-expanded", "false");
		await expect(artifacts).toHaveCount(0);
		await sessionToggle.click();
		await expect(artifacts).toBeVisible();
		await first.getByRole("button", { name: "Toggle Smoke project on ASB smoke", exact: true }).click();
		await first.getByRole("button", { name: "Toggle ASB smoke", exact: true }).click();
		await expect(first.getByRole("button", { name: "Smoke project", exact: true })).toHaveCount(0);
		await expect(first.getByRole("button", { name: "Scratch artifact session", exact: true })).toHaveCount(0);
		await expect(second.getByRole("button", { name: "Second project", exact: true })).toBeVisible();
		await expect(second.getByRole("button", { name: "Second general session", exact: true })).toBeVisible();
		await expect(page).toHaveURL(/host\/smoke-asb\/project\/smoke-project/);
		await page.screenshot({ path: join(evidence, "host-tree-collapsed.png") });
		await page.reload();
		await expect(first.getByRole("button", { name: "Toggle ASB smoke", exact: true })).toHaveAttribute("aria-expanded", "false");
		await expect(first.getByRole("button", { name: "Smoke project", exact: true })).toHaveCount(0);
		await expect(second.getByRole("button", { name: "Second project", exact: true })).toBeVisible();
		await first.getByRole("button", { name: "Toggle ASB smoke", exact: true }).click();
		await expect(first.getByRole("button", { name: "Smoke agent", exact: true })).toHaveCount(0);
		await nav.getByRole("button", { name: "Search", exact: true }).click();
		const search = nav.getByRole("textbox", { name: "Search projects and sessions" });
		await first.getByRole("button", { name: "Toggle ASB smoke", exact: true }).click();
		await search.fill("Smoke agent");
		await expect(first.getByRole("button", { name: "Smoke agent", exact: true })).toBeVisible();
		await search.press("Escape");
		await expect(first.getByRole("button", { name: "Smoke project", exact: true })).toHaveCount(0);
		// The route still belongs to ASB smoke; creation must browse the second host.
		await openHostPanel("New project", "Second host");
		await expect(page.getByRole("dialog", { name: /Second host/ })).toBeVisible();
		await page.getByRole("button", { name: /Open a local folder/ }).click();
		await expect.poll(() => secondRequests.some(([method, path]) => method === "GET" && path === "/api/v1/fs/dirs")).toBe(true);
		await page.getByRole("button", { name: "Close folder picker", exact: true }).click();
		await page.getByRole("dialog", { name: "New project on Second host", exact: true }).press("Escape");
		await second.getByRole("button", { name: "Second general session", exact: true }).click();
		await expect(page).toHaveURL(/host\/smoke-second\/session\/smoke-standalone/);
		await second.getByRole("button", { name: "Toggle Second host", exact: true }).click();
		await app.close();
		app = await launchApp();
		page = await app.firstWindow();
		watchErrors(page);
		const restartedNav = page.getByRole("complementary", { name: "Navigation", exact: true });
		for (const name of ["ASB smoke", "Second host"]) {
			await expect(restartedNav.getByRole("button", { name: `Toggle ${name}`, exact: true })).toHaveAttribute("aria-expanded", "false");
		}
		await page.screenshot({ path: join(evidence, "host-tree-restarted.png") });
		await restartedNav.getByRole("button", { name: "Toggle Second host", exact: true }).click();
		await expect(restartedNav.getByRole("button", { name: "Second general session", exact: true })).toBeVisible();
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "host navigation tree", ok: true, osSandbox: sandbox.enabled, evidence, dataDir: state, hostUrls: [server.address().port, secondServer.address().port].map((port) => `http://127.0.0.1:${port}`), errors }));
		return;
	}
	await expect(notificationTrigger()).toBeVisible();
	await expect(notificationTrigger()).toHaveAccessibleName("Notifications");
	await expect.poll(() => notificationStreams.size).toBe(1);
	notifications = [
		{ id: "smoke-needs-input", type: "needs_input", title: "Smoke task needs action", body: "The remote agent is waiting for your answer.", target: { kind: "session", sessionId: "smoke-session" } },
		{ id: "smoke-merged", type: "pr_merged", title: "Smoke change merged", body: "The remote pull request was merged.", target: { kind: "session", sessionId: "smoke-session" } },
	].map((item) => ({ ...item, sessionId: "smoke-session", projectId: "smoke-project", prUrl: "", status: "unread", createdAt: "2026-11-22T00:00:00Z" }));
	notify("notification_created");
	await expect(notificationTrigger()).toHaveAccessibleName(/^Notifications, 2 unread/);
	await notificationTrigger().click();
	const inbox = page.getByRole("dialog", { name: "Notifications", exact: true });
	await expect(inbox.getByText("Smoke task needs action", { exact: true })).toBeVisible();
	await expect(inbox.getByText("Smoke change merged", { exact: true })).toBeVisible();
	await expect(inbox.getByText("ASB smoke", { exact: true }).first()).toBeVisible();
	await expect.poll(() => [...new Set(notificationAcknowledgements)].sort()).toEqual(["smoke-merged", "smoke-needs-input"]);
	await page.screenshot({ path: join(evidence, "notifications.png") });
	await inbox.getByText("Smoke task needs action", { exact: true }).click();
	await expect(page).toHaveURL(/host\/smoke-asb\/project\/smoke-project\/session\/smoke-session/);
	await expect(inbox).toHaveCount(0);
	await expect(page.getByText("Remote smoke reply", { exact: true })).toBeVisible({ timeout: 30000 });
	showPassiveProgressFixture = true;
	await page.reload();
	const progressNotice = page.getByTestId("agent-progress-notice");
	await expect(progressNotice).toBeVisible();
	await expect(progressNotice.getByRole("article")).toHaveAccessibleName("From DeepSeek review · Recorded");
	await expect(progressNotice.getByText("Progress", { exact: true })).toBeVisible();
	await expect(progressNotice.locator("p")).toHaveText("Cross-check finished; preparing the synthesis");
	await expect(progressNotice.locator("button")).toHaveCount(0);
	await page.screenshot({path:join(evidence,"passive-agent-progress.png")});
 if (process.env.AO_THIN_SMOKE_NAVIGATION_ONLY === "1") {
  const width=await page.locator('[data-slot="sidebar-container"]').evaluate(element=>element.getBoundingClientRect().width);
  await verifyCollapsedNavigation(page,app,width);
  assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"collapsed navigation",ok:true,osSandbox:sandbox.enabled,evidence,errors}));return;
 }
 if(queueOriginFocus){
  await page.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
  const card=page.getByRole("article").filter({hasText:"Keep the selected host after reconnect"});
  await expect(card.getByText("Draft",{exact:true})).toBeVisible();
  if(!queueOriginBaseline){
   await expect(card.getByText(/Raised by agent/)).toBeVisible();
   await expect(card.getByRole("link",{name:"Discovery agent"})).toHaveAttribute("href",/session\/smoke-session/);
  }
  await page.screenshot({path:join(evidence,"agent-proposal-board.png")});
  await card.getByRole("button",{name:/^Keep the selected host after reconnect/}).click();
  const editor=page.getByRole("dialog",{name:"Work item",exact:true});
  if(!queueOriginBaseline)await expect(editor.getByRole("link",{name:"Discovery agent"})).toBeVisible();
  await page.screenshot({path:join(evidence,"agent-proposal-details.png")});
  if(!queueOriginBaseline){
   await editor.getByRole("link",{name:"Discovery agent"}).click();
   await expect(page.getByRole("button",{name:"Send message",exact:true})).toBeVisible();
   await expect(page.getByRole("dialog",{name:"Work item",exact:true})).toHaveCount(0);
  }
  assert.deepEqual(errors,[]);
  console.log(JSON.stringify({scope:"agent-raised draft",baseline:queueOriginBaseline,ok:true,osSandbox:sandbox.enabled,evidence,errors}));return;
 }
 if(queueDraftFocus){
  await page.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
  await page.getByRole("button",{name:"Work item",exact:true}).click();
  const editor=page.getByRole("dialog",{name:"New work item",exact:true});
  await editor.getByRole("textbox",{name:"Work item title"}).fill("Plan queue Draft support");
  await editor.getByRole("textbox",{name:"Work item prompt"}).fill("Keep this work editable until it is ready to start.");
  if(!queueDraftBaseline)await editor.getByRole("checkbox",{name:"Draft",exact:true}).check();
  await editor.getByRole("textbox",{name:"Work item prompt"}).scrollIntoViewIfNeeded();
  await page.screenshot({path:join(evidence,"draft-editor.png")});
  await editor.getByRole("button",{name:queueDraftBaseline?"Add to queue":"Save draft",exact:true}).click();
  await expect(editor).toHaveCount(0);
  const saved=queueFixture.items[0];assert.equal(saved.draft,!queueDraftBaseline);
  await page.getByRole("button",{name:"Start queue",exact:true}).click();
  await page.reload();await expect(page.getByRole("button",{name:"Stop queue",exact:true})).toBeVisible();
  await expect(page.getByText(queueDraftBaseline?"Pending":"Draft",{exact:true})).toBeVisible();
  await page.screenshot({path:join(evidence,"draft-card.png")});
  const options=()=>page.getByRole("button",{name:"Work item options: Plan queue Draft support",exact:true});
  const settled=async()=>{await expect(page.getByRole("menu")).toHaveCount(0);await expect(page.getByRole("button",{name:"Work item",exact:true})).toBeEnabled();};
  await options().click();
  await page.screenshot({path:join(evidence,"draft-menu.png")});
  if(queueDraftBaseline){
   await expect(page.getByRole("menuitem",{name:/Mark as/})).toHaveCount(0);
  }else{
   await page.getByRole("menuitem",{name:"Mark as pending",exact:true}).click();
   await expect(page.getByText("Pending",{exact:true})).toBeVisible();assert.equal(saved.draft,false);await settled();
   await options().click();await page.getByRole("menuitem",{name:"Mark as draft",exact:true}).click();
   await expect(page.getByText("Draft",{exact:true})).toBeVisible();assert.equal(saved.draft,true);
   await settled();
   await page.getByRole("button",{name:/Plan queue Draft support Keep this work/}).click();
   const edit=page.getByRole("dialog",{name:"Work item",exact:true});
   await expect(edit.getByRole("checkbox",{name:"Draft",exact:true})).toBeChecked();
   await edit.getByRole("textbox",{name:"Work item prompt"}).fill("Edited while held in Draft.");
   await edit.getByRole("button",{name:"Save changes",exact:true}).click();await expect(edit).toHaveCount(0);
   assert.equal(queueBriefs.get(saved.id).prompt,"Edited while held in Draft.");assert.equal(saved.draft,true);await settled();
   await options().click();await page.getByRole("menuitem",{name:"Delete",exact:true}).click();
   await expect(page.getByRole("menu")).toHaveCount(0);
   await page.getByRole("alertdialog",{name:"Delete work item?"}).getByRole("button",{name:"Confirm",exact:true}).click();
   await expect(page.getByText("Plan queue Draft support",{exact:true})).toHaveCount(0);assert.equal(queueFixture.items.length,0);
   // Fixture an already-admitted item to verify the UI's immutable boundary.
   Object.assign(saved,{state:"in_progress",phase:"running",draft:false});queueFixture.items.push(saved);
   queueBriefs.set(saved.id,{...saved,prompt:"Already admitted",settings:queueSettingsFixture});await page.reload();
   await options().click();await expect(page.getByRole("menuitem",{name:/Mark as/})).toHaveCount(0);await page.keyboard.press("Escape");await settled();
   await page.getByRole("button",{name:/Plan queue Draft support Edited while held in Draft/}).click();
   const readOnly=page.getByRole("dialog",{name:"Work item",exact:true});await expect(readOnly.getByRole("checkbox",{name:"Draft",exact:true})).toBeDisabled();
   await page.screenshot({path:join(evidence,"draft-active-immutable.png")});
  }
  assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"work queue Draft",baseline:queueDraftBaseline,ok:true,osSandbox:sandbox.enabled,persistedAfterReload:true,pendingOnly:true,noAgentStarted:true,evidence,errors}));return;
 }
 if(queueCompletedFocus){
  await page.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true}).click();
  await expect(page.getByRole("heading",{name:/Work queue/})).toBeVisible();
  await page.screenshot({path:join(evidence,"completed-board.png")});
  const laneName=queueFixture.lanes[0].name;
  await page.getByRole("button",{name:`${laneName} options`,exact:true}).click();
  const remove=page.getByRole("menuitem",{name:"Delete empty lane",exact:true});
  if(queueCompletedBaseline)await expect(remove).toBeDisabled();else await expect(remove).toBeEnabled();
  await page.screenshot({path:join(evidence,"completed-lane-options.png")});
  await page.keyboard.press("Escape");
  if(queueCompletedBaseline){
   await page.getByText("Completed · 2",{exact:true}).click();
   await page.screenshot({path:join(evidence,"completed-history.png")});
  }else{
   const link=page.getByRole("button",{name:"Completed items, 2",exact:true});
   await link.click();
   const dialog=page.getByRole("dialog",{name:"Completed items",exact:true});
   await expect(dialog).toBeVisible();
   await expect(dialog.getByRole("link",{name:"Open task",exact:true})).toHaveCount(2);
   await page.screenshot({path:join(evidence,"completed-history.png")});
   await dialog.getByRole("textbox",{name:"Search completed items",exact:true}).fill("reconnect");
   await expect(dialog.getByRole("button",{name:/Fix reconnect behavior/})).toBeVisible();
   await expect(dialog.getByRole("button",{name:/Improve queue cancellation/})).toHaveCount(0);
   await page.screenshot({path:join(evidence,"completed-search.png")});
   await dialog.getByRole("button",{name:/Fix reconnect behavior/}).click();
   const saved=page.getByRole("dialog",{name:"Work item",exact:true});
   await expect(saved.getByRole("textbox",{name:"Work item prompt",exact:true})).toHaveAttribute("readonly","");
   await expect(saved.getByRole("combobox",{name:"Work item lane",exact:true})).toHaveValue("completed-system");
   await saved.getByRole("button",{name:"Close",exact:true}).click();
   await expect(dialog).toBeVisible();
   await page.keyboard.press("Escape");
   await expect(link).toBeFocused();
   await page.getByRole("button",{name:"Work item",exact:true}).click();
   const editor=page.getByRole("dialog",{name:"New work item",exact:true});
   await expect(editor.getByRole("combobox",{name:"Work item lane",exact:true}).getByRole("option")).toHaveCount(2);
  }
  assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"completed work queue",baseline:queueCompletedBaseline,ok:true,osSandbox:sandbox.enabled,noAgentStarted:true,evidence,errors}));return;
 }
 if(queueFocus){
  const queueNav=page.getByRole("button",{name:"Work queue in Smoke project on ASB smoke",exact:true});
  await queueNav.click();await expect(page.getByRole("heading",{name:/Work queue/})).toBeVisible();await expect(queueNav).toHaveAttribute("aria-current","page");
  await page.getByRole("button",{name:"Lane",exact:true}).click();await page.getByRole("textbox",{name:"Lane name"}).fill("Cross-checks");await page.getByRole("button",{name:"Save",exact:true}).click();await expect(page.getByRole("heading",{name:"Cross-checks",exact:true})).toBeVisible();
  await page.getByRole("button",{name:"Work item",exact:true}).click();const editor=page.getByRole("dialog",{name:"New work item"});await expect(editor).toBeVisible();
  await expect(editor.getByRole("checkbox",{name:"Automatic review",exact:true})).toBeChecked();await expect(editor.getByRole("checkbox",{name:"Auto merge",exact:true})).toBeChecked();
  await editor.getByRole("checkbox",{name:"Auto merge",exact:true}).scrollIntoViewIfNeeded();await page.screenshot({path:join(evidence,"work-queue-defaults.png")});
  const mainBox=await page.getByRole("main").boundingBox();const editorBox=await editor.boundingBox();assert.ok(editorBox.x>=mainBox.x&&editorBox.x+editorBox.width<=mainBox.x+mainBox.width+1,"Queue editor overlaps sidebar");
  await editor.getByRole("textbox",{name:"Work item prompt"}).fill("Implement cancellation without losing task history");await expect(editor.getByRole("button",{name:"Add to queue",exact:true})).toBeDisabled();
  await editor.getByRole("textbox",{name:"Work item title"}).fill("Safe queue cancellation");
  // Exercise real picker callbacks: model changes clear mode and harness changes
  // persist the concrete default model before submitting.
  await editor.getByRole("button",{name:"Lead model",exact:true}).click();await page.getByRole("menuitem",{name:"Fixture alternate",exact:true}).click();await expect(editor.getByRole("button",{name:"Lead model",exact:true})).toHaveText("Fixture alternate");
  await editor.getByRole("button",{name:"Lead harness",exact:true}).click();await page.getByRole("menuitem",{name:"OpenCode 2",exact:true}).click();await expect(editor.getByRole("button",{name:"Add to queue",exact:true})).toBeEnabled();
  await expect(page.getByRole("menu")).toHaveCount(0);
  const automaticReview=editor.getByRole("checkbox",{name:"Automatic review",exact:true});await expect(automaticReview).toBeChecked();
  await editor.getByRole("button",{name:"Reviewer harness",exact:true}).click();await page.getByRole("menuitem",{name:"OpenCode 2",exact:true}).click();
  await editor.getByRole("button",{name:/Reviewer.*Effort/i}).click();await page.getByRole("menuitemradio",{name:"High",exact:true}).click();
  await editor.getByRole("button",{name:"Reviewer model",exact:true}).click();await page.getByRole("menuitem",{name:"Fixture alternate",exact:true}).click();await expect(editor.getByRole("button",{name:"Reviewer model",exact:true})).toHaveText("Fixture alternate");
  const autoMerge=editor.getByRole("checkbox",{name:"Auto merge",exact:true});await expect(autoMerge).toBeChecked();
  // Leave through the sidebar to look up context, then resume the same draft.
  await editor.getByRole("combobox",{name:"Work item lane",exact:true}).selectOption({label:"Cross-checks"});
  await page.getByRole("button",{name:"Artifacts in Smoke project on ASB smoke",exact:true}).press("Enter");await expect(page).toHaveURL(/project\/smoke-project\/artifacts$/);
  await expect(editor).toHaveCount(0);
  await queueNav.click();await expect(editor).toBeVisible();
  await expect(editor.getByRole("textbox",{name:"Work item title"})).toHaveValue("Safe queue cancellation");
  await expect(editor.getByRole("textbox",{name:"Work item prompt"})).toHaveValue("Implement cancellation without losing task history");
  await expect(editor.getByRole("combobox",{name:"Work item lane",exact:true})).toHaveValue(queueFixture.lanes[1].id);
  await expect(editor.getByRole("button",{name:"Lead harness",exact:true})).toHaveText("OpenCode 2");
  await expect(editor.getByRole("button",{name:"Reviewer model",exact:true})).toHaveText("Fixture alternate");
  await expect(editor.getByRole("button",{name:/Reviewer.*Effort/i})).toContainText("High");
  await expect(automaticReview).toBeChecked();await expect(autoMerge).toBeChecked();
  await page.screenshot({path:join(evidence,"work-queue-draft-restored.png")});
  await editor.getByRole("textbox",{name:"Work item title"}).scrollIntoViewIfNeeded();await page.screenshot({path:join(evidence,"work-queue-editor.png")});
  let releaseSubmission;queueSubmissionGate=new Promise(resolve=>{releaseSubmission=resolve;});
  await editor.getByRole("button",{name:"Add to queue",exact:true}).click();
  await expect.poll(()=>requests.filter(([method,path])=>method==="POST"&&path==="/api/v1/projects/smoke-project/work-queue/items").length).toBe(1);
  await page.getByRole("button",{name:"Artifacts in Smoke project on ASB smoke",exact:true}).press("Enter");await expect(page).toHaveURL(/project\/smoke-project\/artifacts$/);
  await queueNav.click();await expect(editor).toBeVisible();
  const pendingPrompt=editor.getByRole("textbox",{name:"Work item prompt"});
  await pendingPrompt.press("End");await pendingPrompt.pressSequentially(" unsent edit");
  await expect(pendingPrompt).toHaveValue("Implement cancellation without losing task history");
  await expect(pendingPrompt).toHaveAttribute("readonly","");
  await expect(editor.getByRole("textbox",{name:"Work item title"})).toBeDisabled();
  for(const name of ["Work item lane","Lead interface"])await expect(editor.getByRole("combobox",{name,exact:true})).toBeDisabled();
  for(const name of ["Lead harness","Lead model","Reviewer harness","Reviewer model","Add to queue","Cancel","Close work item"])await expect(editor.getByRole("button",{name,exact:true})).toBeDisabled();
  await expect(automaticReview).toBeDisabled();await expect(autoMerge).toBeDisabled();
  await page.screenshot({path:join(evidence,"work-queue-submitting-restored.png")});
  releaseSubmission();queueSubmissionGate=undefined;await expect(editor).toHaveCount(0);
  await page.getByRole("button",{name:"Artifacts in Smoke project on ASB smoke",exact:true}).press("Enter");await expect(page).toHaveURL(/project\/smoke-project\/artifacts$/);await queueNav.click();await expect(editor).toHaveCount(0);
  assert.equal(queueBriefs.get(queueFixture.items[0].id).title,"Safe queue cancellation");await expect(page.getByText("Safe queue cancellation",{exact:true})).toBeVisible();
  assert.equal(queueBriefs.get(queueFixture.items[0].id).settings.autoMerge,true);await expect(page.getByText("Auto merge",{exact:true})).toBeVisible();
  await page.getByRole("button",{name:/Implement cancellation without losing task history/}).click();const savedEditor=page.getByRole("dialog",{name:"Work item",exact:true});await expect(savedEditor.getByRole("textbox",{name:"Work item title"})).toHaveValue("Safe queue cancellation");await expect(savedEditor.getByRole("checkbox",{name:"Auto merge",exact:true})).toBeChecked();await savedEditor.getByRole("button",{name:"Cancel",exact:true}).click();
  assert.deepEqual(queueFixture.items[0].lead,{agent:"opencode-v2",agentConfig:{permissions:"auto",model:"fixture-model"}});
  assert.deepEqual(queueBriefs.get(queueFixture.items[0].id).settings.reviewer,{harness:"opencode-v2",agentConfig:{permissions:"auto",model:"fixture-alternate",mode:"",effort:"high"}});
  await expect(page.getByRole("button",{name:/Implement cancellation without losing task history/})).toBeVisible();await page.getByRole("button",{name:"Start queue",exact:true}).click();await expect(page.getByRole("button",{name:"Stop queue",exact:true})).toBeVisible();assert.equal(queueFixture.queue.running,true);
  await page.getByRole("button",{name:"Main lane options"}).click();
  await page.screenshot({path:join(evidence,"work-queue-lane-options.png")});
  await page.getByRole("menuitem",{name:"Pause lane",exact:true}).click();
  const pausedLane=page.getByRole("region",{name:"Main lane",exact:true});
  await expect(pausedLane.getByText("Paused",{exact:true})).toBeVisible();
  await expect(page.getByRole("region",{name:"Cross-checks",exact:true}).getByText("Paused",{exact:true})).toHaveCount(0);
  await expect(page.getByRole("button",{name:"Stop queue",exact:true})).toBeVisible();
  await page.screenshot({path:join(evidence,"work-queue-lane-paused.png")});
  await page.reload();await expect(pausedLane.getByText("Paused",{exact:true})).toBeVisible();
  await page.getByRole("button",{name:"Stop queue",exact:true}).click();
  await page.getByRole("button",{name:"Start queue",exact:true}).click();
  await expect(pausedLane.getByText("Paused",{exact:true})).toBeVisible();
  await page.getByRole("button",{name:"Main lane options"}).click();
  await page.screenshot({path:join(evidence,"work-queue-lane-resume.png")});
  await page.getByRole("menuitem",{name:"Resume lane",exact:true}).click();
  await expect(pausedLane.getByText("Paused",{exact:true})).toHaveCount(0);
  assert.equal(queueFixture.lanes[0].paused,false);
  await page.screenshot({path:join(evidence,"work-queue-lanes.png")});await page.reload();await expect(page.getByRole("button",{name:"Stop queue",exact:true})).toBeVisible();await page.getByRole("button",{name:"Stop queue",exact:true}).click();await expect(page.getByRole("button",{name:"Start queue",exact:true})).toBeVisible();assert.equal(queueFixture.queue.running,false);
  Object.assign(queueFixture.items[0],{state:"completed",phase:"completed",outcome:"completed",autoMerge:true});Object.assign(queueBriefs.get(queueFixture.items[0].id),{state:"completed",phase:"completed",outcome:"completed"});await page.reload();await page.getByRole("button",{name:"Completed items, 1",exact:true}).click();await expect(page.getByText("Merged",{exact:true})).toBeVisible();
  await page.getByRole("button",{name:/Implement cancellation without losing task history/}).click();const completedEditor=page.getByRole("dialog",{name:"Work item",exact:true});await expect(completedEditor.getByRole("textbox",{name:"Work item title"})).toHaveAttribute("readonly","");await expect(completedEditor.getByRole("textbox",{name:"Work item title"})).toHaveValue("Safe queue cancellation");
  assert.deepEqual(errors,[]);console.log(JSON.stringify({scope:"project work queue",titleSavedAndRestored:true,lanePauseResume:true,lanePauseSurvivesReloadAndQueueRestart:true,ok:true,osSandbox:sandbox.enabled,lanes:true,promptAndSavedSettings:true,draftRestoredAfterNavigation:true,submissionLockedAfterNavigation:true,submittedDraftCleared:true,startStop:true,reload:true,mainAreaEditor:true,autoMergeSavedAndRestored:true,mergedLabel:true,noAgentStarted:true,evidence,errors}));return;
 }
 async function verifyInspection() {
  const markdownBaseline = process.env.AO_THIN_SMOKE_INSPECTION_MARKDOWN_BASELINE === "1";
  const verifyInspectionMarkdown = async (inspector, view) => {
   await page.screenshot({path:join(evidence,`${view}-plain.png`)});
   if (markdownBaseline) return;
   const toggle=inspector.getByRole("checkbox",{name:"Render Markdown",exact:true});
   await expect(toggle).not.toBeChecked();
   const checkboxBox=await toggle.locator("..").boundingBox();
   const parsedBox=await inspector.getByRole("button",{name:"Parsed text",exact:true}).boundingBox();
   assert.ok(checkboxBox.x>=parsedBox.x+parsedBox.width&&checkboxBox.x-parsedBox.x-parsedBox.width<=8,"Markdown checkbox must sit immediately after Parsed text");
   await toggle.focus();await page.keyboard.press("Space");
   await expect(toggle).toBeChecked();
   await expect(inspector.getByRole("heading",{name:"Workspace instructions",exact:true})).toBeVisible();
   await expect(inspector.getByRole("table")).toContainText("Confirmed");
   await expect(inspector.locator(".markdown-body ul")).toHaveCSS("list-style-type","disc");
   await expect(inspector.locator("pre code")).toContainText("git status --short");
   await page.screenshot({path:join(evidence,`${view}-markdown.png`)});
   await inspector.getByRole("button",{name:"Raw JSON",exact:true}).click();
   await expect(toggle).toHaveCount(0);
   await expect(inspector.locator("pre")).toContainText("Workspace instructions");
   await inspector.getByRole("button",{name:"Parsed text",exact:true}).click();
   await expect(toggle).toBeChecked();
   await toggle.click();
   await expect(inspector.getByText(inspectionSystem,{exact:true})).toBeVisible();
  };
  await page.getByRole("button",{name:"Inspect context",exact:true}).click();
  const inspector=page.getByRole("region",{name:"Session inspection"});
  await expect(inspector.getByRole("heading",{name:"Context allocation"})).toBeVisible();
  await expect(inspector.getByText(/156,000 of 1,000,000 tokens/)).toBeVisible();
  await expect(inspector.getByRole("button",{name:"Raw JSON",exact:true})).toHaveAttribute("aria-pressed","true");
  await inspector.getByRole("button",{name:"System & context (1)",exact:true}).click();
  await expect(inspector.locator("pre")).toContainText("Workspace instructions");
  await inspector.getByRole("button",{name:"Parsed text",exact:true}).click();
  await expect(inspector.getByText(inspectionSystem,{exact:true})).toBeVisible();
  await verifyInspectionMarkdown(inspector,"context");
  await inspector.getByRole("button",{name:"Tool definitions (1)",exact:true}).click();
  await expect(inspector.getByRole("heading",{name:"Input schema",exact:true})).toBeVisible();
  await inspector.getByRole("button",{name:"Raw JSON",exact:true}).click();
  await expect(inspector.locator("pre")).toContainText('"input_schema"');
  await page.screenshot({path:join(evidence,"session-tool-definitions.png")});
  await inspector.getByRole("button",{name:"All (7)",exact:true}).click();
  await inspector.getByRole("textbox",{name:"Search context text"}).fill("Retained native");
  await expect(inspector.locator("pre")).toContainText("Retained native message: review the changes.");
  await inspector.getByRole("button",{name:"Parsed text",exact:true}).click();
  await page.screenshot({path:join(evidence,"session-context-inspector.png")});
  await inspector.getByRole("textbox",{name:"Search context text"}).fill("");
  await inspector.getByRole("button",{name:"Thinking (1)",exact:true}).click();
  await expect(inspector.getByText(inspectionThinking.thinking,{exact:true})).toBeVisible();
  await inspector.getByRole("button",{name:"Raw JSON",exact:true}).click();
  await expect(inspector.locator("pre")).toContainText('"thinking"');
  await page.screenshot({path:join(evidence,"session-context-thinking.png")});
  await inspector.getByRole("button",{name:"Timeline",exact:true}).click();
  await inspector.getByRole("button",{name:"Expand Review the workspace changes",exact:true}).click();
  await inspector.getByRole("button",{name:"Expand Model request",exact:true}).click();
  await inspector.getByRole("button",{name:"System prompt",exact:true}).click();
  await expect(inspector.getByText(inspectionSystem,{exact:true})).toBeVisible();
  await verifyInspectionMarkdown(inspector,"timeline");
  await inspector.getByRole("button",{name:"Thinking",exact:true}).click();
  await expect(inspector.getByText(inspectionThinking.thinking,{exact:true})).toBeVisible();
  await inspector.getByRole("button",{name:"Raw JSON",exact:true}).click();
  await expect(inspector.locator("pre")).toContainText('"thinking"');
  await inspector.getByRole("button",{name:"Parsed text",exact:true}).click();
  await inspector.getByRole("button",{name:"Expand Independent review",exact:true}).click();
  await inspector.getByRole("button",{name:"Expand Check the edge cases",exact:true}).click();
  await inspector.getByRole("button",{name:"git status",exact:true}).click();
  await expect(inspector.getByText("working tree clean",{exact:true})).toBeVisible();
  const inputHeading=inspector.getByRole("heading",{name:"Input",exact:true}),resultHeading=inspector.getByRole("heading",{name:"Result",exact:true});
  assert.ok((await inputHeading.boundingBox()).y<(await resultHeading.boundingBox()).y,"Tool input must precede result");
  await expect(inspector.getByRole("button",{name:"Read the changed files",exact:true})).toBeVisible();
  await expect.poll(()=>inspector.getByTestId("timeline-scroller").evaluate(n=>n.scrollWidth<=n.clientWidth+1)).toBe(true);
  await page.screenshot({path:join(evidence,"session-timeline-inspector.png")});
  await inspector.getByRole("combobox").selectOption("4");
  await expect.poll(()=>inspector.getByTestId("timeline-scroller").evaluate(n=>n.scrollWidth>n.clientWidth)).toBe(true);
  const box=await inspector.boundingBox();assert.ok(box.x>120,"Inspector must remain inside the main area");
  await page.keyboard.press("Escape");await expect(inspector).toHaveCount(0);
  await page.getByRole("button",{name:"Session actions",exact:true}).click();
  await expect(page.getByRole("menuitem",{name:"Session timeline",exact:true}).locator("svg")).toBeVisible();
  const contextMenu=page.getByRole("menuitem",{name:"Session context",exact:true});await expect(contextMenu.locator("svg")).toBeVisible();await contextMenu.click();
  await expect(page.getByRole("menu")).toHaveCount(0);
  await expect(inspector).toBeVisible();const originalURL=page.url();
  await openSettings();await expect(inspector).toHaveCount(0);assert.equal(page.url(),originalURL);
  await closeSettings();
  await page.getByRole("complementary").getByRole("button",{name:"Smoke agent",exact:true}).click();
  await page.getByRole("button",{name:"Inspect context",exact:true}).click();await expect(inspector).toBeVisible();
  await page.getByRole("complementary").getByRole("button",{name:"Smoke agent",exact:true}).click();await expect(inspector).toHaveCount(0);assert.equal(page.url(),originalURL);
  await page.getByRole("button",{name:"Inspect context",exact:true}).click();
  await page.getByRole("button",{name:"Board in Smoke project on ASB smoke",exact:true}).click();await expect(inspector).toHaveCount(0);await expect(page).toHaveURL(/project\/smoke-project$/);
  assert.equal(requests.some(([method,path])=>method==="POST"&&path.endsWith("/conversation/messages")),false);
  assert.deepEqual(errors,[]);
  console.log(JSON.stringify({scope:"context and session timeline",ok:true,osSandbox:sandbox.enabled,nativeChildrenExpanded:true,rawAndParsed:true,thinking:true,systemAndDefinitions:true,navigation:true,menuIcons:true,noPromptSubmitted:true,evidence,errors}));return;
 }

	if (progressFocus) {
		assert.deepEqual(errors, []);
		assert.equal(requests.some(([method, path]) => method === "POST" && path.endsWith("/conversation/messages")), false);
		console.log(JSON.stringify({scope:"passive agent progress",ok:true,osSandbox:sandbox.enabled,progressNotice:true,noPromptSubmitted:true,evidence,errors}));
		return;
	}
	showPassiveProgressFixture = false;
	await page.reload();
	await expect(progressNotice).toHaveCount(0);
	if (harnessMenuFocus) {
		for (const via of ["dropdown", "contextmenu"]) {
			if (via === "dropdown") await page.getByRole("button", { name: "Session actions", exact: true }).click();
			else await page.getByRole("tab", { name: /^Smoke agent ·/ }).click({ button: "right" });
			await page.getByRole("menu").getByRole("button", { name: "Switch to another agent", exact: true }).click();
			const harnessRow = page.getByRole("menuitem", { name: /^Agent.*Codex/ });
			await harnessRow.hover();
			const choice = page.getByRole("menuitemradio", { name: "OpenCode 2", exact: true });
			await expect(choice).toBeVisible();
			const submenu = choice.locator('xpath=ancestor::*[@role="menu"][1]');
			const rowBox = await harnessRow.boundingBox();
			const menuBox = await submenu.boundingBox();
			const side = await submenu.getAttribute("data-side");
			assert.ok(rowBox && menuBox);
			const right = side === "right";
			const startX = right ? rowBox.x + rowBox.width - 1 : rowBox.x + 1;
			const endX = right ? menuBox.x + 1 : menuBox.x + menuBox.width - 1;
			const y = rowBox.y + rowBox.height / 2;
			await page.screenshot({ path: join(evidence, `harness-submenu-${via}-before-crossing.png`) });
			await page.mouse.move(startX, y);
			for (let step = 1; step <= 10; step++) {
				await page.mouse.move(startX + (endX - startX) * step / 10, y);
				await page.waitForTimeout(60);
				await expect(choice).toBeVisible();
			}
			await choice.hover();
			await expect(choice).toBeVisible();
			await harnessRow.hover();
			await expect(choice).toBeVisible();
			const choiceBox = await page.getByRole("menuitemradio", { name: "Pi", exact: true }).boundingBox();
			assert.ok(choiceBox);
			const diagonalStartX = rowBox.x + rowBox.width / 2;
			const diagonalEndX = right ? menuBox.x + 12 : menuBox.x + menuBox.width - 12;
			const diagonalEndY = choiceBox.y + choiceBox.height / 2;
			await page.mouse.move(diagonalStartX, y);
			for (let step = 1; step <= 20; step++) {
				await page.mouse.move(diagonalStartX + (diagonalEndX - diagonalStartX) * step / 20, y + (diagonalEndY - y) * step / 20);
				await page.waitForTimeout(30);
				await expect(choice).toBeVisible();
			}
			await page.screenshot({ path: join(evidence, `harness-submenu-${via}-after-crossing.png`) });
			await choice.click();
			await expect(page.getByRole("button", { name: "Switch", exact: true })).toBeEnabled();
			await page.getByRole("button", { name: "Cancel", exact: true }).click();
			for (let escape = 0; escape < 4 && await page.getByRole("menu").count(); escape++) {
				const count = await page.getByRole("menu").count();
				await page.keyboard.press("Escape");
				await expect.poll(() => page.getByRole("menu").count()).toBeLessThan(count);
			}
			await expect(page.getByRole("menu")).toHaveCount(0);
		}
		assert.deepEqual(errors, []);
		console.log(JSON.stringify({ scope: "harness submenu pointer crossing", ok: true, dropdown: true, contextmenu: true, selection: true, keyboardDismissal: true, osSandbox: sandbox.enabled, evidence, errors }));
		return;
	}
	await notificationTrigger().click();
	await inbox.getByRole("listitem").filter({ hasText: "Smoke change merged" }).hover();
	await inbox.getByRole("button", { name: "Clear notification: ASB smoke: Smoke change merged", exact: true }).click();
	await expect.poll(() => notifications.length).toBe(1);
	await expect(inbox.getByText("Smoke change merged", { exact: true })).toHaveCount(0);
	await inbox.getByRole("button", { name: "Clear all", exact: true }).click();
	await expect.poll(() => notifications.length).toBe(0);
	await expect(inbox.getByRole("listitem")).toHaveCount(0);
	await expect(inbox.getByText(/could not|failed|choose a connected remote host/i)).toHaveCount(0);
	await page.keyboard.press("Escape");
	await page.getByRole("button", { name: "Board in Smoke project on ASB smoke", exact: true }).click();
	await page.getByRole("button", { name: "Actions for Smoke project on ASB smoke", exact: true }).click();
	await page.getByRole("menuitem", { name: "Project settings", exact: true }).click();
	const settingsDialog = page.getByRole("dialog");
	await settingsDialog.getByRole("button", { name: "Agents", exact: true }).click();
	await expect(settingsDialog.getByRole("button", { name: /Orchestrator.*Effort/i })).toBeVisible();
	await settingsDialog.getByRole("button", { name: /Orchestrator.*Effort/i }).click();
	await page.getByRole("menuitemradio", { name: "High", exact: true }).click();
	await expect.poll(() => projectConfig.orchestrator.agentConfig.effort).toBe("high");
	await settingsDialog.getByRole("button", { name: "Orchestrator agent approval", exact: true }).click();
	await page.getByRole("menuitem", { name: "Bypass permissions", exact: true }).click();
	await expect.poll(() => projectConfig.orchestrator.agentConfig.permissions).toBe("bypass-permissions");

	await expect(settingsDialog.getByText("Using project defaults", { exact: true })).toBeVisible();
	await settingsDialog.getByText("Using project defaults", { exact: true }).scrollIntoViewIfNeeded();
	await page.screenshot({ path: join(evidence, "general-agent-inherited.png") });
	await settingsDialog.getByRole("button", { name: "Customize", exact: true }).click();
	await settingsDialog.getByLabel("General agent 1 name", { exact: true }).fill("Project cross check");
	await expect.poll(() => projectConfig.generalAgents?.[0]?.name).toBe("Project cross check");
	assert.equal(generalAgents[0].name, "Cross check");
	await page.screenshot({ path: join(evidence, "general-agent-project.png") });
	await settingsDialog.getByRole("button", { name: "Remove General agent 1", exact: true }).click();
	await expect.poll(() => projectConfig.generalAgents).toEqual([]);
	await settingsDialog.getByRole("button", { name: "Use project defaults", exact: true }).click();
	await expect.poll(() => projectConfig.generalAgents).toBeUndefined();
	await page.screenshot({ path: join(evidence, "project-agent-settings.png") });
	await settingsDialog.getByRole("button", { name: "Close settings", exact: true }).click();
	await openHostPanel("Project defaults");
	await page.getByRole("button", { name: "Orchestrator model", exact: true }).click();
	await page.getByRole("menuitem", { name: "Fixture model", exact: true }).click();
	await page.getByRole("button", { name: /Orchestrator.*Effort/i }).click();
	await page.getByRole("menuitemradio", { name: "High", exact: true }).click();
	await page.keyboard.press("Escape");
	await expect(page.locator('[role="menu"]')).toHaveCount(0);
	await page.getByRole("button", { name: "Add agent", exact: true }).click();
	const generalRow = page.getByRole("group", { name: "General agent 2", exact: true });
	await generalRow.getByLabel("General agent 2 name", { exact: true }).fill("Local review");
	await generalRow.getByRole("button", { name: "General agent 2 harness", exact: true }).click();
	await page.getByRole("menuitem", { name: "Codex", exact: true }).click();
	await generalRow.getByRole("button", { name: "General agent 2 model", exact: true }).click();
	const alternateModel = page.getByRole("menuitem", { name: "Fixture alternate", exact: true });
	await page.getByRole("menuitem", { name: "Fixture model", exact: true }).focus();
	await page.keyboard.press("ArrowDown");
	await expect(alternateModel).toBeFocused();
	await page.keyboard.press("Enter");
	await expect.poll(() => generalAgents[1]?.agentConfig?.model).toBe("fixture-alternate");
	await expect(page.getByRole("menu")).toHaveCount(0);
	await generalRow.getByRole("button", { name: /General agent 2.*Effort/i }).click();
	await page.getByRole("menuitemradio", { name: "High", exact: true }).click();
	await expect.poll(() => generalAgents[1]?.agentConfig?.effort).toBe("high");
	await generalRow.getByRole("button", { name: "General agent 2 approval", exact: true }).click();
	await page.getByRole("menuitem", { name: "Bypass permissions", exact: true }).click();
	await expect.poll(() => generalAgents[1]?.agentConfig?.permissions).toBe("bypass-permissions");
	await page.screenshot({ path: join(evidence, "general-agent-defaults.png") });
	await closeSettings();
	await expect
		.poll(() =>
			page.evaluate(
				() => JSON.parse(localStorage.getItem("ao.thin.project-defaults.smoke-asb") ?? "null")?.orchestratorEffort,
			),
		)
		.toBe("high");
	await openHostPanel("Session defaults");
	await page.getByRole("button", { name: "Worker agent", exact: true }).click();
	await page.getByRole("menuitem", { name: "Codex", exact: true }).click();
	await page.getByRole("button", { name: "Worker model", exact: true }).click();
	await page.getByRole("menuitem", { name: "Fixture alternate", exact: true }).click();
	await page.getByRole("button", { name: /Worker.*Effort/i }).click();
	await page.getByRole("menuitemradio", { name: "High", exact: true }).click();
	await page.getByRole("button", { name: "Worker approval", exact: true }).click();
	await page.getByRole("menuitem", { name: "Bypass permissions", exact: true }).click();
	await expect(page.getByRole("menu")).toHaveCount(0);
	await page.getByLabel("Starter prompt 1 label", { exact: true }).fill("Inspect safely");
	await page.getByLabel("Starter prompt 1 text", { exact: true }).fill("Inspect this repository and propose a small change.");
	await page.screenshot({ path: join(evidence, "session-defaults.png") });
	await closeSettings();
	await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem("ao.thin.session-defaults.smoke-asb") ?? "null"))).toMatchObject({ harness: "codex", model: "fixture-alternate", effort: "high", approvalMode: "bypass-permissions" });
	await page.getByRole("button", { name: "New general session on ASB smoke", exact: true }).click();
	await expect(page).toHaveURL(/\/new\?/);
	assert.equal(new URL(page.url().split("#")[1], "http://thin").searchParams.get("project"), "__standalone__");
	assert.equal(new URL(page.url().split("#")[1], "http://thin").searchParams.get("host"), "smoke-asb");
	await expect(page.getByRole("heading", { name: "What do you want to work on?", exact: true })).toBeVisible();
	await page.getByRole("button", { name: /Inspect safely/ }).click();
	await expect(page.getByRole("combobox", { name: "Message the agent" })).toContainText("Inspect this repository and propose a small change.");
	assert.equal(requests.some(([method, path]) => method === "POST" && path === "/api/v1/sessions"), false);
	const composerColumn = page.locator(".cursor-chat-composer");
	await expect(page.getByRole("group", { name: "Chat width", exact: true })).toHaveCount(0);
	assert.equal(await page.evaluate(() => localStorage.getItem("ao.thin.chat-width.v1")), null);
	const defaultWidth = await composerColumn.evaluate((element) => element.getBoundingClientRect().width);
	assert.ok(defaultWidth > 900, "Wider should allow more space than Normal");
	assert.equal(await page.evaluate(() => document.documentElement.style.getPropertyValue("--ao-chat-max-width")), "80rem");
	await openSettings();
	await page.getByRole("radio", { name: "Normal", exact: true }).check();
	await closeSettings();
	await expect.poll(() => composerColumn.evaluate((element) => element.getBoundingClientRect().width)).toBeLessThan(defaultWidth - 100);
	const normalWidth = await composerColumn.evaluate((element) => element.getBoundingClientRect().width);
	await openSettings();
	await page.getByRole("radio", { name: "Full width", exact: true }).check();
	await closeSettings();
	await expect.poll(() => composerColumn.evaluate((element) => element.getBoundingClientRect().width)).toBeGreaterThan(normalWidth + 100);
	await expect.poll(() => page.evaluate(() => localStorage.getItem("ao.thin.chat-width.v1"))).toBe("full");
	await page.screenshot({ path: join(evidence, "general-session-starter.png") });
	await expect(page.getByRole("button", { name: "Session interface", exact: true })).toHaveText("Chat UI");
	await page.getByRole("button", { name: "Session interface", exact: true }).click();
	await page.getByRole("menuitem", { name: "Terminal UI", exact: true }).click();
	await expect(page.getByRole("combobox", { name: "Message the agent" })).toContainText("Inspect this repository and propose a small change.");
	await page.getByRole("combobox", { name: "Message the agent" }).press("Enter");
	await expect.poll(() => launches.length).toBe(1);
	assert.equal(launches[0].path, "/api/v1/sessions");
	assert.equal(launches[0].body.mode, "tui");
	assert.equal(launches[0].body.approvalMode, "bypass-permissions");
	assert.equal(defaultInterface, "chat");
	await expect(page).toHaveURL(/session\/smoke-terminal$/);
	await page.getByRole("button", { name: "New session in Smoke project on ASB smoke", exact: true }).click();
	await expect(page.getByRole("button", { name: "Session interface", exact: true })).toHaveText("Chat UI");
	await page.getByRole("button", { name: "Session interface", exact: true }).click();
	await page.getByRole("menuitem", { name: "Terminal UI", exact: true }).click();
	await page.getByRole("combobox", { name: "Message the agent" }).fill("Start a project task in Terminal");
	await page.getByRole("combobox", { name: "Message the agent" }).press("Enter");
	await expect.poll(() => launches.length).toBe(2);
	assert.equal(launches[1].path, "/api/v1/orchestrators/delegate");
	assert.equal(launches[1].body.mode, "tui");
	assert.equal(launches[1].body.projectId, "smoke-project");
	await expect(page).toHaveURL(/session\/smoke-terminal$/);
	await openHostPanel("Project defaults");
	await page.getByRole("button", { name: "Default session interface", exact: true }).click();
	await page.getByRole("menuitem", { name: "Terminal UI", exact: true }).click();
	await expect.poll(() => defaultInterface).toBe("tui");
	await expect(page.locator('[role="menu"]')).toHaveCount(0);
	await page.screenshot({ path: join(evidence, "project-defaults.png") });
	await closeSettings();
	await page.getByRole("button", { name: "New general session on ASB smoke", exact: true }).click();
	await expect(page).toHaveURL(/\/new\?/);
	await expect(page.getByRole("dialog")).toHaveCount(0);
	await expect(page.getByRole("button", { name: "Session interface", exact: true })).toHaveText("Terminal UI");
	await expect(page.getByRole("combobox", { name: "Message the agent" })).toBeVisible();
	await page.screenshot({ path: join(evidence, "terminal-start-page-full.png") });
	const startWidth = () => composerColumn.evaluate((element) => element.getBoundingClientRect().width);
	const fullStartWidth = await startWidth();
	const expectStartInMain = async () => {
		const bounds = await composerColumn.evaluate((element) => {
			const composer = element.getBoundingClientRect();
			const panel = element.closest("main").getBoundingClientRect();
			return { composer: { left: composer.left, right: composer.right }, panel: { left: panel.left, right: panel.right } };
		});
		assert.ok(bounds.composer.left > bounds.panel.left && bounds.composer.right < bounds.panel.right);
		await expect(page.getByRole("dialog")).toHaveCount(0);
		await expect(page.locator(".dialog-overlay")).toHaveCount(0);
	};
	await expectStartInMain();
	for (const [label, rem] of [["Normal", 48], ["Wide", 64], ["Wider", 80], ["Full width", Infinity]]) {
		await openSettings();
		await page.getByRole("radio", { name: label, exact: true }).check();
		await closeSettings();
		await page.getByRole("button", { name: "New general session on ASB smoke", exact: true }).click();
		await expect(page).toHaveURL(/\/new\?/);
		const rootFontSize = await page.evaluate(() => parseFloat(getComputedStyle(document.documentElement).fontSize));
		await expect.poll(startWidth).toBeCloseTo(Math.min(fullStartWidth, rem * rootFontSize), 0);
		await expectStartInMain();
	}
	for (const [button, path] of [["New session in Smoke project on ASB smoke", "/api/v1/orchestrators/delegate"], ["New general session on ASB smoke", "/api/v1/sessions"]]) {
		for (const mode of ["tui", "chat"]) {
			await page.getByRole("button", { name: button, exact: true }).click();
			// When already on /new, wait for its destination search params too.
			await expect(page).toHaveURL((url) => {
				const route = new URL(url.hash.slice(1), "https://fixture.invalid");
				return route.pathname === "/new" && route.searchParams.get("project") ===
					(path === "/api/v1/orchestrators/delegate" ? "smoke-project" : "__standalone__");
			});
			await expect(page.getByRole("dialog")).toHaveCount(0);
			await expect(page.getByRole("button", { name: "Session interface", exact: true })).toHaveText("Terminal UI");
			const composer = page.getByRole("combobox", { name: "Message the agent" });
			await composer.fill("Use the shared start screen for " + mode);
			if (mode === "chat") {
				await page.getByRole("button", { name: "Session interface", exact: true }).click();
				await page.getByRole("menuitem", { name: "Chat UI", exact: true }).click();
				await expect(composer).toContainText("Use the shared start screen for " + mode);
			}
			const before = launches.length;
			await composer.press("Enter");
			// The start page can accept Enter during discovery and waits up to
			// ten seconds for readiness before starting the request.
			await expect.poll(() => launches.length, { timeout: 15_000 }).toBe(before + 1);
			assert.equal(launches.at(-1).path, path);
			assert.equal(launches.at(-1).body.mode ?? defaultInterface, mode);
			if (path === "/api/v1/sessions") assert.equal(launches.at(-1).body.approvalMode, "bypass-permissions");
			assert.equal(defaultInterface, "tui");
			await expect(page).toHaveURL(new RegExp("session/" + (mode === "tui" ? "smoke-terminal" : "smoke-session") + "$"));
		}
	}

	const sidebar = page.getByRole("complementary");
	const handle = sidebar.getByTestId("resize-handle");
	const edge = await handle.boundingBox();
	const initialWidth = await sidebar.evaluate((element) => element.getBoundingClientRect().width);
	assert.ok(edge);
	await page.mouse.move(edge.x + edge.width / 2, edge.y + edge.height / 2);
	await page.mouse.down();
	await page.mouse.move(edge.x + edge.width / 2 + 50, edge.y + edge.height / 2, { steps: 5 });
	await page.mouse.up();
	await expect
		.poll(() => sidebar.evaluate((element) => element.getBoundingClientRect().width))
		.toBeGreaterThan(initialWidth + 30);
	await handle.dblclick();
	await expect.poll(() => sidebar.evaluate((element) => element.getBoundingClientRect().width)).toBe(initialWidth);
	await page.getByRole("button", { name: "Search", exact: true }).click();
	const search = page.getByRole("textbox", { name: "Search projects and sessions" });
	await search.fill("Smoke agent");
	await expect(
		page.getByRole("complementary").getByRole("button", { name: "Smoke terminal", exact: true }),
	).toHaveCount(0);
	await search.press("Escape");
	await verifyCollapsedNavigation(page, app, initialWidth);
	await page.getByRole("complementary").getByRole("button", { name: "Smoke agent", exact: true }).click();
	await expect(
		page.getByRole("complementary").getByRole("button", { name: "Smoke agent", exact: true }),
	).toHaveAttribute("aria-current", "page");
	await expect(page.getByText("Remote smoke reply", { exact: true })).toBeVisible({ timeout: 30000 });
	await expect(page.getByRole("group", { name: "Chat width", exact: true })).toHaveCount(0);
	await expect(boardRow).toBeVisible();
	await page.screenshot({ path: join(evidence, "task-board-link.png") });
	await boardRow.click();
	await expect(page).toHaveURL(/host\/smoke-asb\/project\/smoke-project$/);
	await page.getByRole("complementary").getByRole("button", { name: "Smoke agent", exact: true }).click();
	await expect(page.getByText("Remote smoke reply", { exact: true })).toBeVisible();
	await expect(page.getByText("156k of 1M", { exact: true })).toBeVisible();
	// A narrower column must share the transcript's centre even though the
	// transcript reserves room for its quick-jump rail on the right.
	for (const width of ["Normal", "Wide", "Wider", "Full width"]) {
		await openSettings();
		await page.getByRole("radio", { name: width, exact: true }).check();
		await page.getByRole("dialog").getByRole("button", {name:"Close settings",exact:true}).press("Enter");
		await expect(page.getByRole("dialog")).toHaveCount(0);
		await expect.poll(async () => {
			const transcript = await page.locator("[data-chat-transcript-column]:visible").last().boundingBox();
			const composer = await page.locator("[data-chat-composer-column]:visible").last().boundingBox();
			return transcript && composer ? Math.max(Math.abs(transcript.x-composer.x),Math.abs(transcript.x+transcript.width-composer.x-composer.width)) : Infinity;
		}).toBeLessThan(1);
		await page.screenshot({path:join(evidence,`chat-column-alignment-${width.replaceAll(" ","-").toLowerCase()}.png`)});
	}
	await page.getByRole("button", { name: "Collapse sidebar", exact: true }).click();
	await expect.poll(() => page.getByRole("main").evaluate((element) => element.getBoundingClientRect().left)).toBe(56);
	const tabInset = await page.getByTestId("session-terminal-region").evaluate((element) => parseFloat(getComputedStyle(element).paddingLeft));
	assert.equal(tabInset, 0, "Collapsed navigation must not indent the session tabs");
	await page.screenshot({ path: join(evidence, "collapsed-chat.png") });
	await page.getByRole("button", { name: "Expand sidebar", exact: true }).click();
	const jumpRail = page.getByRole("scrollbar", { name: "Conversation scrollbar", exact: true });
	await expect(jumpRail).toBeVisible();
	// Dialog cleanup may restore the equivalent unhidden state by omitting the attribute.
	await expect(jumpRail).not.toHaveAttribute("aria-hidden", "true");
	await expect(jumpRail).toHaveAttribute("data-crowded", "false");
	await jumpRail.focus();
	await jumpRail.press("End");
	const transcript = page.getByRole("log", { name: "Conversation", exact: true });
	await expect.poll(() => transcript.evaluate((element) => element.scrollTop)).toBeGreaterThan(0);
	const endPosition = await transcript.evaluate((element) => element.scrollTop);
	await jumpRail.locator("[data-chat-scroll-marker]").first().click();
	await expect.poll(() => transcript.evaluate((element) => element.scrollTop)).toBeLessThan(endPosition);

	await expect(page.getByText("Remote model thinking trace 20", { exact: true })).not.toBeVisible();
	await expect(page.locator("[data-thinking-group]")).toHaveCount(0);
	await page.getByRole("button", { name: /Worked for/ }).last().click();
	await expect(transcript.locator("[data-thinking-group]")).toHaveCount(2);
	await expect(transcript.getByText("Checking the remote implementation", { exact: true })).toBeVisible();
	await expect(transcript.locator('[data-chat-activity-id="smoke-command"]')).toBeVisible();
	await transcript.getByText("10 thinking responses", { exact: true }).last().click();
	await expect(page.getByText("Remote model thinking trace 20", { exact: true })).toBeVisible();
	await page.screenshot({ path: join(evidence, "thinking.png") });


 showLeadWorkingFixture=true; await page.reload();
 await expect(page.getByRole("tab", { name: /^Smoke agent ·/ }).getByRole("img", { name: "Working", exact: true })).toBeVisible();
 showLeadWorkingFixture=false;showLiveThinkingFixture=true;await page.reload();
 const liveThinking=page.locator("details").filter({has:page.getByText("Streaming private thinking",{exact:true})}).last();
 await expect(liveThinking).not.toHaveAttribute("open","");
 const collapseThinking=page.getByRole("checkbox",{name:"Keep thinking collapsed",exact:true});
 await expect(collapseThinking).toBeChecked();
 await collapseThinking.uncheck();await expect(liveThinking).toHaveAttribute("open","");
 await collapseThinking.check();
 await expect(liveThinking).not.toHaveAttribute("open","");
 await expect(page.getByText("Streaming private thinking",{exact:true})).not.toBeVisible();
 await page.reload();await expect(collapseThinking).toBeChecked();await expect(liveThinking).not.toHaveAttribute("open","");
 await page.getByRole("button",{name:"New general session on ASB smoke",exact:true}).click();
 await expect(page.getByRole("checkbox",{name:"Keep thinking collapsed",exact:true})).toBeChecked();
 await page.getByRole("checkbox",{name:"Keep thinking collapsed",exact:true}).uncheck();
 await page.getByRole("complementary").getByRole("button",{name:"Smoke agent",exact:true}).click();
 await expect(collapseThinking).not.toBeChecked();await expect(liveThinking).toHaveAttribute("open","");
 await collapseThinking.uncheck();await expect(liveThinking).toHaveAttribute("open","");
 const pickerBox=await page.getByRole("button",{name:"Agent, model and reasoning effort for the next message",exact:true}).boundingBox();
 const thinkingBox=await collapseThinking.boundingBox();assert.ok(pickerBox && thinkingBox && thinkingBox.x>=pickerBox.x+pickerBox.width);
 showLiveThinkingFixture=false;showRunningCommandsFixture=true;shellStartedAt=new Date().toISOString();await page.reload();
 const runningPanel=page.getByRole("region",{name:"Commands in progress",exact:true});
 await expect(runningPanel.getByText("2 commands in progress",{exact:true})).toBeVisible();
 await runningPanel.getByText("2 commands in progress",{exact:true}).click();
 await expect(runningPanel.getByText("/asb/smoke-project",{exact:true}).first()).toBeVisible();
 await expect(runningPanel.getByText("Command · Process process-7",{exact:true})).toBeVisible();
 await expect(runningPanel.getByText("No output yet. Waiting for the command to finish…",{exact:true})).toBeVisible();
 await expect(runningPanel.getByText(shellOutput,{exact:true})).toBeVisible();
 assert.ok((await runningPanel.boundingBox()).y < (await page.getByRole("combobox",{name:"Message the agent",exact:true}).boundingBox()).y);
 await page.screenshot({path:join(evidence,"running-commands.png")});
 firstCommandComplete=true;shellOutput="Build step passed; waiting for remaining checks…";await page.reload();
 await runningPanel.getByText("1 command in progress",{exact:true}).click();await expect(runningPanel.getByText(shellOutput,{exact:true})).toBeVisible();
 showRunningCommandsFixture=false;backgroundWaitPhase=1;shellStartedAt=new Date().toISOString();await page.reload();
 await runningPanel.getByText("1 command in progress",{exact:true}).click();
 await expect(runningPanel.getByText("Waiting for background process",{exact:true})).toBeVisible();
 await expect(runningPanel.getByText("sleep 30; echo finished",{exact:true}).last()).toBeVisible();
 await expect(runningPanel.getByText("Background command · Job bash-smoke-background",{exact:true})).toBeVisible();
 await expect(runningPanel.getByText("/asb/smoke-project",{exact:true})).toBeVisible();
 await expect(runningPanel.getByText("Background fixture started\n[status: running]",{exact:true})).toBeVisible();
 await expect(runningPanel.getByText("started background job bash-smoke-background",{exact:true})).toHaveCount(0);
 await page.screenshot({path:join(evidence,"background-command-wait.png")});
 backgroundWaitPhase=2;await page.reload();await runningPanel.getByText("1 command in progress",{exact:true}).click();
 await expect(runningPanel.getByText("Background check still running…",{exact:true})).toBeVisible();
 backgroundWaitPhase=3;await page.reload();await expect(runningPanel).toHaveCount(0);
 backgroundWaitPhase=0;showRichOutputFixture=true;await page.reload();await expect(runningPanel).toHaveCount(0);
 await expect(page.locator(".katex").first()).toBeVisible();
 await expect(page.getByTestId("mermaid-diagram").locator("svg")).toBeVisible({timeout:30000});
 await page.screenshot({path:join(evidence,"updated-renderers.png")});
 showRichOutputFixture=false;showRenderFixture=true;await page.reload();
 const renderedPage=page.frameLocator('iframe[title="Remote rendered page"]');
 await expect(renderedPage.getByRole("heading",{name:"Remote page works",exact:true})).toBeVisible();
 const renderFrame=page.frames().find(frame=>frame.url().includes("ao-render-"));
 assert.ok(renderFrame);assert.equal(new URL(renderFrame.url()).pathname,"/");
 assert.equal(await page.locator('iframe[title="Remote rendered page"]').evaluate(frame=>getComputedStyle(frame.parentElement).paddingLeft),"8px");
 assert.match(new URL(renderFrame.url()).hostname,/^ao-render-[0-9a-f]{32}\.localhost$/);
 const isolation=await renderFrame.evaluate(()=>{let parentReadable=false;try{parentReadable=Boolean(parent.document);}catch{}return {bridge:typeof window.ao,parentReadable,scriptRan:document.body.dataset.scriptRan,origin:window.origin};});
 assert.deepEqual(isolation,{bridge:"undefined",parentReadable:false,scriptRan:"yes",origin:"null"});
 await renderFrame.evaluate(async port=>{
  const peer=new RTCPeerConnection({iceServers:[{urls:`stun:127.0.0.1:${port}`}]});
  try {peer.createDataChannel("network-probe");await peer.setLocalDescription(await peer.createOffer());await new Promise(resolve=>setTimeout(resolve,2000));}
  finally {peer.close();}
 },rtcSentinel.address().port);
 assert.equal(rtcPackets,0,"Render documents must not send WebRTC packets");
 const frameNetworkBlocked=await renderFrame.evaluate(async url=>{try{await fetch(url);return false;}catch{return true;}},`http://127.0.0.1:${sentinel.address().port}/render-probe`);
 assert.equal(frameNetworkBlocked,true);assert.equal(sentinelHits,0);
 await page.screenshot({path:join(evidence,"remote-render.png")});
 showRenderFixture=false;showLibraryFixture=true;await page.reload();
 assert.ok(Math.abs(await labelLeft(page.getByRole("button",{name:"Standalone artifacts on ASB smoke",exact:true}),"Artifacts")-await labelLeft(page.getByRole("button",{name:"Scratch artifact session",exact:true}),"Scratch artifact session"))<1);
 await expect(page.getByRole("button",{name:"Artifacts in Smoke project on ASB smoke",exact:true})).not.toHaveAttribute("aria-current");
 await page.getByRole("button",{name:"Artifacts in Smoke project on ASB smoke",exact:true}).click();
 await expect(page).toHaveURL(/project\/smoke-project\/artifacts$/);
 await expect(page.getByRole("button",{name:"Artifacts in Smoke project on ASB smoke",exact:true})).toHaveAttribute("aria-current","page");
 const archivedToggle=page.getByRole("checkbox",{name:"Show archived",exact:true});await expect(archivedToggle).not.toBeChecked();
 await expect(page.getByRole("heading",{name:"Archived research agent Archived",exact:true})).toHaveCount(0);
 await page.getByRole("heading",{name:"Smoke agent",exact:true}).getByRole("button").click();
 let crumbs=page.getByRole("navigation",{name:"Artifact breadcrumbs",exact:true});await expect(crumbs).toHaveCount(1);
 await expect(crumbs.getByRole("link",{name:"View transcript for Smoke agent",exact:true})).toHaveAttribute("href","#/host/smoke-asb/project/smoke-project/session/smoke-session");
 await page.getByRole("button",{name:/^tldr-synthesis\.md/}).first().click();
 await expect(page.getByRole("heading",{name:"TLDR synthesis",exact:true})).toBeVisible();
 const artifactType=await page.locator(".markdown-body.ao-markdown").evaluate(element=>({body:getComputedStyle(element).fontSize,h1:getComputedStyle(element.querySelector("h1")).fontSize}));
 assert.deepEqual(artifactType,{body:"14px",h1:"20px"});
 await page.screenshot({path:join(evidence,"artifact-chat-typography.png")});
 await expect(crumbs).toHaveCount(1);
 await crumbs.getByRole("button",{name:"Artifacts",exact:true}).click();
 await archivedToggle.check();
 await expect(page.getByRole("heading",{name:"Archived research agent Archived",exact:true})).toBeVisible();
 await expect(page.getByRole("region",{name:"Smoke agent",exact:true}).getByRole("region",{name:"Archived research agent",exact:true})).toBeVisible();
 await page.getByRole("heading",{name:"Archived research agent Archived",exact:true}).getByRole("button").click();
 await expect(crumbs.getByRole("button",{name:"Smoke agent",exact:true})).toBeVisible();
 await expect(crumbs.getByRole("button",{name:"Archived research agent",exact:true})).toBeVisible();
 const artifactReadsStart=requests.length;
 await page.getByRole("button",{name:/^archived-report\.md/}).first().click();
 await expect(page.getByRole("heading",{name:"Archived research output",exact:true})).toBeVisible();
 await expect(crumbs).toHaveCount(1);
 await expect(crumbs.getByRole("link",{name:"View transcript for Archived research agent",exact:true})).toHaveAttribute("href","#/host/smoke-asb/project/smoke-project/session/smoke-session?agent=smoke-library-child");
 await page.screenshot({path:join(evidence,"agent-artifact-breadcrumb.png")});
 const originalSize = await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].getSize());
 const resize = (width, height) => app.evaluate(({ BrowserWindow }, size) => BrowserWindow.getAllWindows()[0].setSize(...size), [width, height]);
 await verifyNarrowArtifactEditor({ page, expect, resize });
 await resize(...originalSize);
 assert.equal(requests.slice(artifactReadsStart).some(([method,path])=>method==="POST" && /resume-agent|conversation\/messages/.test(path)),false);
 await crumbs.getByRole("button",{name:"Smoke agent",exact:true}).click();
 await expect(page.getByRole("button",{name:/^tldr-synthesis\.md/}).first()).toBeVisible();
 await crumbs.getByRole("button",{name:"Artifacts",exact:true}).click();
 await page.screenshot({path:join(evidence,"project-artifact-library.png")});
 const oldTheme=await page.evaluate(()=>document.documentElement.getAttribute("data-theme"));
 await page.evaluate(()=>document.documentElement.setAttribute("data-theme","dark"));await page.screenshot({path:join(evidence,"project-artifact-library-dark.png")});
 await page.evaluate(theme=>{if(theme)document.documentElement.setAttribute("data-theme",theme);else document.documentElement.removeAttribute("data-theme");},oldTheme);
 await page.getByRole("button",{name:"Standalone artifacts on ASB smoke",exact:true}).click();
 await expect(page).toHaveURL(/host\/smoke-asb\/artifacts$/);
 await expect(page.getByRole("heading",{name:"Scratch artifact session",exact:true})).toBeVisible();
 await expect(page.getByRole("heading",{name:"Archived research agent",exact:true})).toHaveCount(0);
 await page.getByRole("heading",{name:"Scratch artifact session",exact:true}).getByRole("button").click();
 await expect(crumbs.getByRole("link",{name:"View transcript for Scratch artifact session",exact:true})).toHaveAttribute("href","#/host/smoke-asb/session/smoke-standalone");
 await page.getByRole("button",{name:/^scratch-report\.md/}).first().click();
 await expect(page.getByRole("heading",{name:"Standalone artifact output",exact:true})).toBeVisible();
 await expect(crumbs).toHaveCount(1);
 await page.screenshot({path:join(evidence,"standalone-artifact-library.png")});
 showLibraryFixture=false;
 await page.getByRole("complementary").getByRole("button",{name:"Smoke agent",exact:true}).click();await page.reload();
 const openArtifactMenu = async () => {
  await page.getByRole("button",{name:"tldr-synthesis.md",exact:true}).press("ArrowDown");
  await expect(page.getByRole("menu").last()).toBeVisible();
 };
 await page.getByRole("link", {name:"Read TLDR report", exact:true}).click();
 await expect(page.getByRole("heading", {name:"TLDR synthesis",exact:true})).toBeVisible();
 await expect.poll(()=>page.getByRole("img",{name:"Evidence",exact:true}).evaluate(image=>image.complete && image.naturalWidth > 0)).toBe(true);
 await openArtifactMenu();
 await expect(page.getByRole("menuitem",{name:"Show in File Manager",exact:true})).toHaveCount(0);
 await expect(page.getByRole("menuitem",{name:"Open in Terminal",exact:true})).toHaveCount(0);
 await app.evaluate(async ({clipboard,ClipboardItem})=>{globalThis.__aoArtifactClipboard=await Promise.all((await clipboard.read()).filter(item=>item.types.length>0).map(async item=>new ClipboardItem(Object.fromEntries(await Promise.all(item.types.map(async type=>[type,await item.getType(type)]))))));});
 try {
  await page.getByRole("menuitem",{name:"Copy as Markdown",exact:true}).press("Enter");
  await expect.poll(()=>app.evaluate(({clipboard})=>clipboard.readText())).toBe(originalArtifactText);
 } finally { await app.evaluate(async ({clipboard})=>{await clipboard.write(globalThis.__aoArtifactClipboard);delete globalThis.__aoArtifactClipboard;}); }
 await openArtifactMenu();
 await page.getByRole("menuitem",{name:"Edit file",exact:true}).click();
 await expect(page.locator('[role="menu"]')).toHaveCount(0);
 const artifactEditor = page.locator(".cm-content[contenteditable=true]").last();
 await artifactEditor.click();
 await artifactEditor.press("ControlOrMeta+a");
 await page.keyboard.insertText("# Edited synthesis\n\nVerified authenticated remote save.");
 await page.getByRole("button",{name:"Save",exact:true}).click();
 await expect.poll(()=>artifactWrites.length).toBe(1);
 await expect(page.getByRole("heading",{name:"Edited synthesis",exact:true})).toBeVisible();
 await openArtifactMenu();
 await page.getByRole("menuitem",{name:"Version history",exact:true}).hover();
 // Both versions are recorded at midnight UTC. Their local dates vary by host.
 const versions = page.getByRole("menu", { name: "Version history", exact: true }).getByRole("menuitem");
 await expect(versions).toHaveCount(2);
 await versions.filter({ hasNotText: "Current" }).click();
 await expect(page.getByRole("heading",{name:"TLDR synthesis",exact:true})).toBeVisible();
 await expect(page.getByRole("menu")).toHaveCount(0);
 await page.getByRole("button",{name:"Restore this version",exact:true}).press("Enter");
 await expect.poll(()=>artifactRestores.length).toBe(1);
 await page.screenshot({path:join(evidence,"remote-artifact.png")});
 await openArtifactMenu();
 await page.getByRole("menuitem",{name:"Delete artifact",exact:true}).click();
 await page.getByRole("dialog",{name:"Delete artifact?",exact:true}).getByRole("button",{name:"Delete artifact",exact:true}).press("Enter");
 await expect.poll(()=>artifactDeleted).toBe(true);
 if(artifactFocus){
  assert.deepEqual(errors,[]);
  console.log(JSON.stringify({scope:"artifact and composer UI",evidence,archiveToggle:true,nestedAgents:true,ownerOverview:true,singleBreadcrumb:true,transcriptLinks:true,artifactActions:true,thinkingAfterModel:true,thinkingPersisted:true,thinkingShared:true,runningCommands:true,backgroundWaits:true,updatedRenderers:true,renderPadding:true,renderNetworkBlocked:true,errors}));
  return;
 }
 await page.getByRole("button",{name:"Close inspector panel",exact:true}).click();
	const composer = page.getByRole("combobox", { name: "Message the agent" });
	await composer.fill("Remote-only smoke message");
	await composer.press("Enter");
	await expect
		.poll(() => requests.some(([method, path]) => method === "POST" && path.endsWith("/conversation/messages")))
		.toBe(true);
	showCostFixture = true;
	await page.reload();
	const costBadge = page.locator("[data-session-cost]");
	await expect(costBadge).toHaveAttribute("aria-label", "Partial Session cost: $12.34 USD estimated");
	await expect(costBadge).toContainText("+ $2.50 plan");
	await expect.poll(() => requests.some(([method, path]) => method === "GET" && path === "/api/v1/sessions/smoke-session/cost")).toBe(true);
	await costBadge.hover();
	await expect(page.getByRole("tooltip")).toContainText("their cost is excluded");
	await page.screenshot({ path: join(evidence, "claude-session-cost.png") });
	showLiveCostFixture = true;
	await page.reload();
	await expect(costBadge).toHaveAttribute("aria-label", "Partial Session cost: $0.03 USD estimated");
	liveCostAmount = 0.07;
	await expect(costBadge).toHaveAttribute("aria-label", "Partial Session cost: $0.07 USD estimated", {timeout:10_000});
	await page.screenshot({path:join(evidence,"claude-cost-first-running-turn.png")});
	showLiveCostFixture = false;
	showCostFixture = false;
	await page.reload();
	await expect(page.getByText("Remote smoke reply", { exact: true })).toBeVisible();
	await expect(page.locator("[data-session-cost]")).toHaveCount(0);
	await page.getByRole("button", { name: "Session actions", exact: true }).click();
	await page.getByRole("menu").getByRole("button", { name: "Switch to another agent", exact: true }).click();
	await page.getByRole("menuitem", { name: /^Agent.*Codex/ }).hover();
	await page.getByRole("menuitemradio", { name: "OpenCode 2", exact: true }).click();
	await expect(page.getByRole("button", { name: "Switch", exact: true })).toBeEnabled();
	await page.getByRole("button", { name: "Switch", exact: true }).click();
	const switchAlert = page.getByRole("alert").filter({ hasText: "Agent switch failed" });
	await expect(switchAlert).toContainText("Fixture switch refused; the previous agent is still available.");
	for (let i = 0; i < 4 && await page.getByRole("menu").count(); i++) {
		const count = await page.getByRole("menu").count();
		await page.keyboard.press("Escape");
		await expect.poll(() => page.getByRole("menu").count()).toBeLessThan(count);
	}
	await expect(page.getByRole("menu")).toHaveCount(0);
	await switchAlert.getByText("Error details", { exact: true }).click();
	await expect(switchAlert.locator("pre")).toBeVisible();
	await expect(switchAlert.locator("pre")).toContainText("fixture-switch-123");
	await expect(switchAlert.locator("pre")).toContainText("fixture_preflight");
	await page.screenshot({ path: join(evidence, "chat-agent-switch-error.png") });
	await switchAlert.getByRole("button", { name: /dismiss/i }).click();
	await page.screenshot({ path: join(evidence, "session.png") });

    const agentSurface=page.getByTestId("task-agent-surface");
    const agentAction=async (name, action) => {
        await page.getByRole("button",{name:`Actions for ${name}`,exact:true}).click();
        await page.getByRole("menuitem",{name:action,exact:true}).click();
        await expect(page.locator('[role="menu"]')).toHaveCount(0);
    };
    await page.getByRole("button", {name:"Add task agent",exact:true}).click();
    await expect(agentSurface.getByRole("heading",{name:"What do you want to work on?",exact:true})).toBeVisible();
    await agentSurface.getByLabel("Agent name",{exact:true}).fill("Cross check");
    await agentSurface.getByRole("combobox",{name:"Message the agent"}).fill("Review concurrency only");
    await agentSurface.getByRole("button",{name:"Session interface",exact:true}).click();
    await page.getByRole("menuitem",{name:"Chat UI",exact:true}).click();
    await expect(page.locator('[role="menu"]')).toHaveCount(0);
    await page.screenshot({path:join(evidence,"task-agent-start.png")});
    await app.evaluate(({BrowserWindow})=>{const window=BrowserWindow.getAllWindows()[0];window.show();window.focus();});
    await expect.poll(()=>page.evaluate(()=>document.hasFocus())).toBe(true);
    await expect(agentSurface.getByRole("button",{name:"Send message",exact:true})).toBeEnabled();
    await agentSurface.getByRole("button",{name:"Send message",exact:true}).press("Enter");
    await expect(page.getByText("Independent review history",{exact:true})).toBeVisible({timeout:20000});
    showLinkedWorktreeFixture=true;
    await page.reload();
    await page.getByRole("tab",{name:"Cross check",exact:true}).click();
    await agentSurface.getByRole("button",{name:"Review",exact:true}).click();
    const linkedReview=page.locator("[data-linked-worktree-review]");
    await expect(linkedReview.getByText("Worktree · fixture-worktree",{exact:true})).toBeVisible();
    await expect(linkedReview.getByText("Read only",{exact:true})).toBeVisible();
    await expect.poll(()=>requests.some(([method,path])=>method==="GET" && path==="/api/v1/sessions/smoke-session/workspace/file")).toBe(true);
    await expect(linkedReview).toContainText("export const linked = true;");
    await expect.poll(async()=>{
        const pane=await linkedReview.boundingBox();const main=await page.getByRole("main").boundingBox();
        return pane&&main?pane.x+pane.width-main.x-main.width:Infinity;
    }).toBeLessThan(1);
    await page.screenshot({path:join(evidence,"task-agent-linked-worktree.png")});
    await page.getByRole("button",{name:"Close inspector panel",exact:true}).click();
    await agentSurface.getByRole("button",{name:/Open src\/linked.ts in Files/}).click();
    await expect(linkedReview).toBeVisible();
    showLinkedWorktreeFixture=false;
    await page.getByRole("button",{name:"Close inspector panel",exact:true}).click();
    assert.equal(launches.at(-1).body.taskParentId,"smoke-session");
    assert.equal(launches.at(-1).body.prompt,"Review concurrency only");
    await expect(page.getByRole("complementary").getByRole("button",{name:"Cross check",exact:true})).toHaveCount(0);
    taskAgents[0].activity={state:"active"};
    await expect(page.getByRole("tab",{name:"Cross check",exact:true}).getByLabel("Agent working")).toBeVisible();
    taskAgents[0].activity={state:"idle"};
    await expect(page.getByRole("tab",{name:"Cross check",exact:true}).getByLabel("Agent working")).toHaveCount(0);
    await agentAction("Cross check","Rename");
    const renameDialog=page.getByRole("dialog",{name:"Rename agent",exact:true});
    await renameDialog.getByLabel("Agent name",{exact:true}).fill("Second review");
    await renameDialog.getByRole("button",{name:"Rename",exact:true}).click();
    await expect(page.getByRole("tab",{name:"Second review",exact:true})).toBeVisible();
    await agentAction("Second review","Switch to Terminal UI");
    await expect(agentSurface.locator(".xterm-helper-textarea")).toBeVisible({timeout:20000});
    await agentAction("Second review","Switch to Chat UI");
    await expect(agentSurface.getByText("Independent review history",{exact:true})).toBeVisible();
    await agentAction("Second review","Fork agent");
    await expect(page.getByRole("tab",{name:"Fork of Second review",exact:true})).toBeVisible();
    assert.equal(taskAgents[1].taskParentId,"smoke-session");
    await page.getByRole("tab",{name:"Second review",exact:true}).click();
    await agentAction("Second review","Lock");
    await expect(page.getByText(/^Locked · History only/)).toBeVisible();
    await expect(agentSurface.getByRole("combobox",{name:"Message the agent"})).toHaveCount(0);
    await expect(page.getByText("The agent controller stopped",{exact:true})).toHaveCount(0);
    await page.screenshot({path:join(evidence,"task-agent-locked.png")});
    const agentResumes = () => requests.filter(([method,path]) => method === "POST" && /smoke-extra-\d+\/resume-agent$/.test(path)).length;
    const resumesBefore = agentResumes();
    await agentAction("Second review","Unlock");
    await expect(agentSurface.getByText("Independent review history",{exact:true})).toBeVisible();
    assert.equal(agentResumes(),resumesBefore);
    await agentAction("Second review","Archive");
    const archivedAgents = page.getByRole("button",{name:"Archived (1)",exact:true});
    if (await archivedAgents.getAttribute("aria-pressed") === "false") await archivedAgents.click();
    await page.getByRole("tab",{name:/Second review.*archived/}).click();
    await agentAction("Second review","Restore");
    await expect(page.getByText("Independent review history",{exact:true})).toBeVisible({timeout:20000});
    assert.equal(agentResumes(),resumesBefore);
    await page.getByRole("button",{name:"Add task agent",exact:true}).click();
    await agentSurface.getByLabel("Agent name",{exact:true}).fill("Terminal check");
    await agentSurface.getByRole("button",{name:"Session interface",exact:true}).click();
    await page.getByRole("menuitem",{name:"Terminal UI",exact:true}).click();
    await expect(page.locator('[role="menu"]')).toHaveCount(0);
    await agentSurface.getByRole("button",{name:"Start empty",exact:true}).click();
    await expect(agentSurface.locator(".xterm-helper-textarea")).toBeVisible();
    await agentAction("Terminal check","Lock");
    await expect(page.getByText("Saved task-agent terminal output",{exact:true})).toBeVisible();
    await page.screenshot({path:join(evidence,"task-agent-terminal-history.png")});
    const terminalExtraId=taskAgents.at(-1).id;
    await page.evaluate(id => { window.location.hash = `/host/smoke-asb/project/smoke-project/session/${id}`; },terminalExtraId);
    await expect.poll(() => page.url().includes(`agent=${terminalExtraId}`)).toBe(true);
    await expect(page.getByText("Saved task-agent terminal output",{exact:true})).toBeVisible();
    assert.equal(agentResumes(),resumesBefore);
    await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
    await expect(page.getByText("Remote smoke reply",{exact:true})).toBeVisible();
	showReviewerFixture = true;
	await page.reload();
	await expect(page.getByRole("tab", { name: "Reviewer", exact: true })).toBeVisible({ timeout: 30000 });
	await page.getByRole("tab", { name: "Reviewer", exact: true }).click();
	await expect(page.getByText("OpenCode reviewer Chat is connected.", { exact: true })).toBeVisible();
	await page.screenshot({ path: join(evidence, "reviewer-chat.png") });
	await page.getByRole("combobox", { name: "Message the agent" }).fill("Reviewer-specific follow-up");
	await page.getByRole("combobox", { name: "Message the agent" }).press("Enter");
	await expect.poll(() => requests.some(([method, path]) => method === "POST" && path === "/api/v1/reviews/smoke-review/conversation/messages")).toBe(true);
	terminalOpened = false;
	await page.getByRole("complementary").getByRole("button", { name: "Smoke terminal", exact: true }).click();
	await expect.poll(() => terminalOpened, { timeout: 30000 }).toBe(true);
	const terminalInput = page.locator(".xterm-helper-textarea");
	await terminalInput.pressSequentially("remote-only-input");
	await expect.poll(() => terminalInputs.join("")).toContain("remote-only-input");
    await app.evaluate(async ({clipboard,ClipboardItem})=>{
        globalThis.__aoSmokeClipboard=await Promise.all((await clipboard.read()).filter(item=>item.types.length>0).map(async item=>new ClipboardItem(Object.fromEntries(await Promise.all(item.types.map(async type=>[type,await item.getType(type)]))))));
        await clipboard.writeText("native-terminal-paste");
    });
    clipboardSaved=true;
    const pasteCount=()=>terminalInputs.join("").split("native-terminal-paste").length-1;
    await expect.poll(()=>app.evaluate(({BrowserWindow})=>{
        const window=BrowserWindow.getAllWindows()[0];
        window.show();window.moveTop();window.focus();window.webContents.focus();
        return {window:window.isFocused(),contents:window.webContents.isFocused()};
    }),{timeout:15000}).toEqual({window:true,contents:true});
    await terminalInput.focus();
    await terminalInput.press(process.platform === "darwin" ? "Meta+V" : "Control+Shift+V");
    await expect.poll(pasteCount).toBe(1);
    const terminalScreen=page.locator(".xterm-screen").first();
    await terminalScreen.click({button:"right"});
    await page.getByRole("menuitem",{name:"Paste",exact:true}).click();
    await expect.poll(pasteCount).toBe(2);
    await expect(page.locator('[role="menu"]')).toHaveCount(0);
    await terminalScreen.click({button:"right"});
    // On Mac, the DOM changes before the native window finishes its transition.
    // Wait for both before sending another mouse action to the terminal.
    const toggleTerminalFullscreen = async enabled => {
        if (process.platform === "darwin") await app.evaluate(({ BrowserWindow }, enter) => {
            const win = BrowserWindow.getAllWindows()[0];
            win.once(enter ? "enter-full-screen" : "leave-full-screen", () => { globalThis.smokeFullscreen = enter; });
        }, enabled);
        await page.getByRole("menuitem", { name: enabled ? "Fullscreen terminal" : "Exit fullscreen", exact: true }).click();
        await expect.poll(() => page.evaluate(() => Boolean(document.fullscreenElement))).toBe(enabled);
        if (process.platform === "darwin") await expect.poll(() => app.evaluate(() => globalThis.smokeFullscreen)).toBe(enabled);
    };
    await toggleTerminalFullscreen(true);
    await expect(page.locator('[role="menu"]')).toHaveCount(0);
    await page.screenshot({path:join(evidence,"terminal-fullscreen.png")});
    await terminalScreen.click({button:"right"});
    await toggleTerminalFullscreen(false);
	await page.screenshot({ path: join(evidence, "terminal.png") });
	await boardRow.click();
	await expect(page).toHaveURL(/host\/smoke-asb\/project\/smoke-project$/);
	await page.getByRole("complementary").getByRole("button", { name: "Smoke terminal", exact: true }).click();
	await expect(page.locator(".xterm-helper-textarea")).toBeVisible();
	await page.getByRole("button", { name: "Collapse sidebar", exact: true }).click();
	await expect.poll(() => page.getByRole("main").evaluate((element) => element.getBoundingClientRect().left)).toBe(56);
	assert.equal(await page.getByTestId("session-terminal-region").evaluate((element) => parseFloat(getComputedStyle(element).paddingLeft)), 0);
	await page.screenshot({ path: join(evidence, "collapsed-terminal.png") });
	await page.getByRole("button", { name: "Expand sidebar", exact: true }).click();
	await openHostPanel("Harnesses");
	const allHarnesses = page.getByRole("checkbox", { name: "Show all harnesses", exact: true });
	await expect(allHarnesses).not.toBeChecked();
	await expect(page.locator('button[data-agent="codex"]')).toBeVisible();
	await expect(page.locator('button[data-agent="opencode"]')).toHaveCount(0);
	await expect(page.locator('button[data-agent="unreal-agent"]')).toHaveCount(0);
	await page.screenshot({ path: join(evidence, "harnesses-installed.png") });
	await allHarnesses.check();
	await expect(page.locator('button[data-agent="opencode"]')).toBeVisible();
	await expect(page.locator('button[data-agent="unreal-agent"]')).toHaveCount(0);
	await page.screenshot({ path: join(evidence, "harnesses-all.png") });
	await closeSettings();
	await openHostPanel("Harnesses");
	await expect(allHarnesses).toBeChecked();
	await allHarnesses.uncheck();
	await expect(page.locator('button[data-agent="unreal-agent"]')).toHaveCount(0);
	await closeSettings();
	await openSettings();
	await page.getByRole("radio", { name: "Dark", exact: true }).click();
	await closeSettings();
	await page.screenshot({ path: join(evidence, "terminal-dark.png") });
	await openSettings("Remote hosts");
	await expect(page.getByRole("dialog", { name: "Remote hosts", exact: true })).toBeVisible();
	await closeSettings();
	await page.getByRole("button", { name: "Actions for Smoke project on ASB smoke", exact: true }).click();
	await page.getByRole("menuitem", { name: "Archive project", exact: true }).click();
	await expect(page.getByRole("dialog")).toContainText("6 active sessions will be stopped.");
	await page.getByRole("button", { name: "Cancel", exact: true }).click();
	assert.equal(projectArchived, false);
	await page.getByRole("button", { name: "Actions for Smoke project on ASB smoke", exact: true }).click();
	await page.getByRole("menuitem", { name: "Archive project", exact: true }).click();
	await page.getByRole("dialog").getByRole("button", { name: "Archive project", exact: true }).click();
	await expect.poll(() => projectArchived).toBe(true);
	await expect(page.getByRole("button", { name: "Smoke project", exact: true })).toHaveCount(0);
	await expect(page.getByRole("button", { name: "New general session on ASB smoke", exact: true })).toBeVisible();
	await page.screenshot({ path: join(evidence, "project-archived.png") });
	await openHostPanel("Archive");
	await expect(page.getByRole("heading", { name: "Archive", exact: true })).toBeVisible();
	await page.getByRole("button", { name: "Restore Smoke project", exact: true }).click();
	await expect.poll(() => projectArchived).toBe(false);
	await expect(page.getByRole("complementary").getByRole("button", { name: "Smoke project", exact: true })).toBeVisible();
	await page.screenshot({ path: join(evidence, "project-restored.png") });
	await expect(page.getByRole("complementary").getByRole("button", { name: "Smoke agent", exact: true })).toHaveCount(0);
	await page.getByRole("button", { name: "Browse archived sessions", exact: true }).click();
	await expect(page.getByRole("dialog")).toBeVisible();
	await page.getByRole("button", { name: "Restore Smoke agent", exact: true }).click();
	await expect(page.getByRole("dialog")).toHaveCount(0);
	await expect(page.getByRole("complementary").getByRole("button", { name: "Smoke agent", exact: true })).toBeVisible();
	await expect(page.getByRole("complementary").getByRole("button", { name: "Smoke terminal", exact: true })).toHaveCount(0);
	await page.screenshot({ path: join(evidence, "session-restored.png") });


	const denied = await page.evaluate(async (url) => {
		try {
			await fetch(url);
			return false;
		} catch {
			return true;
		}
	}, `http://127.0.0.1:${sentinel.address().port}/probe`);
	assert.equal(denied, true);
	assert.equal(sentinelHits, 0);
	assert.equal(errors.length, 0, JSON.stringify(errors));
	assert.equal(requests.some(([method,path])=>method === "POST" && path.endsWith("/conversation/prompt-suggestion")), false, "Thin Chat must not request generated next-prompt suggestions");
	console.log(
		JSON.stringify({
			ok: true,
			osSandbox: true,
			navigation: true,
			originalBranding: true,
			remoteNotifications: true,
            remoteArtifacts: {view:true,relativeImages:true,copy:true,edit:true,history:true,restore:true,delete:true},
            artifactLibraries:true, archivedAgentArtifacts:true, thinkingOptOut:true, leadTabSpinner:true, isolatedRemoteRender:true, renderNetworkBlocked:true,
			reviewerChat: true,
			projectSettings: true,
			projectDefaults: true,
			sessionDefaults: true,
			generalSessionShortcut: true,
			customStarterPrompts: true,
			projectArchive: true,
			projectRestore: true,
			sessionRestore: true,
			groupedThinking: true,
			projectSessionOrder: true,
			taskBoardNavigation: true,
			orchestratorRoleLabel: true,
			contextCounts: true,
			claudeSessionCost: true,
			collapsedNavigationRail: true,
			quickJumpRail: true,
			appearanceOnlyWidths: true,
			chatWidths: true,
			chatAgentSwitch: true,
			switchDefaultSelection: true,
			switchErrorDetails: true,
			harnessVisibility: true,
			thinking: true,
			terminalDefaults: true,
			launchInterfaceOverrides: true,
			unifiedStartPage: true,
			unifiedStartWidths: true,
			launchApprovals: true,
			state,
			evidence,
			requestCount: requests.length,
            taskAgentMenus:true,
            sharedAgentStartPage:true,
            taskAgentFork:true,
            taskAgentInterfaces:true,
            lockedComposerHidden:true,
            nativeTerminalPaste:true,
            terminalFullscreen:true,
            generatedSuggestionsDisabled:!requests.some(([method,path])=>method === "POST" && path.endsWith("/conversation/prompt-suggestion")),
			chatSend: true,
			terminalOpened,
			terminalInput: terminalInputs.join(""),
			blockedLocalRequest: denied,
			errors,
		}),
	);
} catch (error) {
	const page = app?.windows()[0];
	if (page) {
		await page.screenshot({ path: join(evidence, "failure.png") }).catch(() => undefined);
		await page.locator("body").innerText().then((body) => writeFile(join(evidence, "failure.txt"), body)).catch(() => undefined);
	}
	console.error("Smoke evidence:", evidence);
	if (sessionAgentsFocus) console.error("Session agent fixture diagnostics:", JSON.stringify({errors,launches,taskAgents}));
	throw error;
} finally {
    if(clipboardSaved) await app?.evaluate(async ({clipboard})=>{await clipboard.write(globalThis.__aoSmokeClipboard);delete globalThis.__aoSmokeClipboard;}).catch(()=>undefined);
	await app?.close();
	for (const ws of wsServer.clients) ws.terminate();
	wsServer.close();
	secondServer?.closeAllConnections();
	if (secondServer) await new Promise((resolve) => secondServer.close(resolve));
	server.closeAllConnections();
	sentinel.closeAllConnections();
	await new Promise((r) => server.close(r));
	await new Promise((r) => sentinel.close(r));
	rtcSentinel.close();
}
}
await runSmoke();
