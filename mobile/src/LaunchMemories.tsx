import type { components } from "../../frontend/src/api/schema";

type Memories = components["schemas"]["SessionManagerLaunchMemories"];

export interface MemoryChoice {
	key?: string;
	note: string;
}

// Shared by project and host-only launches. The preview key is valid only
// for the worker and scope of that read. Never persist it as a preference.
export function memoryChoice(worker: string, preview?: Memories): MemoryChoice {
	if (worker === "claude-code") return { note: "Claude Code uses its own memories." };
	if (preview?.status === "unsupported") return { note: "This agent doesn’t support AO memories." };
	if (preview?.status === "unconfigured") return { note: "No memories configured." };
	const scope = preview?.source === "project" ? "Project" : preview?.source === "host" ? "Host" : "";
	if (preview?.status === "unavailable") return { note: (scope || "AO") + " memories are unavailable." };
	if (preview?.status === "available" && scope && worker && typeof preview.key === "string" && /^[a-f0-9]{64}$/.test(preview.key))
		return { key: preview.key, note: scope + " memories" };
	return { note: "Update AO on the host to check memories." };
}

export function MemorySwitch({ choice, enabled, change }: {
	choice: MemoryChoice; enabled: boolean; change: (enabled: boolean) => void;
}) {
	return <div className="memory-choice" data-anchor="Use memories">
		<button type="button" className="ghost" role="switch" aria-label="Use memories" aria-checked={enabled}
			aria-description={choice.note} disabled={!choice.key && !enabled} onClick={() => change(!enabled)}>
			Use memories <span aria-hidden="true" />
		</button>
		<small>{choice.note}</small>
	</div>;
}
