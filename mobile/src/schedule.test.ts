import { buildTrigger, removeRule, triggerLabel } from "./automationEvents";
import type { EventEntry } from "./client";
import { expect, it } from "vitest";
import { scheduleReview } from "../../packages/product-ui/src/schedule-workspace";
import type { Automation, AutomationCapabilities } from "./client";
import { activeEvent, available, canPauseTaskTrigger, changes, checkReceipt, editable, initialDraft, onlyRevoking, rebaseSchedule, restoreGrant, unknownPendingGrant, modes, ruleText, scheduleIssue, writingIssue } from "./schedule";

const profile = { useMemories: false, memoryScope: "", harness: "codex", model: "demo", accountId: "work", approvalModes: ["default"], memoryStatus: "unconfigured", approvalMode: "default" };
const c: AutomationCapabilities = {
	standalone: true, worktree: true, conditionalUpdates: true, agents: [profile], timezoneFormat: "IANA",
	maxPreviewCount: 16, minimumIntervalSeconds: 60, preview: true, rruleInterval: true, finiteRules: false,
	kinds: ["worker"], versions: true, runDetail: true, rruleFrequencies: ["WEEKLY", "DAILY", "MINUTELY", "YEARLY"],
	cron: { minute: "fixed", hour: "fixed", dayOfMonth: "*", month: "*", weekday: ["*", "number"], weekdayMax: 7, weekdayMin: 0 },
};
const date = "2026-12-10T10:00:00Z";
const row: Automation = {
	...profile, id: "a", projectId: "", revision: 7, createdAt: date, updatedAt: date, nextRunAt: date, prompt: "Read",
	displayName: "Daily", enabled: true, kind: "worker", target: "standalone", templateId: "custom", useCase: "other",
	rrule: "DTSTART:20261210T100000Z\nRRULE:FREQ=MINUTELY;INTERVAL=17", timezone: "UTC", effort: "high",
};

it.each(["FREQ=DAILY;BYHOUR=8;BYMINUTE=30;BYSECOND=0", "FREQ=MINUTELY;INTERVAL=17",
	"FREQ=WEEKLY;BYHOUR=8;BYMINUTE=30;BYSECOND=0;BYDAY=MO,WE", "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29"])(
	"does not replace the host anchor after a run or a zone-only edit to %s", rule => {
		const draft = initialDraft(c, { ...row, rrule: "DTSTART:20261210T100000Z\nRRULE:" + rule, lastRunAt: date });
		expect(changes(draft)).toEqual({});
		draft.timing.timezone = "Australia/Brisbane";
		expect(changes(draft)).toEqual({ timezone: "Australia/Brisbane" });
	});

it("limits the phone to conditional standalone workers and supported agents", () => {
	expect(editable(row, c)).toBe(true);
	for (const replacement of [{ target: "project" }, { target: "worktree" }, { projectId: "project" }, { kind: "orchestrator" }, { mode: "chat" },
		{ revision: 0 }, { rrule: "FREQ=SECONDLY" }, { templateId: "daily_issue_triage_v1" }]) {
		expect(editable({ ...row, ...replacement } as Automation, c)).toBeFalsy();
	}
	expect(editable(row, { ...c, conditionalUpdates: false })).toBeFalsy();
	expect(modes({ ...c, rruleInterval: false })).not.toContain("Interval");
	expect(available(c, { ...profile, effort: "medium", approvalMode: "auto" })).toBe(false);
	expect(available(c, { ...profile, effort: "high", harness: "unknown" })).toBe(false);
	expect(() => checkReceipt({ ...row, createdAt: "2026-12-11T10:00:00Z" }, row)).toThrow();
});

it("preserves invalid input, constrains intervals and encodes selected days in host time", () => {
	const draft = initialDraft(c);
	const t = draft.timing;
	t.repeat = "Selected days";
	t.days = [];
	expect(scheduleIssue(c, t)).toMatch(/day/);
	t.days = ["MO", "WE"];
	expect(ruleText(t)).toBe("FREQ=WEEKLY;BYDAY=MO,WE;BYHOUR=8;BYMINUTE=30;BYSECOND=0");
	t.repeat = "Cron";
	t.cron = "*/5 * * * *";
	expect(scheduleIssue(c, t)).toMatch(/Interval/);
	t.cron = "30 8 * * 1-5";
	expect(changes(draft)).toEqual({ timezone: t.timezone, cron: t.cron });
	t.repeat = "Interval";
	t.minutes = "5";
	expect(scheduleIssue({ ...c, minimumIntervalSeconds: 360 }, t)).toMatch(/6/);
	t.repeat = "RRULE";
	t.rule = "FREQ=DAILY;COUNT=3";
	expect(scheduleIssue(c, t)).toMatch(/RRULE/);
	expect(writingIssue("Name", "😀".repeat(1025))).toMatch(/bytes/);
});

it("requires consent only for checkpoint-sensitive edits in the same workspace", () => {
	const saved = { ...row, checkpointName: "cursor.txt" };
	for (const edit of [{ prompt: "New instructions" }, { harness: "deepseek-harness" }, { accountId: "other" },
		{ model: "other" }, { approvalMode: "auto" }]) {
		const next = { ...row, ...edit };
		expect(scheduleReview(saved, next)).toMatchObject({ generation: 0, switched: false, action: "Keep checkpoint" });
		expect(scheduleReview(row, next)).toBeUndefined();
	}
	const timingOnly = { ...row, timezone: "Australia/Brisbane", effort: "low", prompt: "  Read  " };
	expect(scheduleReview(saved, timingOnly)).toBeUndefined();
});

it("reviews conversation state independently of the file and defaults a missing generation to zero", () => {
	const saved = { ...row, continueConversation: true };
	for (const edit of [{ prompt: "New task" }, { useMemories: true, memoryScope: "host" }, { projectId: "p" }]) {
		expect(scheduleReview(saved, { ...row, ...edit })).toMatchObject({ generation: 0 });
	}
	const memory = { ...saved, useMemories: true, memoryScope: "host", checkpointGeneration: 8 };
	expect(scheduleReview(memory, { ...memory, memoryScope: "project" })).toMatchObject({ generation: 8 });
	expect(scheduleReview(saved, { ...row, useMemories: false, memoryScope: "" })).toBeUndefined();
	expect(scheduleReview({ ...row, checkpointName: "cursor.txt" }, { ...memory, continueConversation: false })).toBeUndefined();
	expect(scheduleReview({ ...memory, checkpointName: "cursor.txt" }, { ...memory, projectId: "p" })?.description)
		.toContain("clears the retained conversation");
});

it("keeps task sources independent of workspace, agent, approval and memories without context or work item support", () => {
	const entry: EventEntry = {
		source: { id: "ao.task.completed", scope: "inbox", permission: "automation.task-completions.read",
			fields: [{ name: "epoch", type: "integer", operators: ["differs"] },
				{ name: "automationOrigin", type: "boolean", operators: ["equals"] }] },
		health: { gaps: 0, more: false },
	};
	const trigger = buildTrigger({ scope: "inbox", match: "any", rules: [
		{ field: "epoch", operator: "differs", input: "2" },
		{ field: "automationOrigin", operator: "equals", input: "false" },
	] }, entry)!;
	expect(trigger.filters?.map(f => f.value)).toEqual([{ integer: 2 }, { boolean: false }]);
	const saved = { ...row, trigger, useMemories: true, memoryScope: "host", rrule: "", timezone: "", nextRunAt: "" };
	expect(editable(saved, c, [entry])).toBe(true);
	expect(editable(saved, c, [])).toBe(false);
	expect(canPauseTaskTrigger(saved, c)).toBe(true);
	expect(canPauseTaskTrigger({ ...saved, enabled: false }, c)).toBe(false);
	expect(canPauseTaskTrigger(saved, { ...c, conditionalUpdates: false })).toBe(false);
	expect(canPauseTaskTrigger({ ...saved, trigger: { ...trigger, source: "other" } }, c)).toBe(false);
	expect(editable({ ...row, trigger: { ...trigger, source: "other" } }, c, [entry])).toBe(false);
	expect(editable({ ...row, trigger: { kind: "future" } } as unknown as Automation, c, [entry])).toBe(false);
	const draft = initialDraft(c, saved, [entry]);
	expect(draft.projectId).toBe("");
	expect(draft.profile).toMatchObject({ harness: "codex", model: "demo", approvalMode: "default",
		accountId: "work", effort: "high", useMemories: true, memoryScope: "host" });
	expect(changes(draft)).toEqual({});
	const event = draft.event!;
	expect(buildTrigger(event, entry)).toEqual(trigger);
	expect(buildTrigger({ ...event, scope: "elsewhere" }, entry)).toBeUndefined();
	for (const input of ["", "2.5", "1e3", "9007199254740992"])
		expect(buildTrigger({ ...event, rules: [{ ...event.rules[0], input }] }, entry)).toBeUndefined();
	expect(buildTrigger({ ...event, rules: [{ ...event.rules[0], field: "unknown" }] }, entry)).toBeUndefined();
	const empty = removeRule(removeRule(event, 1), 0);
	expect(empty.match).toBe("all");
	expect(buildTrigger(empty, entry)).toEqual({ ...trigger, match: "all", filters: undefined });
	const timer = { ...draft, triggerKind: "timer" as const };
	expect(activeEvent(timer)).toBeUndefined();
	expect(activeEvent({ ...timer, triggerKind: "event" })).toEqual(event);
	expect(changes(timer)).toMatchObject({ timezone: draft.timing.timezone, rrule: ruleText(draft.timing) });
});

const granted = { ...row, draftGrant: { hostId: "host", projectId: "lab", laneId: "triage", maxDrafts: 1,
	expiresAt: "2030-01-01T00:00:00Z", lead: { agent: "codex", agentConfig: { model: "demo", permissions: "default" } } } };

it("adopts a concurrent revocation unless Work items was explicitly changed", () => {
	const original = initialDraft(c, granted);
	const current = initialDraft(c, { ...row, revision: row.revision + 1 });
	expect(rebaseSchedule(original, current).draftGrant).toBeUndefined();
	const edited = { ...original, draftGrant: { ...granted.draftGrant, maxDrafts: 2 } };
	expect(rebaseSchedule(edited, current).draftGrant).toEqual(edited.draftGrant);
	expect(rebaseSchedule(edited, { ...current, projectId: "another" }).draftGrant).toBeUndefined();
});

it("distinguishes legacy settings and retries from explicit Off across checkpoint serialization", () => {
	const draft = initialDraft(c, granted);
	delete draft.draftGrant;
	const off = restoreGrant(JSON.parse(JSON.stringify(draft)), granted);
	expect(off.draftGrant).toBeUndefined();
	expect(onlyRevoking(off, granted, row.displayName, row.prompt)).toBe(true);
	expect(onlyRevoking({ ...off, continueConversation: true }, granted, row.displayName, row.prompt)).toBe(false);
	expect(onlyRevoking(off, granted, row.displayName, "Changed")).toBe(false);
	expect(onlyRevoking({ ...off, profile: { ...off.profile, accountId: "" } }, granted, row.displayName, row.prompt)).toBe(false);
	delete draft.base!.grant;
	expect(restoreGrant(draft, granted).draftGrant).toEqual(granted.draftGrant);
	const pending = { requestId: "once" };
	const retry = restoreGrant({ ...draft, pending }, { ...granted, revision: row.revision + 1 });
	expect(retry.pending).toEqual(pending);
	expect(unknownPendingGrant(retry)).toBe(true);
	expect(unknownPendingGrant(restoreGrant(retry, { ...row, revision: row.revision + 2 }))).toBe(true);
	expect(unknownPendingGrant({ ...retry, projectId: "lab" })).toBe(false);
	expect(unknownPendingGrant({ ...off, pending })).toBe(false);
	expect(unknownPendingGrant({ ...retry, pending: { ...pending, grantChange: {} } })).toBe(false);
	expect(unknownPendingGrant({ ...retry, base: undefined })).toBe(false);
});

it("keeps merge permissions and branch filters separate from the task and timer drafts", () => {
	const scope = "github.com/acme/widgets";
	const source = "ao.pr.merged";
	const permission = "automation.pr-merges.read";
	const entry: EventEntry = { health: { gaps: 0, more: false }, source: { id: source, scope, permission,
		fields: [{ name: "targetBranch", type: "text", operators: ["equals", "differs"] }] } };
	const draft = { scope, source, match: "all", rules: [{ field: "targetBranch", operator: "equals", input: "main" }] } as const;
	const event = { ...draft, rules: [...draft.rules] };
	expect(buildTrigger(event, entry)).toEqual({ kind: "event", source, scope, permission, match: "all",
		filters: [{ field: "targetBranch", operator: "equals", value: { text: "main" } }] });
	expect(buildTrigger(event, { ...entry, source: { ...entry.source, permission: "automation.task-completions.read" } })).toBeUndefined();
	expect(buildTrigger({ ...event, source: "ao.task.completed" }, entry)).toBeUndefined();
});

it.each([false, true])("round trips GitHub opening filters only with the selected source and permission (PR %s)", pull => {
	const scope = "b".repeat(64);
	const entry: EventEntry = { health: { gaps: 0, more: false }, source: {
		scope, resource: "org/app", id: pull ? "github.pull_request.opened" : "github.issue.opened",
		permission: pull ? "automation.github-pulls.read" : "automation.github-issues.read",
		fields: [{ name: pull ? "draft" : "label", type: pull ? "boolean" : "text", operators: ["equals"] }],
	} };
	const trigger = buildTrigger({ scope, match: "all", github: { connection: scope, repository: scope,
		opening: pull ? "github.pull_request.opened" : "github.issue.opened" },
		rules: [{ field: pull ? "draft" : "label", operator: "equals", input: pull ? "false" : "bug" }] }, entry)!;
	expect(trigger.filters?.[0].value).toEqual(pull ? { boolean: false } : { text: "bug" });
	const saved = { ...row, trigger, rrule: "", timezone: "", nextRunAt: "" };
	expect(editable(saved, c, [entry])).toBe(true);
	expect(editable(saved, c, [])).toBe(false);
	const draft = initialDraft(c, saved, [entry]).event!;
	expect(buildTrigger(draft, entry)).toEqual(trigger);
	expect(buildTrigger(draft, { ...entry, source: { ...entry.source, permission: "automation.github-actions.read" } })).toBeUndefined();
	expect(buildTrigger({ ...draft, rules: [{ field: pull ? "label" : "baseBranch", operator: "equals", input: "bad" }] }, entry)).toBeUndefined();
});

it("identifies GitHub opening repositories in comparisons even when only saved scopes remain", () => {
	const entries: EventEntry[] = ["org/app", "org/web"].map((resource, i) => ({
		health: { gaps: 0, more: false },
		source: { id: "github.pull_request.opened", scope: (i ? "b" : "a").repeat(64), resource,
			permission: "automation.github-pulls.read", fields: [{ name: "draft", type: "boolean", operators: ["equals"] }] },
	}));
	const triggers = entries.map(({ source }) => ({ kind: "event" as const, source: source.id, scope: source.scope, match: "all" as const,
		permission: source.permission, filters: [{ field: "draft", operator: "equals" as const, value: { boolean: false } }] }));
	expect(triggerLabel(triggers[0])).not.toBe(triggerLabel(triggers[1]));
	for (const [i, t] of triggers.entries()) expect(triggerLabel(t, undefined, entries)).toContain(entries[i].source.resource);
});
