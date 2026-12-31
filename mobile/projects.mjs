import { pull } from "./pull.mjs";
import assert from "node:assert/strict";
import { measure } from "./screen-space.mjs";

// Run inside default discovery. Both bundles use the same synthetic host,
// project names and request count.
export async function checkProjects({ page, button, back, before, capture }) {
	const sizes = [[351, 758], [692, 716]];
	const search = page.getByLabel("Search projects");
	const menu = button("Menu");
	const open = async name => { await menu.click(); await button(name).click(); };
	const choose = () => open(/Switch project or host/);
	async function resize(width, height, scale = 1, ime = false, hinge = null) {
		await page.setViewportSize({ width, height });
		await page.evaluate(async metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
			await document.fonts.ready;
			await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
		}, { scale, ime, hinge });
	}
	async function shot(name, size) {
		await resize(...size);
		await capture(["projects", before ? "before" : "after", name, size[0], size[1]].join("-"));
	}
	await button(/River Atlas/).click();
	await page.locator(".master .task-row").first().waitFor();
	for (const size of sizes) {
		await menu.click();
		await shot("drawer", size);
		const drawer = page.getByRole("dialog", { name: "Menu" });
		assert.equal(await drawer.getByRole("button").count(), before ? 10 : 11);
		if (!before) assert.ok(await drawer.getByRole("button", { name: "Automations", exact: true }).isVisible());
		await button(/Switch project or host · River Atlas · Linux lab · Verified/).click();
		await shot("chooser", size);
		const selected = button(/^River Atlas/);
		assert.equal(await selected.getAttribute("aria-pressed"), "true");
		assert.match(await selected.innerText(), /1 (open|request)/);
		await measure("Projects", selected, before);
		if (!before) {
			assert.ok((await selected.boundingBox()).y <= 96);
			assert.equal(await search.count(), 0);
			assert.equal(await page.locator(".projects").getByText(/lab-0/).count(), 0);
			assert.equal(await button(/^Trailhead · lab-[12]/).count(), 2);
		}
		await back();
		if (!before) assert.ok(await menu.evaluate(el => el === document.activeElement));
		await open("Settings");
		await shot("settings", size);
		if (before) {
			await button("Appearance and spacing").click();
			await shot("appearance", size);
			await back();
		} else {
			assert.equal(await button(/Appearance/).count(), 0);
			assert.ok(await page.getByLabel("Dark").isChecked());
			assert.ok(await page.getByRole("switch", { name: "Compact spacing" }).isChecked());
			assert.equal(await button("More").count(), 0);
		}
		await back();
		if (!before) assert.equal(await page.evaluate(() => window.calls.includes("getTaskUsage")), false);
	}
	if (!before) {
		for (const size of [[320, 680, 1.6], [320, 275, 1.4, true], [920, 780, 1, false, { vertical: true, start: 390, end: 420 }]]) {
			await resize(...size);
			await open("Settings");
			await page.getByLabel("Dark").check({ trial: true });
			await back();
			assert.ok(await menu.evaluate(el => el === document.activeElement));
		}
	}
	await choose();
	await shot("large", [320, 680, 1.6]);
	if (!before) await button("Search").click();
	await search.fill("lab-2");
	await shot("ime", [320, 275, 1.4, true]);
	await search.press("9");
	await button(/^Project 29/).waitFor();
	if (!before) {
		assert.equal(await page.locator(".projects .task-row").count(), 1);
		await resize(692, 457, 1, true);
		assert.equal(await search.inputValue(), "lab-29");
		await back();
		assert.ok(await button("Search").evaluate(el => el === document.activeElement));
		await resize(920, 780, 1, false, { vertical: true, start: 390, end: 420 });
		assert.ok((await button(/^River Atlas/).boundingBox()).x >= 420);
		const reads = await page.evaluate(() => window.calls.filter(op => op === "listProjects").length);
		await pull(page, "Projects");
		await page.waitForFunction(n => window.calls.filter(op => op === "listProjects").length === n + 1, reads);
		assert.equal(await button("More").count(), 0);
	}
	await button("Manage hosts").click();
	await page.getByText(/Last synced/).waitFor();
	for (const size of sizes) await shot("hosts", size);
	await back();
	if (!before) {
		await page.getByRole("heading", { name: "Projects & hosts" }).waitFor();
		assert.ok(await button("Manage hosts").evaluate(el => el === document.activeElement));
		await back();
	}
	await button(/^Choose view · Tasks/).waitFor();
	if (!before) {
		await resize(351, 758);
		await choose();
		const pane = page.getByRole("region", { name: "Projects" });
		const target = button(/^Project 40/);
		await target.evaluate(el => el.scrollIntoView({ block: "end" }));
		const offset = await pane.evaluate(el => el.scrollTop);
		assert.ok(offset > 0);
		await page.waitForFunction(top => JSON.parse(sessionStorage.view).entries.some(([, value]) => value?.top === top), offset);
		await page.reload();
		await target.waitFor();
		await resize(351, 758);
		assert.equal(await pane.evaluate(el => el.scrollTop), offset);
		await target.click();
		await choose();
		assert.equal(await target.getAttribute("aria-pressed"), "true");
		assert.equal(await pane.evaluate(el => el.scrollTop), 0);
		assert.ok((await target.boundingBox()).y <= 96);
		const request = button(/^River Atlas.*1 request/);
		assert.ok((await request.boundingBox()).y < 180);
		await request.click();

		await choose();
		await button("General Chat").click();
		await button(/^Choose view · General Chat · Linux lab/).waitFor();
		await page.locator('header [aria-label="New chat"]').waitFor();
		await back();
		await button(/^Choose view · Tasks/).waitFor();
		await open("Settings");
		const manage = button(/^Manage hosts/);
		await manage.click();
		await button("Return to workspace").click();
		assert.ok(await manage.evaluate(el => el === document.activeElement));
		assert.ok(await page.getByLabel("Dark").isChecked());
		await page.getByLabel("Light").check();
		await page.getByRole("switch", { name: "Compact spacing" }).click();
		// A checkpoint from before inline appearance and the drawer migration.
		await page.evaluate(() => {
			const stored = JSON.parse(sessionStorage.view);
			const [, history] = stored.entries.find(([key]) => key.endsWith('"history"]') && JSON.parse(key)[0] === "lab-0");
			const last = history.at(-1);
			last.detail.page = "appearance";
			history.push({ page: last.page, detail: { kind: "settings", page: "usage", group: "map" } });
			sessionStorage.view = JSON.stringify(stored);
		});
		await page.addInitScript(() => {
			const observer = new MutationObserver(() => {
				if (!document.querySelector(".preferences")) return;
				const { theme, density } = document.documentElement.dataset;
				window.initialAppearance = [theme, density];
				observer.disconnect();
			});
			observer.observe(document, { childList: true, subtree: true });
		});
		await page.reload();
		await page.getByRole("radio", { name: "Light", checked: true }).waitFor();
		await page.getByRole("switch", { name: "Compact spacing", checked: false }).waitFor();
		assert.equal(await page.locator("html").getAttribute("data-theme"), "light");
		assert.equal(await page.locator("html").getAttribute("data-density"), "normal");
		assert.deepEqual(await page.evaluate(() => window.initialAppearance), ["light", "normal"]);
		assert.equal(await page.evaluate(() => window.calls.includes("getTaskUsage")), false);
		await back();
		await button(/^Choose view · Tasks/).waitFor();
	}
	await page.evaluate(() => { sessionStorage.removeItem("view"); sessionStorage.removeItem("projects"); });
	await resize(390, 810);
	await page.reload();
	await button(/River Atlas/).waitFor();
}
