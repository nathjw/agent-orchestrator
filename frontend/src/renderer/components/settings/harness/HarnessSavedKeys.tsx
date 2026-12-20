import { LoaderCircle } from "@/components/app-icons";
import { useEffect, useRef, useState } from "react";
import { removeProviderKey, type ProviderKey } from "../../../hooks/useProviderKeys";
import type { AgentId } from "../../../lib/agent-options";
import { Button } from "../../ui/button";
import { KeyWarning, REMOVE_CONFIRM_MS, savedKeySummary } from "../providerKeyUi";
import { HarnessDetailGroup, HarnessDetailRow } from "./harness-ui";

/** Without an agent, offer removal of host keys that have no sign-in panel. */
export function HarnessSavedKeys({ agentId, hostId, providerKeys, onProviderKeysChanged }: {
	agentId?: AgentId;
	hostId?: string;
	providerKeys?: ProviderKey[];
	onProviderKeysChanged?: () => void;
}) {
	const [notice, setNotice] = useState<{ warn: boolean; text: string } | null>(null);
	const keys = providerKeys?.filter((key) => key.configured
		&& (agentId ? key.agents.includes(agentId) : key.agents.length === 0)) ?? [];
	if (!keys.length && !notice) return null;
	return <HarnessDetailGroup title={agentId ? "API keys" : "Other saved API keys on this host"}>
		{keys.map((key) => <SavedKeyRow key={key.name} providerKey={key} hostId={hostId} onRemoved={(result) => {
			setNotice(result.withdrawFailed
				? { warn: true, text: "Removed, but apps outside AO can still see this key until you log out." }
				: { warn: false, text: "Removed. Copies an agent saved in its own settings stay there." });
			onProviderKeysChanged?.();
		}} />)}
		{notice ? <div className="px-3 py-2.5">{notice.warn
			? <KeyWarning>{notice.text}</KeyWarning>
			: <p role="status" className="text-xs leading-4 text-settings-muted">{notice.text}</p>}</div> : null}
	</HarnessDetailGroup>;
}

function SavedKeyRow({ providerKey, hostId, onRemoved }: { providerKey: ProviderKey; hostId?: string; onRemoved: (result: ProviderKey) => void }) {
	const [confirm, setConfirm] = useState(false);
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState("");
	const mounted = useRef(true);
	useEffect(() => {
		mounted.current = true;
		return () => { mounted.current = false; };
	}, []);
	useEffect(() => {
		if (!confirm || busy) return;
		const timer = window.setTimeout(() => setConfirm(false), REMOVE_CONFIRM_MS);
		return () => window.clearTimeout(timer);
	}, [confirm, busy]);
	const remove = async () => {
		if (busy) return;
		if (!confirm) {
			setConfirm(true);
			return;
		}
		setBusy(true);
		setError("");
		try {
			const result = await removeProviderKey(providerKey.name, hostId);
			if (mounted.current) onRemoved(result);
		} catch (err) {
			if (mounted.current) setError(err instanceof Error ? err.message : "Could not remove the key.");
		} finally {
			if (mounted.current) {
				setConfirm(false);
				setBusy(false);
			}
		}
	};
	return <HarnessDetailRow
		label={providerKey.label}
		description={savedKeySummary(providerKey)}
		secondary={error ? <p role="alert" className="w-full text-xs leading-4 text-error">{error}</p> : undefined}
	>
		<Button type="button" size="sm" variant="destructive-ghost" disabled={busy} onClick={() => void remove()}>
			{busy ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : null}
			{confirm ? "Confirm remove" : "Remove"}
		</Button>
	</HarnessDetailRow>;
}
