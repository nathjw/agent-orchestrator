/**
 * owner/name of the repository a pull request URL points at (GitHub
 * /owner/name/pull/N or GitLab /owner/name/-/merge_requests/N), or undefined.
 */
export function prRepositoryFromUrl(raw: string | undefined): string | undefined {
	if (!raw) return undefined;
	try {
		const match = new URL(raw).pathname.match(/^\/([^/]+\/[^/]+)\/(?:pull|issues|-\/merge_requests)\/\d+/);
		return match?.[1];
	} catch {
		return undefined;
	}
}
