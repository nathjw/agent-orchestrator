// Exercise real layout, dialog focus and keyboard navigation under the shell CSP.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { installDrafts } from "./drafts.mjs";
import { chromium } from "playwright";

const browser = await chromium.launch();
try {
	const page = await browser.newPage({ viewport: { width: 932, height: 780 }, reducedMotion: "reduce", hasTouch: true });
	const errors = [];
	page.on("pageerror", () => errors.push("Script error"));
	page.on("console", event => { if (event.type() === "error") errors.push("Console error"); });
	page.setDefaultTimeout(4000);
	let saved, editor, view, finishSave, finishSelect;
	let production = false;
	const hosts = Array.from({ length: 18 }, (_, i) => ({
		handle: i.toString(16).padStart(36, "0"), status: "ONLINE", address: "https://lab" + i + ".invalid", label: "Lab " + i,
	}));
	let active = hosts[0].handle;
	const commands = new Set();
	await page.exposeFunction("native", async raw => {
		const { id, op, workspace, view: nextView, handle: target } = JSON.parse(raw);
		commands.add(op);
		if (op === "checkpoint") {
			saved = workspace;
			return;
		}
		if (op === "remember" || op === "editor") {
			if (op === "remember") view = nextView;
			else editor = nextView;
			return;
		}
		if (op === "save") await new Promise(resolve => { finishSave = resolve; });
		if (op === "select") {
			await new Promise(resolve => { finishSelect = resolve; });
			active = target;
		}
		const handle = production ? active : "a".repeat(36);
		const result = op === "bootstrap" ? "started" : op === "ready" ? "ready" : {
			hosts: production ? hosts : [{ handle, status: "ONLINE", address: "https://lab.invalid", label: "Linux lab" }],
			active: handle, error: "", workspace: saved ?? "", editor,
		};
		return JSON.stringify({ v: 1, id, result, view });
	});
	await page.addInitScript(() => {
		window.aoBootstrap = { async postMessage(raw) {
			const data = await window.native(raw);
			if (data) this.onmessage({ data });
		} };
	});
	const origin = "https://appassets.androidplatform.net";
	await page.route("**/*", async route => {
		const url = new URL(route.request().url());
		if (url.origin !== origin || !/^\/(index\.html|assets\/[\w.-]+)$/.test(url.pathname)) return route.abort();
		const file = new URL((production ? "./dist" : "./.cache/fixture") + url.pathname, import.meta.url);
		await route.fulfill({
			body: await readFile(file),
			contentType: { html: "text/html", js: "text/javascript", css: "text/css", svg: "image/svg+xml" }[url.pathname.split(".").at(-1)],
			headers: { "Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'none'; form-action 'none'" },
		});
	});
	await installDrafts(page, () => saved ?? "");
	await page.goto(origin + "/index.html");
	const click = name => page.getByRole("button", { name, exact: typeof name === "string" }).click();
	const change = async (width, height, scale = 1, hinge = null, ime = false) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, hinge, ime });
		await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
	};
	const back = async () => assert.equal(await page.evaluate(() => window.aoBack()), true);
	await click(/Compare tile/);
	await click(/^Choose view/);
	await click("Results");
	await click("Beside chat");
	const field = page.getByRole("textbox", { name: "Reply to lead" });
	await field.fill("Check the inland route");
	await field.press("Home");
	await field.press("Shift+End");
	const chat = page.getByRole("region", { name: "Conversation" });
	await chat.evaluate(pane => new Promise(done => {
		pane.addEventListener("scroll", () => done(), { once: true });
		pane.scrollTop += pane.querySelector('[data-anchor="turn-5"]').getBoundingClientRect().top -
			pane.getBoundingClientRect().top + 12;
	}));
	const anchor = () => chat.evaluate(pane => [...pane.querySelectorAll("article")].find(
		node => node.getBoundingClientRect().bottom > pane.getBoundingClientRect().top).dataset.anchor);
	const check = async () => {
		assert.deepEqual(await field.evaluate(el => [document.activeElement === el, el.value, el.selectionStart, el.selectionEnd]),
			[true, "Check the inland route", 0, 22]);
		assert.equal(await anchor(), "turn-5");
	};
	await change(360, 700);
	await check();
	await change(936, 750, 1, { vertical: true, start: 406, end: 432 });
	await check();
	await page.reload();
	await check();
	await change(936, 750, 1, { vertical: true, start: 406, end: 432 });
	const detail = page.getByRole("region", { name: "Detail" });
	assert.equal((await detail.boundingBox()).x, 432);
	assert.equal((await chat.boundingBox()).width, 406);
	await change(800, 820, 1, { vertical: false, start: 390, end: 410 });
	assert.equal((await chat.boundingBox()).y >= 410, true);
	assert.equal((await detail.boundingBox()).height <= 390, true);
	await change(800, 470, 1, { vertical: false, start: 390, end: 410 }, true);
	assert.equal(await detail.isVisible(), false);
	const box = await field.boundingBox();
	assert.ok(box.y >= 0 && box.y + box.height <= 390);
	await change(800, 730, 1.6);
	assert.equal(await detail.isVisible(), false);
	await change(920, 760);
	await back();
	await back();
	await field.waitFor();
	// Match the emulator's navigation sequence. Tap visible button centres
	// without Playwright scrolling a clipped control into view for us.
	const tap = async name => {
		const button = page.getByRole("button", { name, exact: true });
		await button.waitFor();
		const { x, y, width, height } = await button.boundingBox();
		await page.touchscreen.tap(x + width / 2, y + height / 2);
	};
	await change(412, 834);
	assert.equal(await field.inputValue(), "Check the inland route");
	assert.equal(await page.getByText("Tune map contrast").isVisible(), false);
	await back();
	await page.getByText("Tune map contrast").waitFor();
	if (!await page.getByRole("button", { name: "Menu", exact: true }).isVisible()) await tap("More");
	await tap("Menu");
	await tap("Queue");
	const queue = page.getByText("Maps · 1 draft");
	await queue.waitFor();
	await tap("Retry interrupted downloads");
	await page.getByText("Maps · Draft").waitFor();
	assert.equal(await queue.isVisible(), false);
	await change(861, 834);
	assert.equal(await queue.isVisible(), false);
	await tap("More");
	await tap("Show list");
	await queue.waitFor();
	await tap("More");
	await tap("Hide list");
	await tap("More");
	await page.getByRole("button", { name: "Show list" }).waitFor();
	assert.equal(await queue.isVisible(), false);
	await tap("Show list");
	await queue.waitFor();
	const listBox = await page.getByRole("button", { name: "Retry interrupted downloads", exact: true }).boundingBox();
	assert.ok((await page.getByRole("button", { name: "Edit brief" }).boundingBox()).x > listBox.x + listBox.width);
	await tap("Edit brief");
	const sheet = page.getByRole("dialog", { name: "Edit work item" });
	await sheet.waitFor();
	await change(366, 320);
	assert.ok(await sheet.isVisible());
	await back();
	await change(412, 834);
	await tap("Edit brief");
	await change(920, 760);
	const brief = page.getByRole("textbox", { name: "Brief" });
	await brief.fill("Check offline");
	await brief.press("Escape");
	await page.getByRole("button", { name: "Keep editing" }).waitFor();
	await page.keyboard.press("Tab");
	assert.equal(await page.evaluate(() => document.activeElement.getAttribute("aria-label")), "Close Discard changes?");
	await page.keyboard.press("Tab");
	assert.equal(await page.evaluate(() => document.activeElement.textContent), "Keep editing");
	await back();
	assert.ok(await brief.evaluate(el => el === document.activeElement));
	await back();
	await click("Discard");
	assert.equal(await page.evaluate(() => document.activeElement.textContent), "Edit brief");
	await change(412, 834);
	if (!await page.getByRole("button", { name: "Menu", exact: true }).isVisible()) await tap("More");
	await tap("Menu");
	await change(861, 834);
	await tap("Test separating fold");
	if (!await page.getByRole("button", { name: "Menu", exact: true }).isVisible()) await tap("More");
	await tap("Menu");
	await tap("Tasks");
	await tap(/Compare tile providers/);
	await field.waitFor();
	const taskList = await page.getByRole("region", { name: "Task list" }).boundingBox();
	assert.ok(taskList.x + taskList.width <= 861 / 2 - 40);
	assert.ok((await field.boundingBox()).x >= 861 / 2 + 40);
	await change(920, 760);
	await click("More");
	await click("Menu");
	await click("Settings");
	await page.getByLabel("Light").check();
	await page.getByRole("switch", { name: "Compact spacing" }).click();
	await back();
	assert.equal(await page.locator("html").getAttribute("data-theme"), "light");
	assert.deepEqual(commands, new Set(["bootstrap", "ready", "hosts", "checkpoint"]));
	production = true;
	saved = "";
	await change(390, 690);
	await page.reload();
	await click("Pair another host");
	await page.getByRole("heading", { name: "Pair a host" }).waitFor();
	// Exercise the short, enlarged form without opening a native code prompt
	// or retaining screenshots of any pairing step.
	await page.getByLabel("Host name").fill("Office");
	const target = page.getByLabel("Address");
	await target.focus();
	await change(320, 275, 1.4, null, true);
	await target.pressSequentially("office.invalid:3011");
	assert.ok(await target.evaluate(el => {
		const r = el.getBoundingClientRect();
		return r.top >= document.querySelector("header").offsetHeight && r.bottom <= innerHeight && el === document.activeElement;
	}));
	const proceed = page.getByRole("button", { name: "Continue to pairing code" });
	assert.ok(await proceed.isDisabled());
	await page.getByRole("checkbox", { name: /without encryption/ }).check();
	await proceed.click({ trial: true });
	await change(692, 457, 1, null, true);
	assert.equal(await target.inputValue(), "office.invalid:3011");
	await back();
	await click("Keep editing");
	await change(390, 690);
	await back();
	await click("Discard");
	assert.ok(!commands.has("pair"));
	await page.getByRole("button", { name: "Pair another host" }).waitFor();

	const hinge = { vertical: true, start: 440, end: 460 };
	await change(900, 500, 1, hinge);
	const list = page.locator(".hosts .list");
	const form = page.locator(".hosts .detail");
	const scroll = (pane, y) => pane.evaluate((el, top) => new Promise(done => {
		el.scrollTop = top;
		requestAnimationFrame(() => requestAnimationFrame(done));
	}), y);
	const top = pane => pane.evaluate(el => el.scrollTop);
	await scroll(list, 360);
	await change(390, 520);
	assert.equal(await top(page.locator("main")), 360);
	await change(900, 500, 1, hinge);
	assert.equal(await top(list), 360);
	await click("Settings for Lab 5");
	const name = page.getByLabel("Host name");
	await name.fill("Private edits");
	await page.getByLabel("Address").fill("lab.invalid:1234");
	await page.getByRole("checkbox").check();
	await name.focus();
	await name.evaluate(el => el.setSelectionRange(2, 7));
	await scroll(form, 64);
	await page.reload();
	await name.waitFor();
	await change(900, 500, 1, hinge);
	assert.equal(await top(list), 360);
	assert.equal(await top(form), 64);
	await change(390, 450);
	assert.equal(await top(page.locator("main")), 64);
	view = ""; // Cold start, no retained Activity.
	await page.reload();
	await name.waitFor();
	assert.deepEqual(await name.evaluate(el => [el.value, el.selectionStart, el.selectionEnd, el === document.activeElement]),
		["Private edits", 2, 7, true]);
	assert.equal(await page.getByLabel("Address").inputValue(), "lab.invalid:1234");
	assert.equal(await page.getByRole("checkbox").isChecked(), false);
	assert.ok(!("trusted" in JSON.parse(editor)) && !("confirm" in JSON.parse(editor)));
	const address = page.getByLabel("Address");
	for (const paste of ["https://user:example@lab.invalid", "https://lab.invalid/?key=example", "lab.invalid#example"]) {
		await address.fill(paste);
		assert.ok(await page.getByRole("button", { name: "Save changes" }).isDisabled());
		assert.ok(!view.includes("example") && !editor.includes("example"));
		view = "";
		await page.reload();
		assert.equal(await name.inputValue(), "Private edits");
		assert.equal(await address.inputValue(), "");
	}
	await address.fill("https://lab.invalid:");
	view = "";
	await page.reload();
	assert.equal(await address.inputValue(), "https://lab.invalid:");
	await back();
	await click("Discard");
	assert.equal(editor, "");
	view = "";
	await page.reload();
	await page.getByRole("heading", { name: "Paired hosts" }).waitFor();
	await click("Settings for Lab 0");
	await name.fill("Renamed");
	await address.fill("https://new.invalid");
	await click("Save changes");
	await page.getByText("Saving host…").waitFor();
	await name.click({ force: true });
	await page.keyboard.type("another edit");
	assert.equal(await name.inputValue(), "Renamed");
	assert.ok(await name.isDisabled() && await address.isDisabled());
	finishSave();
	await page.getByText("Host saved.").waitFor();
	assert.equal(editor, "");
	view = "";
	await page.reload();
	await page.getByRole("heading", { name: "Paired hosts" }).waitFor();
	await change(900, 700, 1, hinge);
	for (const [opener, target] of [["Settings for Lab 0", 1], ["Pair another host", 0]]) {
		await click(opener);
		const original = await name.inputValue();
		await click(new RegExp("^Lab " + target + " Verified"));
		await page.getByText("Checking host…").waitFor();
		await name.click({ force: true });
		await page.keyboard.type("late edit");
		assert.equal(await name.inputValue(), original);
		assert.ok(await name.isDisabled() && await address.isDisabled());
		assert.equal(editor, "");
		finishSelect();
		await page.getByRole("heading", { name: "Lab " + target, exact: true }).waitFor();
		assert.equal(await name.isVisible(), false);
	}
	assert.deepEqual(errors, []);
	console.log("Adaptive browser checks passed");
} finally {
	await browser.close();
}
