import { drawer } from "./screen-space.mjs";
import { pull } from "./pull.mjs";
import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { measure, settle, reach, checkJump, checkHeaderProgress } from "./screen-space.mjs";

export async function checkScreens({ page, button, capture, back, before }) {
	const sizes = [[351, 758], [692, 716]];
	const prefix = before ? "before" : "after";
	const report = {};
	const resize = async (width, height, scale = 1, hinge = null) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: height === 471 || height === 425 || height === 457 || height === 275, hinge });
		await settle(page);
	};
	const field = page.getByRole("textbox", { name: /^Message/ });
	const send = button("Queue message");
	const draft = "Keep the ford closed.";
	const record = async (name, locator, marker, windows = sizes) => {
		await locator.waitFor();
		for (const size of windows) {
			await resize(...size);
			const key = name + "-" + size.join("x");
			report[key] = await measure(name, locator, before, marker);
			if (!before && ["Chat", "Reconnecting"].includes(name)) {
				await reach(field, send, button("Attach files"));
				assert.equal(await field.inputValue(), draft);
				assert.equal(await send.isDisabled(), name === "Reconnecting");
				assert.equal(await field.getAttribute("aria-label"), "Message Codex · Survey creek crossings · river-200");
				assert.ok(await field.evaluate(el => getComputedStyle(el).fontSize === "16px" && el.selectionEnd === el.value.length));
			}
			if (size[0] === 351 || size[0] === 692) await capture(prefix + "-" + key);
		}
	};
	const rows = page.locator(".master .task-row");
	await page.waitForFunction(() => window.held.has("listProjects"));
	if (before) {
		for (const [width, height] of sizes) {
			await resize(width, height);
			await capture("before-startup-" + width);
		}
		await page.evaluate(() => window.held.get("listProjects")());
		await page.waitForFunction(() => window.held.has("getInbox"));
		await page.evaluate(() => { delete window.launchFrames; window.held.get("getInbox")(); });
	} else {
		for (const [width, height] of sizes) {
			await resize(width, height);
			await capture("startup-" + width);
			assert.equal(await page.locator(".startup img").count(), 1);
			assert.equal(await page.locator("header").count(), 0);
		}
		await page.evaluate(() => window.held.get("listProjects")());
		await rows.first().waitFor();
		await settle(page);
		await button(/^Choose view · Tasks/).waitFor();
		await page.evaluate(() => window.held.get("getInbox")());
		await page.locator('header [aria-description^="Inbox · 1 open"]').waitFor();
		await settle(page);
		const frames = await page.evaluate(() => { const result = window.launchFrames; delete window.launchFrames; return result; });
		assert.ok(frames.length > 2 && frames.every(([bar, input, wrong]) => (!bar || bar.includes("Tasks")) && !input && !wrong));
		console.log("Cold launch through held Inbox", frames.length, "frames");
	}
	await rows.first().waitFor();
	const legacy = before && await page.locator(".frame > nav").count() > 0;
	const go = async name => {
		if (!legacy) await drawer(button);
		await button(name).click();
	};
	const open = async row => {
		await row.tap();
		if (legacy) await button("Chat").click();
	};
	const pending = async () => {
		assert.match(await rows.first().innerText(), /Review tool request/);
		await button(/^Choose view/).click();
		await button("Activity · 1 unread").waitFor();
		await button("Needs you · 1").waitFor();
		await back();
	};
	if (!before) {
		await record("Tasks", rows.first(), "strong");
		await go("Inbox · 1 open in River Atlas");
	}
	await record("Inbox", rows.first(), "strong");
	if (!before) {
		await pending();
		assert.equal(await page.locator("html").getAttribute("data-theme"), "dark");
	}
	await go("Tasks");
	if (before) await record("Tasks", rows.first(), "strong");
	const task = rows.filter({ hasText: "Survey creek crossings" });
	const source = await task.getAttribute("data-anchor");
	await open(task);
	const pane = page.getByRole("region", { name: "Conversation" });
	await field.fill(draft);
	await pane.getByText("Checking the signs…").waitFor();
	await record("Chat", pane, '[data-anchor="m179"] p', [...sizes, [692, 457], [390, 810], [920, 780]]);
	if (!legacy) {
		await growReply({ page, button, field, send, pane, before, resize, capture, prefix });
		await field.fill(draft);
		await settle(page);
		await checkJump(page, pane, button, before, () => capture(prefix + "-catch-up"));
		await button("More").click();
		await button("Expand reply").click();
		await settle(page);
		await capture(prefix + "-expanded-reply");
		await back();
	}
	await resize(...sizes[0]);
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/).waitFor();
	await record("Reconnecting", pane, '[data-anchor="m179"] p', [sizes[0]]);
	assert.equal(await field.inputValue(), draft);
	assert.ok(await send.isDisabled());
	if (!before) {
		await field.focus();
		await field.evaluate(el => el.setSelectionRange(2, 6, "backward"));
		await pane.evaluate(el => { el.scrollTop -= 300; });
		await settle(page);
		await field.evaluate(el => {
			const reader = document.querySelector('[aria-label="Conversation"]');
			const anchor = [...reader.querySelectorAll("[data-anchor]")].find(node => node.getBoundingClientRect().top >= 54);
			const y = anchor.getBoundingClientRect().top;
			const send = document.querySelector('[aria-label="Queue message"]');
			const log = window.returnFrames = [];
			requestAnimationFrame(function sample() {
				if (!window.returnFrames) return;
				log.push([el === document.activeElement, el.selectionStart, el.selectionEnd, el.selectionDirection,
					anchor.isConnected && Math.abs(anchor.getBoundingClientRect().top - y) < 2,
					!!document.querySelector(".offline,.hosts,.catalog"), !send.disabled && !!document.querySelector(".connection-spinner")]);
				requestAnimationFrame(sample);
			});
			window.holdNext("listProjects");
		});
	}
	await page.evaluate(() => window.dispatchEvent(new Event("ao-network")));
	if (!before) {
		await page.waitForFunction(() => window.held.has("listProjects"));
		await field.press("Control+Enter");
		assert.ok(await send.isDisabled());
		await page.evaluate(() => window.holdNext("getSessionConversation"));
		await page.evaluate(() => window.held.get("listProjects")());
		await page.waitForFunction(() => window.held.has("getSessionConversation"));
		await checkHeaderProgress(page, "Last known messages");
		await settle(page);
		assert.ok(await send.isDisabled());
		await page.evaluate(() => window.held.get("getSessionConversation")());
	}
	await send.click({ trial: true });
	if (!before) {
		await settle(page);
		const frames = await page.evaluate(() => { const result = window.returnFrames; delete window.returnFrames; return result; });
		assert.equal(await page.evaluate(() => sessionStorage.sent), undefined);
		assert.ok(frames.length > 2);
		for (const frame of frames) assert.deepEqual(frame, [true, 2, 6, "backward", true, false, false]);
		console.log("Chat return through settled connection", frames.length, "frames");
		await pane.evaluate(el => { el.scrollTop = el.scrollHeight; });
		await field.press("End");
	}
	await resize(320, 275, 1.4);
	await capture(prefix + "-keyboard");
	if (!before) {
		await stress({ page, button, back, field, send, pane, draft, resize, capture });
		await replyReflow({ page, button, field, pane, resize });
		await field.fill(draft);
	}
	await resize(...sizes[1]);
	if (!before) {
		await continuity({ page, button, field, draft, send, resize, capture });
		await back();
		const reportDialog = page.getByRole("dialog", { name: /Field report.md/ });
		await reportDialog.getByText(/Revision 2 · Northern track/).waitFor();
		await reportDialog.getByText(/A newer saved version is available/).waitFor();
		await back();
		await pane.waitFor();
		await back();
		await task.waitFor();
		assert.ok(source && await task.getAttribute("data-anchor") === source);
		assert.ok(await task.evaluate(el => el === document.activeElement));
	} else await go("Tasks");
	await open(rows.filter({ hasText: "Fix route export" }));
	await pane.getByText("Is the detour marked?").waitFor();
	await record("Completed", pane, '[data-anchor="m178"] p');
	if (!legacy) await checkJump(page, pane, button, before, () => capture(prefix + "-read-only"));
	assert.equal(await field.count(), 0);
	if (!before) {
		await page.evaluate(() => { window.completedSteps = true; window.burstEvents(); });
		const group = button(/^4 steps/);
		await group.tap();
		await button(/Read notes.md/).tap();
		await button(/65,703 bytes on host/).tap();
		for (const size of sizes) {
			await resize(...size);
			await pane.locator(".step-body pre").last().evaluate(el => el.scrollIntoView({ block: "center" }));
			await settle(page);
			await reach(group);
			assert.ok(Math.abs((await group.boundingBox()).y - (await pane.boundingBox()).y) < 1);
			await capture("completed-steps-" + size[0]);
		}
		await group.tap();
		await reach(group);
		assert.ok(await group.evaluate(el => el === document.activeElement));
		await go("Inbox · 1 open in River Atlas");
		await rows.first().waitFor();
		await pending();
		await button(/^Choose view/).click();
		await button("Activity · 1 unread").click();
		const mark = button(/^Mark as read · Add elevation profiles/);
		await reach(button("Mark all as read"), mark);
		await mark.press("Space");
		await button(/^Choose view · Activity · 0 unread/).waitFor();
		assert.equal(await button("Mark all as read").count(), 0);
		await button(/^Choose view/).click();
		await button("Needs you · 1").click();
		await rows.filter({ hasText: "Review tool request" }).waitFor();
	}

	await page.evaluate(() => {
		const { lanes, items, proposal } = window.editorLab;
		lanes.push({ ...lanes[0], id: "lane-3", name: "Field", position: 3 });
		items.splice(4);
		for (const item of items) delete item.dependencies;
		for (const item of items.slice(1)) Object.assign(item, { laneId: "lane-3", draft: true });
		proposal.prompt = "Check each crossing against the field notes.\n\n" + "Mark the safest route after rain. ".repeat(300);
	});
	await go("Queue");
	const item = page.locator('.queue-row[data-anchor="crossings"]');
	await record("Queue", item, "strong");
	const lanes = page.locator(".queue-lane");
	if (!before) {
		assert.equal(await lanes.count(), 2);
		assert.equal(await lanes.last().locator(".queue-row").count(), 3);
		const first = await item.boundingBox();
		const second = await lanes.last().locator(".queue-row").first().boundingBox();
		assert.ok(first.width === 654 && second.width === 654 && second.x === first.x && second.y > first.y);
		await reach(item, lanes.last().locator(".queue-row").first());
		await resize(920, 716);
		const wide = await item.boundingBox();
		const adjacent = await lanes.last().locator(".queue-row").first().boundingBox();
		assert.ok(wide.width >= 416 && adjacent.width >= 416 && adjacent.x === wide.x + wide.width + 18 && adjacent.y === wide.y);
		const empty = button("2 empty lanes");
		await empty.tap();
		assert.equal(await empty.getAttribute("aria-expanded"), "true");
		await reach(empty, button("Research lane options"), button("Design lane options"));
		await empty.tap();
		assert.equal(await empty.getAttribute("aria-expanded"), "false");
		await reach(item, lanes.last().locator(".queue-row").first());
		await resize(692, 716);
		assert.equal(await page.getByRole("region", { name: "Lane overview" }).count(), 0);
		assert.equal(await page.locator(".dual").count(), 0);
	}
	await page.evaluate(() => window.editorLab.items.shift());
	await pull(page, "queue");
	await item.waitFor({ state: "detached" });
	const proposal = page.locator('.queue-row[data-anchor="contrast"]');
	await record("Single", proposal, "strong");
	if (!before) {
		assert.equal(await lanes.count(), 1);
		for (const [width, height] of sizes) assert.ok(report["Single-" + width + "x" + height].width >= width - 40);
	}
	await proposal.click();
	await record("Brief", page.locator('[data-anchor="brief"]'), legacy ? undefined : "p");
	if (!legacy) await button("More").click();
	await button("Edit work item").click();
	const brief = page.getByRole("textbox", { name: "Brief", exact: true });
	await brief.waitFor();
	assert.match(await brief.inputValue(), /^Check each crossing/);
	await record("Editor", brief);
	if (!before) {
		assert.equal(await page.locator(".brief-files .file-chip").count(), 1);
		assert.equal(await page.evaluate(() => sessionStorage.sent), "1");
		await brief.press("Control+End");
		await brief.press("!");
		assert.ok((await brief.inputValue()).endsWith("!"));
		assert.ok(await brief.evaluate(el => el.scrollTop > 0));
		assert.deepEqual(await page.evaluate(() => [window.editorLab.writes, window.editorLab.actions]), [[], []]);
	}
	if (process.env.AO_CAPTURE) await writeFile(join(process.env.AO_CAPTURE, prefix + "-screens.json"), JSON.stringify(report, null, 2));
}

async function stress({ page, button, back, field, send, pane, draft, resize, capture }) {
	await reach(field, send, button("Attach files"));
	await field.press("End");
	await field.press("!");
	assert.equal(await field.inputValue(), draft + "!");
	await field.press("Backspace");
	await resize(320, 680, 1.4);
	await page.emulateMedia({ reducedMotion: "reduce" });
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await back();
	assert.equal(await page.locator("html").getAttribute("data-theme"), "light");
	const table = pane.locator(".table-scroll");
	await table.scrollIntoViewIfNeeded();
	const cell = table.getByText("9f8b45fa12345678");
	assert.ok(await cell.evaluate(el => {
		const range = new Range();
		range.selectNodeContents(el);
		return range.getClientRects().length === 1 && parseFloat(getComputedStyle(el).fontSize) >= 22;
	}));
	await table.hover();
	await settle(page);
	const readingPosition = () => pane.evaluate(el => [el.scrollLeft, el.scrollTop]);
	const position = await readingPosition();
	assert.equal(position[0], 0);
	assert.equal(await table.evaluate(el => el.scrollLeft), 0);
	await page.mouse.wheel(await table.evaluate(el => el.scrollWidth), 0);
	await page.waitForFunction(el => el.scrollLeft > 0 && el.scrollLeft + el.clientWidth >= el.scrollWidth - 1,
		await table.elementHandle());
	await settle(page);
	assert.deepEqual(await readingPosition(), position);
	await capture("large-light-table");
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Dark").check();
	await back();
	await field.focus();
	for (const vertical of [true, false]) {
		await resize(920, 780, 1, { vertical, start: 350, end: 380 });
		await reach(field, send, button("Attach files"), button("More"));
		await field.press("Control+End");
		await field.press("x");
		assert.equal(await field.inputValue(), draft + "x");
		await field.press("Backspace");
		await pane.evaluate(el => el.scrollTop = 0);
		await button("Jump to latest").click();
		await pane.getByText("Checking the signs…").waitFor();
		assert.ok(await pane.evaluate(el => el.scrollTop > 0 && el.scrollWidth <= el.clientWidth));
	}
}

async function continuity({ page, button, field, draft, send, resize, capture }) {
	const selected = () => field.evaluate(el => [el.value, el.selectionStart, el.selectionEnd]);
	await button("Read the field report").tap();
	const companion = page.locator(".companion");
	await companion.getByText(/Revision 3 · Northern track/).waitFor();
	await button("File actions").click();
	await button(/^Saved versions/).click();
	await button(/^Version 2 /).click();
	await companion.getByText(/Revision 2 · Northern track/).waitFor();
	await field.focus();
	await field.press("Control+Home");
	for (let i = 0; i < 5; i++) await field.press("ArrowRight");
	for (let i = 0; i < 3; i++) await field.press("Shift+ArrowRight");
	await capture("report-and-reply");
	await page.waitForFunction(() => window.savedRange?.[0] === 5 && window.savedRange[1] === 8);
	await page.evaluate(() => { sessionStorage.offline = "1"; window.disconnect(); });
	await page.getByText("Offline · Drafts only", { exact: true }).waitFor();
	await resize(351, 758);
	await button("Back to evidence").waitFor();
	assert.deepEqual(await selected(), [draft, 5, 8]);
	await field.press("Control+Enter");
	assert.ok(await send.isDisabled());
	await page.reload();
	await button("Reconnect").waitFor();
	assert.equal(await page.evaluate(() => window.calls?.length ?? 0), 0);
	await page.evaluate(() => { delete sessionStorage.offline; window.dispatchEvent(new Event("ao-network")); });
	await send.click({ trial: true });
	assert.deepEqual(await selected(), [draft, 5, 8]);
	assert.equal(await page.evaluate(() => sessionStorage.sent), undefined);
	await send.tap();
	await button("Show 1 queued message · " + draft).waitFor();
	await button("Steer").waitFor();
	assert.equal(await page.locator('[data-anchor="queued"]').count(), 0);
	assert.equal(await page.evaluate(() => sessionStorage.sent), "1");
	await page.waitForFunction(() => document.querySelector(".reply textarea")?.value === "");
	assert.deepEqual(await page.evaluate(() => window.chatWrites.map(({ op, args }) => [op, args.sessionId, args.text])),
		[["sendSessionConversationMessage", "river-200", draft]]);
}

// Chromium exposes the actual caret rectangle inside the native textarea.
// Read it before any key, selection change or Playwright action can reveal it.
async function replyReflow({ page, button, field, pane, resize }) {
	const text = "Leave the old route open until Parks confirms the detour.\nPlease send a photo before you reopen it.";
	const latest = button("Jump to latest");
	const gap = () => pane.evaluate(el => el.scrollHeight - el.clientHeight - el.scrollTop);
	const anchor = () => pane.evaluate(el => {
		const top = el.getBoundingClientRect().top;
		const row = [...el.querySelectorAll("[data-anchor]")].find(r => r.getBoundingClientRect().bottom > top);
		return [row.dataset.anchor, Math.round(row.getBoundingClientRect().top - top)];
	});
	const inner = [692, 457], cover = [351, 425], closed = [351, 758];
	for (const history of [false, true]) {
		await resize(...inner);
		if (history) {
			await pane.evaluate(el => { el.scrollTop = 240; });
			await latest.waitFor();
			await settle(page);
		}
		const position = history && await anchor();
		const checkReading = async () => {
			assert.equal(await latest.isVisible(), history);
			if (history) assert.deepEqual(await anchor(), position);
			else assert.ok(await gap() < 2, "Lost the live edge");
		};
		for (const [start, end] of [[text.length, text.length], [41, 41], [13, 91]]) {
			await field.fill(text);
			if (start !== text.length) await field.evaluate((el, [a, b]) => el.setSelectionRange(a, b, "backward"), [start, end]);
			const direction = await field.evaluate(el => el.selectionDirection);
			if (start !== end) assert.equal(direction, "backward");
			for (const size of [cover, closed, cover, inner, [320, 275, 1.4], cover]) {
				await resize(...size);
				const state = await field.evaluate(el => {
					const index = el.selectionDirection === "backward" ? el.selectionStart : el.selectionEnd;
					const caret = el.createValueRange(index, index).getBoundingClientRect();
					const y = caret.top - el.getBoundingClientRect().top - el.clientTop;
					return { selection: [el === document.activeElement, el.value, el.selectionStart, el.selectionEnd, el.selectionDirection],
						y, bottom: y + caret.height, height: el.clientHeight, scroll: el.scrollTop };
				});
				assert.deepEqual(state.selection, [true, text, start, end, direction]);
				assert.ok(state.bottom > state.y && state.y >= -1 && state.bottom <= state.height + 1,
					JSON.stringify({ size, ...state }));
				await reach(field, button("Attach files"), button("Queue message"));
				if (size[0] === 320) assert.ok((await pane.boundingBox()).height >= 100);
				if (history) await reach(latest);
				await checkReading();
			}
			await page.keyboard.type("!");
			assert.equal(await field.inputValue(), text.slice(0, start) + "!" + text.slice(end));
			await settle(page);
			await checkReading();
			await resize(...inner);
		}
		await resize(...closed);
		await field.fill(text);
		await page.keyboard.press("Enter");
		await settle(page);
		await checkReading();
		await resize(...cover);
		await checkReading();
		await page.evaluate(() => { window.burst(); window.burstEvents(); });
		await pane.getByText(history ? /98 99 0 1/ : /97 98 99/).waitFor();
		await settle(page);
		await checkReading();
	}
	await latest.click();
	await settle(page);
	assert.ok(await gap() < 2 && !await latest.isVisible());
	assert.deepEqual(await page.evaluate(() => window.chatWrites), []);
}

// Read the native line boxes before any action can scroll the caret into view.
async function growReply({ page, button, field, send, pane, before, resize, capture, prefix }) {
	const check = async (lines, height) => {
		await settle(page);
		const state = await field.evaluate(el => {
			const box = el.getBoundingClientRect();
			const rects = el.createValueRange(0, el.value.length).getClientRects();
			const caret = el.createValueRange(el.selectionEnd, el.selectionEnd).getBoundingClientRect();
			const visible = r => r.top >= box.top && r.bottom <= box.bottom && r.height > 0;
			return { height: box.height, width: box.width, scroll: el.scrollTop, overflow: el.scrollHeight - el.clientHeight,
				lines: new Set([...rects].filter(visible).map(r => r.top)).size,
				caret: document.activeElement === el && el.selectionEnd === el.value.length && visible(caret) };
		});
		console.log("Reply", JSON.stringify({ window: page.viewportSize(), ...state }));
		if (before) return;
		await reach(field, button("Attach files"), send);
		assert.ok(state.caret);
		assert.equal(state.height, height);
		assert.equal(state.lines, lines);
		assert.equal(state.scroll, 0);
		assert.equal(state.overflow, 0);
		assert.ok(state.width >= 230);
		assert.ok(await pane.evaluate(el => el.scrollHeight - el.clientHeight - el.scrollTop < 2));
	};
	await resize(351, 471);
	await field.tap();
	await page.keyboard.press("Control+a");
	await page.keyboard.press("Backspace");
	await settle(page);
	if (!before) {
		assert.ok(await send.isDisabled());
		await reach(field, button("Attach files"), send);
		assert.equal((await page.locator(".reply").boundingBox()).height, 60);
		assert.deepEqual(await field.evaluate(el => {
			const line = el.closest(".reply-line");
			const field = getComputedStyle(el);
			const stroke = getComputedStyle(line, "::after");
			return {
				focused: el.matches(":focus-visible"), outline: field.outlineStyle,
				fieldShadow: field.boxShadow, lineShadow: getComputedStyle(line).boxShadow,
				width: stroke.borderWidth, style: stroke.borderStyle, matchesCaret: stroke.borderColor === field.caretColor,
			};
		}), { focused: true, outline: "none", fieldShadow: "none", lineShadow: "none", width: "1px", style: "solid", matchesCaret: true });
	}
	await capture(prefix + "-empty");
	await page.keyboard.type("Check the crossing.");
	await check(1, 48);
	await page.keyboard.type(" Keep the ford closed until the water level drops.");
	await check(3, 96);
	await resize(351, 425);
	await check(3, 96);
	await page.keyboard.press("Enter");
	await page.keyboard.type("Send a photo.");
	await check(4, 120);
	await capture(prefix + "-reply");
	await resize(351, 758);
	await check(4, 120);
	await resize(351, 425);
	await check(4, 120);
	// Copy and paste through Chromium's clipboard in this isolated context.
	const draft = await field.inputValue();
	await page.keyboard.press("Control+a");
	await page.keyboard.press("Control+c");
	await page.keyboard.press("Control+End");
	await page.keyboard.press("Control+v");
	await settle(page);
	assert.equal(await field.inputValue(), draft + draft);
	if (!before) {
		assert.ok(await field.evaluate(el => el.offsetHeight === 120 && el.scrollTop > 0 &&
			el.createValueRange(el.selectionEnd, el.selectionEnd).getBoundingClientRect().bottom <= el.getBoundingClientRect().bottom));
	}
	await page.keyboard.press("Control+a");
	await page.keyboard.press("Backspace");
	await page.keyboard.type("Check the ford.");
	await check(1, 48);
}
