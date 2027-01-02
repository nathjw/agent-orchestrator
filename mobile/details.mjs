import assert from "node:assert/strict";
import { settle } from "./screen-space.mjs";

export function detailsHost() {
	const updated = new Date();
	updated.setHours(10, 45, 0, 0);
	const chat = { id: "standalone-6", displayName: "Trip notes", kind: "worker", mode: "chat", taskLifecycle: "open",
		harness: "codex", model: "gpt-6-astra", status: "idle", statusReadiness: "ready", interactionState: "available",
		createdAt: "2026-01-01T08:00:00Z", updatedAt: updated.toISOString(), prs: [] };
	const lead = { ...chat, id: "river-200", projectId: "lab-0", displayName: "Elevation profiles", taskType: "implementation",
		workflowRef: "ao.implementation@1", branch: "feature/elevation-profiles", status: "working",
		prs: [{ number: 34, state: "open", review: "none", ci: "passing" }] };
	const orchestrator = { ...chat, id: "river-0", projectId: lead.projectId, kind: "orchestrator" };
	window.detailsReply = (op, args, reply) => {
		const ok = body => { reply({ status: 200, body }); return true; };
		if (op === "listSessions") return ok({ sessions: [args.kind === "orchestrator" ? orchestrator : args.project ? lead : chat] });
		const row = [lead, chat, orchestrator].find(s => s.id === args.sessionId);
		if (!row) return false;
		switch (op) {
			case "getSession": return ok({ session: row });
			case "getTaskWorkflow": return ok({ task: { taskId: row.id, epoch: 1, revision: 1, lifecycle: "open" } });
			case "getTaskCostLimit": return ok({ taskId: row.id, revision: 1, reached: false, stopPending: false,
				reportedCostUsd: 3.24, maxCostUsd: 15 });
		}
	};
	window.extendBranch = () => {
		lead.prs.push({ number: 33, state: "merged", review: "approved", ci: "passing" });
		lead.branch += "-" + "trail".repeat(24);
		window.ordered(lead.projectId, lead.id);
		return lead.branch;
	};
}

export async function checkDetails({ page, button, before, capture, back, metrics }) {
	const technical = page.getByText("Technical details", { exact: true });
	const pane = page.getByRole("region", { name: "Task details" });
	const focused = el => el === document.activeElement;
	const shot = name => capture((before ? "before-" : "after-") + name);
	async function fit() {
		await settle(page);
		assert.ok(await pane.evaluate(el => el.scrollWidth <= el.clientWidth &&
			[...el.querySelectorAll(".review-fact, .execution-details button")].every(row =>
				row.scrollWidth <= row.clientWidth && row.offsetHeight >= (row.matches("button") ? 48 : 42))));
	}
	await button(/River Atlas/).click();
	for (const [name, title] of [["task", /Elevation profiles/], ["chat", /Trip notes/]]) {
		await page.setViewportSize({ width: 351, height: 758 });
		await metrics(false);
		if (name === "chat") {
			await button("Menu").click();
			await button("General Chat").click();
		}
		await button(title).click();
		await button(name === "task" && !before ? "More" : /^Choose view/).click();
		await button(name === "task" && !before ? "Task details" : "Details").click();
		await pane.getByText(/\$3.24 USD/).waitFor();
		await settle(page);
		await shot(name + "-closed");
		if (!before) assert.equal(await technical.getAttribute("aria-expanded"), "false");
		await technical.click();
		await pane.getByText("Interface").waitFor();
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await page.setViewportSize({ width, height });
			await settle(page);
			await shot(name + "-" + width);
			if (before) continue;
			await fit();
			assert.equal(await pane.locator(".review-fact").count(), name === "task" ? 11 : 7);
			assert.ok(await technical.evaluate(focused));
			assert.ok(await pane.evaluate(el => el.scrollHeight === el.clientHeight));
		}
		if (!before && name === "task") {
			const run = button("Workflow run · ao.implementation@1");
			await run.press("Enter");
			await page.getByRole("region", { name: "Workflow run" }).waitFor();
			// The original trigger offset no longer fits when Back restores Details.
			await page.setViewportSize({ width: 351, height: 420 });
			await settle(page);
			await back();
			async function checkReturn() {
				await settle(page);
				assert.ok(await run.evaluate(focused));
				const link = await run.boundingBox();
				const view = await pane.boundingBox();
				assert.ok(link.y >= view.y && link.y + link.height <= view.y + view.height, JSON.stringify({ link, view }));
			}
			await checkReturn();
			await shot("folded-return");
			await page.setViewportSize({ width: 692, height: 716 });
			await checkReturn();
			await button("More").click();
			await button("Show list").click();
			await page.locator(".dual .master").waitFor();
			await fit();
			await shot("split");
			await button("More").click();
			await button("Hide list").click();
			await page.setViewportSize({ width: 320, height: 680 });
			await page.evaluate(() => {
				document.documentElement.dataset.theme = "light";
				window.aoWindow = { scale: 1.6, ime: false };
				window.dispatchEvent(new Event("ao-window"));
			});
			await technical.focus();
			await technical.evaluate(el => el.scrollIntoView({ block: "center" }));
			await settle(page);
			const top = (await technical.boundingBox()).y;
			const branch = await page.evaluate(() => window.extendBranch());
			await pane.getByText(branch, { exact: true }).waitFor();
			await fit();
			assert.ok(await technical.evaluate(focused));
			assert.ok(Math.abs((await technical.boundingBox()).y - top) < 2);
			await shot("large-light");
			const longRef = pane.getByText(branch, { exact: true });
			await longRef.evaluate(el => el.parentElement.scrollIntoView({ block: "start" }));
			await settle(page);
			await longRef.selectText();
			assert.equal(await page.evaluate(() => window.getSelection().toString()), branch);
			await shot("branch");
			await page.evaluate(() => window.getSelection().removeAllRanges());
			await pane.getByText("#33 · Merged").evaluate(el => el.scrollIntoView({ block: "center" }));
			await settle(page);
			await shot("pull-requests");
			await run.scrollIntoViewIfNeeded();
			await run.press("Enter");
			await back();
			await fit();
			await checkReturn();
			await page.reload();
			await run.waitFor();
			assert.equal(await technical.getAttribute("aria-expanded"), "true");
		}
		await back();
		await back();
		if (!before && name === "task") {
			await button("Menu").click();
			await button("Project orchestrator").click();
			await button(/^Choose view · Project orchestrator/).click();
			await button("Details").click();
			await pane.getByRole("heading", { name: "Orchestrator" }).waitFor();
			assert.equal(await technical.getAttribute("aria-expanded"), "false");
			await technical.click();
			await pane.getByText("river-0").waitFor();
			assert.equal(await pane.getByText("Task spend").count(), 0);
			await fit();
			await shot("orchestrator");
			await back();
			await back();
		}
	}
}
