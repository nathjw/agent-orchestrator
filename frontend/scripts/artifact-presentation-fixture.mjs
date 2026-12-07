import { contractFallbacks, contractState, serveContractFallback, noTurnConversation, verifyContractFallbacks } from "./artifact-contract-fixture.mjs";
import { hierarchy, hierarchyFiles, hierarchyConversation, serveHierarchy, verifyHierarchy } from "./result-hierarchy-fixture.mjs";
import { explicitPresentation, explicitFiles, serveExplicit, explicitConversation, verifyExplicit } from "./artifact-explicit-fixture.mjs";
import assert from "node:assert/strict";
import { join } from "node:path";
import { serveReferenceFixture } from "./artifact-reference-fixture.mjs";
const href = (path, owner = "smoke-session") => `ao://sessions/smoke-project/${owner}/artifacts/${path}`;
export const presentationFiles = (owner, url) => hierarchy ? hierarchyFiles(owner,url) : explicitPresentation ? explicitFiles(owner,url) : (owner === "smoke-session" ? ["before.png", "after.png"] : ["comparison.html"]).filter(path => !contractState.missing || path !== "before.png").map(path => ({ id: path, path, name: path, kind: path.endsWith("html") ? "html" : "file", size: path.endsWith("html") ? 1_702_477 : 5000, registered: true, updatedAt: "2026-12-07T00:00:00Z", rawUrl: url(owner, path) }));
let turnState = "completed";
let compact = false;
let history = false;
let folded = process.env.AO_THIN_SMOKE_FOLDED_BASELINE === "1";
const body = `<!doctype html><html><body style="font:18px sans-serif;background:#eef4fa;color:#123;padding:20px"><h1>Self-contained comparison</h1><div style="display:flex;gap:20px"><section style="background:#ddd;padding:20px">Before</section><section style="background:#bde;padding:20px">After</section></div><label>Preview notes <input aria-label="Preview notes"></label><script>document.body.dataset.scriptRan='yes';fetch('https://artifact-preview.invalid/probe').then(()=>document.body.dataset.network='allowed',()=>document.body.dataset.network='blocked')</script></body></html>`;
const html = body + '<!--' + 'x'.repeat(1_702_477 - Buffer.byteLength(body) - 7) + '-->';
export function servePresentationFixture(path, res) {
 if (contractFallbacks && serveContractFallback(path, res)) return true;
 if (hierarchy && serveHierarchy(path,res,html)) return true;
 if (explicitPresentation && serveExplicit(path,res,html)) return true;
	if (path === "/api/v1/sessions/smoke-library-child/preview/files/comparison.html") {
		res.writeHead(200, { "content-type": "text/html" }); res.end(html); return true;
	}
	if (["before.png", "after.png"].some(file => path === `/api/v1/sessions/smoke-session/preview/files/${file}`)) return serveReferenceFixture("/api/v1/sessions/smoke-library-child/preview/files/plot.png", res);
	return false;
}
export function presentationConversation() {
 if (contractState.noTurn) return noTurnConversation();
 if (hierarchy) return hierarchyConversation();
 if (explicitPresentation) return explicitConversation();
	const at = "2026-12-07T00:00:00Z";
	const old = history ? Array.from({ length: 30 }, (_, index) => ({ id: `old-${index}`, state: "completed", requestedAt: at, completedAt: at })) : [];
	return { conversationId: "presentation-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: turnState === "running" ? "busy" : "ready", latestSequence: 104, activeBranchId: "root",
		turns: [...old, { id: "presentation-turn", state: turnState, requestedAt: at, startedAt: at, ...(turnState !== "running" ? { completedAt: at } : {}), artifacts: { files: ["before.png", "after.png"].map(path => ({ path, status: "added" })) } }],
		messages: [
			...old.flatMap((turn, index) => [{ id: `old-prompt-${index}`, turnId: turn.id, role: "user", origin: "human", text: `Earlier question ${index}`, sequence: index * 2 + 1, createdAt: at }, { id: `old-answer-${index}`, turnId: turn.id, role: "assistant", origin: "provider", text: `Earlier answer ${index}. Synthetic history for virtualization.`, sequence: index * 2 + 2, createdAt: at }]),
			{ id: "presentation-prompt", turnId: "presentation-turn", role: "user", origin: "human", text: "Compare the evidence and show the archived agent’s page.", sequence: 101, createdAt: at },
			...(folded ? [{ id: "presentation-progress", turnId: "presentation-turn", role: "assistant", origin: "provider", text: `[Earlier image](${href("before.png")})\n\n[Earlier page](${href("comparison.html", "smoke-library-child")})`, sequence: 102, createdAt: at }] : []),
			{ id: "presentation-answer", turnId: "presentation-turn", role: "assistant", origin: "provider", text: compact ? `A page inside prose: [Inline](${href("comparison.html", "smoke-library-child")}).\n\n| Evidence |\n| --- |\n| [Before](${href("before.png")}) |\n| [After](${href("after.png")}) |` : `[Before](${href("before.png")}) · [After](${href("after.png")})\n\n[Comparison page](${href("comparison.html", "smoke-library-child")})\n\nAgain: [Before](${href("before.png")}) and [Comparison](${href("comparison.html", "smoke-library-child")}).`, sequence: 103, createdAt: at },
		], activities: [{ id: "legacy-page", turnId: "presentation-turn", sequence: 104, activityKind: "system", status: "completed", summary: "Comparison", detail: { event: "artifact", artifact: { name: "Legacy comparison", path: "comparison.html", url: "/api/v1/sessions/smoke-library-child/artifact-files/comparison.html" } }, createdAt: at }],
		settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" },
	};
}
export async function verifyArtifactPresentations({ page, app, expect, evidence, baseline, requests }) {
 if (contractFallbacks) return verifyContractFallbacks({ page, app, expect, evidence, requests });
 if (hierarchy) return verifyHierarchy({page,app,expect,evidence,baseline,requests});
 if (explicitPresentation) return verifyExplicit({page,app,expect,evidence,baseline,requests});
	await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1100));
	await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
	await expect(page.getByRole("link", { name: "Comparison page", exact: true })).toBeVisible();
	if (folded) {
		await expect(page.getByRole("button", { name: /Worked/ })).toHaveAttribute("aria-expanded", "false");
		await page.getByRole("log").evaluate(element => { element.scrollTop = 0; });
		await page.screenshot({ path: join(evidence, "artifact-presentation-fold-before.png") });
		return;
	}
	if (baseline) {
		await page.getByRole("log").evaluate(element => { element.scrollTop = 0; });
		await page.screenshot({ path: join(evidence, "artifact-presentation-before.png") });
		compact = true;
		await page.reload();
		await expect(page.getByRole("link", { name: "Inline", exact: true })).toBeVisible();
		await page.getByRole("log").evaluate(element => { element.scrollTop = 0; });
		await page.screenshot({ path: join(evidence, "artifact-presentation-compact-before.png") });
		return;
	}
	const before = page.getByRole("button", { name: "Open image: Before", exact: true });
	const after = page.getByRole("button", { name: "Open image: After", exact: true });
	await expect(before).toBeVisible(); await expect(after).toBeVisible();
	await expect(before.locator("img")).toBeVisible();
	await expect.poll(() => before.locator("img").evaluate(image => image.naturalWidth)).toBeGreaterThan(0);
	await expect(page.getByRole("button", { name: /Open before.png, created/ })).toHaveCount(0);
	await after.click();
	await expect(page.getByRole("dialog", { name: "After", exact: true })).toBeVisible();
	await page.keyboard.press("ArrowLeft");
	await expect(page.getByRole("dialog", { name: "Before", exact: true })).toBeVisible();
	await page.keyboard.press("Escape");
	await expect(after).toBeFocused();
	const frame = page.locator('iframe[title="Comparison page"]');
	const notes = page.frameLocator('iframe[title="Comparison page"]').getByRole("textbox", { name: "Preview notes" });
	await expect(notes).toBeVisible();
	await expect(page.locator('iframe')).toHaveCount(1);
	await expect(page.frameLocator('iframe[title="Comparison page"]').locator('body')).toHaveAttribute('data-network', 'blocked');
	assert.equal(await frame.getAttribute("sandbox"), "allow-scripts");
	assert.equal(await frame.getAttribute("referrerpolicy"), "no-referrer");
	await notes.fill("Retained input state");
	await page.getByRole("log").evaluate(element => { element.scrollTop = 0; });
	await page.screenshot({ path: join(evidence, "artifact-presentation-after.png") });
	const original = await frame.elementHandle();
	await page.getByRole("button", { name: "Expand preview", exact: true }).click();
	await expect(notes).toHaveValue("Retained input state");
	await page.screenshot({ path: join(evidence, "artifact-presentation-expanded.png") });
	await page.getByRole("button", { name: "Reduce preview", exact: true }).click();
	await expect(notes).toHaveValue("Retained input state");
	assert.equal(await original.evaluate(element => element.isConnected), true);
	await expect(page.getByRole("button", { name: "Expand preview", exact: true })).toBeFocused();
	assert.equal(requests.some(([method, path]) => method === "POST" && /\/(renders|artifact-files|reports)(?:\/|$)/.test(path)), false);
	await page.reload();
	await expect(page.locator('iframe[title="Comparison page"]')).toHaveCount(1);
	await expect(page.getByRole("button", { name: "Open image: Before", exact: true })).toHaveCount(1);
	assert.ok(requests.some(([method, path]) => method === "GET" && path.includes("/smoke-library-child/preview/files/comparison.html")));
	for (const state of ["running", "interrupted"]) {
		turnState = state;
		await page.reload();
		await expect(page.getByRole("button", { name: "Open image: Before", exact: true })).toBeVisible();
		await expect(page.locator('iframe[title="Comparison page"]')).toHaveCount(1);
		await expect(page.getByText("2 Artifacts", { exact: true })).toHaveCount(0);
		await page.screenshot({ path: join(evidence, `artifact-presentation-${state}.png`) });
	}

	turnState = "completed";
	folded = true;
	await page.reload();
	await expect(before).toBeVisible();
	await notes.fill("Final answer survives fold toggles");
	const finalFrame = await frame.elementHandle();
	const fold = page.getByRole("button", { name: /Worked/ });
	await expect(fold).toHaveAttribute("aria-expanded", "false");
	await page.getByRole("log").evaluate(element => { element.scrollTop = 0; });
	await page.screenshot({ path: join(evidence, "artifact-presentation-fold-after.png") });
	await fold.click();
	await expect(page.getByRole("link", { name: "Earlier image", exact: true })).toBeVisible();
	await expect(page.getByRole("button", { name: "Open image: Earlier image", exact: true })).toHaveCount(0);
	await expect(page.locator("iframe")).toHaveCount(1);
	await fold.click();
	assert.equal(await finalFrame.evaluate(element => element.isConnected), true);
	await expect(notes).toHaveValue("Final answer survives fold toggles");
	await page.reload();
	await expect(before).toBeVisible();
	await expect(notes).toBeVisible();
	await expect(page.locator("iframe")).toHaveCount(1);
	folded = false;
	compact = true;
	await page.reload();
	const trigger = page.getByRole("button", { name: "Preview: Inline", exact: true });
	await expect(trigger).toBeVisible();
	await expect(page.locator("iframe")).toHaveCount(0);
	await expect(page.getByRole("table").getByRole("button", { name: "Open image: Before", exact: true })).toBeVisible();
	await page.screenshot({ path: join(evidence, "artifact-presentation-compact-after.png") });
	await trigger.click();
	const compactNotes = page.frameLocator('iframe[title="Inline"]').getByRole("textbox", { name: "Preview notes" });
	await compactNotes.fill("Compact state");
	await page.getByRole("button", { name: "Expand preview", exact: true }).click();
	await expect(compactNotes).toHaveValue("Compact state");
	await page.getByRole("button", { name: "Reduce preview", exact: true }).click();
	await expect(compactNotes).toHaveValue("Compact state");
	await page.getByRole("button", { name: "Close", exact: true }).click();
	await expect(trigger).toBeFocused();

	compact = false;
	history = true;
	await page.reload();
	await expect(notes).toBeVisible();
	await notes.fill("Virtualized history state");
	const historyFrame = await frame.elementHandle();
	await page.getByRole("log").evaluate(element => { element.scrollTop = 0; });
	await expect(page.getByText("Earlier answer 0. Synthetic history for virtualization.", { exact: true })).toBeVisible();
	assert.equal(await historyFrame.evaluate(element => element.isConnected), true);
	await expect(notes).toHaveValue("Virtualized history state");
	await page.getByRole("log").evaluate(element => { element.scrollTop = element.scrollHeight; });
	await expect(notes).toBeVisible();
	await expect(notes).toHaveValue("Virtualized history state");

}
