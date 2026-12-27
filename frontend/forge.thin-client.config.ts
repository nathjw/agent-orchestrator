import type { ForgeConfig } from "@electron-forge/shared-types";
import { VitePlugin } from "@electron-forge/plugin-vite";
import { FusesPlugin } from "@electron-forge/plugin-fuses";
import { FuseV1Options, FuseVersion } from "@electron/fuses";
import { compileMacIcon, macIconCatalog } from "./scripts/mac-icon";

// No upstream helpers/resources, signing credentials, publishers, update feed,
// daemon, ACP runtime, tmux, cloudflared or native execution dependencies.
const config: ForgeConfig = {
	packagerConfig: {
		asar: true,
		name: "ao-remote",
		executableName: "ao-remote",
		appBundleId: "io.nathanw.ao-remote",
		// Seal the final bundle after Forge changes the plist, resources and fuses.
		// Ad hoc signing needs no developer identity or provisioning profile.
		osxSign: process.platform === "darwin" ? {
			identity: "-",
			identityValidation: false,
			preEmbedProvisioningProfile: false,
			preAutoEntitlements: false,
			continueOnError: false,
			// Keep Electron's ad hoc runtime settings. Hardened library validation
			// requires a Team ID shared by the app and Electron Framework.
			optionsForFile: () => ({ hardenedRuntime: false, entitlements: [], timestamp: "none" }),
		} : undefined,
		icon: "assets/icon",
		extendInfo: { CFBundleDisplayName: "Agent Orchestrator", CFBundleIconName: "AppIcon" },
		win32metadata: { FileDescription: "Agent Orchestrator", ProductName: "Agent Orchestrator" },
		extraResource: ["assets/icon.png", ...(process.platform === "darwin" ? [macIconCatalog] : [])],
		ignore: (file) => file !== "" && file !== "/package.json" && !file.startsWith("/.vite"),
	},
	hooks: {
		prePackage: async (_config, platform) => {
			if (platform === "darwin") compileMacIcon();
		},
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
