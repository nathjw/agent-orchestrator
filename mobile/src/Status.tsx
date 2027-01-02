import { CircleAlert, type LucideIcon } from "lucide-react";
import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useState, type ReactNode } from "react";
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

// Each reader owns its lifetime. The header owns the single delayed indicator,
// including hand-offs from task discovery to the selected pane's reads.
const RegisterRead = createContext<((label: string) => () => void) | undefined>(undefined);
export const TaskProgress = createContext<string | undefined | null>(null);

export function TaskReads({ children }: { children: ReactNode }) {
	const [reads, set] = useState<{ label: string }[]>([]);
	const register = useCallback((label: string) => {
		const read = { label };
		set(all => [...all, read]);
		return () => set(all => all.filter(entry => entry !== read));
	}, []);
	return <RegisterRead.Provider value={register}>
		<TaskProgress.Provider value={reads[0]?.label}>{children}</TaskProgress.Provider>
	</RegisterRead.Provider>;
}

export function QueryProgress({ label, pane }: { label: string; pane?: boolean }) {
	const register = useContext(RegisterRead);
	useLayoutEffect(() => register?.(label), [register, label]);
	if (!register) return <ReadState label={label} pane={pane} />;
	return pane ? <div className="task-placeholder" aria-hidden="true"><i /><i /><i /></div> : null;
}

export function HeaderProgress({ label, line }: { label: string; line?: boolean }) {
	return <span className="header-progress" role="status" aria-atomic="true">
		{!line && <BusyIcon className="connection-spinner" />}<span>{label}</span>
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
