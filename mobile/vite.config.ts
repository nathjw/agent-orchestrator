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
	test: { deps: { optimizer: { client: { enabled: true, include: ["@mynaui/icons-react", "lucide-react"] } } },
		setupFiles: ["./src/test/setup.ts"], environment: "jsdom", globals: true },
	build: { target: "chrome115", assetsInlineLimit: 0, modulePreload: false },
	plugins: [{
		name: "isolated-android-fixtures",
		apply: (_, env) => env.mode === "fixture",
		transformIndexHtml: { order: "pre", handler: html => html.replace("/src/main.tsx", "/src/test/entry.tsx") },
	}, {
		name: "mobile-import-boundary",
		apply: "build",
		enforce: "pre",
		resolveId(id) {
			if (isBuiltin(id) || /^electron(\/|$)/.test(id)) this.error("Desktop dependency: " + id);
		},
		generateBundle() {
			const production = Array.from(this.getModuleIds()).some(id => id.endsWith("/mobile/src/main.tsx"));
			for (const id of this.getModuleIds()) {
				if (id.includes("browser-external")) {
					this.error("External mobile dependency: " + id);
				}
				if (id.startsWith("\0")) continue;
				const path = relative(workspace, id).replaceAll("\\", "/");
				if (production && /^mobile\/src\/(test\/|.*\.test\.)/.test(path)) this.error("Test dependency: " + path);
				if (/^(mobile\/(src\/|index\.html$)|packages\/product-ui\/src\/)/.test(path)) continue;
				if (/^frontend\/src\/thin-client\/renderer\/message-(intent|row)\.ts$/.test(path)) continue;
				if (/^frontend\/src\/renderer\/components\/chat\/(composerSuggest|activity-(action|icons|payload|step|summary)|literal-tool-calls|memory-path|memory-writes|orchestrator-commands)\.ts$/.test(path)) continue;
				if (["frontend/src/api/daemon-updates.ts", "frontend/src/renderer/components/app-icons.tsx", "frontend/src/renderer/components/chat/LatticeLoader.tsx",
					"frontend/src/renderer/components/chat/lattice.css", "frontend/src/renderer/lib/model-labels.ts", "frontend/src/renderer/lib/mcp-tool.ts", "frontend/src/renderer/lib/render-frame.ts",
					"frontend/src/renderer/lib/emoji-shortcodes.ts", "frontend/src/renderer/lib/utils.ts", "frontend/src/renderer/types/conversation.ts",
					"frontend/src/renderer/components/chat/messageAttachments.ts", "frontend/src/renderer/lib/file-media.ts",
					"packages/shared/chat/ansi.ts", "packages/shared/chat/pull-request-automation.ts", "packages/shared/files/file-formats.ts", "packages/shared/files/diff-parser.ts", "packages/shared/artifacts/links.ts", "packages/shared/artifacts/deliverables.ts", "frontend/assets/ao-logo.svg", "frontend/src/styles/tokens.css", "frontend/src/renderer/lib/sse-backoff.ts"].includes(path)) continue;
				if (/^frontend\/src\/renderer\/lib\/(workflow-(run|run-labels|run-map|activity|history|status)|pr-repository)\.ts$/.test(path)) continue;
				if (/^node_modules\/(prop-types|acorn|@mynaui\/icons-react|lucide-react|diff|gemoji|marked|react|react-dom|scheduler|clsx|tailwind-merge)\//.test(path)) continue;
				this.error("Unexpected mobile dependency: " + path);
			}
		},
	}],
});
