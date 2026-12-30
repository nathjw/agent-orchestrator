import { workspaceLimit } from "../hosts";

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
