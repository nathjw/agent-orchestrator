import assert from "node:assert/strict";
import { chart } from "./image-detail.mjs";

// Only the bridge reply is synthetic here. The paired AVD opens a ZIP from
// the fixture server through Android's verifier and isolated image decoder.
export function archiveHost() {
	const calls = window.archiveCalls = [];
	window.archiveReply = (op, args, reply) => {
		if (op === "previewVersion" && args.path === "comparisons.zip" ||
			op === "downloadWorkQueueAttachment" && args.name === "comparisons.zip") {
			const archive = crypto.randomUUID();
			const rows = [];
			const add = (name, kind, size = 0, parent) => {
				const id = crypto.randomUUID();
				rows.push({ id, name, kind, bytes: size * 1024, parent, exportable: !["folder", "encrypted", "limit"].includes(kind) });
				return id;
			};
			const screens = add("Screens", "folder");
			add("overview.png", "image", 287, screens);
			add("cover.png", "image", 316, screens);
			add("unfolded.png", "image", 410, screens);
			add("Review.md", "markdown", 12);
			add("Notes.txt", "text", 2);
			add("Report.pdf", "pdf", 89);
			add("Export.bin", "unsupported");
			if (args.version === 2) {
				add("Private.txt", "encrypted");
				add("Report.html", "html");
				for (let i = 0; i < 240; i++) add("測定 " + i + ".txt", "text", 2);
				add("測定 999" + "先".repeat(72) + ".txt", "text", 1);
			}
			window.snapshot = { kind: "archive", archive, entries: rows };
			calls.push(args);
			reply({ status: 200, body: window.snapshot });
			return true;
		}
		if (op === "pdfPage") {
			if (args.document !== window.pdfDocument) throw new Error("Invalid document identity");
			reply(args.page === 2 && window.denySecondPage ? { status: 0, failure: "DENIED" } : { status: 200, body: {
				kind: "pdf", pages: 2, src: "https://appassets.androidplatform.net/preview/" + crypto.randomUUID(),
			} });
			return true;
		}
		if (op !== "previewMember") return;
		calls.push(args);
		const entry = window.snapshot.entries.find(row => row.id === args.entry);
		if (args.archive !== window.snapshot.archive || !entry || Object.keys(args).sort().join() !== "archive,entry,page")
			throw new Error("Invalid member identity");
		if (entry.kind === "pdf" && args.page === 2 && window.denySecondPage) {
			reply({ status: 0, failure: "DENIED" });
			return true;
		}
		const markdown = "# Review notes\nCheck each layout before submitting the review.\n\n" +
			"## Cover display\n- Show the item title first.\n- Keep the primary action visible.\n\n" +
			"## Unfolded display\nUse both panes to compare the proposed changes.";
		const media = ["image", "pdf"].includes(entry.kind);
		reply({ status: 200, body: media ? {
			document: entry.kind === "pdf" ? (window.pdfDocument = crypto.randomUUID()) : undefined,
			kind: entry.kind, pages: entry.kind === "pdf" ? 2 : 1, frameOnly: false,
			src: "https://appassets.androidplatform.net/preview/" + crypto.randomUUID(),
			detail: entry.kind === "image" ? window.detail : undefined,
		} : { kind: "text", text: entry.kind === "markdown" ? markdown : "Survey " + entry.name, truncated: false } });
		return true;
	};
}

export async function checkArchive({ page, button, back, metrics, capture }) {
	const base = process.argv.includes("--originals-base");
	const save = async (name, member = false, version = 3) => {
		const action = button((member ? "Download file · " : "Download ZIP · ") + name);
		const box = await action.boundingBox();
		assert.ok(box.width >= 48 && box.height >= 48 && box.x >= 0 && box.x + box.width <= page.viewportSize().width);
		await action.tap();
		const { source, snapshot } = await page.evaluate(() => {
			window.downloadReply("CANCELLED");
			return { source: window.downloadSource, snapshot: window.snapshot };
		});
		assert.equal(source.kind, "archive");
		assert.equal(source.archive, snapshot.archive);
		assert.equal(source.name, name);
		assert.equal(source.original.version, version);
		assert.equal(source.entry, member ? snapshot.entries.find(row => row.name === name).id : undefined);
		assert.equal(source.bytes, member ? snapshot.entries.find(row => row.name === name).bytes : 8912896);
	};
	const compare = async (state, width) => {
		for (const [theme, scale] of [["light", 1], ["dark", 1.5], ["dark", 1]]) {
			await page.evaluate(async ({ theme, scale }) => {
				document.documentElement.dataset.theme = theme;
				document.documentElement.dataset.density = "compact";
				window.aoWindow = { scale, ime: false };
				dispatchEvent(new Event("ao-window"));
				await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
			}, { theme, scale });
			await capture(["archive", state, width, theme, scale].join("-"));
		}
	};
	const link = button("Compare layouts");
	const folder = button(/^Screens folder/);
	const overview = button(/^overview.png/);
	const list = page.getByRole("region", { name: "Archive contents" });
	const image = await page.evaluate(chart, [3600, 2400]);
	const route = "https://appassets.androidplatform.net/preview/**";
	const used = new Set();
	await page.route(route, async request => {
		const url = request.request().url();
		assert.ok(!used.has(url));
		used.add(url);
		await request.fulfill({ body: Buffer.from(image, "base64"), contentType: "image/png", headers: { "Cache-Control": "no-store" } });
	});
	for (const [width, height] of [[351, 758], [692, 716]]) {
		const shot = async name => { await metrics(false); await capture("zip-" + name + "-" + width); };
		await page.setViewportSize({ width, height });
		await link.tap();
		await folder.waitFor();
		await shot("root");
		const reader = page.locator(".archive-reader");
		assert.equal((await reader.locator(".file-heading").boundingBox()).height, 53);
		assert.ok(await reader.locator("button").evaluateAll(nodes => nodes.every(b => b.offsetWidth >= 48 && b.offsetHeight >= 48)));
		assert.equal(await page.locator(".primary .thread").isVisible(), width === 692);
		await page.keyboard.press("Tab");
		assert.ok(await button("File actions").evaluate(el => el === document.activeElement));
		await button("File actions").tap();
		await compare("01-zip", width);
		if (base) await back();
		else {
			await button("File details").tap();
			await button("Back to actions").tap();
			await save("comparisons.zip");
		}
		await folder.tap();
		await overview.waitFor();
		await shot("folder");
		if (!base) {
			await button("File actions").tap();
			await save("comparisons.zip");
		}
		await overview.tap();
		await page.waitForFunction(() => document.querySelector(".archive-reader img")?.naturalWidth);
		await shot("image");
		await button("Expand image").tap();
		await button("Fit image").waitFor();
		if (!base) {
			await page.getByRole("dialog", { name: "overview.png" }).getByLabel("File actions").tap();
			await save("overview.png", true);
			await button("Fit image").waitFor();
		}
		await back();
		await button("Back to Screens").tap();
		await overview.waitFor();
		assert.ok(await overview.evaluate(el => el === document.activeElement));
		await back();
		await folder.waitFor();
		assert.ok(await folder.evaluate(el => el === document.activeElement));
		await button(/^Review.md/).tap();
		await page.getByRole("heading", { name: "Review notes" }).waitFor();
		await shot("markdown");
		await button("File actions").tap();
		await compare("02-member", width);
		if (base) await back();
		else await save("Review.md", true);
		await button("Expand document").tap();
		await button("Return to pane").waitFor();
		await back();
		await button("Expand document").waitFor();
		await page.getByRole("heading", { name: "Review notes" }).waitFor();
		await back();
		await folder.waitFor();
		await shot("members");
		await button(/^Export.bin/).tap();
		await page.getByText(base ? /Preview isn’t available/ : /No preview for this file type/).waitFor();
		await compare("03-unknown", width);
		if (!base) await save("Export.bin", true);
		await shot("unavailable");
		await button(/^Report.pdf/).tap();
		if (width === 351) await button("Next").tap();
		await page.getByText("Page 2 of 2").waitFor();
		if (!base) {
			await button("File actions").tap();
			await save("Report.pdf", true);
			await page.getByText("Page 2 of 2").waitFor();
		}
		await back();
		await folder.waitFor();
		await back();
		await metrics(false);
		await link.waitFor();
		assert.ok(await link.evaluate(el => el === document.activeElement));
	}
	assert.equal(await page.evaluate(() => window.archiveCalls.filter(a => a.version).length), 2);
	await link.tap();
	await folder.waitFor();
	await button("File actions").tap();
	await button("Version 2").tap();
	await page.getByText("248 entries").waitFor();
	assert.equal(await list.locator(".action-row").count(), 100);
	await page.evaluate(() => { window.denySecondPage = true; });
	await button(/^Report.pdf/).tap();
	await page.getByText("Page 1 of 2").waitFor();
	await button("Next").tap();
	await page.getByRole("alert").filter({ hasText: /Preview unavailable/ }).waitFor();
	await capture("zip-pdf-recovery");
	await button("Return to page 1").tap();
	await page.getByText("Page 1 of 2").waitFor();
	await back();
	const row = button(/^測定 62.txt/);
	await row.evaluate(el => el.scrollIntoView({ block: "center" }));
	await metrics(false);
	const top = await list.evaluate(el => el.scrollTop);
	assert.ok(top > 0);
	await row.tap();
	await page.getByText("Survey 測定 62.txt").waitFor();
	await button("File actions").tap();
	if (!base) {
		await save("測定 62.txt", true, 2);
		await button("File actions").tap();
	}
	await button("Reading controls").tap();
	await button("Zoom in").tap();
	await page.getByText("125%").waitFor();
	await page.setViewportSize({ width: 351, height: 758 });
	await metrics(false);
	await page.setViewportSize({ width: 692, height: 716 });
	await back();
	await row.waitFor();
	await metrics(false);
	assert.ok(Math.abs(await list.evaluate(el => el.scrollTop) - top) <= 1);
	assert.ok(await row.evaluate(el => el === document.activeElement));
	await list.getByText("Next").tap();
	await list.getByText("Next").tap();
	await button(/^Report.html/).tap();
	await page.getByText(/separately registered/).waitFor();
	await button(/^Private.txt/).tap();
	await page.getByText(/is encrypted/).waitFor();
	assert.equal(await button(/^Download file/).count(), 0);
	await page.evaluate(() => {
		document.documentElement.dataset.theme = "light";
		document.documentElement.dataset.density = "normal";
		window.aoWindow = { scale: 1.5 };
		window.dispatchEvent(new Event("ao-window"));
	});
	await page.setViewportSize({ width: 351, height: 758 });
	await button(/^測定 999/).evaluate(el => el.scrollIntoView({ block: "center" }));
	await capture("zip-light-large-text");
	assert.ok(await list.evaluate(el => el.scrollWidth <= el.clientWidth));
	assert.equal(await page.evaluate(() => window.archiveCalls.at(-1).page), 1);
	assert.equal(await page.evaluate(() => window.archiveCalls.filter(a => a.version === 2).length), 1);
	await page.evaluate(() => {
		document.documentElement.dataset.theme = "dark";
		document.documentElement.dataset.density = "compact";
	});
	await metrics(false);
	await back();
	await metrics(false);
	await link.waitFor();
	await page.unroute(route);
}
