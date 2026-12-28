import assert from "node:assert/strict";
import { join } from "node:path";

export function report(version) {
	const marker = version === 1 ? "Bridge checks underway" : "North bridge open";
	return `<!doctype html><meta charset="utf-8">
<style>body{background:#f3faf7;color:#154637;font:18px system-ui;padding:5%}h1{font-size:1.7em}button{background:#146451;color:white;padding:12px 20px;border:none;border-radius:8px;font:inherit}</style>
<img alt="Crossing" width="96" src="data:image/svg+xml;base64,${Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="96" height="40"><path d="M0 35Q48 -20 96 35" stroke="#146451" fill="none" stroke-width="8"/></svg>').toString("base64")}">
<p>RIVER ATLAS · v${version}</p><h1>${marker}</h1>
<button disabled>Checks: 0</button>
<!--${"x".repeat(1_100_000)}-->
<script>let count=0;const button=document.querySelector("button");button.disabled=false;button.onclick=e=>e.target.textContent="Checks: "+(++count)</script>`;
}

export async function verifyHtmlArtifact({ page, app, expect, evidence, baseline, artifactPath }) {
	await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1000));
	await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
	const button = name => page.getByRole("button", { name, exact: true });
	const capture = state => page.screenshot({ path: join(evidence, `html-${state}-${baseline ? "before" : "after"}.png`) });
	const document = page.frameLocator(`iframe[title="${artifactPath}"]`);
	const check = async version => {
		await expect(document.getByRole("heading")).toHaveText(version === 1 ? "Bridge checks underway" : "North bridge open");
		await expect(document.locator("body")).toHaveCSS("color", "rgb(21, 70, 55)");
		await expect.poll(() => document.locator("img").evaluate(img => img.naturalWidth)).toBe(96);
		await expect(page.locator(`iframe[title="${artifactPath}"]`)).toHaveAttribute("sandbox", "allow-scripts");
		await expect(page.locator(`iframe[title="${artifactPath}"]`)).toHaveAttribute("src", /^http:\/\/ao-render-[a-f0-9]+\.localhost:\d+\/$/);
		await expect(page.locator('diffs-container, [data-artifact-selection-scope]')).toHaveCount(0);
		const counter = document.getByRole("button");
		await expect(counter).toBeEnabled();
		await counter.press("Enter");
		await expect(counter).toHaveText("Checks: 1");
		assert.equal(await counter.evaluate(() => typeof window.ao), "undefined");
	};
	await page.getByRole("link", { name: "Read TLDR report", exact: true }).click();
	await button("Maximize").click();
	if (baseline) await expect(page.locator('pre[aria-label="large-report.html"]')).toBeVisible();
	else await check(2);
	await capture("live");
	await button(artifactPath).press("ArrowDown");
	await page.getByRole("menuitem", { name: "Version history", exact: true }).hover();
	const versions = page.getByRole("menu", { name: "Version history" }).getByRole("menuitem");
	await expect(versions).toHaveCount(2);
	await versions.filter({ hasNotText: "Current" }).click();
	if (baseline) await expect(page.locator("pre").filter({ hasText: "Bridge checks underway" })).toBeVisible();
	else await check(1);
	await capture("saved");
	if (baseline) return;
	await button("Zoom in").click();
	await expect.poll(() => page.locator(`iframe[title="${artifactPath}"]`).evaluate(frame => new DOMMatrix(getComputedStyle(frame).transform).a)).toBeGreaterThan(1);
	await button("Reset zoom").click();
	await button("Return to panel").click();
	await expect(document.getByRole("button")).toHaveText("Checks: 1");
	await button("Maximize").click();
	// Chromium can drop clicks just after a cross-origin frame moves even
	// when hover already matches. Require a stable pointer target first.
	const counter = document.getByRole("button");
	let target, stableSince;
	await expect.poll(async () => {
		const box = await counter.boundingBox();
		assert.ok(box);
		const x = box.x + box.width / 2, y = box.y + box.height / 2;
		await page.mouse.move(x, y);
		if (target?.x !== x || target.y !== y || !await counter.evaluate(el => el.matches(":hover"))) {
			target = { x, y };
			stableSince = performance.now();
		}
		return performance.now() - stableSince;
	}).toBeGreaterThan(500);
	await expect(counter).toHaveText("Checks: 1");
	await counter.click();
	await expect(counter).toHaveText("Checks: 2");
	await button("Back to current").click();
	await check(2);
}
