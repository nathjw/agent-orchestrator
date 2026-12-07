import assert from "node:assert/strict";
import { join } from "node:path";

// Synthetic mutations only; never reads a real task or artifact directory.
export const contractFallbacks = process.env.AO_THIN_SMOKE_ARTIFACT_FALLBACKS === "1";
export const contractState = { missing: false, noTurn: false, offline: false };
export function serveContractFallback(path, res) {
 if (contractState.offline || contractState.missing && path.endsWith("/preview/files/before.png")) {
  res.writeHead(contractState.offline ? 503 : 404, { "content-type": "application/json" });
  res.end(JSON.stringify({ error: { code: "FIXTURE_UNAVAILABLE", message: "Synthetic unavailable artifact" } }));
  return true;
 }
 return false;
}
export function noTurnConversation() {
 return { conversationId: "presentation-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "ready", latestSequence: 0, activeBranchId: "root", turns: [], messages: [], activities: [], settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" } };
}
export async function verifyContractFallbacks({ page, app, expect, evidence, requests }) {
 await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1100));
 await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
 await expect(page.getByRole("button", { name: "Open image: Before", exact: true })).toBeVisible();
 contractState.missing = true;
 await page.reload();
 await expect(page.getByText("Artifact unavailable or registering", { exact: true }).first()).toBeVisible();
 await expect(page.getByRole("link", { name: "Before", exact: true }).first()).toHaveAttribute("href", "ao://sessions/smoke-project/smoke-session/artifacts/before.png");
 await page.screenshot({ path: join(evidence, "artifact-deleted.png") });
 contractState.missing = false;
 contractState.noTurn = true;
 await page.reload();
 await expect(page.getByRole("combobox", { name: "Message the agent", exact: true })).toBeVisible();
 await expect(page.locator("iframe")).toHaveCount(0);
 await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/artifacts?owner=smoke-session"; });
 await expect(page.getByRole("button", { name: /^before\.png/ }).first()).toBeVisible();
 await page.screenshot({ path: join(evidence, "artifact-no-turn-panel.png") });
 contractState.noTurn = false;
 await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
 await page.reload();
 await expect(page.getByRole("button", { name: "Open image: Before", exact: true })).toBeVisible();
 contractState.offline = true;
 await page.evaluate(() => window.dispatchEvent(new Event("ao:remote-host-check")));
 await expect(page.getByText("Host disconnected", { exact: true }).first()).toBeVisible({ timeout: 30000 });
 await expect(page.getByRole("link", { name: "Before", exact: true }).first()).toBeVisible();
 await page.screenshot({ path: join(evidence, "artifact-offline.png") });
 assert.equal(requests.some(([method, path]) => method === "POST" && /\/(renders|artifact-registrations|reports|workflow)(?:\/|$)/.test(path)), false);
}
