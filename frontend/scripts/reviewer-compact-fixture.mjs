import assert from "node:assert/strict";
import { join } from "node:path";

export const reviewerCompactFocus = process.env.AO_THIN_SMOKE_REVIEWER_COMPACT_ONLY === "1";
const compacted = new Set();

export function serveReviewerCompact(req, path, send) {
	if (!reviewerCompactFocus || req.method !== "POST" || !/^\/api\/v1\/reviews\/[^/]+\/conversation\/compact$/.test(path)) return false;
	compacted.add(path.split("/")[4]);
	send({ tokensBefore: 42000 }, 202);
	return true;
}

export function reviewerCompactActivities(id) {
	return compacted.has(id) ? [{ id: `compact-${id}`, sequence: 3, activityKind: "system", status: "completed", summary: "Compacted history", detail: { event: "compaction", tokensBefore: 42000, tokensAfter: 6000 } }] : [];
}

export async function verifyReviewerCompact({ page, expect, evidence, requests, errors }) {
	const baseline = process.env.AO_THIN_SMOKE_REVIEWER_COMPACT_BASELINE === "1";
	await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session"; });
	for (const [tab, id] of [["Reviewer", "smoke-review"], ["Reviewer 2 · opencode-v2", "support-a"]]) {
		await page.getByRole("tab", { name: tab, exact: true }).click();
		const editor = page.getByRole("combobox", { name: "Message the agent" });
		await editor.fill("/");
		const option = page.getByRole("option", { name: /compact/i });
		await expect(option).toHaveCount(baseline ? 0 : 1);
		await editor.fill("/compact");
		await page.screenshot({ path: join(evidence, `${id}-compact-${baseline ? "before" : "after"}.png`) });
		if (baseline) {
			await editor.fill("");
		} else {
			await editor.press("Enter");
			await expect.poll(() => requests.some(([method, path]) => method === "POST" && path === `/api/v1/reviews/${id}/conversation/compact`)).toBe(true);
			await expect(page.getByText("The conversation history was compacted", { exact: true })).toBeVisible();
			await page.screenshot({ path: join(evidence, `${id}-compacted-after.png`) });
		}
	}
	assert.equal(requests.some(([method, path]) => method === "POST" && path.includes("/conversation/messages")), false);
	assert.equal(requests.some(([method, path]) => method === "POST" && /^\/api\/v1\/sessions\/[^/]+\/conversation\/compact$/.test(path)), false);
	assert.deepEqual(errors, []);
	console.log(JSON.stringify({ scope: "reviewer compaction", baseline, ok: true, evidence }));
}
