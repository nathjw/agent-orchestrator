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
	window.automationReply = (op, args, reply) => {
		let body;
		if (op === "listAutomations" && window.noScheduleSupport) {
			reply({ status: 501, body: {} });
			return true;
		}
		if (op === "listAutomations") body = { automations: window.emptySchedules ? [] :
			[morning, paused].filter(row => !args.projectId || row.projectId === args.projectId) };
		else if (op === "getAutomation") body = { automation: args.automationId === morning.id ? morning : paused };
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

export async function checkAutomations({ page, button, before, capture, back, unfold }) {
	const shot = async name => {
		await page.evaluate(() => document.fonts.ready);
		await capture("automations-" + name);
	};
	await button("General Chat").tap();
	await button("Menu").tap();
	await page.locator(".drawer .sheet-content").evaluate(el => Promise.all(el.getAnimations().map(a => a.finished)));
	await shot(before ? "before" : "drawer");
	if (before) return;
	await page.evaluate(() => window.holdNext("listAutomations"));
	await button("Automations").tap();
	await page.getByText("Loading automations…").waitFor();
	await shot("loading");
	await page.evaluate(() => window.held.get("listAutomations")());
	const project = page.getByRole("combobox", { name: "Project" });
	const morning = button(/Morning issue triage/);
	await morning.waitFor();
	await shot("list");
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
	console.log("Automation list, linked session, phone Back, split selection and themes passed");
}
