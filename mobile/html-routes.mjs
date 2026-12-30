import { actionLayout } from "./action-layout.mjs";
import { drawer, reach } from "./screen-space.mjs";
import assert from "node:assert/strict";

// Production shell, synthetic paired port. The AVD checks the actual document
// boundary, including the two distinct interactive pages and native controls.
export function htmlHost() {
	const path = "survey/Bridge #1.HtM";
	const file = { path, name: "Bridge #1.HtM", kind: "file", registered: true, id: "chart", sha256: "2".repeat(64), size: 21810381 };
	const url = "ao://sessions/lab-0/river-200/artifacts/survey/Bridge%20%231.HtM";
	const first = "1".repeat(64);
	const reports = ["North.html", "South.html", "East.html", "West.html", "Creek.html", "Ridge.html"];
	const long = "Crossing-" + "accessibility".repeat(8) + ".html";
	const versions = [2, 1].map(version => ({ version, size: version === 2 ? 21810381 : 52428799, fileFingerprint: String(version).repeat(64) }));
	window.aoDownloads = { postMessage(raw) {
		const { id, handle, source } = JSON.parse(raw);
		window.downloadPin = source;
		window.completeDownload = status => this.onmessage?.({ data: JSON.stringify({ v: 1, id, handle, status }) });
	} };
	window.resetVersions = () => { versions.splice(0, 28); Object.assign(file, { size: 21810381, sha256: "2".repeat(64) }); };
	window.moreVersions = () => {
		for (let version = 3; version <= 30; ++version) {
			versions.unshift({ version, size: 200, fileFingerprint: version.toString(16).padStart(64, "0") });
		}
		Object.assign(file, { sha256: versions[0].fileFingerprint, size: 200 });
	};
	const saved = { kind: "artifact", sessionId: "child", projectId: "lab-0", reference: path, artifactId: file.id, version: 1, fingerprint: first };
	window.htmlReply = (op, args, tasks, reply) => {
		const lead = { ...tasks[0], status: "idle", taskLifecycle: "open", artifactFiles: [file,
			{ ...file, path: "Pending.html", id: "pending", registered: false },
			...reports.map(path => ({ ...file, path, id: path }))] };
		const child = { ...lead, id: "child", taskParentId: lead.id, displayName: "Survey assistant", createdAt: "2026-11-02T08:00:00Z" };
		const ok = body => { reply({ status: 200, body }); return true; };
		switch (op) {
			case "releaseHtml": window.released = args.reader; return true;
			case "getSession": return ok({ session: args.sessionId === child.id ? child : lead });
			case "listTaskAgents": return ok({ agents: [child] });
			case "listSessionArtifactVersions": return ok({ path: args.path, versions });
			case "getSessionConversation": return ok({
				sessionId: args.sessionId, controller: "ready", mode: "chat", conversationId: "survey",
				turns: [{ id: "done", state: "completed", artifacts: { files: [{ path, status: "added" }] } },
					{ id: "bundle", state: "completed", artifacts: { files: reports.map(path => ({ path, status: "added" })) } },
					{ id: "names", state: "completed", artifacts: { files: ["a/Map.html", "b/Map.html", long].map(path => ({ path, status: "added" })) } }],
				messages: [url, "[Saved survey](" + url + ")", "Keep the draft while comparing these routes."].map((text, i) =>
					({ kind: "message", id: "m" + i, role: "assistant", sequence: i + 1, revision: 1, text,
						...(i === 2 && { turnId: "done", presentation: {
							metadata: { sources: [{ reportId: "r", sender: { projectId: "lab-0", sessionId: "child" } }] },
							reports: [{ id: "r", outputs: [{ kind: "artifact", reference: path }] }],
						} }),
					})).concat([
						{ kind: "message", role: "assistant", id: "names", turnId: "names", sequence: 6, revision: 1,
							text: "Compare the two maps. Mentioning trail.html does not attach it." },
						{ kind: "message", role: "assistant", id: "bundle", turnId: "bundle", sequence: 7, revision: 1,
							text: "The six route reports are ready for review. Each includes the surveyed crossings and proposed detours.\n\n**Verified.** All six open offline. The bridge at the northern crossing is still closed." },
					]),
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
	const bundle = button(/^Preview HTML · river-200 · (North|South|East|West|Creek|Ridge)\.html$/);
	await actionLayout({ page, capture, before }, "files", bundle, 6);
	if (!before) {
		const names = ["North.html", "South.html", "East.html", "West.html", "Creek.html", "Ridge.html"];
		assert.deepEqual(await bundle.allTextContents(), names);
		await bundle.last().scrollIntoViewIfNeeded();
		await reach(...await bundle.all());
		assert.ok(await bundle.evaluateAll(rows => rows.every((el, i) =>
			el.querySelectorAll(":scope > svg").length === 2 && (!i || getComputedStyle(el).borderTopWidth === "1px"))));
		assert.equal(await page.locator('[data-anchor="bundle"] .action-list').count(), 1);
		await bundle.first().focus();
		for (const [index, name] of names.entries()) {
			if (index) await page.keyboard.press("Tab");
			assert.ok(await bundle.nth(index).evaluate((el, path) => el === document.activeElement &&
				el.dataset.destination === "ao://sessions/lab-0/river-200/artifacts/" + path, name));
		}
		assert.equal(await page.evaluate(() => window.calls.includes("listSessionArtifactVersions")), false);
		await bundle.last().press("Enter");
		await page.waitForFunction(() => !!window.report);
		const selected = await page.evaluate(() => {
			const args = window.report.args;
			delete window.report;
			window.finishReport("");
			return args;
		});
		assert.deepEqual([selected.sessionId, selected.path, selected.version], ["river-200", "Ridge.html", 2]);
		await page.getByRole("dialog").waitFor({ state: "detached" });
		assert.ok(await bundle.last().evaluate(el => el === document.activeElement));
		const mixed = page.locator('[data-anchor="names"] .action-row');
		await actionLayout({ page, capture, before }, "names", mixed, 3);
		assert.deepEqual(await mixed.locator("small").allTextContents(), ["a/", "b/"]);
		assert.equal(await mixed.last().locator("bdi").textContent(), "Crossing-" + "accessibility".repeat(8) + ".html");
		assert.equal(await button(/trail.html/).count(), 0);
		const single = button(/river-200 · survey.*Preview HTML/);
		await actionLayout({ page, capture, before }, "single", single, 1);
		assert.ok(await single.evaluate(el => el.matches(":only-child")));
	}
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
			size: version === 2 ? 21810381 : 52428799, light: false, ...(version === 1 && { saved: true }) });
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
	await link.tap();
	await request(lead, 2);
	await page.evaluate(() => window.aoData.onmessage({ data: JSON.stringify({ ...window.report, received: 10905191 }) }));
	await page.getByText("50%").waitFor();
	await button("Cancel").tap();
	await page.waitForFunction(() => window.cancelledReport);
	await page.evaluate(() => { delete window.report; window.finishReport(""); });
	await link.tap();
	await request(lead, 2);
	await page.evaluate(() => { delete window.report; window.finishReport("FILE_STORAGE"); });
	await page.getByText(/Free space on this device/).waitFor();
	await button("Retry preview").tap();
	await request(lead, 2);
	await page.evaluate(() => window.aoData.onmessage({ data: JSON.stringify({ ...window.report, reader: "c".repeat(36) }) }));
	await finish(true);
	const versions = page.getByRole("group", { name: "Report versions" });
	const first = button(/^Version 1 · Saved · 50.0 MiB/);
	const second = button(/^Version 2 · Current · 20.8 MiB/);
	const download = version => button("Download survey/Bridge #1.HtM · v" + version);
	await first.waitFor();
	await capture("after-html-picker");
	assert.ok(await first.evaluate(el => el.offsetHeight >= 48));
	assert.equal(await versions.locator('[aria-current=true]').count(), 1);
	assert.equal(await second.getAttribute("aria-current"), "true");
	assert.equal(await versions.locator("svg").count(), 4);
	for (const target of [first, second, download(1), download(2)]) {
		const { width, height } = await target.boundingBox();
		assert.ok(width >= 48 && height >= 48);
	}
	await first.focus();
	await page.keyboard.press("Tab");
	assert.ok(await download(1).evaluate(el => el === document.activeElement));
	await page.keyboard.press("Enter");
	assert.deepEqual(await page.evaluate(() => window.downloadPin), {
		kind: "artifact", projectId: "lab-0", sessionId: lead, createdAt: "2026-11-01T08:00:00Z",
		path: "survey/Bridge #1.HtM", artifactId: "chart", version: 1, size: 52428799, fingerprint: "1".repeat(64),
	});
	await page.evaluate(() => window.completeDownload("CANCELLED"));
	assert.equal(await second.getAttribute("aria-current"), "true");
	assert.equal(await page.evaluate(() => window.released), undefined);
	await first.press("Enter");
	await page.waitForFunction(() => window.released === "c".repeat(36));
	await request(lead, 1);
	await page.setViewportSize({ width: 692, height: 716 });
	await page.setViewportSize({ width: 351, height: 395 });
	await page.waitForFunction(() => sessionStorage.view.includes("1111111111111111"));
	assert.equal(await page.evaluate(() => window.calls.filter(op => op === "openHtmlArtifact").length), 5);
	await page.reload();
	await request(lead, 1);
	await finish();
	assert.deepEqual(await draft.evaluate(el => [el.value, el.selectionStart, el.selectionEnd]), ["Compare the bridge", 16, 17]);
	await page.setViewportSize({ width: 692, height: 716 });
	await open(button(/river-200 · survey.*Preview HTML/), lead, 2);
	await open(button(/^Preview HTML · river-200 · survey/), lead, 2);
	await open(button(/^Preview HTML · child/), "child", 2);
	await button(/Presentation.*Preview HTML/).tap();
	await request(lead, 1);
	await page.evaluate(() => { delete window.report; window.finishReport("UNSUPPORTED"); });
	await page.getByText(/Isolated preview unavailable/).waitFor();
	await download(1).tap();
	assert.equal(await page.evaluate(() => window.downloadPin.version), 1);
	await page.evaluate(() => window.completeDownload("ERROR"));
	await button("Retry").tap();
	assert.equal(await page.evaluate(() => window.downloadPin.version), 1);
	await page.evaluate(() => window.completeDownload("CANCELLED"));
	await page.keyboard.press("Escape");
	await page.getByRole("dialog").waitFor({ state: "detached" });
	await open(button(/^survey.*Preview HTML/), "child", 1);
	const tab = async name => { await button(/^Choose view/).tap(); await button(name).tap(); };
	await tab("Results");
	assert.ok(await button(/Pending.html.*Register this report/).isDisabled());
	await button(/Delivery 2.*Preview HTML/).tap();
	await request("child", 1);
	await page.evaluate(() => window.moreVersions());
	await finish(true);
	const delivered = button(/^Version 1 · Delivered/);
	await delivered.waitFor();
	assert.equal(await delivered.getAttribute("aria-current"), "true");
	assert.equal(await button(/^Version 30 · Current/).getAttribute("aria-current"), "false");
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.3, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	assert.ok(await versions.evaluate(el => el.scrollHeight > el.clientHeight && el.clientHeight <= innerHeight * .61));
	await delivered.focus();
	await download(1).tap();
	assert.equal(await page.evaluate(() => window.downloadPin.sessionId), "child");
	await page.evaluate(() => window.completeDownload("STALE"));
	await page.getByRole("dialog").getByText(/Version unavailable/).waitFor();
	await button("Dismiss download status").tap();
	await page.keyboard.press("Escape");
	await request("child", 1);
	await finish();
	await page.evaluate(() => {
		window.resetVersions();
		window.aoWindow = { scale: 1, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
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
	assert.deepEqual(await page.evaluate(() => window.calls.filter(op => !/^(get|list|events|openHtmlArtifact|releaseHtml)/.test(op))), []);
	console.log("Chat, presentation, child render, saved selection, current and previous deliveries, files, work item and Team report identities passed");
}
