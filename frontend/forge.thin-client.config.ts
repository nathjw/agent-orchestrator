import type { ForgeConfig } from "@electron-forge/shared-types";
import { VitePlugin } from "@electron-forge/plugin-vite";
import { FusesPlugin } from "@electron-forge/plugin-fuses";
import { FuseV1Options, FuseVersion } from "@electron/fuses";

// No upstream helpers/resources, signing credentials, publishers, update feed,
// daemon, ACP runtime, tmux, cloudflared or native execution dependencies.
const config: ForgeConfig = {
	packagerConfig: {
		asar: true,
		name: "ao-remote",
		executableName: "ao-remote",
		appBundleId: "io.nathanw.ao-remote",
		icon: "assets/icon",
		extendInfo: { CFBundleDisplayName: "Agent Orchestrator", CFBundleIconName: "AppIcon" },
		win32metadata: { FileDescription: "Agent Orchestrator", ProductName: "Agent Orchestrator" },
		extraResource: ["assets/icon.png", ...(process.platform === "darwin" ? ["assets/Assets.car"] : [])],
		ignore: (file) => file !== "" && file !== "/package.json" && !file.startsWith("/.vite"),
	},
	rebuildConfig: { onlyModules: [] },
	makers: [],
	publishers: [],
	plugins: [
		new VitePlugin({
			build: [
				{ entry: "src/thin-client/main.ts", config: "vite.thin.main.config.ts" },
				{ entry: "src/thin-client/preload.ts", config: "vite.preload.config.ts", target: "preload" },
			],
			renderer: [{ name: "main_window", config: "vite.thin.renderer.config.ts" }],
		}),
		new FusesPlugin({
			version: FuseVersion.V1,
			[FuseV1Options.RunAsNode]: false,
			[FuseV1Options.EnableNodeOptionsEnvironmentVariable]: false,
			[FuseV1Options.EnableNodeCliInspectArguments]: false,
			[FuseV1Options.OnlyLoadAppFromAsar]: true,
			[FuseV1Options.GrantFileProtocolExtraPrivileges]: false,
		}),
	],
};
export default config;
