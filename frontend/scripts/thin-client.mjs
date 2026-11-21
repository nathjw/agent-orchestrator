import { execFileSync, spawn } from "node:child_process";
import { createRequire } from "node:module";
import { dirname } from "node:path";
import { fileURLToPath } from "node:url";
const frontend = fileURLToPath(new URL("../", import.meta.url));
const [command = "start", ...args] = process.argv.slice(2);
if (!["start", "package"].includes(command)) throw new Error("Use thin-client.mjs start|package");
if (command === "start" && process.platform === "linux") {
	const require = createRequire(import.meta.url);
	execFileSync(
		"bash",
		[fileURLToPath(new URL("../../scripts/prepare-thin-sandbox.sh", import.meta.url)), dirname(require("electron"))],
		{ stdio: "inherit" },
	);
}
const env = { ...process.env, AO_THIN_CLIENT: "1" };
delete env.CHROME_DEVEL_SANDBOX;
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
		env,
	},
);
child.on("error", (error) => {
	console.error(error.message);
	process.exitCode = 1;
});
child.on("exit", (code) => {
	process.exitCode = code ?? 1;
});
