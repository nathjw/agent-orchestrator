import { expect, it } from "vitest";
import { cadence, localClock } from "./ChatTime";

const brisbane = localClock("en-AU", "Australia/Brisbane", true);

it("starts the local day at Brisbane midnight, including the year boundary", () => {
	const next = cadence(brisbane);
	expect(next("2025-12-31T13:59:59Z", "Sent")).toMatchObject({ day: "31 Dec 2025", short: "23:59" });
	expect(next("2025-12-31T09:00:00-05:00", "Recorded")).toMatchObject({ day: "1 Jan 2026", short: "00:00" });
	expect(next("2026-01-01T00:00:01+10:00", "Sent", true)?.short).toBe("00:00");
});

it("counts 30 seconds from the last shown clock and keeps exact instants for quiet steps", () => {
	const next = cadence(brisbane);
	const at = (seconds: number, important = false) =>
		next(new Date(Date.UTC(2024, 1, 29, 0, 0, seconds)).toISOString(), "Recorded", important);
	expect(at(0)?.day).toContain("29 Feb 2024");
	expect(at(10)?.short).toBeUndefined();
	expect(at(29)?.exact).toMatch(/Recorded .*10:00:29 GMT\+10:00/);
	expect(at(30)?.short).toBe("10:00");
	expect(at(31, true)?.short).toBe("10:00");
	expect(at(60)?.short).toBeUndefined();
	expect(at(61)?.short).toBe("10:01");
	expect(at(30)?.short).toBe("10:00");
});

it("distinguishes the repeated hour by historical offset and respects locale and clock overrides", () => {
	const ny = localClock("en-US", "America/New_York", true);
	const next = cadence(ny);
	const first = "2020-11-01T05:14:15Z", second = "2020-11-01T06:14:15Z";
	expect(next(first, "Sent")?.exact).toMatch(/1:14:15 GMT-04:00/);
	expect(next(second, "Sent")).toMatchObject({ short: "01:14", exact: expect.stringContaining("GMT-05:00") });
	expect(cadence(localClock("en-GB", "America/New_York", false))(second, "Sent")).toMatchObject({ day: "1 Nov 2020", short: "01:14 am" });
});

it("ignores malformed or missing wire dates without using the client clock or advancing cadence", () => {
	const next = cadence(brisbane);
	for (const value of [null, undefined, "", "now", "1", "2026-02-29T10:30:00Z", "0001-01-01T00:00:00Z",
		"2026-04-30", "2026-04-30T23:59:59", "2026-04-30T24:00:00Z", "2026-04-30T12:00:00+29:00"])
		expect(next(value, "Sent", true)).toBeUndefined();
	expect(next("2026-04-30T12:00:00.456Z", "Recorded")?.day).toContain("30 Apr 2026");
});
