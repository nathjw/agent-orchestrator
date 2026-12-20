// @vitest-environment node
import { describe, it, expect, beforeEach, afterEach } from "vitest";
import { mkdtemp, rm, writeFile, readFile, readdir } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import {
	readUiSettings,
	writeUiSettings,
	UI_SETTINGS_FILE_NAME,
	DEFAULT_UI_SETTINGS,
} from "./ui-settings";

describe("ui-settings", () => {
	let dir: string;
	beforeEach(async () => {
		dir = await mkdtemp(path.join(os.tmpdir(), "ao-ui-settings-"));
	});
	afterEach(async () => {
		await rm(dir, { recursive: true, force: true });
	});

	it("returns safe defaults when no file exists", async () => {
		expect(await readUiSettings(dir)).toEqual(DEFAULT_UI_SETTINGS);
	});

	it("ignores an old language preference and preserves sound and shell settings", async () => {
		const file = path.join(dir, UI_SETTINGS_FILE_NAME);
		await writeFile(file, JSON.stringify({ locale: "ja", soundNotificationsEnabled: false }));
		expect(await readUiSettings(dir)).toEqual({ ...DEFAULT_UI_SETTINGS, soundNotificationsEnabled: false });
		await writeUiSettings(dir, { terminalShell: { kind: "git-bash" } });
		expect(JSON.parse(await readFile(file, "utf8"))).toEqual({
			soundNotificationsEnabled: false,
			terminalShell: { kind: "git-bash" },
		});
	});

	it("falls back to defaults on garbage", async () => {
		await writeFile(path.join(dir, UI_SETTINGS_FILE_NAME), "{not json", "utf8");
		expect(await readUiSettings(dir)).toEqual(DEFAULT_UI_SETTINGS);
	});

	it("atomic write leaves no temp file behind", async () => {
		await writeUiSettings(dir, { soundNotificationsEnabled: false });
		const entries = await readdir(dir);
		expect(entries).toEqual([UI_SETTINGS_FILE_NAME]);
	});
});
