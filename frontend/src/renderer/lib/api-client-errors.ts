// Preserve plain-text API failures as Errors for callers that throw response.error.
export function withNormalizedApiErrors<T extends object>(client: T): T {
	const wrapped = { ...client };
	for (const key of ["GET", "PUT", "POST", "DELETE", "OPTIONS", "HEAD", "PATCH", "TRACE"]) {
		const method: unknown = Reflect.get(client, key);
		if (typeof method !== "function") continue;
		Reflect.set(wrapped, key, async (...args: unknown[]) => {
			let result: unknown = await Reflect.apply(method, client, args);
			if (result && typeof result === "object" && "error" in result) {
				if (result.error != null && typeof result.error !== "object") result = { ...result, error: new Error(String(result.error)) };
			}
			return result;
		});
	}
	return wrapped;
}
