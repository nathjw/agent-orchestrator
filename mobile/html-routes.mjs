import { drawer } from "./screen-space.mjs";
import assert from "node:assert/strict";

// Production shell, synthetic paired port. The AVD checks the actual document
// boundary, including the two distinct interactive pages and native controls.
export function htmlHost() {
	const path = "survey/Bridge #1.HtM";
	const file = { path, name: "Bridge #1.HtM", kind: "file", registered: true, id: "chart", sha256: "2".repeat(64), size: 200002 };
	const url = "ao://sessions/lab-0/river-200/artifacts/survey/Bridge%20%231.HtM";
	const first = "1".repeat(64);
	const versions = [2, 1].map(version => ({ version, size: 200000 + version, fileFingerprint: String(version).repeat(64) }));
	const saved = { kind: "artifact", sessionId: "child", projectId: "lab-0", reference: path, artifactId: file.id, version: 1, fingerprint: first };
	window.htmlReply = (op, args, tasks, reply) => {
		const lead = { ...tasks[0], status: "idle", taskLifecycle: "open", artifactFiles: [file] };
		const child = { ...lead, id: "child", taskParentId: lead.id, displayName: "Survey assistant", createdAt: "2026-11-02T08:00:00Z" };
		const ok = body => { reply({ status: 200, body }); return true; };
		switch (op) {
			case "getSession": return ok({ session: args.sessionId === child.id ? child : lead });
			case "listTaskAgents": return ok({ agents: [child] });
			case "listSessionArtifactVersions": return ok({ path, versions });
			case "getSessionConversation": return ok({
				sessionId: args.sessionId, controller: "ready", mode: "chat", conversationId: "survey",
				turns: [{ id: "done", state: "completed", artifacts: { files: [{ path, status: "added" }] } }],
				messages: [url, "[Saved survey](" + url + ")", "Keep the draft while comparing these routes."].map((text, i) =>
					({ kind: "message", id: "m" + i, role: "assistant", sequence: i + 1, revision: 1, text,
						...(i === 2 && { turnId: "done", presentation: {
							metadata: { sources: [{ reportId: "r", sender: { projectId: "lab-0", sessionId: "child" } }] },
							reports: [{ id: "r", outputs: [{ kind: "artifact", reference: path }] }],
						} }),
					})),
				activities: [{ event: "artifact", artifact: { path, name: "Presentation", savedVersion: 1, fingerprint: first,
					artifactId: file.id, url: "/api/v1/sessions/river-200/artifact-files/survey/Bridge%20%231.HtM" } },
				{ event: "render", render: { id: "r", path: "/api/v1/sessions/child/renders/r", title: "Chart", height: 400,
					artifact: { ...saved, path } } }].map((detail, i) => ({ kind: "activity", id: "a" + i, sequence: i + 4,
					activityKind: "system", summary: "Report", status: "completed", revision: 1, detail })),
			});
			case "listCoordinationWork": return ok({ requests: [] });
			case "listReports": return ok({ reports: [lead, child].map(row => ({ id: row.id, sessionId: row.id, projectId: "lab-0",
				state: "done", createdAt: row.createdAt, outputs: [{ kind: "artifact", reference: path }] })) });
			case "getTaskCostLimit": return ok({ taskId: lead.id, revision: 0, maxCostUsd: null, reached: false, stopPending: false });
			case "getTaskWorkflow": return ok({ task: { taskId: lead.id, lifecycle: "open", epoch: 2, revision: 3,
				planningResults: [1, 2].map(epoch => ({ id: "survey-" + epoch, epoch, taskId: lead.id, current: epoch === 2,
					deliveredAt: child.createdAt, summary: "Survey " + epoch, references: [{ ...saved, caption: "Delivery " + epoch }] })) } });
			case "previewVersion": return ok({ kind: "text", truncated: false, text: "<button>Bridge checks underway</button>" });
			default: return false;
		}
	};
}

export async function checkHtmlRoutes({ page, button, before, capture }) {
	await page.emulateMedia({ reducedMotion: "reduce" });
	await page.setViewportSize({ width: 351, height: 758 });
	await button(/River Atlas/).press("Enter");
	await button(/Survey creek/).tap();
	const draft = page.getByRole("textbox", { name: /^Message / });
	await draft.fill("Compare the bridge");
	await draft.press("ArrowLeft");
	await draft.press("Shift+ArrowLeft");
	const link = button("Saved survey");
	await link.scrollIntoViewIfNeeded();
	await capture((before ? "before" : "after") + "-html-chat");
	if (before) {
		await link.tap();
		await page.getByText("<button>Bridge checks underway</button>").waitFor();
		await capture("before-html-reader");
		return;
	}
	const request = async (sessionId, version) => {
		await page.waitForFunction(() => !!window.report);
		const { handle, generation, args } = await page.evaluate(() => window.report);
		assert.equal(handle, "a".repeat(36));
		assert.equal(generation, "b".repeat(36));
		assert.deepEqual(args, { projectId: "lab-0", sessionId, createdAt: sessionId === "child" ? "2026-11-02T08:00:00Z" : "2026-11-01T08:00:00Z",
			path: "survey/Bridge #1.HtM", artifactId: "chart", version, fingerprint: String(version).repeat(64),
			size: 200000 + version, light: false, ...(version === 1 && { saved: true }) });
		assert.equal(await page.locator("iframe, .reader .source").count(), 0);
		assert.equal(await button("Copy").count(), 0);
		assert.equal(await page.evaluate(() => window.calls.includes("previewVersion")), false);
	};
	const finish = async (versions = false) => {
		await page.evaluate(pick => { delete window.report; window.finishReport(pick ? "VERSIONS" : ""); }, versions);
		if (!versions) await page.getByRole("dialog").waitFor({ state: "detached" });
	};
	const open = async (row, owner, version) => {
		await row.tap();
		await request(owner, version);
		await finish();
	};
	const lead = "river-200";
	assert.ok(await link.evaluate(el => el.offsetWidth >= 48 && el.offsetHeight >= 48));
	assert.equal(await page.evaluate(() => window.calls.includes("listSessionArtifactVersions")), false);
	await link.tap();
	await request(lead, 2);
	await finish(true);
	const first = button("Saved · v1");
	await first.waitFor();
	await capture("after-html-picker");
	assert.ok(await first.evaluate(el => el.offsetHeight >= 48));
	await first.press("Enter");
	await request(lead, 1);
	await page.setViewportSize({ width: 692, height: 716 });
	await page.setViewportSize({ width: 351, height: 395 });
	await page.waitForFunction(() => sessionStorage.view.includes("1111111111111111"));
	assert.equal(await page.evaluate(() => window.calls.filter(op => op === "openHtmlArtifact").length), 2);
	await page.reload();
	await request(lead, 1);
	await finish();
	assert.deepEqual(await draft.evaluate(el => [el.value, el.selectionStart, el.selectionEnd]), ["Compare the bridge", 16, 17]);
	await page.setViewportSize({ width: 692, height: 716 });
	await open(button(/river-200 · survey.*Preview HTML/), lead, 2);
	await open(button(/^Preview HTML · river-200/), lead, 2);
	await open(button(/^Preview HTML · child/), "child", 2);
	await open(button(/Presentation.*Preview HTML/), lead, 1);
	await open(button(/^survey.*Preview HTML/), "child", 1);
	const tab = async name => { await button(/^Choose view/).tap(); await button(name).tap(); };
	await tab("Results");
	await open(button(/Delivery 2.*Preview HTML/), "child", 1);
	await button("Inspect evidence").tap();
	await open(button(/Delivery 1.*Preview HTML/), "child", 1);
	await open(button(/^survey.*Preview HTML/), lead, 2);
	await tab("Team");
	for (const [index, owner] of [lead, "child"].entries()) {
		const member = page.locator(".team-member").nth(index);
		await member.locator("summary").tap();
		await open(member.getByRole("button", { name: /Preview HTML/ }), owner, 2);
	}
	await page.setViewportSize({ width: 351, height: 758 });
	await page.evaluate(() => {
		window.editorLab.items[0].prompt = "[Survey in brief](ao://sessions/lab-0/river-200/artifacts/survey/Bridge%20%231.HtM)";
	});
	await drawer(button);
	await button("Queue").tap();
	await page.locator('[data-anchor="crossings"]').tap();
	await open(button("Survey in brief"), lead, 2);
	assert.deepEqual(await page.evaluate(() => window.calls.filter(op => !/^(get|list|events|openHtmlArtifact)/.test(op))), []);
	console.log("Chat, presentation, child render, saved selection, current and previous deliveries, files, work item and Team report identities passed");
}
