import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { measure, settle } from "./screen-space.mjs";

export async function checkScreens({ page, button, capture, back, before }) {
	const sizes = [[351, 758], [692, 716]];
	const prefix = before ? "before" : "after";
	const report = {};
	const resize = async (width, height, scale = 1, hinge = null) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: height === 425 || height === 457 || height === 275, hinge });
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
	await rows.first().waitFor();
	const legacy = before && await page.locator(".frame > nav").count() > 0;
	const go = async name => {
		if (!legacy) await button("Menu").click();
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
	await record("Inbox", rows.first(), "strong");
	if (!before) {
		await pending();
		assert.equal(await page.locator("html").getAttribute("data-theme"), "dark");
	}
	await go("Tasks");
	await record("Tasks", rows.first(), "strong");
	const task = rows.filter({ hasText: "Survey creek crossings" });
	const source = await task.getAttribute("data-anchor");
	await open(task);
	const pane = page.getByRole("region", { name: "Conversation" });
	await field.fill(draft);
	await pane.getByText("Checking the signs…").waitFor();
	await record("Chat", pane, '[data-anchor="m179"] p', [...sizes, [692, 457], [390, 810], [920, 780]]);
	await resize(...sizes[0]);
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(/Last known data/).waitFor();
	await record("Reconnecting", pane, '[data-anchor="m179"] p', [sizes[0]]);
	assert.equal(await field.inputValue(), draft);
	assert.ok(await send.isDisabled());
	await page.evaluate(() => window.dispatchEvent(new Event("ao-network")));
	await send.click({ trial: true });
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
	assert.equal(await field.count(), 0);
	if (!before) {
		await go("Inbox · 1 open in River Atlas");
		await rows.first().waitFor();
		await pending();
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
		assert.ok(first.width >= 310 && second.width >= 310 && second.x >= first.x + first.width && second.y === first.y);
		await button("2 empty lanes").waitFor();
		await reach(item, lanes.last().locator(".queue-row").first());
		assert.equal(await page.getByRole("region", { name: "Lane overview" }).count(), 0);
		assert.equal(await page.locator(".dual").count(), 0);
	}
	await page.evaluate(() => window.editorLab.items.shift());
	if (!legacy) await button("More").click();
	await button("Refresh queue").click();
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

// Check before tapping. Playwright would otherwise scroll a hidden action into view.
async function reach(...targets) {
	for (const target of targets) {
		assert.ok(await target.evaluate(el => {
			const r = el.getBoundingClientRect();
			const x = r.left + r.width / 2, y = r.top + r.height / 2;
			const hinge = window.aoWindow.hinge;
			if (hinge && (hinge.vertical ? r.left < hinge.end && r.right > hinge.start :
				r.top < hinge.end && r.bottom > hinge.start)) return false;
			return el.checkVisibility({ opacityProperty: true, visibilityProperty: true }) &&
				r.width >= 48 && r.height >= 48 && [[x, y], [r.left + 2, y], [r.right - 2, y], [x, r.top + 2], [x, r.bottom - 2]]
					.every(([left, top]) => el.contains(document.elementFromPoint(left, top)));
		}), String(target));
	}
}

async function stress({ page, button, back, field, send, pane, draft, resize, capture }) {
	await reach(field, send, button("Attach files"));
	await field.press("End");
	await field.press("!");
	assert.equal(await field.inputValue(), draft + "!");
	await field.press("Backspace");
	await resize(320, 680, 1.4);
	await page.emulateMedia({ reducedMotion: "reduce" });
	await button("More").click();
	await button("Appearance").click();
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
	await button("More").click();
	await button("Appearance").click();
	await page.getByLabel("Dark").check();
	await back();
	await field.focus();
	for (const vertical of [true, false]) {
		await resize(920, 780, 1, { vertical, start: 350, end: 380 });
		await reach(field, send, button("Attach files"), button("Menu"));
		await field.press("Control+End");
		await field.press("x");
		assert.equal(await field.inputValue(), draft + "x");
		await field.press("Backspace");
		await pane.evaluate(el => el.scrollTop = 0);
		await button(/Latest/).click();
		await pane.getByText("Checking the signs…").waitFor();
		assert.ok(await pane.evaluate(el => el.scrollTop > 0 && el.scrollWidth <= el.clientWidth));
	}
}

async function continuity({ page, button, field, draft, send, resize, capture }) {
	const selected = () => field.evaluate(el => [el.value, el.selectionStart, el.selectionEnd]);
	await button("Read the field report").tap();
	const companion = page.locator(".companion");
	await companion.getByText(/Revision 3 · Northern track/).waitFor();
	await button("Reading controls").click();
	await companion.getByRole("combobox", { name: "Saved version" }).selectOption("2");
	await companion.getByText(/Revision 2 · Northern track/).waitFor();
	await button("Reading controls").click();
	await field.focus();
	await field.press("Control+Home");
	for (let i = 0; i < 5; i++) await field.press("ArrowRight");
	for (let i = 0; i < 3; i++) await field.press("Shift+ArrowRight");
	await capture("report-and-reply");
	await page.waitForFunction(() => window.savedRange?.[0] === 5 && window.savedRange[1] === 8);
	await page.evaluate(() => { sessionStorage.offline = "1"; window.disconnect(); });
	await page.getByText(/Last known data/).waitFor();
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
	await page.locator('[data-anchor="queued"]').getByText(draft, { exact: true }).waitFor();
	assert.equal(await page.evaluate(() => sessionStorage.sent), "1");
	await page.waitForFunction(() => document.querySelector(".reply textarea")?.value === "");
	assert.deepEqual(await page.evaluate(() => window.chatWrites.map(({ op, args }) => [op, args.sessionId, args.text])),
		[["sendSessionConversationMessage", "river-200", draft]]);
}

// Chromium exposes the actual caret rectangle inside the native textarea.
// Read it before any key, selection change or Playwright action can reveal it.
async function replyReflow({ page, button, field, pane, resize }) {
	const text = "Leave the old route open until Parks confirms the detour.\nPlease send a photo before you reopen it.";
	const latest = button(/Latest/);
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
