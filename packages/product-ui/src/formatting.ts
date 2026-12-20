export type FormatTimeCompactOptions = {
	now?: number | Date;
};

export function formatTimeCompact(
	isoDate: string | null | undefined,
	options: FormatTimeCompactOptions = {},
): string {
	if (!isoDate) {
		return "just now";
	}
	const timestamp = new Date(isoDate).getTime();
	if (!Number.isFinite(timestamp)) {
		return "just now";
	}
	const now = options.now instanceof Date ? options.now.getTime() : (options.now ?? Date.now());
	const diffMs = now - timestamp;
	if (diffMs <= 0) {
		return "just now";
	}
	const diffMinutes = Math.floor(diffMs / 60_000);
	const diffHours = Math.floor(diffMinutes / 60);
	if (diffMinutes < 1) {
		return "just now";
	}
	if (diffMinutes < 60) {
		return `${diffMinutes}m ago`;
	}
	if (diffHours < 24) {
		return `${diffHours}h ago`;
	}
	return `${Math.floor(diffHours / 24)}d ago`;
}

export function formatTokenCount(totalTokens: number): string {
	const tokens = Math.max(0, Math.trunc(totalTokens));
	if (tokens < 1_000) {
		return `${tokens} tok`;
	}
	if (tokens < 1_000_000) {
		return `${formatUnit(tokens / 1_000)}K tok`;
	}
	if (tokens < 1_000_000_000) {
		return `${formatUnit(tokens / 1_000_000)}M tok`;
	}
	return `${formatUnit(tokens / 1_000_000_000)}B tok`;
}

function formatUnit(value: number): string {
	return value.toFixed(1).replace(/\.0$/, "");
}

/**
 * A session branch as people read it: the topic after the `ao/<session>/`
 * namespace, which only ties the PR to its session. A bare `root` branch has
 * no topic, so the session's own name stands in for it. Other branches are
 * returned unchanged.
 */
export function branchTopic(name: string): string {
	const match = /^ao\/([^/]+)\/(.+)$/.exec(name);
	if (!match) return name;
	return match[2] === "root" ? match[1] : match[2];
}
