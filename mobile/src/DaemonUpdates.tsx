import { createContext, useContext, useId, useLayoutEffect, useMemo, useRef, useSyncExternalStore, type ReactNode } from "react";
import { Activity, ArrowDownToLine, ArrowRight, Bot, Check, ChevronDown, CircleAlert, CircleCheck,
	Clock3, CloudOff, Info, LockKeyhole, RotateCw, Server, ShieldAlert, Terminal, TriangleAlert } from "lucide-react";
import { blockerLabels, canForce, interruptedInstalled, waitingForIdle, type UpdateStatus } from "../../frontend/src/api/daemon-updates";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { BusyIcon } from "./BusyIcon";
import type { PairedClient } from "./client";
import { canCheck, UpdateObserver, type UpdateView } from "./updateObserver";
import type { Host } from "./hosts";
import { Sheet } from "./Surface";

const Updates = createContext<UpdateObserver | undefined>(undefined);

export function UpdateProvider({ host, client, retryBlocked, reconnect, children }: {
	host?: Host; client?: PairedClient; retryBlocked?: boolean; reconnect: () => void; children: ReactNode;
}) {
	const observer = useMemo(() => new UpdateObserver(host?.handle ?? ""), [host?.handle, host?.address, host?.label]);
	const status = host?.status ?? "STALE";
	useLayoutEffect(() => observer.bind(client, status, retryBlocked), [observer, client, status, retryBlocked]);
	return <Updates.Provider value={observer}>
		{children}
		{host && <UpdateSheet observer={observer} host={host} reconnect={reconnect} />}
	</Updates.Provider>;
}

export function DaemonUpdateEntry({ manage }: { manage?: () => void }) {
	const observer = useContext(Updates);
	return observer && <Entry observer={observer} manage={manage} />;
}

function Entry({ observer, manage }: { observer: UpdateObserver; manage?: () => void }) {
	const view = useSyncExternalStore(observer.subscribe, observer.snapshot);
	useLayoutEffect(() => observer.entry(), [observer]);
	const { status: s, problem, sending } = view;
	const offer = s && !problem && !sending && !s.checkError && canForce(s) && s.checkState === "idle";
	const text = problem || sending || !s || s.phase !== "idle" && !waitingForIdle(s) || s.checkState === "checking" ?
		describe(view, "").title : s.mode === "pinned" ? [s.installedTag, "Pinned"].filter(Boolean).join(" · ") :
		waitingForIdle(s) ? s.offeredTag + " · Waiting for idle" : offer ? s.offeredTag + " available" :
		s.installedTag ? s.installedTag + " installed" : "Version unknown";
	return <button className={"task-row daemon-entry" + (offer ? " offered" : "")}
		onClick={event => observer.open(event.currentTarget, manage)}>
		<ArrowDownToLine /><span><strong>Daemon updates</strong><small>{text}</small></span><ChevronIcon direction="right" />
	</button>;
}

function duration(ms: number) {
	const minutes = Math.floor(ms / 60_000);
	if (!minutes) return Math.floor(ms / 1000) + " sec";
	if (minutes < 60) return minutes + " min";
	return Math.floor(minutes / 60) + " h " + minutes % 60 + " min";
}

function ago(now: number, time: number) {
	if (time > now || !now) return new Date(time).toLocaleString();
	return now - time < 10_000 ? "just now" : duration(now - time) + " ago";
}

function waiting(s: UpdateStatus) {
	const now = s.hostTime;
	return [now && s.waitingSince && now >= s.waitingSince ? "Waiting " + duration(now - s.waitingSince) : "",
		now && s.nextIdleRetryAt && s.nextIdleRetryAt > now ? "Next check in " + duration(s.nextIdleRetryAt - now) : "",
		s.reason].filter(Boolean).join(" · ") || "The host is waiting for work to finish.";
}

function ActiveWork({ status: s, inspect }: { status: UpdateStatus; inspect: () => void }) {
	const rows = s.blockers ?? [];
	const count = rows.reduce((sum, row) => sum + 1 + (row.omitted ?? 0), 0);
	const now = s.hostTime;
	const checked = s.idleCheckedAt;
	const old = checked && (!now || now < checked || now - checked > 120_000 || checked < (s.decisionAt ?? 0));
	return <details className="daemon-work" onToggle={event => { if (event.currentTarget.open) inspect(); }}>
		<summary><Activity />Active work{checked && !old ? " · " + count : ""}<ChevronDown /></summary>
		{!checked ? <p>Activity unknown. No idle check is available.</p> : <>
			{old && <p>Last known activity. It may have changed.</p>}
			{!rows.length && <p>No blockers found at the last check.</p>}
			{rows.map((row, i) => {
				const Icon = row.kind.startsWith("terminal") ? Terminal : row.kind === "task-agent" ? Bot : Activity;
				const owner = [row.projectId, row.sessionId, row.reviewId, row.itemId, row.harness].filter(Boolean).join(" · ") || row.id;
				return <p key={i}><Icon /><span>{Object.hasOwn(blockerLabels, row.kind) ? blockerLabels[row.kind] : "Activity unknown"}{owner && " · " + owner}
					{!!row.omitted && " · " + row.omitted + " more omitted"}</span></p>;
			})}
			<p>Activity checked {ago(now ?? 0, checked)}</p>
		</>}
	</details>;
}

// Release checks leave the last installation result intact. Keep its version
// attached to the explanation even when a newer release is available.
function installFailure(s: UpdateStatus, label: string, expected?: string) {
	if (!s.lastResult || s.lastResult === "ready" || s.lastResult === "cancelled") return;
	const tag = s.lastTag || "The last update";
	switch (s.lastResult) {
		case "rolled-back": return { title: "Update rolled back", note: label + " restored " + s.installedTag +
			" after " + (s.lastTag || "the update") + " failed." };
		case "recovery-required": return { title: "Recovery required", note: tag + " requires recovery. Restore the daemon on the host before retrying." };
		case "verification-failed": return { title: "Update failed verification", note: tag + " failed verification." };
		case "interrupted": return interruptedInstalled(s, expected) ? undefined :
			{ title: "Update interrupted", note: "Installation of " + (s.lastTag || "the update") + " was interrupted." };
		default: return { title: "Update failed", note: tag + " failed to install." };
	}
}

function describe({ status: s, fresh, feedback, problem, sending, expired, expected }: UpdateView, label: string) {
	const busy = (title: string, note: string) => ({ title, note, icon: BusyIcon, tone: "info" });
	const warn = (title: string, note: string) => ({ title, note, icon: CircleAlert, tone: "warn" });
	const failure = (title: string, note: string) => ({ title, note, icon: CircleAlert, tone: "bad" });
	const target = s?.phase === "idle" ? s.offeredTag : expected || s?.offeredTag;
	if (typeof problem === "object") return failure("Reconnect failed", problem.reconnectError);
	if (problem === "identity") return { title: "Host identity changed", note: "Verify the saved address before reconnecting.", icon: ShieldAlert, tone: "bad" };
	if (problem === "access") return failure("Access lost", "Check this phone’s pairing in Manage hosts. Pair again if revoked.");
	if (problem === "unsupported") return { title: "Updates unavailable", note: "This daemon doesn’t support remote updates. Update it on the host.", icon: Info, tone: "info" };
	if (problem === "invalid") return warn("Invalid update status", "Check the daemon version on the host before retrying.");
	if (expired) return warn("Status refresh paused", "Check status to see the latest version.");
	if (feedback === "unconfirmed") return warn("Request unconfirmed", "The restart may already be under way. Check the host before retrying.");
	if (problem === "offline" && s && (s.phase === "switching" || s.forced))
		return busy("Reconnecting…", "Waiting for " + label + " to confirm " + target + ".");
	if (problem === "offline") return { title: "Host offline", note: "Check your connection to " + label + ".", icon: CloudOff, tone: "warn" };
	if (problem) return warn("Update service unavailable", "Check the daemon on the host, then try again.");
	if (!s || !fresh) return busy("Checking daemon version…", "Reading the host’s update status.");
	if (sending === "force") return busy("Requesting update…", "Waiting for the host to accept " + target + ".");
	if (s.mode === "pinned") return { title: "Managed on the host", note: "This installation is pinned. Update it directly on " + label + ".", icon: LockKeyhole, tone: "info" };
	if (feedback === "retry") return warn("No restart confirmed", "Review the same update before retrying.");
	if (s.phase === "switching") return s.reason?.startsWith("Recovery required") ?
		failure("Recovery required", "Check the update service and restore the daemon on the host.") :
		busy("Restarting the daemon…", s.reason || "The connection may drop briefly.");
	if (s.phase === "preparing" || s.forced) return busy("Preparing the update…", "The host is downloading and verifying " + target + ".");
	if (sending === "check" || s.checkState === "checking") return busy("Checking for updates…", "Looking for a compatible release.");
	if (feedback === "changed") return warn("The update changed", waitingForIdle(s) ? waiting(s) :
		target ? "Review the latest version before continuing." : "The host reports " + s.installedTag + " running.");
	if (waitingForIdle(s)) return { title: "Waiting for idle", note: waiting(s), icon: Clock3, tone: "warn" };
	if (feedback === "verified") return { title: "Update verified", note: label + " is running the new version.", icon: CircleCheck, tone: "ok" };
	const checked = s.checkedAt ? "Checked " + ago(s.hostTime ?? 0, s.checkedAt) : "";
	const advice = "Check the host logs before retrying.";
	const checkFailed = s.checkError || feedback === "checkFailed";
	if (feedback === "unverified") return failure("Couldn’t verify the update",
		"Expected " + expected + ". Running " + s.installedTag + ". " + advice + (checkFailed ? " The release check also failed." : ""));
	const install = installFailure(s, label, expected);
	const history = install ? " " + install.note : "";
	if (checkFailed) return warn("Couldn’t check for updates",
		"Check that the host can reach GitHub, then try again." +
		(checked ? " Last successful check " + ago(s.hostTime ?? 0, s.checkedAt) + "." : "") + history);
	if (install && s.checkedAt <= s.finishedAt) return failure(install.title,
		install.note + (s.lastResult === "recovery-required" ? "" : " " + advice));
	const note = install ? checked + "." + history : checked;
	if (target) return { title: "Update available", note, icon: ArrowDownToLine, tone: "info" };
	if (s.checkedAt > s.finishedAt) return { title: "Up to date", note, icon: CircleCheck, tone: "ok" };
	return { title: "Running " + s.installedTag, note: checked || "No release check yet.", icon: Info, tone: "info" };
}

function UpdateSheet({ observer, host, reconnect }: { observer: UpdateObserver; host: Host; reconnect: () => void }) {
	const view = useSyncExternalStore(observer.subscribe, observer.snapshot);
	const { opener, review, feedback, problem, fresh, sending } = view;
	const s = review ?? view.status;
	const warningId = useId();
	const root = useRef<HTMLDivElement>(null);
	const entered = useRef(0);
	useLayoutEffect(() => {
		if (!root.current) return;
		if (review) entered.current = performance.now();
		const sheet = root.current.closest("dialog")!;
		sheet.querySelector("h2")?.focus({ preventScroll: true });
		sheet.querySelector(".sheet-content")!.scrollTop = 0;
	}, [review]);
	if (!opener) return null;
	const { title, note, icon: Icon, tone } = describe(view, host.label);
	const verified = fresh && feedback === "verified";
	const past = problem || s?.phase === "switching";
	const failedCheck = s?.checkError || feedback === "checkFailed";
	const lastKnown = !review && failedCheck && s?.phase === "idle";
	const target = s?.phase === "switching" ? view.expected || s.offeredTag : s?.offeredTag;
	const wait = !!s && waitingForIdle(s);
	const check = (label: string, primary = true) => <button className={primary ? "secondary" : "ghost"}
		onClick={() => observer.check(s!)}><RotateCw />{label}</button>;
	const done = <button className="ghost" onClick={observer.close}>Done</button>;
	function actions() {
		if (review) return <>
			<button className="ghost" onClick={observer.cancel}>Cancel</button>
			<button key="force" className="danger" disabled={!!sending || view.status?.checkState === "checking"} onClick={event => {
				// A second tap at the same position must not approve the new dialog.
				if (!event.detail || performance.now() - entered.current >= 400) observer.confirm(review);
			}}><RotateCw />Update now</button>
		</>;
		if (problem === "identity" || problem === "access") return view.manage ?
			<button className="secondary" onClick={() => { observer.close(); view.manage?.(); }}><Server />Manage hosts</button> : done;
		if (problem === "unsupported" || s?.mode === "pinned") return done;
		if (problem === "offline" && (s?.forced || s?.phase === "switching")) return;
		if (problem === "offline" || typeof problem === "object") return <button className="secondary" onClick={reconnect}><RotateCw />Reconnect</button>;
		if (problem || view.expired) return <button className="secondary" onClick={() => observer.refresh()}><RotateCw />Check status</button>;
		if (!s || !fresh || sending || s.checkState === "checking") return;
		if (verified) return <button className="secondary" onClick={observer.close}><Check />Done</button>;
		if (canForce(s)) return <>
			{wait || feedback === "retry" || feedback === "changed" ?
				<button className="ghost" onClick={observer.close}>{wait && feedback !== "retry" ? "Keep waiting" : "Close"}</button> :
				canCheck(s) && check("Check again", false)}
			<button className="secondary" onClick={() => observer.review(s)}><ArrowDownToLine />Update now</button>
		</>;
		if (wait) return <button className="ghost" onClick={observer.close}>Keep waiting</button>;
		if (canCheck(s)) return check(failedCheck ? "Try again" : "Check for updates");
		return null;
	}
	return <Sheet small title={review ? "Update now?" : "Daemon updates"} icon={review && <TriangleAlert />}
		closeLabel={review ? "Cancel confirmation" : "Close daemon updates"} returnFocus={opener} descriptionId={review ? warningId : undefined}
		close={review ? observer.cancel : observer.close} actions={actions()}>
		<div className="daemon-update" ref={root}>
			<div className="daemon-host"><Server /><span><strong><bdi>{host.label}</bdi></strong><small>{host.address}</small></span></div>
			<div className="daemon-versions"><span>{past ? "Last seen" : verified ? "Running" : target ? "Version" : "Installed"}</span>
				<b>{s?.installedTag || "Unknown"}</b>
				{target && <><ArrowRight aria-label="to" /><b>{lastKnown && "Last known "}{target}</b></>}
			</div>
			{review ? <div className="daemon-warning" id={warningId}>
					Restarting the daemon now skips the idle check once. Running agents, terminals and jobs may stop. Unsaved work may be lost.
					<small>You can’t cancel once it starts. Auto-update settings stay the same.</small>
				</div> : <>
					<div className={"daemon-state " + tone}>
						<Icon /><div>
							<strong role="status" aria-atomic="true">{title}
								{(verified || target) && <span className="sr-only"> · {verified ? s?.installedTag : target}</span>}
							</strong>
							<small>{note}</small>
						</div>
					</div>
					{s && wait && fresh && <ActiveWork key={s.requestId} status={s} inspect={() => observer.refresh(true)} />}
				</>}
		</div>
	</Sheet>;
}
