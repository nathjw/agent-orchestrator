import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
const frontend = fileURLToPath(new URL("../", import.meta.url));
const [command = "start", ...args] = process.argv.slice(2);
if (!["start", "package"].includes(command)) throw new Error("Use thin-client.mjs start|package");
const child = spawn(
	process.execPath,
	[
		fileURLToPath(new URL("../node_modules/@electron-forge/cli/dist/electron-forge.js", import.meta.url)),
		command,
		...args,
	],
	{
		cwd: frontend,
		stdio: "inherit",
		env: { ...process.env, AO_THIN_CLIENT: "1" },
	},
);
child.on("error", (error) => {
	console.error(error.message);
	process.exitCode = 1;
});
child.on("exit", (code) => {
	process.exitCode = code ?? 1;
});
