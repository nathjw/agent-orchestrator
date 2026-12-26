import { isBuiltin } from "node:module";
import { resolve, relative } from "node:path";
import { defineConfig } from "vitest/config";

const workspace = resolve(import.meta.dirname, "..");
export default defineConfig({
	publicDir: false,
	envDir: false,
	resolve: {
		alias: { "@aoagents/product-ui/UnpairedHostView": resolve(workspace, "packages/product-ui/src/UnpairedHostView.tsx") },
	},
	test: { environment: "jsdom", globals: true },
	build: { target: "chrome115", assetsInlineLimit: 0, modulePreload: false },
	plugins: [{
		name: "mobile-import-boundary",
		apply: "build",
		enforce: "pre",
		resolveId(id) {
			if (isBuiltin(id) || /^electron(\/|$)/.test(id)) this.error("Desktop dependency: " + id);
		},
		generateBundle() {
			for (const id of this.getModuleIds()) {
				if (id.includes("browser-external")) {
					this.error("External mobile dependency: " + id);
				}
				if (id.startsWith("\0")) continue;
				const path = relative(workspace, id).replaceAll("\\", "/");
				if (/^(mobile\/(src\/|index\.html$)|packages\/product-ui\/src\/)/.test(path)) continue;
				if (["frontend/assets/ao-logo.svg", "frontend/src/styles/tokens.css"].includes(path)) continue;
				if (/^node_modules\/(react|react-dom|scheduler)\//.test(path)) continue;
				this.error("Unexpected mobile dependency: " + path);
			}
		},
	}],
});
