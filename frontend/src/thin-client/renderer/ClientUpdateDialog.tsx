import { useEffect, useState } from "react";
import type { ClientUpdate } from "../../shared/client-update";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { Button } from "../../renderer/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle } from "../../renderer/components/ui/dialog";
import { hasPendingFiles } from "../../renderer/hooks/useFileAttachments";
import { aoBridge } from "../../renderer/lib/bridge";
import { hasUnsafeChatDrafts } from "../../renderer/lib/chat-draft-boundary";
import { useWorkQueueDraftStore } from "./work-queue-drafts";

const hostKey = "ao.clientUpdate.host";
export function restartHost() {
	try {
		return localStorage.getItem(hostKey) ?? "";
	} catch {
		return "";
	}
}

const errors = {
	check: "Couldn’t reach or verify the client release. Check your connection and try again.",
	login: "Sign in to github.com with GitHub CLI using the OS credential store, then retry.",
	drafts: "Couldn’t save all drafts. Finish pending edits and attachments or unlock your OS credential store, then retry.",
	launch: "The new client didn’t start. The previous version has been restored.",
	install: "Couldn’t verify or install the update. Your current version is still active.",
};
const progress = {
	saving: "Saving drafts…",
	downloading: "Downloading client…",
	verifying: "Verifying and staging client…",
	restarting: "Restarting Agent Orchestrator…",
};

export function ClientUpdateDialog({ hostId, dirty }: { hostId?: string; dirty: boolean }) {
	const bridge = aoBridge.app.clientUpdate;
	const [state, setState] = useState<ClientUpdate>({ phase: "idle" });
	const [blocked, setBlocked] = useState(false);
	const [restoreAttempt, setRestoreAttempt] = useState(0);
	useEffect(() => {
		if (!bridge) return;
		let mounted = true;
		const stop = bridge.onChange(next => {
			if (restartHost() && (next.phase === "failed" || next.phase === "idle")) localStorage.removeItem(hostKey);
			setBlocked(false);
			setState(next);
		});
		void (async () => {
			const data = await bridge.restoreDrafts();
			if (!mounted) return;
			if (data) useWorkQueueDraftStore.setState({ drafts: JSON.parse(data) });
			const initial = await bridge.ready();
			if (restartHost()) localStorage.removeItem(hostKey);
			if (mounted) setState(initial);
		})().catch(() => setState({ phase: "failed", reason: "drafts" }));
		return () => { mounted = false; stop(); };
	}, [bridge, restoreAttempt]);

	if (!bridge || state.phase === "idle") return null;
	if (state.phase === "failed" && state.reason === "install" && !state.tag) {
		return (
			<Dialog open onOpenChange={open => { if (!open) void bridge.later(); }}>
				<DialogContent showCloseButton={false}>
					<DialogTitle>Client updates unavailable</DialogTitle>
					<DialogDescription>
						Couldn’t verify this installation. Restart the desktop to try again.
						If the problem persists, reinstall with the desktop installer.
					</DialogDescription>
					<DialogClose asChild><Button className="self-end">Dismiss</Button></DialogClose>
				</DialogContent>
			</Dialog>
		);
	}
	const busy = state.phase !== "available" && state.phase !== "failed";
	const retry = state.phase === "failed";
	const restoring = retry && state.reason === "drafts" && !state.tag;
	const apply = () => {
		if (busy) return;
		if (restoring) return setRestoreAttempt(value => value + 1);
		if (!state.tag) return void bridge.apply();
		const drafts = useWorkQueueDraftStore.getState().drafts;
		// Respect the same unsaved-change guards as closing the window. Never
		// serialize pending files or silently bypass an unsuccessful chat write.
		if (dirty || hasUnsafeChatDrafts() || hasPendingFiles() ||
			Object.values(drafts).some(draft => draft.submitting || draft.attachments?.length) ||
			!window.dispatchEvent(new Event("beforeunload", { cancelable: true }))) {
			setBlocked(true);
			return;
		}
		try {
			if (hostId) localStorage.setItem(hostKey, hostId);
			void bridge.apply(state.tag, Object.keys(drafts).length ? JSON.stringify(drafts) : undefined);
		} catch {
			setBlocked(true);
		}
	};
	return (
		<ConfirmDialog
			open
			title={retry ? "Client update paused" : busy ? "Updating Agent Orchestrator" : "Client update available"}
			description={busy ? progress[state.phase] : retry ? errors[state.reason] :
				`Install Agent Orchestrator ${state.tag} and restart this desktop. Your remote sessions will keep running.`}
			error={blocked ? errors.drafts : undefined}
			busy={busy}
			cancelLabel="Later"
			confirmLabel={retry || blocked ? "Retry" : "Update and restart"}
			onConfirm={apply}
			onOpenChange={open => {
				if (open || busy) return;
				if (restoring) setState({ phase: "idle" });
				else void bridge.later();
			}}
		>
			{busy && <progress aria-label="Client update progress" className="w-full" max={100} value={state.percent} />}
		</ConfirmDialog>
	);
}
