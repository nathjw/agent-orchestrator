/** Resolve literal host paths without using the desktop's filesystem semantics. */
export function memoryAbsolutePath(value: string, cwd = ""): string | undefined {
	if (!value || /[$`*?\[\]{}\n\r]/.test(value) || value.startsWith("~")) return undefined;
	const windows = /^[a-z]:[\\/]/i.test(value) || /^[a-z]:[\\/]/i.test(cwd);
	const slash = (path: string) => windows ? path.replaceAll("\\", "/") : path;
	let path = slash(value);
	const absolute = (path: string) => windows ? /^[a-z]:\//i.test(path) : path.startsWith("/");
	if (!absolute(path)) {
		if (!absolute(slash(cwd))) return undefined;
		path = `${slash(cwd)}/${path}`;
	}
	const prefix = windows ? path.slice(0, 2).toLowerCase() : "";
	const parts: string[] = [];
	for (const part of path.slice(windows ? 3 : 1).split("/")) {
		if (part === "..") parts.pop();
		else if (part && part !== ".") parts.push(part);
	}
	return `${prefix}/${parts.join("/")}`;
}

export function isMemoryPath(path: string, directory: string): boolean {
	const root = memoryAbsolutePath(directory);
	if (!root) return false;
	// Windows paths are case insensitive; POSIX paths are not.
	if (/^[a-z]:/i.test(root)) return path.toLowerCase().startsWith(`${root.replace(/\/$/, "").toLowerCase()}/`);
	return path.startsWith(`${root.replace(/\/$/, "")}/`);
}
