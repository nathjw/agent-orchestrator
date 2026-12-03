// AO_TEST_BROWSER may select an installed Chromium; its sandbox stays enabled.
import { createServer } from "vite";
import { chromium, expect } from "@playwright/test";
import { mkdir, mkdtemp, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import assert from "node:assert/strict";
const root = dirname(dirname(fileURLToPath(import.meta.url)));
const baseline = process.env.AO_WELCOME_BASELINE === "1";
const evidence = process.env.AO_WELCOME_EVIDENCE_DIR ?? await mkdtemp(join(tmpdir(), "ao-welcome-annotations-"));
await mkdir(evidence, { recursive: true });
const server = await createServer({ configFile: join(root, "vite.thin.renderer.config.ts"), root,
	server: { host: "127.0.0.1", port: 0 },
	plugins: [{ name: "welcome-annotation-regression-page", configureServer(server) {
		server.middlewares.use(async (req, res, next) => {
			if (!req.url?.startsWith("/__welcome-annotations__")) return next();
			res.setHeader("Content-Type", "text/html");
			res.end(await server.transformIndexHtml(req.url, '<!doctype html><html><body><div id="root"></div><script type="module" src="/scripts/welcome-annotation-fixture.tsx"></script></body></html>'));
		});
	} }],
});
await server.listen();
const browser = await chromium.launch({ executablePath: process.env.AO_TEST_BROWSER, chromiumSandbox: true });
const measurements = [];
try {
	for (const annotated of [true, false]) {
		const context = await browser.newContext({ viewport: { width: 1000, height: 900 } });
		const page = await context.newPage();
		const errors = [];
		await page.addInitScript(() => { window.fixtureErrors = []; window.addEventListener("error", event => window.fixtureErrors.push(event.message)); });
		page.on("pageerror", error => errors.push(error.message));
		await page.route("**/api/**", route => route.fulfill({ contentType: "application/json", body: JSON.stringify({ state: "unchanged", items: [], occurrences: [], total: 0 }) }));
		await page.goto(`http://127.0.0.1:${server.httpServer.address().port}/__welcome-annotations__?annotated=${Number(annotated)}`);
		const editor = page.getByRole("combobox", { name: "Message the agent" });
		await expect(editor).toBeVisible({ timeout: 60000 });
		await expect(page.locator("[data-composer-placement]")).toHaveAttribute("data-composer-placement", "center");
		for (const height of [900, 620, 900]) {
			await page.setViewportSize({ width: 1000, height });
			// Allow the ResizeObserver budget and editor to settle after the resize.
			await page.waitForTimeout(250);
			const measure = () => page.locator(".cursor-chat-composer-dock").evaluate(dock => {
				const editor = dock.querySelector("[data-composer-editor]");
				const field = editor.querySelector("[contenteditable]");
				return { dock: dock.clientHeight, scroll: dock.scrollHeight, editor: editor.offsetHeight,
					budget: parseFloat(dock.style.getPropertyValue("--ao-composer-max-height")),
					column: dock.querySelector("[data-chat-composer-column]").offsetHeight,
					placement: dock.parentElement.clientHeight, minimum: parseFloat(getComputedStyle(field).minHeight), fieldScroll: field.scrollHeight, fieldHeight: field.clientHeight };
			});
			const sizes = await measure();
			measurements.push({ annotated, height, ...sizes });
			await page.screenshot({ path: join(evidence, `welcome-${annotated}-${height}.png`) });
			if (baseline && annotated) {
				assert.ok(sizes.budget > sizes.dock, "reproduce editor allowance exceeding capped dock");
			} else {
				assert.ok(sizes.fieldScroll > sizes.fieldHeight, "long draft scrolls inside editor");
				assert.ok(sizes.budget <= sizes.dock, "editor budget stays within usable dock");
				assert.ok(sizes.column >= sizes.editor, "chrome cannot become negative");
				await page.waitForTimeout(250);
				assert.deepEqual(await measure(), sizes, "budget stabilizes rather than growing on resize observations");
				// A short window may need dock scrolling to preserve the minimum editor,
				// but must not acquire hundreds of pixels of extra editor allowance.
				assert.ok(sizes.scroll <= sizes.dock + sizes.minimum, "bounded overflow at the editor minimum");
				if (height === 900) assert.ok(sizes.scroll <= sizes.dock + 1, "all controls fit at normal height");
				for (const target of [page.getByRole("heading", { name: "Welcome sizing regression" }), page.getByRole("button", { name: "Send message", exact: true }), page.getByRole("checkbox", { name: "Keep thinking collapsed" })]) {
					await target.scrollIntoViewIfNeeded();
					await expect(target).toBeInViewport({ ratio: 1 });
					assert.ok(await target.evaluate(el => { const r = el.getBoundingClientRect(); return el.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2)); }), "welcome control remains reachable");
				}
			}
			console.log(JSON.stringify({ baseline, annotated, height, ...sizes }));
		}
		if (annotated && !baseline) {
			const dock = page.locator(".cursor-chat-composer-dock");
			const originalBudget = await dock.evaluate(el => el.style.getPropertyValue("--ao-composer-max-height"));
			await page.getByRole("button", { name: "Show more", exact: true }).click();
			await expect.poll(() => dock.evaluate(el => parseFloat(el.style.getPropertyValue("--ao-composer-max-height")))).toBe(72);
			await page.getByRole("button", { name: "Send message", exact: true }).scrollIntoViewIfNeeded();
			await expect(page.getByRole("button", { name: "Send message", exact: true })).toBeInViewport({ ratio: 1 });
			await page.getByRole("button", { name: "Show less", exact: true }).click();
			await expect.poll(() => dock.evaluate(el => el.style.getPropertyValue("--ao-composer-max-height"))).toBe(originalBudget);
			// Find belongs to a visible transcript; test both layers in an existing chat.
			await page.goto(`http://127.0.0.1:${server.httpServer.address().port}/__welcome-annotations__?conversation=1`);
			await expect(editor).toBeVisible();
			for (const query of ["/rev", "@src"]) {
				await editor.fill(query);
				// Open Find first, then refocus the same composer and open suggestions.
				await page.keyboard.press("Escape");
				await page.keyboard.press("Control+f");
				const find = page.getByRole("searchbox", { name: "Find in chat" });
				await expect(find).toBeFocused();
				await editor.fill(""); await editor.fill(query);
				await expect(page.getByRole("listbox")).toBeVisible();
				for (const composition of [{ isComposing: true }, { keyCode: 229 }]) {
					await editor.evaluate((el, properties) => el.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true, ...properties })), composition);
					await expect(page.getByRole("listbox")).toBeVisible();
					await expect(find).toBeVisible();
					await expect(editor).toBeFocused();
				}
				await page.keyboard.press("Escape");
				await expect(page.getByRole("listbox")).toHaveCount(0);
				await expect(find).toBeVisible();
				await expect(editor).toBeFocused();
				await expect(editor).toHaveText(query);
				await page.screenshot({ path: join(evidence, `find-${query[0] === "/" ? "slash" : "file"}-first-escape.png`) });
				await page.keyboard.press("Escape");
				await expect(find).toHaveCount(0);
			}
		}
		assert.deepEqual(await page.evaluate(() => window.fixtureErrors), []);
		assert.deepEqual(errors, []);
		await context.close();
	}
} finally {
	await writeFile(join(evidence, "measurements.json"), JSON.stringify(measurements, null, 2));
	await browser.close();
	await server.close();
}
