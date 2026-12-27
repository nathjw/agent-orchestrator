import { execFileSync } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

export const macIconCatalog = ".cache/Assets.car";

// The app and its standalone launcher both request AppIcon. Build a regular
// flat asset catalog from the same ICNS the older macOS fallback displays.
// Unlike Icon Composer's .icon bundles this also works on our macOS 15 runner.
export function compileMacIcon() {
	const temp = mkdtempSync(join(tmpdir(), "ao-icon-"));
	try {
		const catalog = join(temp, "Assets.xcassets");
		const appIcon = join(catalog, "AppIcon.appiconset");
		const iconset = join(temp, "AppIcon.iconset");
		const info = { author: "xcode", version: 1 };
		mkdirSync(catalog);
		writeFileSync(join(catalog, "Contents.json"), JSON.stringify({ info }));
		execFileSync("iconutil", ["-c", "iconset", "-o", iconset, "assets/icon.icns"]);
		renameSync(iconset, appIcon);
		const images = [16, 32, 128, 256, 512].flatMap(points => {
			const size = `${points}x${points}`;
			return ["1x", "2x"].map(scale => ({
				idiom: "mac", size, scale,
				filename: `icon_${size}${scale === "2x" ? "@2x" : ""}.png`,
			}));
		});
		writeFileSync(join(appIcon, "Contents.json"), JSON.stringify({ info, images }));
		execFileSync("xcrun", [
			"actool", catalog, "--compile", temp, "--app-icon", "AppIcon",
			"--output-partial-info-plist", join(temp, "partial.plist"),
			"--target-device", "mac", "--platform", "macosx", "--minimum-deployment-target", "13.0",
		], { stdio: "inherit" });
		mkdirSync(".cache", { recursive: true });
		copyFileSync(join(temp, "Assets.car"), macIconCatalog);
	} finally {
		rmSync(temp, { recursive: true, force: true });
	}
}
