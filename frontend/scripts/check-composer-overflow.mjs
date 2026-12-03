// Run with installed Playwright Chromium, or AO_TEST_BROWSER=/path/to/chrome.
// Uses actual composers/styles in an isolated browser context, never live data.
import { createServer } from "vite";
import { chromium, expect } from "@playwright/test";
import { mkdir, mkdtemp } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import assert from "node:assert/strict";
const root = dirname(dirname(fileURLToPath(import.meta.url)));
const baseline = process.env.AO_COMPOSER_BASELINE === "1";
const evidence = process.env.AO_COMPOSER_EVIDENCE_DIR ?? await mkdtemp(join(tmpdir(), "ao-composer-overflow-"));
await mkdir(evidence, { recursive: true });
const server = await createServer({ configFile: join(root, "vite.thin.renderer.config.ts"), root,
	server: { host: "127.0.0.1", port: 0 },
	plugins: [{ name: "composer-regression-page", configureServer(server) {
		server.middlewares.use(async (req, res, next) => {
			if (!req.url?.startsWith("/__composer-overflow__")) return next();
			res.setHeader("Content-Type", "text/html");
			res.end(await server.transformIndexHtml(req.url, '<!doctype html><html><body><div id="root"></div><script type="module" src="/scripts/composer-overflow-fixture.tsx"></script></body></html>'));
		});
	} }],
});
await server.listen();
const browser = await chromium.launch({ executablePath: process.env.AO_TEST_BROWSER, chromiumSandbox: true });
const hit = (locator) => locator.evaluate(el => {
	const r = el.getBoundingClientRect();
	return el.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2));
});
try {
	for (const side of [false, true]) {
		for (const { queue, tall, mcp, long } of [{ queue: 0 }, { queue: 2 }, { queue: 5 }, { queue: 0, tall: true }, { queue: 0, long: true }, ...(!side ? [{ queue: 0, mcp: true }] : [])]) {
			const context = await browser.newContext({ viewport: { width: 1000, height: 900 } });
			const page = await context.newPage();
			const errors = [];
			page.on("pageerror", error => errors.push(error.message));
			await page.goto(`http://127.0.0.1:${server.httpServer.address().port}/__composer-overflow__?side=${Number(side)}&queue=${queue}&tall=${Number(Boolean(tall))}&mcp=${Number(Boolean(mcp))}&long=${Number(Boolean(long))}`);
			const editor = page.getByRole("combobox", { name: side ? "Side chat question" : "Message the agent" });
			await expect(editor).toBeVisible({ timeout: 60000 });
			const annotations = page.getByRole("region", { name: "Referenced chat annotations" });
			await expect(annotations).toBeVisible();
			if (mcp) {
				const notice = page.getByText("Playwright didn’t start. Continuing without it.", { exact: true });
				await expect(notice).toBeVisible();
				const bounds = await notice.boundingBox();
				const dock = await page.locator(".cursor-chat-composer-dock").boundingBox();
				await page.screenshot({ path: join(evidence, "main-mcp-notice.png") });
				assert.ok(bounds && dock && bounds.y >= dock.y && bounds.y + bounds.height <= dock.y + dock.height, "MCP notice must be within the dock scroll bounds");
			}
			if (tall && !baseline) {
				const sizes = await page.locator(".cursor-chat-composer-dock").evaluate(el => ({ height: el.clientHeight, scrollHeight: el.scrollHeight, parent: el.parentElement.clientHeight }));
				assert.ok(sizes.height <= sizes.parent * .71 && sizes.scrollHeight > sizes.height);
				const row = await annotations.evaluate(el => ({ height: el.clientHeight, scrollHeight: el.scrollHeight }));
				assert.equal(row.height, row.scrollHeight, "annotation row has no vertical overflow");
				await editor.scrollIntoViewIfNeeded();
				await expect(editor).toBeInViewport({ ratio: 0.99 });
			}
			if (queue) {
				const toggle = page.getByTestId("queued-message-toggle");
				await expect(toggle).toHaveAttribute("aria-expanded", "true");
				assert.equal(await hit(toggle), !(baseline && !side), "expanded queue header pointer access");
				if (!baseline || side) {
					await toggle.click(); await expect(toggle).toHaveAttribute("aria-expanded", "false");
					await toggle.click(); await expect(toggle).toHaveAttribute("aria-expanded", "true");
					for (const index of [1, queue]) {
						const row = page.getByTestId(`queued-message-queued-${index}`);
						await row.hover();
						await row.getByRole("button", { name: "Edit queued message", exact: true }).click();
						await expect(page.locator("output")).toHaveText(`edit queued-${index}`);
						await row.getByRole("button", { name: "Delete queued message", exact: true }).click();
						await expect(page.locator("output")).toHaveText(`delete queued-${index}`);
					}
				}
			}
			await page.screenshot({ path: join(evidence, `${side ? "side" : "main"}-${tall ? "tall" : "short"}-queue-${queue}.png`) });
			for (const query of side ? ["/rev"] : ["/rev", "@src"]) {
				await editor.fill(query);
				const option = page.getByRole("option").first();
				await expect(option).toBeVisible();
				if (long) {
					const list = page.getByRole("listbox");
					assert.ok(await list.evaluate(el => el.scrollHeight > el.clientHeight));
					await page.screenshot({ path: join(evidence, `${side ? "side" : "main"}-long-${query[0] === "/" ? "slash" : "file"}-top.png`) });
					await expect(list).toHaveAttribute("data-fade-end", "");
					await expect(list).not.toHaveAttribute("data-fade-start");
					await list.evaluate(el => { el.scrollTop = el.scrollHeight; });
					await expect(list).toHaveAttribute("data-fade-start", "");
					await expect(list).not.toHaveAttribute("data-fade-end");
					await page.screenshot({ path: join(evidence, `${side ? "side" : "main"}-long-${query[0] === "/" ? "slash" : "file"}-bottom.png`) });
					await list.evaluate(el => { el.scrollTop = 0; });
					await expect(list).toHaveAttribute("data-fade-end", "");
					await expect(list).not.toHaveAttribute("data-fade-start");
				}
				// With no preceding queue/notices the old absolute menu starts above
				// the scroll origin even for one short annotation.
				if (!queue || !baseline) assert.equal(await hit(option), !baseline, "suggestion pointer access");
				await page.screenshot({ path: join(evidence, `${side ? "side" : "main"}-${tall ? "tall" : "short"}-queue-${queue}-${query[0] === "/" ? "slash" : "file"}.png`) });
				if (!baseline) {
					await option.click();
					await expect(page.getByRole("listbox")).toHaveCount(0);
					await expect(editor).toBeFocused();
					await expect(editor).toContainText(query[0] === "/" ? "/review" : "example.ts");
					if (query[0] === "@") await expect(editor.locator('[data-composer-token="file"]')).toHaveAttribute("data-value", "src/example.ts");
				}
			}
			if (!baseline && !side && !tall) {
				await editor.fill("@sr");
				await expect(page.getByRole("listbox")).toBeVisible();
				await page.locator("form.cursor-chat-composer").click({ position: { x: 5, y: 5 } });
				await expect(editor).toBeFocused();
				await expect(page.getByRole("listbox")).toBeVisible();
				await page.keyboard.type("c");
				await expect(editor).toHaveText("@src");
				await page.keyboard.press("Enter");
				await expect(editor.locator('[data-composer-token="file"]')).toHaveAttribute("data-value", "src/example.ts");
				await expect(page.locator("output")).not.toContainText("send ");
			}
			if (!baseline) {
				const query = side ? "/rev" : "@sr";
				await editor.fill(""); await editor.fill(query);
				await expect(page.getByRole("listbox")).toBeVisible();
				await page.evaluate(() => document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
				await expect(page.getByRole("listbox")).toHaveCount(0);
				await expect(editor).toHaveText(query);
				if (side) {
					await page.keyboard.press("Tab");
					await expect(editor).toHaveText(query);
					await expect(editor.locator('[data-composer-token="skill"]')).toHaveCount(0);
					await expect(page.locator("output")).not.toContainText("send ");
					await editor.fill(""); await editor.fill(query);
					await page.keyboard.press("Escape");
					await page.keyboard.press("Enter");
					await expect(page.locator("output")).toHaveText(`send ${query}`);
					await expect(editor.locator('[data-composer-token="skill"]')).toHaveCount(0);
				}
				await editor.fill(""); await editor.fill(query);
				await expect(page.getByRole("listbox")).toBeVisible();
				await page.getByRole("button", { name: "Open file pane" }).click();
				await expect(page.getByRole("region", { name: "File viewer" })).toBeVisible();
				await expect(page.getByRole("listbox", { includeHidden: true })).toHaveCount(0);
				await page.screenshot({ path: join(evidence, `${side ? "side" : "main"}-${tall ? "tall" : "short"}-queue-${queue}-inactive.png`) });
				await page.getByRole("button", { name: "Return to chat" }).click();
				await expect(editor).toHaveText(query);
				// Resume the same token after the pane switch; do not replace the draft.
				await editor.focus(); await page.keyboard.press("End");
				await page.keyboard.type(side ? "i" : "c");
				await expect(page.getByRole("listbox")).toBeVisible();
				// Programmatic pane changes have no outside pointer event to dismiss it.
				await page.getByTestId("chat-pane").evaluate(el => { el.inert = true; el.classList.add("invisible"); });
				await expect(page.getByRole("listbox", { includeHidden: true })).toHaveCount(0);
				assert.equal(await page.evaluate(() => document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }))), true, "hidden composer must not consume Escape");
			}
			assert.deepEqual(errors, []);
			console.log(JSON.stringify({ side, queue, tall: Boolean(tall), mcp: Boolean(mcp), long: Boolean(long), baseline, passed: true, evidence }));
			await context.close();
		}
	}
} finally { await browser.close(); await server.close(); }
