import { readerDownloads } from "./reader-downloads.mjs";
import { checkArchive } from "./archive.mjs";
import { drawer, reach } from "./screen-space.mjs";
import { readerLayout } from "./reader-layout.mjs";
import assert from "node:assert/strict";

async function markdownPane({ page, button, before, capture, back, metrics }) {
	const link = button("Read the field report");
	const sizes = [[351, 758], [692, 716]];
	for (const [width, height] of sizes) {
		await page.setViewportSize({ width, height });
		await metrics(false);
		await link.tap();
		await page.getByRole("heading", { name: "Creek crossings", exact: true }).waitFor();
		await metrics(false);
		const shot = state => capture([before ? "before" : "after", state, width].join("-"));
		if (!before) {
			const title = page.getByRole("heading", { name: "northern-footbridge-survey-notes.md" });
			assert.ok(await title.evaluate(el => {
				const stem = el.querySelector("bdi");
				return document.activeElement === el && stem.scrollWidth > stem.clientWidth &&
					el.scrollWidth <= el.clientWidth && el.lastChild.textContent === ".md";
			}));
		}
		await shot("pane");
		await button("File actions").tap();
		await shot("actions");
		if (before) {
			await back();
			await back();
			continue;
		}
		const reader = page.getByRole("region", { name: "File contents" });
		const bar = page.locator(".markdown-heading");
		const controls = async () => {
			assert.equal(await bar.count(), 1);
			assert.equal(await bar.getByRole("button").count(), 3);
			assert.equal(await page.locator(".reader-tools").count(), 0);
			assert.ok((await bar.boundingBox()).height <= 54);
			assert.ok(await bar.locator("button").evaluateAll(rows => rows.every(el => el.offsetWidth >= 48 && el.offsetHeight >= 48)));
		};
		assert.equal(await button("Download").evaluate(el => el === document.activeElement), true);
		await button(/^Saved versions.*v3.*Latest/).tap();
		await shot("versions");
		assert.equal(await button(/^Version 3 /).getAttribute("aria-pressed"), "true");
		await back();
		await button("File details").tap();
		await page.getByText(/lab-0 .* river-200 .* reports\/northern-footbridge-survey-notes.md/).waitFor();
		await back();
		await back();
		assert.ok(await button("File actions").evaluate(el => el === document.activeElement));
		await controls();
		await page.keyboard.press("Shift+Tab");
		assert.ok(await button("Expand document").evaluate(el => el === document.activeElement));
		await page.keyboard.press("Tab");
		assert.ok(await button("File actions").evaluate(el => el === document.activeElement));
		await page.keyboard.press("Tab");
		assert.ok(await button(/^Close northern/).evaluate(el => el === document.activeElement));
		const conversation = page.locator(".primary .thread .reading");
		const top = () => conversation.evaluate(el => el.scrollTop);
		if (width === 692) {
			await conversation.evaluate(el => el.scrollTop -= 140);
			await metrics(false);
			assert.ok(await top() > 0);
		}
		const chat = await top();
		await button("Expand document").tap();
		await metrics(false);
		await shot("full");
		await controls();
		assert.ok(await button("Return to pane").evaluate(el => el === document.activeElement));
		const box = await reader.boundingBox();
		assert.equal(box.width, width);
		assert.equal(box.height, height - box.y);
		assert.ok(box.y <= 54);
		await reader.evaluate(el => { el.scrollTop = 1250; });
		await metrics(false);
		const position = () => reader.evaluate(el => {
			const y = el.getBoundingClientRect().top;
			const row = [...el.querySelectorAll("[data-anchor]")].find(row => row.getBoundingClientRect().bottom > y + .5);
			return [row.dataset.anchor, Math.round(row.getBoundingClientRect().top - y)];
		});
		const anchor = await position();
		await button("File actions").tap();
		await back();
		await button("Return to pane").waitFor();
		await back();
		await metrics(false);
		const restored = await position();
		assert.equal(restored[0], anchor[0]);
		assert.ok(Math.abs(restored[1] - anchor[1]) <= 1);
		assert.ok(await button("Expand document").evaluate(el => el === document.activeElement));
		assert.equal(await top(), chat);
		await reader.evaluate(el => { el.scrollTop = 0; });
		await metrics(false);
		await back();
		await link.waitFor();
		assert.ok(await link.evaluate(el => document.activeElement === el));

		await link.press("Enter");
		await reader.waitFor();
		await button("Expand document").tap();
		await button(/^Close northern/).tap();
		await link.waitFor();
		assert.ok(await link.evaluate(el => document.activeElement === el), "Direct Close returns focus to the Chat link");
	}
	if (before) return;
	await page.setViewportSize({ width: 850, height: 700 });
	await metrics(false, { vertical: true, start: 400, end: 420 });
	await link.tap();
	await page.getByRole("region", { name: "File contents" }).waitFor();
	await button("File actions").tap();
	await reach(button("Copy"), button("View source"), button(/^Saved versions/), button("File details"));
	await capture("hinge-actions");
	await button("View source").tap();
	await page.locator(".source").getByText("# Creek crossings").waitFor();
	await back();
	await metrics(false);
}

async function longDocument({ page, button, back, metrics }) {
	await page.setViewportSize({ width: 351, height: 758 });
	await metrics(false);
	await page.evaluate(() => {
		const limit = 96 * 1024;
		const text = "# First observation\n\n" + "## Creek crossing\n\nUse the northern footbridge.\n\n".repeat(2090) +
			"# Final observation\n\nThe last crossing is open.";
		const textSource = crypto.randomUUID();
		const offsets = window.textOffsets = [];
		window.savedArchiveReply = window.archiveReply;
		window.archiveReply = (op, args, reply) => {
			if (op === "listSessionArtifactVersions") {
				reply({ status: 200, body: { path: args.path, versions: [{ version: 3, size: text.length, fileFingerprint: "3".repeat(64) }] } });
				return true;
			}
			if (op !== "previewText" && op !== "previewVersion") return false;
			const offset = args.offset ?? 0;
			offsets.push(offset);
			if (offset && offsets.length === 2) {
				reply({ status: 503, body: {} });
				return true;
			}
			if (offset && args.textSource !== textSource) throw new Error("Wrong text source");
			const next = Math.min(text.length, offset + limit);
			reply({ status: 200, body: { kind: "text", textSource, size: text.length, offset, next,
				text: text.slice(offset, next), truncated: next < text.length } });
			return true;
		};
	});
	await button("Read the field report").tap();
	const pane = page.getByRole("region", { name: "File contents" });
	await pane.getByText("First observation").waitFor();
	assert.deepEqual(await page.evaluate(() => window.textOffsets), [0]);
	assert.equal(await pane.getByText("End of file").count(), 0);
	await page.waitForFunction(() => {
		const el = document.querySelector(".reader .reading");
		el.scrollTop = el.scrollHeight;
		return el.innerText.includes("Retry section");
	}, undefined, { timeout: 12000 });
	assert.equal(await pane.getByText("End of file").count(), 0);
	await button("Retry section").tap();
	await page.waitForFunction(() => {
		const el = document.querySelector(".reader .reading");
		el.scrollTop = el.scrollHeight;
		return el.innerText.includes("End of file");
	}, undefined, { timeout: 12000 });
	assert.equal(await pane.getByText("Final observation").count(), 1);
	assert.ok(await pane.evaluate(el => el.textContent.length < 65536));
	await button("Expand document").tap();
	await page.setViewportSize({ width: 692, height: 716 });
	await metrics(false);
	await back();
	await pane.getByText("Final observation").waitFor();
	const top = await pane.evaluate(el => el.scrollTop);
	await button("File actions").tap();
	await button("Download").tap();
	assert.ok(await page.evaluate(() => window.downloadSource.size > 98304));
	await page.evaluate(() => window.downloadReply("SAVED", "report.md"));
	await button("Dismiss download status").tap();
	assert.equal(await pane.evaluate(el => el.scrollTop), top);
	assert.deepEqual(await page.evaluate(() => window.textOffsets), [0, 98304, 98304]);
	await back();
	await page.evaluate(() => window.archiveReply = window.savedArchiveReply);
}

async function checkWindowRetention({ page, button, back, metrics }) {
	const pane = page.getByRole("region", { name: "File contents" });
	const open = async (pin, text) => {
		await page.evaluate(([pin, text]) => {
			sessionStorage.readerText = text;
			sessionStorage.readerPin = pin;
		}, [pin, text]);
		await button(/Field report.md/).click();
		await pane.locator("[data-anchor]").first().waitFor();
	};
	const position = () => pane.evaluate(el => {
		const y = el.getBoundingClientRect().top;
		const row = [...el.querySelectorAll("[data-anchor]")].find(node => node.getBoundingClientRect().bottom > y + .5);
		return [row.dataset.anchor, Math.round(row.getBoundingClientRect().top - y)];
	});
	await open("4", Array.from({ length: 1000 }, (_, i) => ("Note " + i).padEnd(80, "x") + "\n\n").join(""));
	await page.waitForFunction(() => {
		const el = document.querySelector(".reader .reading");
		if (el.querySelector('[data-anchor^="text-7-"]')) return true;
		el.scrollTop = el.scrollHeight;
	});
	await pane.evaluate(el => el.scrollTop = 110);
	await metrics(false);
	const saved = await position();
	assert.match(saved[0], /^text-[4-9]-/);
	await page.waitForFunction(item => sessionStorage.view.includes(item), saved[0]);
	await page.reload();
	await pane.locator("[data-anchor]").first().waitFor();
	await metrics(false);
	assert.deepEqual(await position(), saved);
	await back();

	const lines = Array.from({ length: 8 }, (_, i) => ("Line " + i).padEnd(9000, "."));
	await open("5", ["~~~", ...lines, "~~~"].join("\n"));
	await page.waitForFunction(() => document.querySelectorAll(".reader pre").length === 4);
	// Give the live IntersectionObserver time to react to each short section.
	const visible = () => pane.evaluate(async el => {
		for (let i = 0; i < 12; i++) await new Promise(requestAnimationFrame);
		return [...el.querySelectorAll("pre")].map(node => node.textContent.slice(0, 6));
	});
	const expected = offset => lines.slice(offset, offset + 4).map(line => line.slice(0, 6));
	assert.deepEqual(await visible(), expected(0));
	await button("Load more").tap();
	assert.deepEqual(await visible(), expected(1));
	await button("Load previous section").tap();
	assert.deepEqual(await visible(), expected(0));
	for (let i = 1; i <= 4; i++) {
		assert.equal(await pane.getByText("End of file").count(), 0);
		await button("Load more").tap();
		assert.deepEqual(await visible(), expected(i));
	}
	await pane.getByText("End of file").waitFor();
	await back();
	await page.evaluate(() => { delete sessionStorage.readerText; delete sessionStorage.readerPin; });
}

// Real production screens, synthetic paired replies. Never issue a host write.
export async function checkFiles({ page, button, before, capture, back, cover, unfold, metrics }) {
	await button(/River Atlas/).press("Enter");
	await button(/Survey creek/).click();
	await readerDownloads({ page, button, before, capture, back, metrics });
	if (!before) await checkArchive({ page, button, back, metrics, capture });
	await markdownPane({ page, button, before, capture, back, metrics });
	if (!before) await longDocument({ page, button, back, metrics });
	await button(/^Choose view/).click();
	await button("Results").click();
	await page.getByText(/Field report.md/).waitFor();
	if (!before) await checkWindowRetention({ page, button, back, metrics });
	if (before) {
		await capture("files-before-cover");
		await unfold();
		await capture("files-before-expanded");
	}
	if (!before) {
		assert.equal(await button("Download Uncaptured.bin").count(), 0);
		assert.ok(await button(/^Uncaptured.bin .*Download unavailable/).isEnabled());
	}
	await button(/Field report.md/).click();
	const viewer = page.getByRole("dialog", { name: /Field report.md/ });
	const contents = viewer.getByRole("region", { name: "File contents" });
	await contents.getByText(/Revision 3/).waitFor();
	await readerLayout({ page, before, capture }, "report", contents);
	if (before) return;
	await cover();
	await capture("files-cover");
	await unfold();
	await capture("files-expanded");
	await button("File actions").click();
	await button(/^Saved versions/).click();
	await button(/^Version 2 /).click();
	await contents.getByText(/Revision 2/).waitFor();
	assert.equal(await button(/Zoom/).count(), 0);
	const anchor = () => page.getByRole("region", { name: "File contents" }).evaluate(el => {
		const y = el.getBoundingClientRect().top;
		return [...el.querySelectorAll("[data-anchor]")].find(row => row.getBoundingClientRect().bottom > y)?.dataset.anchor;
	});
	// A reflow can clamp a manual scroll before the first ResizeObserver callback.
	await page.setViewportSize({ width: 320, height: 758 });
	await metrics(false);
	await contents.evaluate(el => { el.scrollTop = el.scrollHeight - el.clientHeight - 12; });
	await metrics(false);
	const nearEnd = await anchor();
	await unfold();
	await metrics(false);
	assert.ok(await contents.evaluate(el => el.scrollHeight - el.clientHeight - el.scrollTop < 1));
	await page.setViewportSize({ width: 320, height: 758 });
	await metrics(false);
	assert.equal(await anchor(), nearEnd);
	await unfold();
	await metrics(false);
	await contents.evaluate(el => { el.scrollTop = 1100; });
	await metrics(false);
	await page.waitForFunction(() => sessionStorage.getItem("view").includes("line-"));
	const line = await anchor();
	assert.ok(line && line !== "line-0");
	await page.reload();
	await contents.getByText(/Revision 2/).waitFor();
	assert.equal(await anchor(), line);
	const reads = () => page.evaluate(() => window.calls.filter(op =>
		["listSessionArtifactVersions", "previewVersion"].includes(op)));
	const original = await reads();
	const reply = page.getByRole("textbox", { name: /^Message / });
	await button("File actions").click();
	await button("Copy").click();
	assert.match(await page.getByLabel("Select to copy").inputValue(), /^# Creek crossings\nRevision 2/);
	await back();
	await button("File actions").click();
	await button("File details").click();
	await button("Beside chat").click();
	await reply.fill("Still checking the older file.");
	await button("File actions").tap();
	await button("View source").tap();
	await button("Expand document").tap();
	await page.setViewportSize({ width: 351, height: 758 });
	await metrics(false);
	await page.locator(".source").getByText("# Creek crossings").waitFor();
	await button("File actions").tap();
	await page.setViewportSize({ width: 692, height: 716 });
	await metrics(false);
	await button("Show Markdown").tap();
	await page.getByText(/Revision 2 · Northern/).waitFor();
	await button("Return to pane").tap();
	await metrics(false);
	assert.equal(await anchor(), line);
	assert.equal(await reply.inputValue(), "Still checking the older file.");
	await reply.focus();
	await reply.press("Control+Home");
	for (let i = 0; i < 9; i++) await reply.press("ArrowRight");
	for (let i = 0; i < 7; i++) await reply.press("Shift+ArrowLeft");
	await page.setViewportSize({ width: 692, height: 457 });
	await metrics(true);
	await capture("report-keyboard");
	assert.equal(await anchor(), line);
	assert.deepEqual(await reads(), original);
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/).waitFor();
	for (let i = 0; i < 3; i++) {
		await cover();
		await button("Back to evidence").waitFor();
		assert.deepEqual(await reply.evaluate(el => [el === document.activeElement, el.selectionStart, el.selectionEnd, el.selectionDirection]),
			[true, 2, 9, "backward"]);
		assert.ok(await button("Send message").isDisabled());
		await page.setViewportSize({ width: 692, height: 716 });
		await metrics(false);
		await page.getByText(/Revision 2 · Northern/).waitFor();
		assert.equal(await anchor(), line);
	}
	assert.deepEqual(await reads(), original);
	assert.deepEqual(await page.evaluate(() => window.calls.filter(op => !/^(get|list|preview|events)/.test(op))), []);
	await cover();
	await button("Back to evidence").waitFor();
	await page.reload();
	await reply.waitFor();
	assert.equal(await reply.inputValue(), "Still checking the older file.");
	assert.deepEqual(await reply.evaluate(el => [el.selectionStart, el.selectionEnd]), [2, 9]);
	await back();
	await page.getByText(/Revision 2 · Northern/).waitFor();
	assert.equal(await reply.isVisible(), false);
	// Back reveals the report before ResizeObserver restores its saved position.
	await page.waitForFunction(() => document.querySelector(".reader .reading").scrollTop > 0);
	assert.equal(await anchor(), line);
	await back();

	// Android consumes each raster URL on its first read.
	let requests = 0;
	await page.route("https://appassets.androidplatform.net/preview/**", route => route.fulfill({
		status: ++requests === 1 ? 200 : 404, headers: { "Cache-Control": "no-store" }, contentType: "image/png",
		body: Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=", "base64"),
	}));
	await unfold();
	await button(/Map.pdf/).click();
	const image = page.getByRole("img", { name: /Map.pdf/ });
	await image.evaluate(el => el.decode());
	const loaded = await image.elementHandle();
	const mapReads = await reads();
	await button("File actions").click();
	await button("File details").click();
	await button("Beside chat").click();
	await reply.waitFor();
	await page.getByRole("region", { name: "File contents" }).focus();
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/).waitFor();
	for (const resize of [cover, unfold, cover]) {
		await resize();
		await metrics(false);
		assert.ok(await image.isVisible());
		assert.ok(await loaded.evaluate(el => el.isConnected && el.naturalWidth > 0));
	}
	assert.equal(requests, 1);
	assert.deepEqual(await reads(), mapReads);
	await button("Close Map.pdf").click();
	await button(/Map.pdf/).waitFor();
	await page.reload();
	await button(/^Choose view/).click();
	await button("Chat").click();
	const editor = page.getByRole("textbox", { name: /^Message / });
	// Home alone starts at the last visual line when the reply wraps.
	await page.setViewportSize({ width: 320, height: 758 });
	await editor.fill("Please compare both crossings.");
	await editor.press("Control+Home");
	await editor.press("ArrowRight");
	await editor.press("Shift+ArrowRight");
	const selection = () => editor.evaluate(el => [el.value, el.selectionStart, el.selectionEnd]);
	assert.deepEqual(await selection(), ["Please compare both crossings.", 1, 2]);
	await cover();
	await button("Attach files").press("Enter");
	await button(/2 files/).click();
	const opener = button(/Preview Field report/);
	await opener.waitFor();
	await back();
	await button("Send message").scrollIntoViewIfNeeded();
	await capture("chat-cover");
	await unfold();
	await capture("chat-expanded");
	await button(/2 files/).click();
	const requestsOutside = [];
	page.on("request", request => {
		if (request.url().startsWith("https://invalid.example")) requestsOutside.push(request.url());
	});
	await opener.press("Enter");
	await contents.waitFor();
	await page.evaluate(() => {
		document.documentElement.dataset.theme = "light";
		document.documentElement.dataset.density = "normal";
		window.aoWindow = { scale: 1.5, ime: true };
		window.dispatchEvent(new Event("ao-window"));
	});
	await page.setViewportSize({ width: 351, height: 758 });
	await contents.getByRole("table").waitFor();
	assert.equal(await button("Expand document").count(), 0);
	assert.equal(await contents.locator("script,img,a,iframe,button").count(), 0);
	assert.equal(await page.evaluate(() => window.previewScript), undefined);
	assert.deepEqual(requestsOutside, []);
	assert.ok(await contents.evaluate(el => {
		const wide = [...el.querySelectorAll("pre, .table-scroll")];
		return getComputedStyle(el.querySelector("article")).fontSize === "24px" && el.scrollWidth <= el.clientWidth &&
			wide.length === 2 && wide.every(row => row.scrollWidth > row.clientWidth);
	}));
	await capture("large-light");
	await button("File actions").tap();
	assert.equal(await button(/^Saved versions/).count(), 0);
	await button("File details").tap();
	await page.getByText(/On this device · 1.8 KiB/).waitFor();
	await back();
	await back();
	await back();
	assert.deepEqual(await selection(), ["Please compare both crossings.", 1, 2]);
	assert.equal(await opener.evaluate(el => el === document.activeElement), true);
	await page.keyboard.press("Tab");
	assert.equal(await button(/Remove Field report/).evaluate(el => el === document.activeElement), true);
	await page.keyboard.press("Enter");
	assert.equal(await opener.count(), 0);
	await page.evaluate(() => {
		document.documentElement.dataset.theme = "dark";
		document.documentElement.dataset.density = "compact";
		window.aoWindow = { scale: 1, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	await back();
	await back();
	await button("New task").click();
	await page.getByLabel("Brief", { exact: true }).fill("Check both crossings against the survey.");
	await button("Attach files").click();
	await opener.waitFor();
	await capture("launch-cover");
	if (!before) {
		await opener.click();
		await contents.getByText(/Revision 3/).waitFor();
		await page.reload();
		await contents.getByText(/Revision 3/).waitFor();
		assert.ok(await contents.evaluate(el => {
			const rect = el.getBoundingClientRect();
			return el.contains(document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2));
		}), "Restored file preview must be above the editor");
		await back();
		await viewer.waitFor({ state: "detached" });
		const brief = page.getByRole("textbox", { name: "Brief", exact: true });
		await brief.click();
		assert.equal(await brief.inputValue(), "Check both crossings against the survey.");
	}
	await button(before ? "Close" : "Close New task").click();
	if (!before) await drawer(button);
	await button("Queue").click();
	await button(before ? "New draft" : "Work item").click();
	await page.getByLabel("Title", { exact: true }).fill("Verify trail access");
	await page.getByLabel("Brief", { exact: true }).fill("Read the field report and check the latest route.");
	await button("Attach files").click();
	await opener.waitFor();
	await unfold();
	await button("Save draft").scrollIntoViewIfNeeded();
	await capture("queue-expanded");
	assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
	console.log("Version pinning, recreation, file picker, text scale, focus, Back and fold checks passed");
}

// Exercise only the trusted task-list side here. The paired API 35 test
// drives the actual opaque document and checks the effect of its script.
export async function checkHtml({ page, button, back, capture, before }) {
	await page.emulateMedia({ reducedMotion: "reduce" });
	await button(/River Atlas/).press("Enter");
	await button(/Survey creek/).tap();
	await button(/^Choose view/).tap();
	await button("Results").tap();
	const report = button(before ? /Crossings.HTM.*Saved versions/ : /Crossings.HTM.*Preview HTML/);
	await report.waitFor();
	if (!before) {
		const draft = button(/Draft.html/);
		assert.ok(await draft.isDisabled());
		assert.match(await draft.innerText(), /Register this report on the host to preview it/);
		const box = await draft.boundingBox();
		await page.touchscreen.tap(box.x + box.width / 2, box.y + box.height / 2);
	}
	assert.deepEqual(await page.evaluate(() => window.calls.filter(op =>
		["listSessionArtifactVersions", "openHtmlArtifact", "previewVersion"].includes(op))), []);
	const verifying = page.getByRole("dialog", { name: /Crossings.HTM/ });
	for (const [width, height, scale, theme, state] of [
		[351, 758, 1, "dark", ""], [692, 716, 1, "light", "UNSUPPORTED"],
		[351, 395, 1.5, "light", "cancel"], [692, 457, 1.5, "dark", "EXPIRED"],
	]) {
		await page.setViewportSize({ width, height });
		await page.evaluate(({ scale, theme }) => {
			window.aoWindow = { scale, ime: scale > 1 };
			document.documentElement.dataset.theme = theme;
			window.dispatchEvent(new Event("ao-window"));
			delete window.report;
		}, { scale, theme });
		await report.scrollIntoViewIfNeeded();
		await report.focus();
		const box = await report.boundingBox();
		assert.ok(box.width >= 48 && box.height >= 48 && box.x >= 0 && box.x + box.width <= width);
		await capture((before ? "before" : "after") + "-html-task-" + width + "-" + height);
		if (before) continue;
		if (theme === "dark") await report.press("Enter");
		else await report.tap();
		await verifying.waitFor();
		await page.waitForFunction(() => !!window.report);
		const request = await page.evaluate(() => window.report);
		assert.equal(request.handle, "a".repeat(36));
		assert.equal(request.generation, "b".repeat(36));
		assert.deepEqual(request.args, { projectId: "lab-0", sessionId: "river-200", createdAt: "2026-11-01T08:00:00Z",
			artifactId: "crossings", path: "reports/Crossings.HTM", size: 1842, version: 3, fingerprint: "3".repeat(64), light: theme === "light" });
		if (state === "cancel") {
			await back();
			await page.waitForFunction(() => window.cancelledReport);
			await page.evaluate(() => window.finishReport());
		} else {
			await page.evaluate(state => window.finishReport(state), state);
			if (state) {
				await verifying.getByText(state === "EXPIRED" ? /Preview expired/ : /Isolated preview unavailable/).waitFor();
				await page.keyboard.press("Escape");
			}
		}
		await verifying.waitFor({ state: "detached" });
		assert.ok(await report.evaluate(row => row === document.activeElement));
		assert.equal(await page.locator("iframe").count(), 0);
		assert.ok(await page.evaluate(() => !window.calls.includes("previewVersion")));
		console.log("HTML task return", width, height, theme, scale, "target", box.width, box.height);
	}
}

// Paired production entry with synthetic host metadata and picker callbacks.
// The Android provider and byte-for-byte readback run in pairing-smoke.py.
export async function checkDownloads({ page, button, before, capture }) {
	await button(/River Atlas/).click();
	await button(/Survey creek/).click();
	await button(/^Choose view/).click();
	await button("Results").click();
	await page.getByText("Design.bin").waitFor();
	for (const [theme, scale] of [["dark", 1], ["light", 1], ["dark", 1.5]]) {
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await page.setViewportSize({ width, height });
			await page.evaluate(async ({ theme, scale }) => {
				document.documentElement.dataset.theme = theme;
				window.aoWindow = { scale, ime: false };
				dispatchEvent(new Event("ao-window"));
				await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
			}, { theme, scale });
			const shot = state => capture([before ? "before" : "after", theme, scale, width, state].join("-"));
			await shot("files");
			if (before) continue;
			const download = button("Download comparisons.zip");
			const box = await download.boundingBox();
			assert.ok(box.width >= 48 && box.height >= 48);
			await download.click();
			await page.waitForFunction(() => !!window.downloadReply);
			await page.evaluate(() => window.downloadReply("SAVING"));
			await page.getByRole("progressbar").waitFor();
			await shot("progress");
			await page.evaluate(() => window.downloadReply("ERROR"));
			await button("Retry").waitFor();
			await shot("error");
			await button("Retry").click();
			await page.evaluate(() => window.downloadReply("SAVED", "comparisons (1).zip"));
			await page.getByText("comparisons (1).zip").waitFor();
			await shot("saved");
			await button("Dismiss download status").click();
			await page.evaluate(() => delete window.downloadReply);
		}
	}
	if (before) return;
	const binary = button("Download Design.bin");
	await binary.scrollIntoViewIfNeeded();
	const scroll = () => binary.evaluate(el => el.closest(".reading").scrollTop);
	const reading = await scroll();
	assert.ok(reading > 0);
	await binary.tap();
	await page.waitForFunction(() => !!window.downloadReply);
	await page.evaluate(() => dispatchEvent(new Event("ao-background")));
	await page.setViewportSize({ width: 351, height: 758 });
	await page.evaluate(() => {
		window.downloadReply("CANCELLED");
		delete window.downloadReply;
		dispatchEvent(new Event("ao-network"));
	});
	await page.setViewportSize({ width: 692, height: 716 });
	await page.waitForFunction(() => document.querySelector(".download:enabled"));
	await page.locator(".download-notice").waitFor({ state: "detached" });
	await page.waitForFunction(() => document.querySelector('[aria-label="Download Design.bin"]')?.closest(".reading").scrollTop > 0);
	assert.ok(Math.abs(await scroll() - reading) <= 1);

	// The task, project and landing page are different subtrees of one pairing.
	await binary.tap();
	await page.waitForFunction(() => !!window.downloadReply);
	await page.evaluate(() => window.downloadReply("SAVING"));
	const progress = page.getByRole("progressbar");
	await progress.waitFor();
	await button("Menu").click();
	await button(/Switch project or host/).click();
	await button(/^Project 1\b/).first().click();
	await button(/^Choose view · Tasks/).waitFor();
	assert.ok(await progress.isVisible(), "Project switch cancelled the active save");
	await page.evaluate(() => window.aoBack());
	await button(/^River Atlas/).waitFor();
	assert.ok(await progress.isVisible(), "Project list cancelled the active save");
	await page.evaluate(() => window.downloadReply("SAVED", "Design.bin"));
	await page.getByText("Design.bin", { exact: true }).waitFor();
	assert.deepEqual(await page.evaluate(() => window.cancelledDownloads), []);

	await button("Dismiss download status").click();
	await page.evaluate(() => delete window.downloadReply);
	await button(/^River Atlas/).click();
	await binary.tap();
	await page.waitForFunction(() => !!window.downloadReply);
	await page.evaluate(() => window.downloadReply("SAVING"));
	await progress.waitFor();
	await page.evaluate(() => window.replaceHost());
	await page.waitForFunction(() => window.requests.some(r => r.op === "listProjects" && r.handle.startsWith("c")));
	assert.deepEqual(await page.evaluate(() => window.cancelledDownloads), ["a".repeat(36)]);
	await page.evaluate(() => window.downloadReply("SAVED", "late.bin"));
	assert.equal(await page.locator(".download-notice").count(), 0);
}
