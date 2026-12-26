// Exercise real layout, dialog focus and keyboard navigation under the shell CSP.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { chromium } from "playwright";

const browser = await chromium.launch();
try {
	const page = await browser.newPage({ viewport: { width: 932, height: 780 }, reducedMotion: "reduce" });
	const errors = [];
	page.on("pageerror", () => errors.push("Script error"));
	page.on("console", event => { if (event.type() === "error") errors.push("Console error"); });
	page.setDefaultTimeout(4000);
	let saved;
	const commands = new Set();
	await page.exposeFunction("native", raw => {
		const { id, op, workspace } = JSON.parse(raw);
		commands.add(op);
		if (op === "checkpoint") {
			saved = workspace;
			return;
		}
		const handle = "a".repeat(36);
		const result = op === "bootstrap" ? "started" : op === "ready" ? "ready" : {
			hosts: [{ handle, status: "ONLINE", address: "https://lab.invalid", label: "Linux lab" }],
			active: handle, error: "", workspace: saved,
		};
		return JSON.stringify({ v: 1, id, result });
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
		const file = new URL("./.cache/fixture" + url.pathname, import.meta.url);
		await route.fulfill({
			body: await readFile(file),
			contentType: { html: "text/html", js: "text/javascript", css: "text/css", svg: "image/svg+xml" }[url.pathname.split(".").at(-1)],
			headers: { "Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'none'; form-action 'none'" },
		});
	});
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
	await back();
	await click("Queue");
	await click(/Retry interrupted/);
	await click("Edit brief");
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
	await click("Appearance");
	await page.getByLabel("Light").check();
	await page.getByLabel("Compact spacing").check();
	await back();
	assert.equal(await page.locator("html").getAttribute("data-theme"), "light");
	assert.deepEqual(commands, new Set(["bootstrap", "ready", "hosts", "checkpoint"]));
	assert.deepEqual(errors, []);
	console.log("Adaptive browser checks passed");
} finally {
	await browser.close();
}
