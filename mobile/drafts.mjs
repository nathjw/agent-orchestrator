import { drawer } from "./screen-space.mjs";
import assert from "node:assert/strict";

export async function checkDrafts({ page, button, before, back, capture, metrics }) {
	const field = name => page.getByRole("textbox", { name, exact: true });
	const brief = field("Brief");
	const body = n => ("Bridge clearance at berth " + n + ". ").repeat(2440);
	assert.equal(Buffer.byteLength(body(1)), 70760);
	const resize = async (width, height, ime = false) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(() => document.fonts.ready.then(() => true));
		await metrics(ime);
	};
	await resize(351, 758);
	await button(/River Atlas/).click();
	if (!before) await drawer(button);
	await button("Queue").click();
	await button("Work item").click();
	await field("Title").fill("West trail");
	await brief.fill(body(1));
	await back();
	if (!before) await button("Build lane options").click();
	await button("New draft").first().click();
	await field("Title").fill("East trail");
	await brief.fill(body(2));
	const check = async n => {
		assert.equal(await field("Title").inputValue(), n === 1 ? "West trail" : "East trail");
		assert.ok((await brief.inputValue()) === body(n));
	};
	const measure = async state => {
		for (const [width, height] of [[351, 758], [692, 716], [692, 457]]) {
			await resize(width, height, height === 457);
			if (state !== "failure") await brief.evaluate(el => el.scrollIntoView({ block: "center" }));
			await metrics(height === 457);
			const visible = await brief.evaluate(el => {
				let { top, bottom } = el.getBoundingClientRect();
				for (let a = el.parentElement; a && a.tagName !== "DIALOG"; a = a.parentElement) {
					if (getComputedStyle(a).overflowY === "visible") continue;
					const r = a.getBoundingClientRect();
					top = Math.max(top, r.top);
					bottom = Math.min(bottom, r.bottom);
				}
				return Math.max(0, Math.round(bottom - top));
			});
			if (state === "failure") {
				for (const name of ["Retry save", "Keep editing", "Select unsaved brief"]) {
					const box = await button(name).evaluate(el => {
						const { x, y, width, height } = el.getBoundingClientRect();
						const hit = (left, top) => el.contains(document.elementFromPoint(left, top));
						return [Math.round(height), hit(x + width / 2, y + 2) && hit(x + width / 2, y + height - 2) &&
							hit(x + 2, y + height / 2) && hit(x + width - 2, y + height / 2)];
					});
					assert.ok(box[0] >= 48 && box[1], name + " reachable");
				}
				console.log(state, width, height, "recovery controls reachable");
			} else {
				assert.ok(await brief.evaluate(el => {
					const { x, y, width, height } = el.getBoundingClientRect();
					return [y + 3, y + height - 3].every(top => document.elementFromPoint(x + width / 2, top) === el);
				}));
				if (state === "attached" && !before && height > 550) assert.ok(visible >= height * .4);
				console.log(state, width, height, "brief intersection", visible);
			}
			if (state !== "attached") await capture("draft-" + state + "-" + width + "-" + height);
		}
	};
	const attached = async () => {
		await button("Attach files").click();
		await button(/Remove Crossings/).click();
		await button(/Preview Field report/).waitFor();
		await measure("attached");
	};
	if (before) {
		await button("Save draft").click();
		await page.getByText(/Couldn’t save recovery details/).waitFor();
		await measure("before");
		assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
		await page.reload();
		assert.equal((await brief.inputValue()).length, 0);
		await brief.fill(body(2));
		await attached();
		return;
	}
	await measure("after");
	await resize(351, 758);
	await brief.press("Control+Home");
	await brief.press("Shift+ArrowRight");
	await page.waitForFunction(() => window.savedRange?.[0] === 0 && window.savedRange[1] === 1);
	await page.reload();
	await check(2);
	assert.deepEqual(await brief.evaluate(el => [el.selectionStart, el.selectionEnd]), [0, 1]);
	await back();
	if (!before) await drawer(button);
	await button(/Switch project or host/).click();
	await button(before ? /^Project 1 / : "Project 1").click();
	if (!before) await drawer(button);
	await button(/Switch project or host/).click();
	await button(/River Atlas/).click();
	await button("Work item").click();
	await check(1);
	await back();
	if (!before) await button("Build lane options").click();
	await button("New draft").first().click();
	await check(2);
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
	await button("Save draft").click();
	await page.locator('.work-item [data-anchor="title"]').getByText("Draft", { exact: true }).waitFor();
	await button(/^Choose view · Work item .*Revision 1/).waitFor();
	assert.deepEqual(await page.evaluate(() => {
		const { writes, drafts } = window.editorLab;
		return [writes.length, drafts.size, writes[0].body.draft, writes[0].body.prompt.length];
	}), [1, 1, true, 70760]);
	await back();
	await button("Work item").click();
	await check(1);
	await page.reload();
	await check(1);
	await brief.focus();
	const unicode = ('🔭"\\'.repeat(17) + '\n').repeat(993) + 'a'.repeat(117);
	assert.equal(Buffer.byteLength(unicode), 102396);
	await brief.evaluate((el, text) => {
		window.failDrafts = true;
		el.select();
		document.execCommand("insertText", false, text);
	}, unicode);
	await button("Retry save").waitFor();
	await measure("failure");
	await button("Select unsaved brief").click();
	const copy = field("Unsaved text");
	assert.ok(await copy.evaluate(el => el.readOnly && el.selectionStart === 0 && el.selectionEnd === el.value.length));
	assert.ok((await copy.inputValue()) === unicode);
	await back();
	await button("Keep editing").click();
	assert.ok(await brief.isEditable());
	await back();
	await button("Leave without saving…").click();
	await back();
	await button("Retry save").click();
	await page.getByText(/Still unable/).waitFor();
	await page.evaluate(() => { window.failDrafts = false; });
	await button("Retry save").click();
	await button("Retry save").waitFor({ state: "detached" });
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
	await page.reload();
	assert.ok((await brief.inputValue()) === unicode);
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
	await attached();
	console.log("Two independent 70,760-byte briefs, one draft create, local recovery and 102,396-byte escaped Unicode passed");
}

// Device storage lives in the fixture process, outside the page and Web Storage.
export async function installDrafts(page, getWorkspace) {
	const records = new Map();
	await page.exposeFunction("phoneDrafts", (request, fail) => {
		const { handle, changes, id } = request;
		const entries = records.get(handle) ?? {};
		records.set(handle, entries);
		if (fail) return { id, error: "STORAGE" };
		for (const [key, value] of Object.entries(changes ?? {})) {
			if (value) entries[key] = value;
			else delete entries[key];
		}
		return { v: 1, id, handle, session: handle, ...(!changes && { entries, workspace: getWorkspace?.() }) };
	});
	await page.addInitScript(() => {
		window.aoDrafts = { async postMessage(raw) {
			const request = JSON.parse(raw);
			const response = await window.phoneDrafts(request, window.failDrafts);
			if (!response.error) {
				if (request.op === "open") response.workspace ??= sessionStorage.view ?? "";
				if (request.migration) sessionStorage.view = request.migration;
				for (const [key, value] of Object.entries(request.changes ?? {})) {
					const field = value && JSON.parse(value);
					if (typeof field?.start === "number") window.savedRange = [field.start, field.end];
					if (JSON.parse(key)[5] === "answers") {
						window.savedAnswerRanges = Object.values(field || {}).map(({ focus, selection }) => ({ focus, selection }));
					}
				}
			}
			this.onmessage({ data: JSON.stringify(response) });
		} };
	});
}
