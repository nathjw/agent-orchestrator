import { drawer } from "./screen-space.mjs";
import assert from "node:assert/strict";

// A different client saved this proposal. No device picker or task session
// owns the saved bytes, even when the user later picks a same-name file.
export const savedSpec = { filename: "Field report.md", pin: "attachment-" + "a".repeat(64) + ".md" };

const zip = { name: "comparisons.zip", path: "attachment-" + "b".repeat(64) + ".zip", mimeType: "application/zip", bytes: 1842 };

export function savedHost({ filename, pin }) {
	window.savedGeneration = crypto.randomUUID();
	window.addEventListener("DOMContentLoaded", () => {
		const lab = window.editorLab;
		lab.proposal.attachments = [{ name: filename, bytes: 70042, mimeType: "text/markdown", path: pin }];
		lab.downloads = [];
		const original = window.queueReply;
		window.queueReply = (op, args, reply) => {
			if (op !== "downloadWorkQueueAttachment") return original(op, args, reply);
			lab.downloads.push(args);
			if (lab.conflict) {
				lab.conflict = false;
				reply({ status: 409, body: { code: "WORK_QUEUE_ATTACHMENT_CHANGED" } });
				return true;
			}
			const text = "# Field survey\nReview the proposed route before authorising work.\n\n## Creek crossings\n" +
				"- Check clearance at the north bridge.\n- Avoid the flooded ford.\n\n" +
				"**Record** each closure and the nearest safe alternative.\n\n" +
				Array.from({ length: 450 }, (_, i) => "## Survey point " + (i + 1) +
					"\nRecord trail conditions, the date of the last inspection and any changes to the marked detour for the field team.\n").join("\n");
			const send = () => reply({ status: 200, body: { kind: "text", text: text.padEnd(70042, " "), truncated: false } });
			if (lab.delay) lab.release = send;
			else send();
			return true;
		};
	});
}

export async function checkSavedFiles({ page, before, button, metrics, capture, back }) {
	const { filename, pin } = savedSpec;
	let saved = button(/Preview Field report.md.*Saved on host/);
	const brief = page.getByRole("textbox", { name: "Brief", exact: true });
	const contents = page.getByLabel("File contents", { exact: true });
	const sizes = [[351, 758], [692, 716]];
	const resize = async (width, height) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(() => document.fonts.ready.then(() => true));
		await metrics(height === 457);
	};
	const shot = name => capture((before ? "before-" : "after-") + name + "-" + page.viewportSize().width);
	const center = async locator => {
		await locator.evaluate(el => el.scrollIntoView({ block: "center" }));
		await metrics(false);
	};
	// Count only the intersection with clipping ancestors. Check hit targets
	// at the edges so a fixed footer or a hidden dialog cannot mask a failure.
	const visible = locator => locator.evaluate(el => {
		let { top, bottom, left, right } = el.getBoundingClientRect();
		top = Math.max(0, top);
		bottom = Math.min(innerHeight, bottom);
		for (let a = el.parentElement; a && a !== document.body && a.tagName !== "DIALOG"; a = a.parentElement) {
			const r = a.getBoundingClientRect();
			if (getComputedStyle(a).overflowY !== "visible") {
				top = Math.max(top, r.top);
				bottom = Math.min(bottom, r.bottom);
			}
			if (getComputedStyle(a).overflowX !== "visible") {
				left = Math.max(left, r.left);
				right = Math.min(right, r.right);
			}
		}
		const hit = (x, y) => el.contains(document.elementFromPoint(x, y));
		if (!hit((left + right) / 2, top + 3) || !hit((left + right) / 2, bottom - 3) ||
			!hit(left + 3, (top + bottom) / 2) || !hit(right - 3, (top + bottom) / 2)) throw Error("Obscured " + el.className);
		return [Math.round(right - left), Math.round(bottom - top)];
	});
	const base = process.argv.includes("--originals-base");
	const save = async row => {
		if (base) return;
		const chip = row.locator("..");
		const more = chip.getByRole("button", { name: /^File actions for/ });
		if (await more.isVisible()) {
			await more.tap();
			await chip.getByRole("button", { name: "Download " + filename }).waitFor();
			await shot("editor-file-actions");
		}
		const download = chip.getByRole("button", { name: "Download " + filename });
		assert.ok((await visible(download)).every(n => n >= 48));
		await download.tap();
		assert.deepEqual(await page.evaluate(() => window.downloadSource), { kind: "queue", projectId: "lab-0", itemId: "contrast",
			createdAt: "2026-01-01T00:00:00Z", revision: 3, attachmentId: pin, name: filename, mimeType: "text/markdown", bytes: 70042 });
		const cancel = button("Cancel download of " + filename);
		assert.ok((await visible(cancel)).every(n => n >= 48));
		await cancel.tap();
	};
	const inspect = async count => {
		const { downloads, writes, actions, laneWrites, calls } = await page.evaluate(() => {
			const { downloads, writes, actions, laneWrites } = window.editorLab;
			return { downloads, writes, actions, laneWrites, calls: window.calls };
		});
		assert.deepEqual([writes, actions, laneWrites], [[], [], []]);
		assert.ok(!calls.includes("stageSessionAttachments"));
		assert.equal(downloads.length, count);
		for (const d of downloads) assert.deepEqual(d, { projectId: "lab-0", itemId: "contrast", revision: 3,
			createdAt: "2026-01-01T00:00:00Z", attachmentId: pin, name: filename, mimeType: "text/markdown", bytes: 70042, page: 1 });
	};
	await resize(...sizes[0]);
	await button(/River Atlas/).tap();
	if (!before) await drawer(button);
	await button("Queue").tap();
	await page.locator('[data-anchor="contrast"]').tap();
	const returnTo = async (row, close = back) => {
		await close();
		assert.ok(await row.evaluate(el => el === document.activeElement));
		assert.ok((await visible(row))[1] >= 48);
	};
	const open = async () => {
		await saved.tap();
		await page.getByRole("heading", { name: "Field survey", exact: true }).waitFor();
	};
	if (!before) {
		await saved.waitFor();
		await page.evaluate(zip => {
			window.editorLab.proposal.attachments.push(zip);
			window.change();
		}, zip);
		const archive = button(/Preview comparisons.zip.*Saved on host/);
		await archive.tap();
		await button(/^Review.md/).tap();
		await page.getByRole("heading", { name: "Review notes" }).waitFor();
		await resize(...sizes[1]);
		if (!base) {
			await button("File actions").tap();
			await button("Download file · Review.md").tap();
			const source = await page.evaluate(() => {
				window.downloadReply("CANCELLED");
				return window.downloadSource;
			});
			assert.equal(source.original.kind, "queue");
			assert.equal(source.original.attachmentId, zip.path);
			assert.equal(source.original.revision, 3);
		}
		await back();
		await button(/^Review.md/).waitFor();
		await returnTo(archive);
		const calls = await page.evaluate(() => window.archiveCalls);
		assert.equal(calls.length, 2);
		assert.deepEqual(calls[0], { projectId: "lab-0", itemId: "contrast", revision: 3, createdAt: "2026-01-01T00:00:00Z",
			attachmentId: zip.path, name: zip.name, bytes: zip.bytes, mimeType: zip.mimeType, page: 1 });
		await page.evaluate(() => {
			window.editorLab.proposal.attachments.pop();
			window.change();
		});
		await archive.waitFor({ state: "hidden" });
	}
	for (const [width, height] of sizes) {
		await resize(width, height);
		await center(before ? page.locator(".hint").filter({ hasText: filename }) : saved);
		await shot("item");
		if (!before) {
			await save(saved);
			for (const [theme, size] of [["dark", 16], ["light", 16], ["light", 22]]) {
				await page.evaluate(([theme, size]) => {
					document.documentElement.dataset.theme = theme;
					window.aoWindow = { scale: size / 16, ime: false };
					window.dispatchEvent(new Event("ao-window"));
				}, [theme, size]);
				await saved.evaluate(el => el.scrollIntoView({ block: "center" }));
				assert.equal(await page.evaluate(() => getComputedStyle(document.documentElement).fontSize), size + "px");
				await capture("original-queue-" + width + "-" + theme + "-" + size);
			}
			await page.evaluate(() => {
				document.documentElement.dataset.theme = "dark";
				window.aoWindow = { scale: 1, ime: false };
				window.dispatchEvent(new Event("ao-window"));
			});
		}
		if (before) continue;
		assert.equal(await button(/Remove Field report/).count(), 0);
		await open();
		await metrics(false);
		const heading = page.locator(".file-heading");
		const header = (await heading.boundingBox()).height;
		const reader = await visible(contents);
		console.log(width, height, "header", header, "reader", reader);
		assert.ok(header <= 56 && reader[1] >= height - 56);
		assert.equal(await heading.getByRole("heading").count(), 1);
		assert.equal((await heading.textContent()).trim(), filename);
		await shot("reader");
		await button("File actions").tap();
		assert.equal(await button(/^Saved versions/).count(), 0);
		await button("File details").tap();
		await page.getByText(/Item revision 3/).waitFor();
		await back();
		await button("View source").tap();
		await page.getByText("# Field survey", { exact: true }).waitFor();
		assert.equal(await button("Expand document").count(), 0);
		await button("File actions").tap();
		await button("Show Markdown").tap();
		await contents.evaluate(el => el.scrollTop = 240);
		await metrics(false);
		assert.ok(await contents.evaluate(el => el.scrollTop > 200));
		const position = await contents.evaluate(el => el.scrollTop);
		await button("File actions").tap();
		await button("Download").tap();
		assert.deepEqual(await page.evaluate(() => window.downloadSource), {
			kind: "queue", projectId: "lab-0", itemId: "contrast", revision: 3,
			createdAt: "2026-01-01T00:00:00Z", attachmentId: pin, name: filename, mimeType: "text/markdown", bytes: 70042,
		});
		await page.evaluate(() => window.downloadReply("CANCELLED"));
		assert.equal(await contents.evaluate(el => el.scrollTop), position);
		await contents.evaluate(el => el.scrollTop = 0);
		await metrics(false);
		await returnTo(saved);
	}
	if (!before) await button("More").click();
	await button("Edit work item").tap();
	const editor = page.getByRole("dialog", { name: "Edit work item", exact: true });
	const inEditor = editor.getByRole("button", { name: /Preview Field report.md.*Saved on host/ });
	saved = inEditor;
	await brief.fill("Unsaved brief. Check both approaches to the bridge.");
	await brief.press("Control+Home");
	await brief.press("Shift+ArrowRight");
	for (const [width, height] of sizes) {
		await resize(width, height);
		await center(brief);
		const edit = await visible(brief);
		console.log(width, height, "brief", edit);
		assert.ok(edit[1] >= height * .4);
		const remove = button(/Remove Field report/);
		await center(remove);
		await shot("editor");
		if (!before) await save(saved);
		if (before) continue;
		const hit = await visible(remove);
		assert.ok(hit.every(n => n >= 48));
		console.log(width, height, "remove", hit);
		const top = () => page.getByLabel("Work item editor", { exact: true }).evaluate(el => el.scrollTop);
		const prior = await top();
		await open();
		await returnTo(saved, () => page.keyboard.press("Escape"));
		assert.ok(Math.abs(await top() - prior) <= 1);
		assert.deepEqual(await brief.evaluate(el => [el.selectionStart, el.selectionEnd, el.value]),
			[0, 1, "Unsaved brief. Check both approaches to the bridge."]);
	}
	if (!before) {
		await resize(351, 758);
		await page.evaluate(() => {
			window.aoWindow = { scale: 1.375, ime: false };
			window.dispatchEvent(new Event("ao-window"));
		});
		await saved.evaluate(el => el.scrollIntoView({ block: "center" }));
		if (!base) await button(/^File actions for Field report/).waitFor();
		await shot("editor-large");
		await save(saved);
	}
	await resize(692, 457);
	await brief.focus();
	await brief.evaluate(el => el.scrollIntoView({ block: "center" }));
	await metrics(true);
	await shot("keyboard");
	await resize(...sizes[0]);
	await editor.getByRole("button", { name: before ? "Review & approve" : "Review", exact: true }).tap();
	const review = page.getByRole("dialog", { name: "Approve this work?", exact: true });
	await review.waitFor();
	saved = review.getByRole("button", { name: /Preview Field report.md.*Saved on host/ });
	for (const [width, height] of sizes) {
		await resize(width, height);
		await center(before ? review.getByText(/Field report.md/) : saved);
		await shot("review");
		if (!before) await save(saved);
		if (before) continue;
		assert.equal(await review.getByRole("button", { name: /Remove Field report/ }).count(), 0);
		await open();
		await returnTo(saved, () => button("Close Field report.md").tap());
		assert.ok(await review.isVisible());
	}
	if (before) return;
	// The server can detect a changed file before the foreground stream
	// changes. A refresh may still return the same revision and descriptor.
	const reads = () => page.evaluate(() => window.calls.filter(op => op === "getWorkQueueItem").length);
	const prior = await reads();
	await page.evaluate(() => { window.editorLab.conflict = true; });
	await saved.tap();
	await page.getByText(/The item or saved file changed/).waitFor();
	await metrics(false);
	assert.ok(await reads() > prior);
	assert.equal(await button("Retry preview").count(), 0);
	await inspect(7);
	await returnTo(saved);
	assert.ok(await review.isVisible());
	await open();
	await contents.evaluate(el => el.scrollTop = 620);
	await page.waitForFunction(() => JSON.parse(sessionStorage.view).entries.some(([, value]) =>
		value?.item?.startsWith("line-") && value.top > 500));
	await inspect(8);
	await page.reload();
	await button("Recheck preview").waitFor();
	await inspect(0);
	assert.equal(await review.count(), 0);
	await button("Recheck preview").tap();
	await page.waitForFunction(() => document.querySelector(".queue-reader .reading")?.scrollTop > 500);
	saved = inEditor;
	await returnTo(saved);
	assert.deepEqual(await brief.evaluate(el => [el.selectionStart, el.selectionEnd]), [0, 1]);
	await button("Attach files").tap();
	const picked = button(/Preview Field report.md.*Ready/);
	await picked.tap();
	await page.getByRole("heading", { name: "Creek crossings" }).waitFor();
	await returnTo(picked);
	await open();
	await resize(320, 275);
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.4, ime: true };
		window.dispatchEvent(new Event("ao-window"));
	});
	await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
	await shot("stress");
	assert.ok((await visible(button("Close Field report.md"))).every(n => n >= 48));
	await page.evaluate(() => { window.runLab = { offline: true }; window.disconnect(); });
	await page.getByText(/Offline. Reconnect to the original host/).waitFor();
	await resize(...sizes[1]);
	await shot("offline");
	await back();
	assert.equal(await brief.inputValue(), "Unsaved brief. Check both approaches to the bridge.");
	await page.evaluate(() => { window.runLab.offline = false; window.dispatchEvent(new Event("ao-network")); });
	await button("Save draft").click({ trial: true });
	await page.evaluate(() => { window.editorLab.delay = true; });
	await saved.tap();
	await page.waitForFunction(() => !!window.editorLab.release);
	await page.evaluate(() => { window.editorLab.proposal.revision++; window.change(); });
	await page.getByText(/The item or saved file changed/).waitFor();
	await page.evaluate(() => window.editorLab.release());
	await metrics(false);
	assert.equal(await contents.count(), 0);
	await shot("changed");
	await back();
	assert.ok(await button("Save draft").isDisabled());
	assert.equal(await brief.inputValue(), "Unsaved brief. Check both approaches to the bridge.");
	await inspect(3);
}
