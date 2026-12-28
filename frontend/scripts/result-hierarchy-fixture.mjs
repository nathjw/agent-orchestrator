import { readFile } from "node:fs/promises";
import { join } from "node:path";
import assert from "node:assert/strict";
import { serveReferenceFixture } from "./artifact-reference-fixture.mjs";
export const hierarchy = process.env.AO_THIN_SMOKE_RESULT_HIERARCHY === "1";
let mode = "129";
const at = "2026-12-07T00:00:00Z",
	fingerprint = "a".repeat(64),
	owner = "smoke-session",
	project = "smoke-project";
const ref = (path, caption) => ({
	kind: "artifact",
	reference: path,
	artifactId: path,
	sessionId: owner,
	projectId: project,
	version: 1,
	fingerprint,
	caption,
});
const paths = () =>
	mode === "126" || mode === "128"
		? []
		: mode === "pruned"
			? ["renamed-plan.md"]
			: mode === "118"
			? ["plan.md"]
			: mode === "129"
				? ["comparison.html", ...Array.from({ length: 11 }, (_, i) => `capture-${i}.png`)]
				: [
						"report.md",
						"before.png",
						"after.png",
						...Array.from({ length: mode === "127" ? 8 : 13 }, (_, i) => `older-${i}.png`),
						"diagnostic.log",
						"input.json",
					];
export function hierarchyFiles(session, url) {
	return session === owner
		? paths().map((path) => ({
				id: mode === "pruned" ? "plan.md" : path,
				path,
				name: path,
				kind: path.endsWith("html") ? "html" : path.endsWith("md") ? "markdown" : "file",
				size: 5000,
				registered: true,
				updatedAt: at,
				sha256: fingerprint,
				rawUrl: url(session, path),
			}))
		: [];
}
function refs() {
	if (mode === "pruned") return [ref("plan.md", "Saved plan")];
	if (mode === "126")
		return [
			{
				kind: "response",
				reference: "answer",
				sessionId: owner,
				projectId: project,
				conversationId: "hierarchy-conversation",
				turnId: "hierarchy-turn",
				caption: "Conversation findings",
			},
		];
	if (mode === "128") return [1, 2].map((i) => ({ kind: "proposal", reference: `draft-${i}`, sessionId: owner, projectId: project }));
	const all = paths();
	return [
		{
			...ref(all[0], mode === "129" ? "Before and after comparison" : mode === "118" ? "Implementation plan" : "Verification report"),
			supporting: all
				.slice(1)
				.map((path, i) => ({
					...ref(path, i === 0 ? "Before" : i === 1 ? "After" : path),
					group: i < 2 ? "Settings comparison" : "Additional evidence",
				})),
		},
	];
}
export function hierarchyConversation() {
	return {
		conversationId: "hierarchy-conversation",
		sessionId: owner,
		harness: "codex",
		mode: "chat",
		controller: "ready",
		latestSequence: 2,
		activeBranchId: "root",
		turns: [
			{
				id: "hierarchy-turn",
				state: "completed",
				requestedAt: at,
				completedAt: at,
				artifacts: { files: paths().map((path) => ({ path, status: "added" })) },
			},
		],
		messages: [
			{
				id: "prompt",
				turnId: "hierarchy-turn",
				role: "user",
				origin: "human",
				sequence: 1,
				text: `Synthetic task ${mode}: review the main result and its evidence.`,
				createdAt: at,
			},
			{
				id: "answer",
				turnId: "hierarchy-turn",
				role: "assistant",
				origin: "provider",
				sequence: 2,
				text:
					mode === "126"
						? "Findings are recorded here. Review and merge are still pending."
						: mode === "128"
							? "Two draft proposals are ready for human review."
							: `The result is ready to inspect.\n\n[${mode === "129" ? "Comparison" : "Report"}](ao://sessions/${project}/${owner}/artifacts/${paths()[0]})`,
				createdAt: at,
			},
		],
		activities: [],
		settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" },
	};
}
export function serveHierarchy(path, res, html) {
	const json = (value) => {
		res.writeHead(200, { "content-type": "application/json" });
		res.end(JSON.stringify(value));
		return true;
	};
	if (path === `/api/v1/sessions/${owner}/workflow`)
		return json({
			task: {
				taskId: owner,
				lifecycle: mode === "126" ? "completed" : "open",
				revision: 1,
				epoch: 0,
				outputReady: false,
				planningResults: [
					{
						id: "result",
						taskId: owner,
						epoch: 0,
						current: true,
						presentationOnly: true,
						turnId: "hierarchy-turn",
						summary: "Synthetic results",
						deliveredAt: at,
						references: refs(),
					},
				],
			},
		});
	if (path.includes("/work-queue/items/draft-"))
		return json({
			item: {
				id: path.split("/").at(-1),
				title: `Proposal ${path.split("-").at(-1)}`,
				prompt: "Synthetic draft for human approval",
				draft: true,
				state: "pending",
				projectId: project,
				laneId: "lane",
				revision: 1,
			},
		});
	if (path.endsWith("/artifact-versions"))
		return json({ path: "comparison.html", mediaVersions: true, versions: mode === "pruned" ? Array.from({ length: 50 }, (_, i) => ({ version: i + 2, fileFingerprint: fingerprint, createdAt: at })) : [{ version: 1, fileFingerprint: fingerprint, createdAt: at }] });
	if (path.includes("/artifact-versions/1"))
		return json({ content: "# Verification report\n\nSynthetic saved report.", version: 1, createdAt: at });
	if (path.includes(`/sessions/${owner}/preview/files/`)) {
		if (path.endsWith(".png")) return serveReferenceFixture("/api/v1/sessions/smoke-library-child/preview/files/plot.png", res);
		res.writeHead(200, { "access-control-expose-headers": "ETag", etag: `"${fingerprint}"`, "content-type": path.endsWith("html") ? "text/html" : "text/plain" });
		res.end(path.endsWith("html") ? html : "# Verification report\n\nSynthetic result and evidence.");
		return true;
	}
	return false;
}
export async function verifyHierarchy({ page, app, expect, evidence, baseline, requests }) {
	await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1100));
	await page.evaluate(() => {
		window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session";
	});
	for (const scenario of ["129", "127", "123", "118", "126", "128", "pruned"]) {
		mode = scenario;
		await page.reload();
		await expect(page.getByText(`Synthetic task ${mode}: review the main result and its evidence.`, { exact: true })).toBeVisible();
		if (!baseline) {
			const bar = page.getByRole("button", { name: /primary results? View in inspector/ });
			await expect(bar).toBeVisible();
			assert.ok((await bar.boundingBox()).height <= 40, "Chat results bar stays one slim row");
			await page.screenshot({ path: join(evidence, `hierarchy-${mode}-bar.png`) });
			await bar.focus();
			await page.keyboard.press("Enter");
			await expect(page.getByRole("tab", { name: "Artifacts", exact: true })).toHaveAttribute("aria-selected", "true");
			const results = page.getByRole("region", { name: "Task results" });
			await expect(results).toHaveCount(1);
			await expect(results).toBeVisible();
			if (mode === "129") {
				await expect(page.locator("iframe")).toHaveCount(1);
 await expect.poll(() => results.getByRole("button",{name:"Open image: Before",exact:true}).locator("img").evaluate(image=>image.naturalWidth)).toBeGreaterThan(0);
 await expect(page.getByRole("button", {name:/Open capture-0.png, created/})).toHaveCount(0);
				await expect(results.getByText("Primary result · Presented")).toBeVisible();
				await expect(results.getByRole("region", { name: "Settings comparison" })).toBeVisible();
				const disclosure = results.getByText("Show all evidence (11)");
				await disclosure.focus();
				await page.keyboard.press("Enter");
				await expect(disclosure).toHaveAttribute("aria-expanded", "true");
				await page.screenshot({ path: join(evidence, "hierarchy-keyboard-expanded.png") });
				await page.keyboard.press("Space");
				await expect(disclosure).toHaveAttribute("aria-expanded", "false");
				await expect(disclosure).toBeFocused();
				await results.evaluate((el) => (el.scrollTop = 0));
			}
			if (mode === "127") {
				const before = results.getByRole("button", {name:"Open image: Before",exact:true});
 await before.click();
 await expect(page.getByRole("dialog",{name:"Before",exact:true})).toBeVisible();
 await page.keyboard.press("ArrowRight");
 await expect(page.getByRole("dialog",{name:"After",exact:true})).toBeVisible();
 await page.keyboard.press("Escape");
 await expect(before).toBeFocused();
 await results.getByRole("button", { name: "Before", exact: true }).click();
 const savedDialog = page.getByRole("dialog", { name: "Before · Saved version 1", exact: true });
 await expect(savedDialog).toBeVisible();
 await expect.poll(() => savedDialog.getByRole("img", { name: "before.png", exact: true }).evaluate(image => image.naturalWidth)).toBeGreaterThan(0);
 await page.screenshot({ path: join(evidence, "hierarchy-saved-media-dialog.png") });
 await page.keyboard.press("Escape");
 const destination = join(evidence, "downloaded-evidence.md");
				await app.evaluate(({ dialog }, filePath) => {
					dialog.showSaveDialog = async () => ({ canceled: false, filePath });
				}, destination);
				await results.getByRole("button", { name: "Download: Verification report", exact: true }).click();
				await expect.poll(async () => readFile(destination, "utf8").catch(() => "")).toContain("Synthetic result");
			}
			if (mode === "127" || mode === "123") await expect(results.getByText(`Show all evidence (${paths().length - 1})`)).toBeVisible();
			if (mode === "118") {
				for (const from of ["artifacts", "summary", "closed"]) {
					await results.getByRole("button", { name: "View latest", exact: true }).click();
					await expect(page.getByText("Synthetic result and evidence.", { exact: true })).toBeVisible();
					await expect(results).toHaveCount(0);
					if (from === "summary") await page.getByRole("tab", { name: "Summary", exact: true }).click();
					if (from === "closed") await page.getByRole("button", { name: "Close inspector panel", exact: true }).click();
					await bar.click();
					await expect(results).toBeVisible();
					await expect(page.getByRole("tab", { name: "Artifacts", exact: true })).toHaveAttribute("aria-selected", "true");
				}
				await page.screenshot({ path: join(evidence, "hierarchy-results-return.png") });
			}
			if (mode === "126") {
				await expect(results.getByRole("link", { name: "Conversation findings" })).toBeVisible();
				await expect(results.getByText("Task: completed")).toBeVisible();
				await results.getByRole("link", { name: "Conversation findings" }).click();
				await expect(page.locator('[data-chat-message-id="answer"] .chat-annotation-target')).toBeVisible();
				await page.screenshot({ path: join(evidence, "hierarchy-response-focus.png") });
				await expect(page.getByText("Findings are recorded here. Review and merge are still pending.", { exact: true })).toBeVisible();
			}
			if (mode === "pruned") {
				await expect(results.getByRole("button", { name: "Saved plan", exact: true })).toBeDisabled();
				await expect(results.getByRole("button", { name: "Download: Saved plan", exact: true })).toHaveCount(0);
				await expect(results.getByRole("button", { name: "View latest", exact: true })).toBeEnabled();
				await page.screenshot({ path: join(evidence, "hierarchy-pruned-after.png") });
				await results.getByRole("button", { name: "View latest", exact: true }).click();
				await expect(page.getByRole("button", { name: "renamed-plan.md", exact: true }).and(page.locator('[aria-haspopup="menu"]'))).toBeVisible();
				await expect(page.getByText("Synthetic result and evidence.", { exact: true })).toBeVisible();
				await page.screenshot({ path: join(evidence, "hierarchy-pruned-live-open.png") });
			}
			if (mode === "128") {
				await expect(results.getByRole("link", { name: "Proposal 1" })).toBeVisible();
				await expect(results.getByText(/draft-2 · Draft/)).toBeVisible();
			}
		}
		if (baseline || mode !== "pruned") await page.screenshot({ path: join(evidence, `hierarchy-${mode}-${baseline ? "before" : "after"}.png`) });
	}
	mode = "123";
	await page.evaluate(() => {
		window.location.hash = "/host/smoke-asb/project/smoke-project/artifacts?owner=smoke-session";
	});
	await page.reload();
	if (!baseline) {
		const results = page.getByRole("region", { name: "Task results" });
		await expect(results.getByRole("button", { name: "Verification report", exact: true })).toBeVisible();
		const all = page.getByRole("button", { name: "Show all files (18)", exact: true });
		await all.focus();
		await page.keyboard.press("Enter");
		await expect(page.getByRole("button", {name:"Show fewer files",exact:true})).toHaveAttribute("aria-expanded", "true");
		await page.getByRole("list").last().evaluate(el => { el.scrollTop = 0; });
		await expect(page.getByRole("button", { name: /^input\.json/ }).first()).toBeVisible();
	}
	await page.screenshot({ path: join(evidence, `hierarchy-inspector-${baseline ? "before" : "after"}.png`) });
	assert.equal(
		requests.some(([method, path]) => method === "POST" && /workflow|artifact-registrations/.test(path)),
		false,
	);
}
