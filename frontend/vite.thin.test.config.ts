import { defineConfig } from "vitest/config";
import type { Plugin } from "vite";
import react from "@vitejs/plugin-react";
import thin from "./vite.thin.renderer.config";

export default defineConfig({
	resolve: thin.resolve,
	plugins: [
		...(thin.plugins ?? []).filter((plugin): plugin is Plugin =>
			Boolean(plugin && "name" in plugin && plugin.name === "ao-thin-capabilities"),
		),
		react(),
	],
	test: {
		environment: "jsdom",
		clearMocks: false,
		silent: "passed-only",
		testTimeout: 20_000,
		globals: true,
		setupFiles: "./src/renderer/test/setup.ts",
		exclude: ["**/node_modules/**", "dist/**", "dist-electron/**", "e2e/**", "src/docs/**"],
	},
});
