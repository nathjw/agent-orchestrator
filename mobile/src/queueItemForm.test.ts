import { expect, it, vi } from "vitest";
import { HostError, type PairedClient, type WriteGuard } from "./client";
import type { Address } from "./files";
import type { Item, Queue } from "./queue";
import { queueSections } from "./QueueFields";
import { checkOffers, rolePolicy } from "./queuePolicy";
import { approvalIssue, bodyFor, checkReviewedItem, consequence, cycleTargets, formFor, queueFieldIssue, queueProblem, reviewedBody,
	updateFields, workFields, writeQueueItem, type QueueReview } from "./queueItemForm";
import { draftGuidance, requirements, workIssue, type WorkOptions } from "./workSettings";

const settings: Item["settings"] = {
	lead: { agent: "codex", agentConfig: { permissions: "accept-edits", model: "lab", effort: "high" } },
	taskAgents: [{ name: "Reader", harness: "codex", agentConfig: { model: "other", permissions: "auto" }, useMemories: false }],
	mode: "chat", useMemories: true, maxCostUsd: 0, taskType: "implementation",
	autoReview: true, autoMerge: true, reviewer: { harness: "codex", agentConfig: { useMemories: false } },
	additionalReviewers: [{ harness: "claude-code", agentConfig: { model: "review", useMemories: true } }],
	workflowRef: "lab.review@2",
};
const file = { name: "test.txt", path: "attachment-" + "a".repeat(64) + ".txt", bytes: 12, mimeType: "text/plain" };
const item: Item = {
	id: "base", laneId: "a", title: "Proposed", settings, position: 3, taskGroupId: "one", projectId: "p",
	createdAt: "start", updatedAt: "then", phase: "pending", state: "pending", cancelRequested: false,
	draft: true, category: "feature", parallelisable: true, revision: 7, attachments: [file], prompt: "Full\nbrief",
	dependencyIds: ["old"], raisedByAgent: { name: "Planner", sessionId: "task" },
};
const view = { defaults: settings, queue: { running: true, projectId: "p", revision: 3 }, lanes: [
	{ id: "a", projectId: "p", maxConcurrency: 2, name: "Field", paused: false },
	{ id: "b", projectId: "p", maxConcurrency: 1, name: "Lab", paused: true },
], items: [item, { id: "old", laneId: "b", title: "Old", state: "completed", outcome: "cancelled" },
	{ id: "next", laneId: "b", dependencies: [{ id: "base" }] },
	{ id: "last", laneId: "a", dependencies: [{ id: "next" }] }] } as unknown as Queue;
const address: Address = { handle: "phone", scope: { kind: "queue", project: "p", instance: JSON.stringify(["base", "start"]),
	owner: "base", draft: "edit", version: "7" } };
const options = { workflows: [{ ref: "lab.review@2", taskType: "implementation", published: true, revision: 2, source: "" }],
	groups: [{ id: "one", revision: 3 }, { id: "two", revision: 9 }],
	defaults: { worker: "codex", config: { model: "different" } } } as WorkOptions;
const signal = new AbortController().signal;
const guard: WriteGuard = { signal, continuity: 0, current: () => true, dispose: () => {} };
const form = formFor(view, "b", item)!;
const brief = { title: "Retitled", prompt: item.prompt, files: [file], settings: workFields(form) };
const body = bodyFor(form, brief, options, item);
const review: QueueReview = { body, identity: "checked", issues: [], options, brief, lane: "Field", dependencies: [], prerequisites: [], inheritedPolicy: false, effect: "" };
const readerKey = "b".repeat(64);
const submission = { review, item, consent: "" };

it("round trips proposal settings, file references and group on a title-only edit", async () => {
	expect(body.settings).toEqual(settings);
	expect(body.taskGroup).toBeUndefined();
	expect(body).toMatchObject({ draft: true, dependencyIds: ["old"], parallelisable: true, category: "feature",
		title: "Retitled", prompt: item.prompt, laneId: "a" });
	const write = vi.fn(async () => ({ body: { item: { ...item, revision: 8 } } }));
	const client = { scope: { handle: "phone" }, write } as unknown as PairedClient;
	await writeQueueItem(client, address, submission, guard, signal);
	expect(write).toHaveBeenCalledWith("editWorkQueueItem", { body: { ...body, revision: 7 }, ids: [],
		scope: address.scope, retained: [{ bytes: 12, path: file.path }] }, guard, signal, undefined);
	for (const replacement of [{ revision: 8 }, { createdAt: "replacement" }, { draft: false }, { state: "in_progress" as const }]) {
		await expect(writeQueueItem(client, address, { ...submission, item: { ...item, ...replacement } }, guard, signal)).rejects.toMatchObject({ status: 409 });
	}
	await expect(writeQueueItem(client, address, { review, consent: "", requestId: "id" }, guard, signal)).rejects.toMatchObject({ status: 409 });
	expect(write).toHaveBeenCalledTimes(1);
});

it("shows the queue model default after clearing an explicit effort, independent of the project worker", () => {
	const catalogue = { ...options, agents: [], accounts: [], workflows: [],
		defaults: { ...options.defaults, config: { effort: "high" } },
		models: [{ id: "lab", label: "Lab", efforts: ["low", "medium", "high"], defaultEffort: "medium" }] };
	const detail = (value: typeof form) => queueSections({ form: value, view, item, options: catalogue,
		scope: { project: "p" }, change: vi.fn(), switchTask: vi.fn() }).find(section => section.name === "Agent")?.detail;
	const explicit = updateFields(form, { ...brief.settings, effort: "low" });
	expect(detail(explicit)).toMatch(/^low · /);
	const cleared = updateFields(explicit, { ...workFields(explicit), effort: "" });
	const saved = bodyFor(cleared, { ...brief, settings: workFields(cleared) }, catalogue, item);
	expect(saved.settings.lead.agentConfig.effort).toBeUndefined();
	expect(detail(cleared)).toMatch(/^medium · /);
});

it("retains lead approval when switching away and back against a different project default", () => {
	const away = updateFields(form, { ...brief.settings, worker: "claude-code", model: "", effort: "" });
	const restored = updateFields(away, { ...workFields(away), worker: "codex" });
	const defaults = { ...options.defaults, config: { permissions: "auto", model: "default" } };
	const saved = bodyFor(restored, { ...brief, settings: workFields(restored) }, { ...options, defaults }, item);
	expect(saved.settings.lead).toEqual({ agent: "codex", agentConfig: { permissions: "accept-edits", model: "default" } });
	expect(away.settings.lead.agentConfig?.permissions).toBe("accept-edits");
});

it("uses explicit queue defaults, current group references and safe Planning automation", () => {
	expect(formFor(view, "b")).toMatchObject({ laneId: "b", settings, draft: true });
	expect(bodyFor({ ...form, group: "two" }, brief, options, item).taskGroup).toEqual({ id: "two", revision: 9 });
	expect(bodyFor({ ...form, group: "" }, brief, options, item).taskGroup).toEqual({ id: "", revision: 0 });
	const plan = updateFields(form, { ...brief.settings, taskType: "planning", workflowRef: "plan@4", output: "artifact" });
	expect(plan.settings).toMatchObject({ requestedOutput: "artifact", workflowRef: "plan@4", autoReview: false, autoMerge: false });
	expect(formFor(view, "", { ...item, settings: { ...settings, mode: "tui" } })).toBeUndefined();
	const future = { ...settings, unsupportedField: true };
	expect(formFor(view, "", { ...item, settings: future })).toBeUndefined();
});

it("does not carry the saved admission error forward as a wait condition for an executable edit", () => {
	const pending = { ...item, draft: false, dependencyIds: [], error: "Implementation workflow approval required" };
	const edit = formFor(view, "", pending)!;
	expect(consequence(view, edit, pending, true)).toBe("Can start as soon as it’s eligible");
	expect(consequence(view, { ...edit, laneId: "b" }, pending, true)).toBe("Pending work will wait · lane paused");
});

it("detects indirect cycles, shows waits and removes the last cancelled or missing link explicitly", () => {
	expect([...cycleTargets(view, "base")]).toEqual(["base", "next", "last"]);
	expect(queueFieldIssue({ ...form, dependencyIds: ["last"] }, view, item)?.message).toMatch(/cycle/);
	expect(queueFieldIssue({ ...form, dependencyIds: ["missing"] }, view, item)?.message).toMatch(/missing/);
	expect(consequence(view, form, item)).toMatch(/Old · Lab · cancelled/);
	const cleared = { ...form, dependencyIds: [] };
	expect(bodyFor(cleared, brief, options, item).dependencyIds).toEqual([]);
	expect(consequence(view, cleared, item)).toMatch(/immediately/);
	expect(consequence(view, cleared, item, true)).toBe("Can start as soon as it’s eligible");
	expect(consequence({ ...view, queue: { ...view.queue, running: false, error: "Project hold" } },
		{ ...form, laneId: "b" }, item, true)).toMatch(/queue stopped · lane paused · Project hold · unfinished prerequisites/);
	expect(consequence(view, { ...cleared, laneId: "b" })).toMatch(/paused/);
	expect(queueProblem(new HostError("editWorkQueueItem", 400, { code: "INVALID_WORK_QUEUE",
		message: "Link would create a cycle", error: "bad_request" }))).toMatch(/cycle/);
});

it("requires current publisher consent for pending, and never carries it into a separate draft", () => {
	const publisher = { id: 4, login: "test" };
	const prior = { ...settings, workflowPanelKey: "old", workflowPublisher: publisher, workflowSnapshot: "graph" };
	expect(formFor(view, "", { ...item, settings: prior })!.settings).toEqual(settings);
	const review = { body: { ...body, draft: false }, identity: "new", issues: [], options, brief, lane: "Field", dependencies: [], prerequisites: [], inheritedPolicy: false, effect: "",
		preview: { readerKey, panel: { active: true, key: "new-panel" }, workflowPublisher: publisher } } as unknown as QueueReview;
	expect(() => reviewedBody(review, "old")).toThrow();
	expect(reviewedBody(review, "new").settings.workflowPublisher).toEqual(publisher);
	expect(reviewedBody({ ...review, body }, "").settings.workflowPublisher).toBeUndefined();
});

it("requires reviewed readers even without a panel and omits their key on drafts", () => {
	const pending = { ...review, body: { ...body, draft: false } };
	const preview = { readerKey } as QueueReview["preview"];
	expect(() => reviewedBody(pending, "")).toThrow();
	expect(reviewedBody({ ...pending, preview }, "").workflowReaderKey).toBe(readerKey);
	expect(reviewedBody({ ...review, preview }, "")).not.toHaveProperty("workflowReaderKey");
});

it("only promotes an explicitly confirmed review through the human item endpoint", async () => {
	const preview = { readerKey } as QueueReview["preview"];
	const promotion = { ...submission, review: { ...review, preview, body: { ...body, draft: false } } };
	const write = vi.fn(async () => ({ body: { item: { ...item, draft: false, revision: 8 } } }));
	const client = { scope: { handle: "phone" }, write } as unknown as PairedClient;
	for (const confirmedIdentity of [undefined, "previous"]) {
		await expect(writeQueueItem(client, address, { ...promotion, confirmedIdentity }, guard, signal)).rejects.toMatchObject({ status: 409 });
	}
	expect(write).not.toHaveBeenCalled();
	await writeQueueItem(client, address, { ...promotion, confirmedIdentity: review.identity }, guard, signal);
	expect(write).toHaveBeenCalledWith("editWorkQueueItem", expect.objectContaining({
		body: { ...body, revision: 7, draft: false, workflowReaderKey: readerKey }, retained: [{ path: file.path, bytes: file.bytes }],
	}), guard, signal, undefined);
});

it("targets the exact hidden queue field without changing the workflow or title rules", () => {
	const catalogue = { ...options, types: ["implementation"], workflows: [], models: [], agents: [], accounts: [] } as WorkOptions;
	expect(workIssue({ ...brief, title: "" }, catalogue, "draft")?.message).toBe("Enter a title.");
	expect(workIssue({ ...brief, title: "" }, catalogue, "direct")?.message).not.toMatch(/title/);
	expect(workIssue({ ...brief, title: "a".repeat(120) }, catalogue, "draft"))
		.toMatchObject({ section: "Task", field: "Workflow" });
	expect(workIssue({ ...brief, title: "a".repeat(121) }, catalogue, "draft")?.message).toBe("Shorten the title.");
	const invalid = updateFields(form, { ...brief.settings, budget: "0.5" });
	expect(workIssue({ ...brief, settings: workFields(invalid) }, catalogue, "draft"))
		.toMatchObject({ section: "Agent", field: "Max cost · USD" });
	expect(workIssue({ ...brief, settings: workFields(invalid) }, catalogue, "queue"))
		.toMatchObject({ section: "Agent", field: "Max cost · USD" });
	expect(workIssue({ ...brief, settings: workFields(invalid) }, catalogue, "direct"))
		.toMatchObject({ section: "Task", field: "Workflow" });
	expect(invalid.settings.workflowRef).toBe("lab.review@2");
	expect(queueFieldIssue({ ...invalid, laneId: "missing" }, view, item)).toMatchObject({ section: "Lane", field: "Lane" });
	expect(queueFieldIssue({ ...form, dependencyIds: ["last"] }, view, item)).toMatchObject({ section: "Prerequisites" });
	const additionalReviewers = [...settings.additionalReviewers!, { harness: "" }];
	expect(queueFieldIssue({ ...form, settings: { ...settings, additionalReviewers } }, view, item))
		.toMatchObject({ section: "Reviewers", field: "Supporting reviewer 2" });
});

it("guides incomplete drafts through file removal and whitespace edits without blocking Save", () => {
	const workflow = { ref:"lab.research-brief@3", taskType:"planning" as const, published:true, revision:1, source:"",
		requirements: { question:{type:"Text", nonBlank:true}, documents:{type:"Artifact[]", minItems:2} } };
	const choices: WorkOptions = { ...options, types:["planning"], workflows:[workflow], agents:[], accounts:[], models:[] };
	const settings = { ...brief.settings, taskType:"planning" as const, workflowRef:workflow.ref };
	expect(requirements(workflow)).toBe("At least 2 files required · Question required");
	const files = [file, { ...file, path:"second.txt" }];
	for (const count of [0,1,2,1]) {
		const draft = { ...brief, settings, prompt:"   ", files:files.slice(0,count) };
		expect(workIssue(draft, choices, "draft")).toBeUndefined();
		expect(draftGuidance(draft, choices)).toMatch(/Enter a question/);
		const hint = draftGuidance({ ...draft, prompt:"Compare" }, choices);
		if (count === 2) expect(hint).toBeUndefined();
		else expect(hint).toContain(count === 0 ? "Attach 2 more files." : "Attach 1 more file.");
	}
});

it("checks the original brief, files and links even without a revision bump", () => {
	const edited = { ...brief, files: [], prompt: "Keep my phone edits" };
	const current = { ...item, updatedAt: "later" };
	expect(() => checkReviewedItem(view, item, current, edited)).not.toThrow();
	for (const patch of [{ prompt: "Changed remotely" }, { attachments: [] }, { revision: 8 },
		{ taskGroupId: "two" }, { settings: { ...settings, autoMerge: false } }, { dependencyIds: [] },
		{ createdAt: "reused" }, { laneId: "b" }]) {
		expect(() => checkReviewedItem(view, item, { ...current, ...patch }, edited)).toThrow();
	}
	expect(() => checkReviewedItem({ ...view, items: [] }, item, item, edited)).toThrow();
	expect(() => checkReviewedItem({ ...view, items: [], hasMore: true }, item, item, edited)).not.toThrow();
	expect(edited.prompt).toBe("Keep my phone edits");
});

it("uses queue role copy and preserves the Codex default wire value and reviewer omissions", () => {
	const policy = rolePolicy("codex", "default");
	expect(policy.choices.map(c => c.label)).toEqual(["Auto", "Accept edits", "Bypass permissions"]);
	expect(policy.selected).toBe("bypass-permissions");
	expect(rolePolicy("deepseek-harness", undefined, true).summary).toBe("Read-only (default)");
	expect(rolePolicy("deepseek-harness", "auto", true).choices[1].description).toMatch(/workspace writes/);
	expect(rolePolicy("claude-code", "auto", true).fixed).toBe(true);
	const local = structuredClone(form);
	local.settings.lead.agentConfig!.permissions = "default";
	const result = JSON.parse(JSON.stringify(bodyFor(local, brief, options, item)));
	expect(result.settings.lead.agentConfig.permissions).toBe("default");
	expect(result.settings.reviewer.agentConfig).toEqual({ useMemories: false });
	const switched = updateFields(local, { ...brief.settings, worker: "claude-code" });
	expect(approvalIssue(switched, options)?.field).toBe("Lead approval policy");
	expect(() => bodyFor(switched, brief, options)).toThrow("POLICY");
});

it("fills only a missing lead policy from reviewed defaults and rejects unknown settings on every role", () => {
	const inherited = structuredClone(form);
	delete inherited.settings.lead.agentConfig!.permissions;
	const defaults = { ...options.defaults, config: { permissions: "auto" } };
	expect(bodyFor(inherited, brief, { ...options, defaults }).settings.lead.agentConfig.permissions).toBe("auto");
	expect(() => bodyFor(inherited, brief, options)).toThrow("POLICY");
	for (const index of [0, 1, 2, 3]) {
		const local = structuredClone(form);
		const q = local.settings;
		[q.lead, q.taskAgents[0], q.reviewer, q.additionalReviewers![0]][index].agentConfig!.permissions = "future";
		expect(() => bodyFor(local, brief, { ...options, defaults })).toThrow("POLICY");
	}
});

it("rechecks the selected host once per harness and never substitutes an offered grant", async () => {
	const read = vi.fn().mockResolvedValueOnce({ body: { agents: [{ agent: "codex", modes: ["bypass-permissions"] }] } })
		.mockRejectedValueOnce(new HostError("listChatPermissionModes", 403))
		.mockRejectedValueOnce(new HostError("listChatPermissionModes", 504));
	const api = { read } as unknown as PairedClient;
	for (const cause of [/unavailable/, /denied/, /confirm/]) {
		expect((await checkOffers(api, settings, signal))?.message).toMatch(cause);
		expect(settings.lead.agentConfig?.permissions).toBe("accept-edits");
	}
	expect(read).toHaveBeenCalledTimes(3);
});

it.each([true, false])("checks and submits only workflow panel choices without losing native policies (draft %s)", async draft => {
	const panel = { ...options, workflows: [{ ...options.workflows[0], reviewPanel: true }] };
	const changed = structuredClone(form);
	changed.draft = draft;
	changed.settings.reviewer = { harness: "deepseek-harness", agentConfig: {
		model: "peak", effort: "high", permissions: "bypass-permissions", useMemories: true,
	} };
	changed.reviewerSources = [{ original: 0, policyFor: "codex" }, { original: 1 }];
	const native = structuredClone(changed);
	expect(approvalIssue(changed, options)?.field).toBe("Primary reviewer approval policy");
	expect(approvalIssue(changed, panel)).toBeUndefined();
	const request = bodyFor(changed, brief, panel, item);
	expect(request.draft).toBe(draft);
	expect(request.settings.reviewer).toEqual({ harness: "deepseek-harness", agentConfig: { model: "peak", effort: "high" } });
	expect(request.settings.additionalReviewers).toEqual([{ harness: "claude-code", agentConfig: { model: "review" } }]);
	expect(request.settings.lead).toEqual(settings.lead);
	expect(request.settings.taskAgents).toEqual(settings.taskAgents);
	const read = vi.fn().mockResolvedValue({ body: { agents: [{ agent: "codex", modes: ["accept-edits"] }] } });
	const api = { read } as unknown as PairedClient;
	expect(await checkOffers(api, request.settings, signal, settings, draft, changed.reviewerSources)).toBeUndefined();
	expect(read).toHaveBeenCalledTimes(draft ? 0 : 1);
	expect(changed).toEqual(native);
	changed.leadPolicyFor = "claude-code";
	expect(approvalIssue(changed, panel)?.field).toBe("Lead approval policy");
	delete changed.leadPolicyFor;
	changed.settings.autoReview = false;
	expect(approvalIssue(changed, panel)?.field).toBe("Primary reviewer approval policy");
});

it("keeps dormant settings independent of readiness but rechecks edits even with Auto Review off", async () => {
	const saved = { ...settings, autoReview: false };
	const read = vi.fn().mockResolvedValue({ body: { agents: [{ agent: "codex", modes: ["accept-edits"] }] } });
	const api = { read } as unknown as PairedClient;
	expect(await checkOffers(api, saved, signal, saved, true)).toBeUndefined();
	expect(read).not.toHaveBeenCalled();
	const changed = structuredClone(saved);
	changed.reviewer.agentConfig!.permissions = "auto";
	expect(await checkOffers(api, changed, signal, saved, true)).toMatchObject({ section: "Reviewers", field: "Primary reviewer approval policy" });
	expect(read).toHaveBeenCalledTimes(1);
});
