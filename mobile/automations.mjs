import assert from "node:assert/strict";

export function automationHost() {
	const run = { id: "first", automationId: "morning", scheduledFor: "2026-12-15T22:30:00Z", status: "completed",
		sessionId: "river-200", startedAt: "2026-12-15T22:30:00Z", finishedAt: "2026-12-15T22:32:14Z" };
	const morning = { id: "morning", displayName: "Morning issue triage", enabled: true, projectId: "lab-0", latestRun: run,
		kind: "worker", harness: "codex", model: "GPT-5.4", effort: "high", timezone: "Australia/Brisbane",
		prompt: "Review new issues and flag regressions. Group duplicates and save a concise report.",
		rrule: "DTSTART;TZID=Australia/Brisbane:20261201T083000\nRRULE:FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR;BYHOUR=8;BYMINUTE=30",
		nextRunAt: "2026-12-16T22:30:00Z", createdAt: "2026-10-01T00:00:00Z" };
	const paused = { ...morning, id: "release", displayName: "Release digest", enabled: false, latestRun: undefined,
		rrule: "FREQ=DAILY;BYHOUR=18;BYMINUTE=0" };
	const profile = { harness: "codex", accountId: "Personal", model: "GPT-5.4", efforts: ["high", "medium"] };
	const store = () => JSON.parse(sessionStorage.schedules || "[]");
	const save = rows => { sessionStorage.schedules = JSON.stringify(rows); };
	window.scheduleWrites = [];
	window.automationReply = (op, args, reply) => {
		let body;
		const rows = store();
		const current = rows.find(row => row.id === args.automationId);
		if (op === "getAutomationCapabilities") {
			reply({ status: 200, body: { standalone: true, preview: true, kinds: ["worker"], conditionalUpdates: true,
				timezoneFormat: "IANA", minimumIntervalSeconds: 60, maxPreviewCount: 16, rruleInterval: true,
				rruleFrequencies: ["MINUTELY", "DAILY", "WEEKLY"], standaloneProfiles: [window.retireModel ? { ...profile, model: "Replacement" } : profile],
				cron: { minute: "fixed", hour: "fixed", month: "*", dayOfMonth: "*" } } });
			return true;
		}
		if (op === "previewAutomation") {
			const input = args.body;
			const original = rows.find(row => row.id === input.automationId);
			if (input.rrule?.includes("INVALID")) reply({ status: 400, body: { message: "Invalid schedule" } });
			else reply({ status: 200, body: { anchor: morning.createdAt, timezone: input.timezone ?? original?.timezone,
				rrule: input.rrule ? "DTSTART:20261001T000000Z\nRRULE:" + input.rrule : original?.rrule ?? morning.rrule,
				nextRuns: [morning.nextRunAt, "2026-12-17T22:30:00Z", "2026-12-20T22:30:00Z"].slice(0, input.count),
				workerInstructions: "Use only the supplied inputs. Return one final text result." } });
			return true;
		}
		if (op === "createAutomation" || op === "updateAutomation") {
			const input = args.body;
			window.scheduleWrites.push(input);
			if (window.scheduleConflict) {
				save(rows.map(row => row.id === current.id ? { ...row, revision: row.revision + 1, prompt: "Updated elsewhere" } : row));
				reply({ status: 409, body: { code: "AUTOMATION_REVISION_CONFLICT" } });
				return true;
			}
			const prior = rows.find(row => row.requestId === input.requestId);
			const automation = prior ?? { ...morning, projectId: "", templateId: "custom", latestRun: undefined, ...current, ...input,
				id: current?.id ?? "new-" + rows.length, revision: (current?.revision ?? 0) + 1 };
			if (!prior) save([...rows.filter(row => row.id !== automation.id), automation]);
			reply({ status: 200, body: { automation } });
			return true;
		}
		if (op === "listAutomations" && window.noScheduleSupport) {
			reply({ status: 501, body: {} });
			return true;
		}
		if (op === "listAutomations") body = { automations: window.emptySchedules ? [] :
			[morning, paused, ...rows].filter(row => !args.projectId || row.projectId === args.projectId) };
		else if (op === "getAutomation") body = { automation: current ?? (args.automationId === morning.id ? morning : paused) };
		else if (op === "listAutomationRuns") body = args.cursor ?
			{ runs: [{ ...run, id: "older", scheduledFor: "2026-12-13T22:30:00Z", sessionId: "removed" }] } :
			{ runs: [run, { id: "failed", automationId: morning.id, scheduledFor: "2026-12-14T22:30:00Z",
				status: "failed", errorMessage: "Could not launch" }], nextCursor: "Mg" };
		else if (op === "getSession" && args.sessionId === "removed") {
			reply({ status: 404, body: { code: "SESSION_NOT_FOUND" } });
			return true;
		} else return false;
		reply({ status: 200, body });
		return true;
	};
}

export async function checkAutomations({ page, button, before, capture, back, unfold, metrics }) {
	const shot = async name => {
		await page.evaluate(() => document.fonts.ready);
		await capture("automations-" + name);
	};
	await button("General Chat").tap();
	await button("Menu").tap();
	await page.locator(".drawer .sheet-content").evaluate(el => Promise.all(el.getAnimations().map(a => a.finished)));
	await shot(before ? "before" : "drawer");
	if (before) {
		await button("Automations").tap();
		await button(/Morning issue triage/).waitFor();
		await shot("before-list");
		return;
	}
	await page.evaluate(() => window.holdNext("listAutomations"));
	await button("Automations").tap();
	await page.getByText("Loading automations…").waitFor();
	await shot("loading");
	await page.evaluate(() => window.held.get("listAutomations")());
	const project = page.getByRole("combobox", { name: "Project" });
	const morning = button(/Morning issue triage/);
	await morning.waitFor();
	await shot("list");
	await button("New automation").tap();
	await page.getByRole("textbox", { name: "Instructions" }).waitFor();
	await shot("dark");
	await button("Cancel").tap();
	await project.selectOption("");
	await page.getByText("No matches").waitFor();
	await project.selectOption("lab-0");
	await button("Search").tap();
	await page.getByLabel("Find automations").fill("unknown");
	await page.getByText("No matches").waitFor();
	await shot("no-matches");
	await page.getByLabel("Find automations").fill("triage");
	await morning.tap();
	await page.getByText("Completed records only", { exact: false }).waitFor();
	await shot("overview");
	await button("View run history").tap();
	await button("Load older runs").tap();
	const ended = button(/Completed · Session ended/);
	await ended.last().tap();
	await page.getByText(/linked session is unavailable/).waitFor();
	await shot("missing");
	await back();
	await button("Completed").tap();
	await ended.first().tap();
	await button(/Open linked session/).waitFor();
	await shot("run");
	await button(/Open linked session/).tap();
	await page.getByRole("heading", { name: "Survey creek crossings" }).waitFor();
	await button(/^Choose view/).tap();
	await button("Results").tap();
	await page.getByText(/Field report.md/).waitFor();
	await back();
	await page.waitForFunction(() => document.activeElement.dataset.anchor === "first");
	assert.equal(await button("Completed").getAttribute("aria-pressed"), "true");
	assert.equal(await ended.count(), 2);
	await button("All").tap();
	await shot("history");
	await button(/Failed/).last().tap();
	await page.getByText("No session link is available for this run.").waitFor();
	await back();
	await back();
	assert.equal(await project.inputValue(), "lab-0");
	assert.equal(await page.getByLabel("Find automations").inputValue(), "triage");
	assert.ok(await morning.evaluate(el => document.activeElement === el));
	await page.getByLabel("Find automations").fill("");
	await back();
	await unfold();
	await morning.tap();
	await button("Overview").tap();
	await button("More").tap();
	await button("Show list").tap();
	await button(/Release digest/).tap();
	await page.getByText("No upcoming runs").waitFor();
	assert.equal(await button(/Release digest/).getAttribute("aria-pressed"), "true");
	await shot("split");
	assert.ok(await page.locator(".panes button:visible, .panes select:visible").evaluateAll(nodes =>
		nodes.every(el => el.offsetHeight >= 48 && el.offsetWidth >= 48)));
	await back();
	assert.ok(await button(/Release digest/).evaluate(el => document.activeElement === el));
	await button("Menu").tap();
	await button("Settings").tap();
	await page.getByText("Light", { exact: true }).tap();
	await back();
	await project.selectOption("");
	await page.getByText("No matches").waitFor();
	await shot("light");
	await page.setViewportSize({ width: 390, height: 810 });
	await page.evaluate(() => { window.emptySchedules = true; });
	await project.selectOption("*");
	await page.getByText("No automations yet").waitFor();
	await shot("empty");
	await page.evaluate(() => { window.noScheduleSupport = true; });
	await project.selectOption("lab-0");
	await page.getByText("Automations unavailable").waitFor();
	await shot("unsupported");
	await page.reload();
	await project.selectOption("*");
	await button(/Morning issue triage/).waitFor();
	await checkAuthoring({ page, button, back, shot, unfold, metrics });
	console.log("Automation list, linked session, phone Back, split selection and themes passed");
}

async function checkAuthoring({ page, button, back, shot, unfold, metrics }) {
	const title = page.getByRole("textbox", { name: "Title", exact: true });
	const prompt = page.getByRole("textbox", { name: "Instructions", exact: true });
	const tick = button("Close Automation settings");
	const schedule = button(/^Schedule /);
	const submit = button("Create automation");
	const panel = page.locator("dialog[open]").last();
	await button("New automation").tap();
	await prompt.waitFor();
	await shot("new");
	await title.fill("Daily digest");
	await prompt.fill("Read engineering updates.");
	await metrics(true);
	await page.setViewportSize({ width: 351, height: 485 });
	await button("Settings").waitFor();
	assert.ok((await prompt.boundingBox()).height >= 120);
	await shot("ime");
	await button("Settings").tap();
	await metrics(false);
	await page.setViewportSize({ width: 390, height: 810 });
	await page.getByLabel("Reasoning effort").selectOption("medium");
	await shot("agent");
	await tick.tap();
	assert.equal(await prompt.inputValue(), "Read engineering updates.");
	await schedule.tap();
	const repeat = page.getByLabel("Repeat", { exact: true });
	await repeat.selectOption("Selected days");
	await button("Wednesday").tap();
	await page.getByLabel("Time zone").fill("Australia/Brisbane");
	await page.getByText("Upcoming runs").waitFor();
	await shot("days");
	assert.ok(await panel.locator("button:visible, select:visible, input:visible").evaluateAll(nodes =>
		nodes.every(el => el.offsetHeight >= 48 && el.offsetWidth >= 48)));
	await repeat.selectOption("Cron");
	await page.getByLabel("Five fields").fill("*/5 * * * *");
	await panel.getByText(/Choose a fixed minute/).first().waitFor();
	assert.equal(await page.getByText("Upcoming runs").count(), 0);
	await shot("invalid");
	await button("Switch to interval").tap();
	assert.equal(await page.getByLabel("Minutes").inputValue(), "5");
	await page.getByText("Upcoming runs").waitFor();
	await shot("interval");
	await repeat.selectOption("RRULE");
	await page.getByLabel("Advanced RRULE").fill("FREQ=DAILY;INVALID=2");
	await panel.getByText("Invalid schedule").first().waitFor();
	await page.evaluate(() => window.holdNext("previewAutomation"));
	await repeat.selectOption("Daily");
	await page.waitForFunction(() => window.held.has("previewAutomation"));
	await repeat.selectOption("Weekdays");
	await page.getByText("Upcoming runs").waitFor();
	await page.evaluate(() => window.held.get("previewAutomation")());
	await page.getByRole("switch", { name: "Keep paused" }).tap();
	await back();
	assert.equal(await prompt.inputValue(), "Read engineering updates.");
	await page.reload();
	await prompt.waitFor();
	assert.equal(await prompt.inputValue(), "Read engineering updates.");
	await page.waitForFunction(() => document.querySelector(".editor > .sheet-content > .actions button:last-child:enabled"));
	await panel.getByRole("button", { name: "More" }).tap();
	await button("Preview full brief").tap();
	await page.getByText(/Use only the supplied inputs/).waitFor();
	await shot("brief");
	await back();
	await page.evaluate(() => window.holdNext("createAutomation"));
	await submit.tap();
	await page.waitForFunction(() => window.held.has("createAutomation"));
	assert.equal(await button("Saving…").isDisabled(), true);
	const [sent] = await page.evaluate(() => window.scheduleWrites);
	assert.equal(sent.enabled, false);
	assert.equal(sent.effort, "medium");
	assert.equal(sent.target, "standalone");
	assert.match(sent.rrule, /WEEKLY/);
	assert.ok(!("projectId" in sent));
	await shot("saving");
	await page.evaluate(() => { sessionStorage.offline = "1"; window.disconnect(); });
	await page.getByText(/Save unconfirmed/).waitFor();
	await page.evaluate(() => {
		delete sessionStorage.offline;
		window.savedGeneration = "e".repeat(36);
		window.dispatchEvent(new Event("ao-network"));
	});
	await page.waitForFunction(() => document.querySelector(".editor > .sheet-content > .actions button:last-child:enabled"));
	await page.evaluate(() => window.held.get("createAutomation")());
	assert.deepEqual(await page.evaluate(() => window.scheduleWrites), [sent]);
	await shot("retry");
	await page.reload();
	await button("Retry save").waitFor();
	assert.deepEqual(await page.evaluate(() => window.scheduleWrites), []);
	await button("Retry save").tap();
	await button("Resume").waitFor();
	assert.deepEqual(await page.evaluate(() => window.scheduleWrites), [sent]);
	await shot("paused");
	await button("Preview full brief").tap();
	await page.getByText(/Use only the supplied inputs/).waitFor();
	await back();
	await button("Resume").tap();
	await panel.getByText(/Earlier held runs/).waitFor();
	await panel.getByRole("button", { name: "Resume", exact: true }).tap();
	await button("Pause").tap();
	await shot("pause");
	await panel.getByRole("button", { name: "Pause", exact: true }).tap();
	await button("Resume").waitFor();
	await page.evaluate(() => {
		const [row] = JSON.parse(sessionStorage.schedules);
		row.latestRun = { id: "held", status: "pending", revision: 1, held: true, scheduledFor: row.nextRunAt };
		row.nextRunAt = "2026-12-17T22:30:00Z";
		sessionStorage.schedules = JSON.stringify([row]);
		window.ordered("");
	});
	await button(/Held · v1/).waitFor();
	await button("Edit").tap();
	await prompt.fill("Changed after the run");
	await button("Save changes").tap();
	await page.getByText("Changed after the run", { exact: true }).waitFor();
	const update = await page.evaluate(() => window.scheduleWrites.at(-1));
	assert.equal(update.expectedRevision, 3);
	assert.ok(!("rrule" in update || "timezone" in update || "enabled" in update));
	await button("Edit").tap();
	await prompt.fill("My changes");
	await page.evaluate(() => { window.scheduleConflict = true; });
	await button("Save changes").tap();
	await button(/Compare versions/).tap();
	await panel.getByText(/Updated elsewhere/).waitFor();
	await panel.getByText(/My changes/).waitFor();
	await shot("conflict");
	await back();
	await panel.getByRole("button", { name: "Cancel" }).tap();
	await shot("discard");
	await button("Discard edits").tap();
	await page.evaluate(() => { window.scheduleConflict = false; window.retireModel = true; window.ordered(""); });
	await page.getByText(/saved agent is unavailable/).waitFor();
	await button("Edit").tap();
	await button(/^Agent /).tap();
	await shot("unavailable");
	await page.getByLabel("Model", { exact: true }).selectOption("Replacement");
	await tick.tap();
	await unfold();
	await page.locator(".writing-area.split").waitFor();
	await shot("editor-split");
	await back();
	await back();
	await button("New automation").tap();
	await title.fill("Clean create");
	await prompt.fill("Write a report.");
	await submit.tap();
	await button("Pause").waitFor();
	assert.equal(await page.evaluate(() => window.scheduleWrites.at(-1).enabled), true);
	console.log("Schedule creation, delayed preview, recovery, conditional edits, conflict, agent replacement and pause/resume passed");
}
