export function formatRelativeTime(iso: string, now: Date): string {
	const seconds = Math.min(0, (new Date(iso).getTime() - now.getTime()) / 1000);
	if (!Number.isFinite(seconds)) return "";
	const format = new Intl.RelativeTimeFormat("en", { numeric: "auto" });
	const abs = Math.abs(seconds);
	if (abs < 60) return format.format(Math.round(seconds), "second");
	if (abs < 3600) return format.format(Math.round(seconds / 60), "minute");
	if (abs < 86_400) return format.format(Math.round(seconds / 3600), "hour");
	return format.format(Math.round(seconds / 86_400), "day");
}
