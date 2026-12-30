import assert from "node:assert/strict";
import { chart } from "./image-detail.mjs";
import { reach } from "./screen-space.mjs";

// Exercise the production menus with the same paired fixture on both bundles.
// The Android journey separately checks the provider's actual bytes.
export async function readerDownloads({ page, button, before, capture, back, metrics }) {
	const raster = Buffer.from(await page.evaluate(chart, [1600, 1200]), "base64");
	const preview = "https://appassets.androidplatform.net/preview/**";
	await page.route(preview, route => route.fulfill({ contentType: "image/png", body: raster }));
	const actions = button("File actions");
	const download = button("Download");
	const cancel = async (path, version = 3) => {
		const source = await page.evaluate(() => {
			const source = window.downloadSource;
			window.downloadReply("CANCELLED");
			return source;
		});
		assert.equal(source.path, path);
		assert.equal(source.version, version);
		assert.equal(source.fingerprint, String(version).repeat(64));
		assert.equal(source.sessionId, "river-200");
		assert.equal(source.size, 1842);
		assert.ok(await actions.evaluate(el => el === document.activeElement));
	};
	for (const [theme, scale] of [["dark", 1], ["light", 1], ["dark", 1.5]]) {
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await page.setViewportSize({ width, height });
			await page.evaluate(async ({ theme, scale }) => {
				document.documentElement.dataset.theme = theme;
				document.documentElement.dataset.density = "compact";
				window.aoWindow = { scale, ime: false };
				dispatchEvent(new Event("ao-window"));
				await document.fonts.ready;
				await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
			}, { theme, scale });
			const shot = state => capture(["reader", before ? "before" : "after", state, theme, scale, width].join("-"));
			await button("Read the field report").tap();
			await page.getByRole("heading", { name: "Creek crossings", exact: true }).waitFor();
			await actions.tap();
			await shot("01-markdown");
			if (!before) await reach(download, button("Copy"), button("View source"), button(/^Saved versions/), button("File details"));
			await button(/^Saved versions/).tap();
			await shot("02-versions");
			if (!before) {
				await reach(button("Download version 2"), button("Download version 3"));
				await button("Download version 2").tap();
				await cancel("reports/northern-footbridge-survey-notes.md", 2);
				await actions.tap();
				await button(/^Saved versions/).tap();
				assert.equal(await button(/^Version 3 /).getAttribute("aria-pressed"), "true");
			}
			await back();
			await back();
			await back();
			await button(/^Choose view/).tap();
			await button("Results").tap();
			for (const [path, state] of [["Stations.gif", "03-image"], ["Readings.ts", "04-text"], ["Checks.pdf", "05-pdf"], ["Survey.bin", "06-binary"]]) {
				await button(new RegExp("^" + path + " ·")).tap();
				const binary = path.endsWith(".bin"), image = path.endsWith(".gif"), pdf = path.endsWith(".pdf");
				if (binary) {
					await page.getByText(before ? /Couldn’t load this preview/ : "Preview unavailable").waitFor();
				} else {
					if (pdf) {
						await button("Next").tap();
						await page.getByText("Page 2 of 2").waitFor();
					}
					if (image || pdf) await page.locator("img.page-image").evaluate(img => img.decode());
					else await page.getByText("export const readings = [", { exact: true }).waitFor();
					await button(before && !image ? "Reading controls" : "File actions").tap();
				}
				await shot(state);
				if (!before) {
					await reach(download);
					await download.tap();
					if (binary) await page.evaluate(() => window.downloadReply("CANCELLED"));
					else await cancel(path);
					if (pdf) {
						await reach(button("Previous"), button("Next"));
						await page.getByText("Page 2 of 2").waitFor();
					}
					if (image) {
						await actions.tap();
						await button("Version 2").tap();
						await page.getByText("Version 2", { exact: true }).waitFor();
						await actions.tap();
						await download.tap();
						await cancel(path, 2);
						if (theme === "dark" && scale === 1 && width === 351) {
							await button("Expand image").tap();
							const stage = page.locator(".image-stage img");
							await stage.evaluate(img => img.decode());
							await button("Zoom image").press("+");
							const transform = await stage.evaluate(img => img.style.transform);
							assert.match(transform, /scale\(1.5\)/);
							await page.locator(".media.image").getByLabel("File actions").tap();
							await download.tap();
							await page.evaluate(() => dispatchEvent(new Event("ao-background")));
							await page.evaluate(() => {
								window.downloadReply("CANCELLED");
								window.savedGeneration = crypto.randomUUID();
								dispatchEvent(new Event("ao-network"));
							});
							await page.waitForFunction(src => {
								const image = document.querySelector(".image-stage img");
								return image?.naturalWidth && image.style.transform === src;
							}, transform);
							await button("Exit full screen").tap();
						}
					}
					if (path.endsWith(".ts")) {
						await actions.tap();
						await button("Reading controls").tap();
						await button("Reset zoom").tap();
						await button("Zoom in").tap();
						assert.equal(await page.locator(".reader .source").evaluate(el => el.style.fontSize), "125%");
						await button("Reset zoom").tap();
						await back();
						await back();
					}
				} else if (image) await back();
				if (pdf) await button("Previous").tap();
				await button("Close " + path).tap();
			}
			await button(/^Choose view/).tap();
			await button("Chat").tap();
		}
	}
	await page.unroute(preview);
	await metrics(false);
	console.log("Reader downloads at both widths in dark compact, light and enlarged text passed");
}
