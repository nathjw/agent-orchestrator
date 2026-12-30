import { workspaceLimit } from "../hosts";

// Leave room for the existing entries but force the next route or receipt to reclaim space.
export function nearLimit(handle: string, entries: [string, unknown][]) {
	const recovery = JSON.stringify(["park", "one", null, "item", "1", "recovery"]);
	const encode = (data: string) => JSON.stringify({ v: 1, handle, entries: [...entries, [recovery, data]] });
	return encode("x".repeat(workspaceLimit - encode("").length - 8));
}

// V1 saved each disclosure and reading position independently, in write order.
export function busyWorkspace(handle: string, saved: [string, unknown][] = []) {
	const entries = [...saved];
	const encode = () => JSON.stringify({ v: 1, handle, entries });
	let length = encode().length;
	for (let i = 0; ; i++) {
		const item = i % 2 ? "survey-" + i : "river-🌊";
		const version = i % 2 ? "2026-10-02T17:04:23Z" : String(i + 1);
		const fields = { section: "settings", anchor: { item: "settings", offset: -14, top: 425 }, execution: true, technical: true };
		const group: [string, unknown][] = Object.entries(fields).map(([field, value]) =>
			[JSON.stringify(["park", item, null, "item", version, field]), value]);
		length += JSON.stringify(group).length - 1;
		if (length > workspaceLimit) return encode();
		entries.push(...group);
	}
}
