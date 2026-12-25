import { useState } from "react";
import { useFileAttachments, type FileAttachmentPayload } from "../hooks/useFileAttachments";

export type DocumentCheck = { name?: string; mimeType: string; digest: string };

// Keep only a verifier in the launch journal. The upload data is canonical
// base64 from useFileAttachments. Hash one file at a time to bound memory.
export async function documentChecks(files: FileAttachmentPayload[]) {
	const checks: DocumentCheck[] = [];
	for (const { name, mimeType, data } of files) {
		const bytes = new TextEncoder().encode(data);
		const hash = await crypto.subtle.digest("SHA-256", bytes);
		checks.push({ name, mimeType, digest: btoa(String.fromCharCode(...new Uint8Array(hash))) });
	}
	return checks;
}

export function LaunchDocuments({ expected, onVerified }: {
	expected: DocumentCheck[];
	onVerified: (files: FileAttachmentPayload[]) => void;
}) {
	const picker = useFileAttachments();
	const [matched, setMatched] = useState(new Map<number, FileAttachmentPayload>());
	const [checking, setChecking] = useState(false);
	const [error, setError] = useState("");

	async function verify(files: File[]) {
		setChecking(true);
		setError("");
		try {
			const selected = await picker.addFiles(files);
			const payload = selected.flatMap(({ name, mimeType, data }) => data ? [{ name, mimeType, data }] : []);
			const checks = await documentChecks(payload);
			// Allow separate folders and reordered selections. Match each occurrence
			// once, then restore the original order for the request fingerprint.
			const next = new Map(matched);
			for (const [i, check] of checks.entries()) {
				const index = expected.findIndex((a, j) => !next.has(j) && a.digest === check.digest &&
					a.mimeType === check.mimeType && a.name === check.name);
				if (index >= 0) next.set(index, payload[i]!);
			}
			if (next.size !== matched.size + files.length) {
				setError("These files don’t match the remaining documents. Choose the original files.");
				return;
			}
			if (next.size === expected.length) onVerified(expected.map((_, index) => next.get(index)!));
			else setMatched(next);
		} catch {
			setError("Couldn’t verify the documents. Retry is blocked.");
		} finally {
			picker.clear();
			setChecking(false);
		}
	}

	return <div className="space-y-1 text-sm">
		<p role="status" className="break-words">Reattach the original documents to retry this launch. {expected
			.filter((_, index) => !matched.has(index)).map(file => file.name).join(", ")}</p>
		<input className="max-w-full" type="file" multiple aria-label="Reattach documents" disabled={checking} onChange={event => {
			const files = Array.from(event.currentTarget.files ?? []);
			event.currentTarget.value = "";
			if (files.length) void verify(files);
		}} />
		{checking && <p role="status">Checking documents…</p>}
		{error && <p role="alert">{error}</p>}
	</div>;
}
