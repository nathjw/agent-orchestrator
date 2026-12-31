import { CircleAlert, type LucideIcon } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { BusyIcon } from "./BusyIcon";

// Quick reads should neither move the controls nor announce a transient state.
// One delay per uninterrupted wait, even if the operation changes.
function useDelayedVisibility(pending: boolean) {
	const [visible, show] = useState(false);
	useEffect(() => {
		if (!pending) {
			show(false);
			return;
		}
		const timer = setTimeout(() => show(true), 200);
		return () => clearTimeout(timer);
	}, [pending]);
	return pending && visible;
}

export function useDelayedNotice(label?: string) {
	return useDelayedVisibility(!!label) ? label : undefined;
}

export function DelayedNotice({ children }: { children: ReactNode }) {
	return useDelayedVisibility(true) ? children : null;
}

export function HeaderProgress({ label }: { label: string }) {
	return <span className="header-progress" role="status" aria-atomic="true">
		<BusyIcon className="connection-spinner" /><span>{label}</span>
	</span>;
}

// Only pane owners opt into centring. Embedded checks use the inline treatment.
export function ReadState({ label, pane, icon: Icon }: { label: string; pane?: boolean; icon?: LucideIcon }) {
	const state = <div role="status" className={pane ? "read-state pane-state" : "read-state"}>
		<span>{Icon ? <Icon aria-hidden /> : <BusyIcon />}</span>{label}
	</div>;
	return Icon ? state : <DelayedNotice>{state}</DelayedNotice>;
}

export function TaskWarning({ children }: { children: string }) {
	return <span className="task-warning" role="alert"><CircleAlert aria-hidden />{children}</span>;
}

export function RequestNotice({ title = "Request unconfirmed", children, check, disabled }: {
	title?: string; children: ReactNode; check: () => void; disabled: boolean;
}) {
	return <div className="request-notice">
		<CircleAlert aria-hidden />
		<div role="status"><strong>{title}</strong><small>{children}</small></div>
		<button className="ghost" disabled={disabled} onClick={check}>Check status</button>
	</div>;
}
