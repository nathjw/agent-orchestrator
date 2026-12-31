import assert from "node:assert/strict";
import { settle } from "./screen-space.mjs";

// Only the bridge can supply a preview, including when replaying a cold page.
export function imageHost(before) {
	const files = (n, opening = false) => Array.from({ length: n }, (_, i) => ({
		name: opening ? "attachment-" + (i + 1) + (i ? ".png" : ".html") : ["Draft.png", "Review.png", "Confirm.png"][i] ?? "Photo " + i + ".png",
		mimeType: opening && !i ? "text/html" : "image/png", bytes: 11004 + i, opening,
		token: opening && !i ? undefined : (n * 100 + i).toString().padStart(64, "0"),
		identity: "attachment-" + (n * 100 + i).toString().padStart(64, "0") + ".png",
		projectId: "lab-0", createdAt: "2026-11-01T08:00:00Z",
	}));
	const m = (sequence, text, promptFiles, opening) => ({
		id: "img" + sequence, sequence, kind: "message", role: promptFiles ? "user" : "assistant",
		origin: opening ? "automation" : promptFiles ? "human" : "provider",
		createdAt: "2026-11-01T08:00:00Z", revision: 0,
		text: before && opening ? text + "\n\nAttached files (read these files in the workspace for context):\n" +
			promptFiles.map(f => "- .ao/attachments/" + f.name).join("\n") : text,
		promptFiles: before ? undefined : promptFiles,
		content: before && !opening ? promptFiles?.map(({ name, mimeType }, i) => ({
			name, type: "file", mimeType, uri: ".ao/attachments/attachment-" + String(i).repeat(32) + ".png",
		})) : undefined,
	});
	const context = "Keep the writing area clear on both displays and preserve drafts while settings are open. Use the attached examples for the screen layout.";
	const source = { kind: "conversation_message", id: "img4" };
	const presentation = { version: 1, direction: "incoming", source, text: { ...source, field: "text" },
		metadata: { version: 1, sourceKind: "queue_notice", intent: "task_start_request", emitter: { kind: "daemon" },
			workflow: { state: "start_requested", title: "Review the new task screen" } },
		delivery: { state: "processed", evidence: "provider_input_receipt", processedAt: "2026-11-01T08:00:01Z" } };
	const [brief, left, right, notes] = files(4);
	const markdown = "# Screen layout\n\nKeep the writing area clear.";
	Object.assign(brief, { name: "Brief.md", mimeType: "text/markdown", bytes: markdown.length });
	Object.assign(notes, { name: "Notes.txt", mimeType: "text/plain" });
	left.name = right.name = "Screen.png";
	const mixed = (sequence, promptFiles, content) => ({
		...m(sequence, "Check the brief first, then compare the two screens with the notes.", promptFiles),
		promptFiles: promptFiles.map(file => ({ ...file, opening: true })), content,
	});
	const documents = [brief, notes].map(({ name, mimeType }) => ({ type: "file", name, mimeType }));
	const messages = [
		m(1, "Check the initial screen.", files(1)),
		m(2, "Review all examples.", files(60)),
		m(3, "Earlier notes\n\n".repeat(24)),
		{ ...m(4, context, files(5, true), true), revision: 1, presentation },
		m(5, "I’ll check the branch and mobile guidance, then inspect the offline comparisons at both display sizes."),
		m(6, "I’ll keep this change in the Android client and use synthetic drafts and screenshots."),
		m(7, "Further notes\n\n".repeat(20)),
		m(8, "• Remove the separate Manage lanes screen.  \n• Add Add lane to the Work queue menu.  \n• Keep editing and other lane actions in each lane’s menu.\n\nI’ll wait for the remaining feedback."),
		m(9, "Task and work item confirmation screens  \n• Use icons to make each confirmation visually appealing and easy to read.", files(3)),
		m(10, "I’ll wait for the rest of your feedback."),
		m(11, "Later notes\n\n".repeat(22) + "I checked the new task list and the reviewer settings on both displays."),
		mixed(12, [brief, left, right, notes]),
		m(13, "I’ll check the cover and unfolded views against the same brief."),
		mixed(14, [{ ...left, ordinal: 2 }, { ...right, ordinal: 4 }], documents),
		mixed(15, [brief, left, { ...right, token: undefined }, notes]),
		mixed(16, [brief, { ...left, bytes: 52428799 }], [documents[1]]),
		m(17, "End notes\n\n".repeat(24)),
	];
	window.imageReads = [];
	window.imageReply = (op, args) => {
		if (op === "getSessionConversation") return { sessionId: args.sessionId, conversationId: "gallery", mode: "chat",
			oldestSequence: 1, latestSequence: messages.length, controller: "ready", turns: [], activities: [], messages };
		if (op !== "downloadConversationImage") return;
		const file = messages[args.sequence - 1].promptFiles.find(f => f.token === args.token);
		if (args.sessionId !== "river-200" || !file || args.identity !== file.identity || args.name !== file.name || args.path) throw Error("Wrong image");
		const src = "https://appassets.androidplatform.net/preview/" + crypto.randomUUID();
		window.imageReads.push({ ...args, src });
		if (file.name === "Brief.md" && !args.thumbnail)
			return { kind: "text", text: markdown, size: markdown.length, offset: 0, next: markdown.length, truncated: false };
		if (args.sequence === 15 && args.thumbnail) return { kind: "image", src: "" };
		return { kind: "image", pages: 1, src, frameOnly: false };
	};
}

export async function checkImages({ page, button, back, capture, before }) {
	await page.emulateMedia({ reducedMotion: "reduce" });
	await button(/River Atlas/).click();
	await button(/Survey creek/).click();
	const pane = page.getByRole("region", { name: "Conversation" });
	const editor = page.getByRole("textbox", { name: /^Message / });
	await pane.locator("[data-anchor=img9]").waitFor();
	const reads = () => page.evaluate(() => window.imageReads);
	const used = new Set();
	await page.route("https://appassets.androidplatform.net/preview/**", async route => {
		const url = route.request().url();
		assert(!used.has(url));
		used.add(url);
		const data = await page.evaluate(src => {
			const entry = window.imageReads.find(r => r.src === src);
			const canvas = document.createElement("canvas");
			canvas.width = entry.thumbnail ? 160 : 780;
			canvas.height = canvas.width * 1.4;
			const ctx = canvas.getContext("2d");
			ctx.scale(canvas.width / 320, canvas.width / 320);
			ctx.fillStyle = "#1f2125";
			ctx.fillRect(0, 0, 320, 450);
			ctx.fillStyle = "#dee9f6";
			ctx.font = "14px system-ui";
			for (const [i, text] of ["Codex", "Approval policy", "Implementation", "Review", entry.name].entries()) {
				ctx.fillText(text, 46, 30 + i * 48);
				ctx.fillText("›", 296, 30 + i * 48);
				ctx.strokeStyle = "#34373d";
				ctx.strokeRect(0, i * 48, 320, 48);
				ctx.fillStyle = "#a2c3ed";
				ctx.fillRect(18, 21 + i * 48, 11, 11);
			}
			return canvas.toDataURL().split(",")[1];
		}, url);
		await route.fulfill({ contentType: "image/png", body: Buffer.from(data, "base64"), headers: { "Cache-Control": "no-store" } });
	});
	await editor.fill("Keep this draft");
	await editor.blur();
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await page.setViewportSize({ width, height });
		for (const [kind, id] of [["sent", 9], ["work", 4]]) {
			const row = pane.locator("[data-anchor=img" + id + "]");
			if (before && id === 9) await row.locator("details").evaluate(el => el.open = true);
			await settle(page);
			await pane.locator("[data-anchor=img" + (id === 9 ? 8 : id) + "]").evaluate(el => el.scrollIntoView());
			await settle(page);
			const tiles = row.locator(".prompt-tile");
			if (!before) {
				assert.equal(await tiles.count(), id === 9 ? 3 : 4);
				if (id === 4 && !process.argv.includes("--originals-base")) {
					const card = row.getByRole("article", { name: "From Orchestrator daemon · Processed" });
					assert.equal(await card.locator(".prompt-tile").count(), 4);
					assert.ok(await card.getByText("Review the new task screen").isVisible());
				}
				await tiles.last().locator("img").waitFor();
				await tiles.evaluateAll(nodes => Promise.all(nodes.map(n => n.querySelector("img").decode())));
				assert.ok(await tiles.evaluateAll(nodes => nodes.every(n => n.clientWidth >= 48 && n.clientHeight >= 48)));
				assert.ok(await pane.evaluate(el => el.scrollWidth <= el.clientWidth));
				assert.doesNotMatch(await row.innerText(), /\.ao\/|Saved on host/);
			}
			const tag = "images-" + kind + "-" + width;
			await capture(tag + (before ? "-before" : "-after"));
			if (before) continue;
			const anchor = () => row.evaluate(el => Math.round(el.getBoundingClientRect().top));
			const top = await anchor();
			const count = (await reads()).filter(r => !r.thumbnail).length;
			const name = id === 9 ? "Review.png" : "attachment-3.png";
			const tap = row.getByRole("button", { name: "Open " + name + " · " + (id === 9 ? "2 of 3" : "3 of 5") });
			const summary = row.locator(".prompt-files > summary");
			await summary.focus();
			await page.keyboard.press("Tab");
			if (id === 4) {
				assert.ok(await row.locator(".prompt-file summary").evaluate(el => el === document.activeElement));
				await page.keyboard.press("Tab");
			}
			assert.ok(await tiles.first().evaluate(el => el === document.activeElement));
			await tap.tap();
			await button("Expand image").waitFor();
			await page.locator(".page-image").evaluate(el => el.decode());
			assert.equal(await page.locator(".page-image").evaluate(el => el.naturalWidth), 780);
			const originals = (await reads()).filter(r => !r.thumbnail);
			assert.equal(originals.length, count + 1);
			assert.equal(originals.at(-1).name, name);
			assert.equal(originals.at(-1).sequence, id);
			await capture(tag + "-preview");
			await button("Expand image").tap();
			await button("Exit full screen").waitFor();
			if (id === 9) await capture(tag + "-expanded");
			if (id === 9) {
				await page.setViewportSize(width === 351 ? { width: 692, height: 716 } : { width: 351, height: 758 });
				await settle(page);
				await button("Exit full screen").waitFor();
				await page.setViewportSize({ width, height });
				await settle(page);
				assert.equal((await reads()).filter(r => !r.thumbnail).length, count + 1);
			}
			await back();
			await button("Expand image").waitFor();
			await back();
			await tap.waitFor();
			await settle(page);
			assert.ok(Math.abs(await anchor() - top) <= 1, "Transcript moved: " + [top, await anchor()]);
			assert.equal(await editor.inputValue(), "Keep this draft");
			assert.equal(await row.locator("details[open]").count(), 1);
			assert.ok(await tap.evaluate(el => document.activeElement === el), "Return focus to image");
			await summary.click();
			await settle(page);
			assert.equal(await row.locator("details[open]").count(), 0);
			await summary.click();
		}
	}
	if (!before) assert.ok((await reads()).every(r => r.sequence === 4 || r.sequence === 9));
	await editor.fill("");
	await editor.blur();
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await page.setViewportSize({ width, height });
		for (const [theme, size] of [["dark", 16], ["light", 16], ["light", 22]]) {
			await page.evaluate(([theme, size]) => {
				document.documentElement.dataset.theme = theme;
				window.aoWindow = { scale: size / 16, ime: false };
				window.dispatchEvent(new Event("ao-window"));
			}, [theme, size]);
			// Let the transcript restore its anchor after a fold or text
			// resize before scrolling the next lazy gallery into view.
			await settle(page);
			assert.equal(await page.locator("html").getAttribute("data-density"), "compact");
			for (const [id, names, groups] of [
				[12, ["Brief.md", "Screen.png", "Screen.png", "Notes.txt"], [2]],
				[14, ["Brief.md", "Screen.png", "Notes.txt", "Screen.png"], [1, 1]],
				[15, ["Brief.md", "Screen.png", "Screen.png", "Notes.txt"], [1]],
				[16, ["Brief.md", "Screen.png", "Notes.txt"], [1]],
			]) {
				if (id !== 12 && theme !== "dark") continue;
				const row = pane.locator("[data-anchor=img" + id + "]");
				await row.evaluate(el => el.scrollIntoView({ block: "center" }));
				await settle(page);
				const tiles = row.locator(".prompt-tile");
				if (id === 16) assert.ok(!(await reads()).some(r => r.sequence === 16 && r.thumbnail));
				else if (id === 15) await row.getByRole("button", { name: /2 of 4 · Thumbnail unavailable/ }).waitFor();
				else {
					await tiles.last().locator("img").waitFor();
					await tiles.evaluateAll(nodes => Promise.all(nodes.map(n => n.querySelector("img").decode())));
				}
				const scenario = { 12: "mixed", 14: "alternating", 15: "unavailable", 16: "legacy" }[id];
				await capture(scenario + "-" + width + "-" + theme + "-" + size + (before ? "-before" : "-after"));
				if (before) continue;
				const set = row.locator(".prompt-set");
				assert.ok(await set.evaluate(el => el.scrollWidth <= el.clientWidth));
				if (id === 12) assert.ok(await set.evaluate(el => el.scrollHeight <= el.clientHeight), "Mixed files fit the bounded gallery");
				assert.deepEqual(await set.locator(".prompt-gallery").evaluateAll(nodes => nodes.map(n => n.childElementCount)), groups);
				const items = set.locator(".prompt-file summary, .prompt-tile, :scope > small");
				assert.deepEqual(await items.locator("bdi").allTextContents(), names.map((name, i) =>
					name === "Screen.png" && !(id === 15 && i === 2) ? "#" + (i + 1) : name));
				const tree = await set.ariaSnapshot();
				assert.deepEqual(tree.match(/\d+ of \d+/g), names.map((_, i) => i + 1 + " of " + names.length), tree);
				const boxes = await items.evaluateAll(nodes => nodes.map(n => {
					const { x, y, width, height } = n.getBoundingClientRect();
					return { x, y, width, height, control: !n.matches("small") };
				}));
				for (const [i, rect] of boxes.entries()) {
					if (rect.control) assert.ok(rect.width >= 48 && rect.height >= 48);
					if (i) assert.ok(rect.y > boxes[i - 1].y || rect.y === boxes[i - 1].y && rect.x > boxes[i - 1].x);
					assert.ok((await items.nth(i).innerText()).includes("#" + (i + 1)));
				}
				if (id === 12) {
					const base = process.argv.includes("--originals-base");
					const shot = async name => {
						await settle(page);
						assert.equal(await page.evaluate(() => getComputedStyle(document.documentElement).fontSize), size + "px");
						await capture("original-" + name + "-" + width + "-" + theme + "-" + size);
					};
					const download = async (name, index) => {
						const save = button("Download " + name);
						const box = await save.boundingBox();
						assert.ok(box.width >= 48 && box.height >= 48);
						await save.tap();
						const pin = await page.evaluate(() => window.downloadSource);
						assert.equal(pin.kind, "prompt");
						assert.equal(pin.sequence, 12);
						assert.equal(pin.token, String(400 + index).padStart(64, "0"));
						await page.evaluate(() => window.downloadReply("CANCELLED"));
					};
					const file = row.locator(".prompt-file summary").first();
					await file.tap();
					await shot("document");
					if (!base) {
						await row.getByRole("button", { name: "Open Brief.md · 1 of 4" }).tap();
						await page.getByRole("heading", { name: "Screen layout" }).waitFor();
						await shot("markdown");
						await back();
						await download("Brief.md", 0);
					}
					await file.tap();
					await tiles.first().tap();
					await button("Expand image").waitFor();
					await page.locator(".page-image").evaluate(el => el.decode());
					await button("File actions").tap();
					await button("File information").waitFor();
					await shot("menu");
					if (base) await back();
					else await download("Screen.png", 1);
					await button("Expand image").tap();
					await button("Exit full screen").waitFor();
					const zoom = button("Zoom image");
					await zoom.press("+");
					await zoom.press("ArrowRight");
					const transform = () => page.locator(".image-stage img").evaluate(el => el.style.transform);
					const initial = await transform();
					assert.match(initial, /scale\(1.5\)/);
					if (!base) await page.locator(".media.image").getByRole("button", { name: "File actions" }).tap();
					await shot("full");
					if (!base) {
						await page.locator("dialog.files.anchored").waitFor();
						await download("Screen.png", 1);
						await button("Exit full screen").waitFor();
						assert.equal(await transform(), initial);
						if (width === 351 && theme === "dark") {
							await page.setViewportSize({ width: 692, height: 716 });
							await settle(page);
							await page.setViewportSize({ width, height });
							await settle(page);
							assert.match(await transform(), /scale\(1.5\)/);
						}
					}
					await back();
					await back();
					await settle(page);
				}
				if (theme !== "dark") continue;
				for (const [i, tile] of (await tiles.all()).entries()) {
					await tile.tap();
					await button("Expand image").waitFor();
					const original = (await reads()).filter(r => !r.thumbnail).at(-1);
					assert.equal(original.token, String(401 + i).padStart(64, "0"));
					assert.equal(original.sequence, id);
					await back();
					await settle(page);
					assert.ok(await tile.evaluate(el => document.activeElement === el));
				}
			}
		}
	}
	if (before) return;
	await page.evaluate(() => {
		document.documentElement.dataset.theme = "light";
		document.documentElement.style.fontSize = "22px";
	});
	await page.setViewportSize({ width: 351, height: 758 });
	await settle(page);
	assert.ok(await pane.evaluate(el => el.scrollWidth <= el.clientWidth));
	await pane.locator("[data-anchor=img2]").evaluate(el => el.scrollIntoView());
	await settle(page);
	assert.ok((await reads()).filter(r => r.sequence === 2).length < 24);
	assert.ok(await pane.locator("[data-anchor=img2] .prompt-set").evaluate(el => el.scrollHeight > el.clientHeight));
	console.log("Prompt image visibility, identity, full-screen Back, anchors and draft passed");
}
