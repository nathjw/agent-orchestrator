// jsdom doesn't implement the dialog top layer. Chromium exercises the native behavior.
HTMLDialogElement.prototype.showModal ??= function () { this.open = true; };
HTMLDialogElement.prototype.close ??= function () { this.open = false; };
window.requestAnimationFrame ??= callback => window.setTimeout(() => callback(performance.now()), 0);

// Synchronous device fixture for component tests. Browser journeys exercise
// the real asynchronous adapter, including process recreation and I/O errors.
import { beforeEach, vi } from "vitest";
import type { DraftSession } from "../draftBridge";
export const phone = new Map<string, Record<string, string>>();
export const full = new Set<string>();
export const unreadable = new Set<string>();
export const delayed = new Map<string, Promise<void>>();
beforeEach(() => { phone.clear(); full.clear(); unreadable.clear(); delayed.clear(); });
vi.mock("../draftBridge", () => ({
	connectDrafts(handle: string, ready: (session: DraftSession) => void, fail: () => void, workspace = "") {
		if (unreadable.has(handle)) return fail();
		const entries = phone.get(handle) ?? {};
		phone.set(handle, entries);
		ready({ workspace, entries, async write(changes) {
			if (full.has(handle)) throw new Error("Storage full");
			for (const [key, value] of Object.entries(changes)) {
				if (value) entries[key] = value;
				else delete entries[key];
			}
			if (delayed.has(handle)) await delayed.get(handle);
		} });
	},
}));
