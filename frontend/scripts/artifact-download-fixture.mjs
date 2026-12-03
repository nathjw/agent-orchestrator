import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";

/** Real sandboxed thin client + authenticated fixture host; only the native picker is stubbed. */
export async function verifyArtifactDownloads({ page, app, expect, evidence, baseline, artifactText }) {
	const phase = baseline ? "before" : "after";
	await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
	const link = page.getByRole("link", { name: "Read TLDR report", exact: true });
	await expect(link).toBeVisible();
	await link.click({ button: "right" });
	await expect(page.getByRole("menu")).toBeVisible();
	await page.screenshot({ path: join(evidence, `download-chat-${phase}.png`) });
	await page.keyboard.press("Escape");
	await link.click();
	await expect(page.getByRole("heading", { name: "TLDR synthesis", exact: true })).toBeVisible();
	await page.screenshot({ path: join(evidence, `download-viewer-${phase}.png`) });
	await page.getByRole("button", { name: "tldr-synthesis.md", exact: true }).press("ArrowDown");
	await expect(page.getByRole("menu")).toBeVisible();
	await page.screenshot({ path: join(evidence, `download-menu-${phase}.png`) });
	if (!baseline) {
		const destination = join(evidence, "downloaded-report.md");
		await app.evaluate(({ dialog }, destination) => {
			globalThis.__downloadDialogs = [];
			dialog.showSaveDialog = async (_window, options) => {
				globalThis.__downloadDialogs.push(options);
				return { canceled: false, filePath: destination };
			};
		}, destination);
		await page.getByRole("menuitem", { name: "Download", exact: true }).click();
		await expect.poll(async () => readFile(destination, "utf8").catch(() => "")).toBe(artifactText);
		const options = await app.evaluate(() => globalThis.__downloadDialogs);
		assert.equal(options.length, 1);
		assert.ok(options[0].defaultPath.endsWith("tldr-synthesis.md"));
		assert.ok(options[0].properties.includes("showOverwriteConfirmation"));
		// Cancellation must neither download nor surface an error.
		await app.evaluate(({ dialog }) => { dialog.showSaveDialog = async () => ({ canceled: true }); });
		await page.getByRole("button", { name: "Download: tldr-synthesis.md", exact: true }).click();
		await expect(page.getByRole("button", { name: "Download: tldr-synthesis.md", exact: true })).toBeEnabled();
		await expect(page.getByRole("alert")).toHaveCount(0);
	} else await page.keyboard.press("Escape");
	if (!baseline && process.env.AO_THIN_SMOKE_DOWNLOAD_FAILURE_ONLY === "1") {
		// Accept the native picker, then hold the main-process transfer request
		// while the user navigates away. Renderer API requests are unaffected.
		await app.evaluate(({ dialog }, destination) => {
			dialog.showSaveDialog = async () => ({ canceled: false, filePath: destination });
			const originalFetch = globalThis.fetch;
			globalThis.__downloadStarted = false;
			globalThis.fetch = (url, options) => {
				if (!String(url).includes("/preview/files/")) return originalFetch(url, options);
				globalThis.__downloadStarted = true;
				return new Promise((_resolve, reject) => { globalThis.__failDownload = () => { globalThis.fetch = originalFetch; reject(new Error("Fixture host disconnected")); }; });
			};
		}, join(evidence, "failed-download.md"));
		await page.getByRole("button", { name: "Download: tldr-synthesis.md", exact: true }).click();
		await expect.poll(() => app.evaluate(() => globalThis.__downloadStarted)).toBe(true);
		await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/artifacts"; });
		await expect(page.getByRole("heading", { name: "Artifacts", exact: true })).toBeVisible();
		await app.evaluate(() => globalThis.__failDownload());
		const failureBaseline = process.env.AO_THIN_SMOKE_DOWNLOAD_FAILURE_BASELINE === "1";
		if (failureBaseline) {
			await page.waitForTimeout(300);
			await expect(page.getByRole("alert")).toHaveCount(0);
		} else {
			await expect(page.getByRole("alert")).toContainText("Download failed: tldr-synthesis.md");
			await expect(page.getByRole("alert")).toContainText("Fixture host disconnected");
		}
		await page.screenshot({ path: join(evidence, `download-failure-navigation-${failureBaseline ? "before" : "after"}.png`) });
		if (!failureBaseline) {
			await page.getByRole("button", { name: "Dismiss notification", exact: true }).click();
			await expect(page.getByRole("alert")).toHaveCount(0);
		}
	}
	await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/artifacts"; });
	await expect(page.getByRole("heading", { name: "Artifacts", exact: true })).toBeVisible();
	await page.screenshot({ path: join(evidence, `download-library-${phase}.png`) });
	if (!baseline) await expect(page.getByRole("button", { name: "Download: tldr-synthesis.md", exact: true })).toBeVisible();
}
