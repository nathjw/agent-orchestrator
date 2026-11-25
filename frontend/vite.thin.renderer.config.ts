import path from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

const root = path.dirname(fileURLToPath(import.meta.url));

// The complete build-time replacement manifest. Failures after an upstream
// export change are build errors, making new cloud dependencies reviewable.
export const THIN_REPLACEMENTS = {
	"src/renderer/lib/telemetry": "src/thin-client/renderer/no-telemetry.ts",
	"src/renderer/lib/sentry": "src/thin-client/renderer/no-sentry.ts",
	"src/renderer/components/BrowserPanel": "src/thin-client/renderer/RemoteBrowser.tsx",
	"src/renderer/hooks/useBrowserView": "src/thin-client/renderer/useRemoteBrowser.ts",
	"src/renderer/lib/cloud-session": "src/thin-client/renderer/no-cloud-session.ts",
	"src/renderer/hooks/useCloudCp": "src/thin-client/renderer/no-cloud.ts",
};
const replacements = new Map(
	Object.entries(THIN_REPLACEMENTS).map(([source, target]) => [path.join(root, source), path.join(root, target)]),
);
const thinModules: Plugin = {
	name: "ao-thin-capabilities",
	enforce: "pre",
	resolveId(source, importer) {
		if (!importer || !source.startsWith(".")) return null;
		return replacements.get(path.resolve(path.dirname(importer.split("?")[0]), source).replace(/\.tsx?$/, "")) ?? null;
	},
	generateBundle() {
		const modules = [...this.getModuleIds()]
			.filter((id) => !id.startsWith("\0"))
			.map((id) => path.relative(root, id))
			.sort();
		this.emitFile({ type: "asset", fileName: "thin-modules.json", source: JSON.stringify(modules, null, 2) });
	},
};
const csp = [
	"default-src 'self'",
	"script-src 'self' 'wasm-unsafe-eval'",
	"style-src 'self' 'unsafe-inline'",
	"img-src 'self' data: blob: http://127.0.0.1:*",
	"font-src 'self' data:",
	"connect-src 'self' blob: data: http://127.0.0.1:* ws://127.0.0.1:*",
	"media-src 'self' blob: http://127.0.0.1:*",
	"frame-src http://*.localhost:*",
	"object-src 'none'",
	"base-uri 'none'",
	"form-action 'none'",
].join("; ");

export default defineConfig({
	define: {
		"import.meta.env.VITE_AO_THIN_CLIENT": JSON.stringify("1"),
		"import.meta.env.VITE_AO_TEAMS": JSON.stringify("off"),
	},
	resolve: {
		dedupe: ["react", "react-dom", "motion"],
		alias: {
			"@": path.join(root, "src/renderer"),
			"@aoagents/product-ui": path.join(root, "../packages/product-ui/src/index.ts"),
			clsx: path.join(root, "node_modules/clsx"),
			"tailwind-merge": path.join(root, "node_modules/tailwind-merge"),
		},
	},
	plugins: [
		thinModules,
		react(),
		tailwindcss(),
		{
			name: "thin-csp",
			apply: "build",
			transformIndexHtml: () => [
				{ tag: "meta", attrs: { "http-equiv": "Content-Security-Policy", content: csp }, injectTo: "head-prepend" },
			],
		},
	],
	build: {
		outDir: ".vite/renderer/main_window",
		rollupOptions: { input: path.join(root, "thin-client.html") },
		sourcemap: false,
	},
});
