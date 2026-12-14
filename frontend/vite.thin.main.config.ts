import { defineConfig } from "vite";

export default defineConfig({
	build: {
		sourcemap: false,
		license: { fileName: "main-licenses.md" },
		rolldownOptions: { external: ["original-fs"] },
	},
	plugins: [{
		name: "thin-client-process-boundary",
		moduleParsed(module) {
			const imports = [...module.importedIds, ...module.dynamicallyImportedIds];
			if (imports.some(id => /^(node:)?child_process$/.test(id)) &&
				!module.id.replaceAll("\\", "/").endsWith("/src/thin-client/update/native.ts")) {
				this.error("Only the managed client updater may import child_process.");
			}
		},
	}],
});
