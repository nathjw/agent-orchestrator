import { Check, Pencil } from "lucide-react";
import { useId, useLayoutEffect, useRef, useState } from "react";
import { HostError, type PairedClient, type Session } from "./client";
import { instance, title, useWriteState, valid } from "./discovery";
import { Sheet } from "./Surface";
import { refused, useTaskReview } from "./taskReview";

function nameOf(row: Session) {
	const display = title(row);
	return display === row.id ? "" : display.trim();
}

// A chat's first message can span lines. Keep host names intact for conflict checks.
const singleLine = (name: string) => name.replace(/\r\n?|\n/g, " ");

async function readLead(client: PairedClient, expected: Session, signal: AbortSignal) {
	const { body: { session } } = await client.read("getSession", { sessionId: expected.id }, signal);
	if (!valid(session) || instance(session) !== instance(expected) || session.projectId !== expected.projectId ||
		session.kind !== "worker" || session.taskParentId || !session.projectId && session.mode !== "chat")
		throw new HostError("getSession");
	return session;
}

export function RenameSession({ label, lead, client, verified, refresh, close }: {
	label: string; lead: Session; client?: PairedClient; verified: boolean; refresh: () => void; close: () => void;
}) {
	const field = useRef<HTMLInputElement>(null);
	const id = useId();
	const [original] = useState(() => nameOf(lead));
	const [value, edit] = useState(() => singleLine(original));
	const [error, report] = useState("");
	const [unsupported, disable] = useState<PairedClient>();
	const [pending, setPending] = useState(false);
	const [unconfirmed, remember] = useState<string>();
	const active = useRef<AbortController | undefined>(undefined);
	const ready = useWriteState(client) === "ready" && verified;
	const check = useTaskReview(client, lead.projectId ?? "", instance(lead));
	// The preflight may see a rename before the live detail catches up.
	const [newer, show] = useState<{ lead: Session; name: string }>();
	const current = newer?.lead === lead ? newer.name : nameOf(lead);
	const name = value.trim();
	const count = [...name].length;
	const tooLong = count > 100;
	const unavailable = !!client && unsupported === client;
	const disabled = !ready || pending || unavailable || !count || tooLong || name === singleLine(current);
	useLayoutEffect(() => {
		field.current?.select();
		return () => active.current?.abort();
	}, []);

	async function submit() {
		if (!client || active.current || !ready || (!unconfirmed && disabled)) return;
		const controller = new AbortController();
		active.current = controller;
		const { signal } = controller;
		setPending(true);
		report("");
		let sent = false;
		const confirmed = () => {
			if (signal.aborted || client.signal.aborted) return;
			client.invalidate();
			refresh();
			close();
		};
		const reconcile = async (attempt: string) => {
			remember(attempt);
			try {
				const fresh = await readLead(client, lead, signal);
				if (fresh.displayName === attempt && attempt === name) return confirmed();
				show({ lead, name: nameOf(fresh) });
				remember(undefined);
				if (fresh.displayName !== attempt) report("Save unconfirmed. Check the current name and tap Save to retry.");
				refresh();
			} catch {
				report("Save unconfirmed. Check the name on the host before trying again.");
			}
		};
		try {
			if (unconfirmed) {
				await reconcile(unconfirmed);
				return;
			}
			await check(signal, [lead.id], async guard => {
				const fresh = await readLead(client, lead, signal);
				if (nameOf(fresh) !== current) {
					show({ lead, name: nameOf(fresh) });
					refresh();
					return;
				}
				const { body } = await client.write("renameSession", { sessionId: lead.id, body: { displayName: name } },
					guard, signal, () => { sent = true; });
				if (body.ok !== true || body.sessionId !== lead.id || body.displayName !== name) throw new Error();
				confirmed();
			});
		} catch (e) {
			if (signal.aborted) return;
			if (e instanceof HostError && e.operation === "renameSession" && e.unsupported) disable(client);
			else if (!sent) report("Couldn’t verify this session. Check the connection and try again.");
			else if (refused(e)) report("The host refused the name. Check your access or try another name.");
			else await reconcile(name);
		} finally {
			active.current = undefined;
			setPending(false);
		}
	}

	return <Sheet small title={label} icon={<Pencil aria-hidden />} close={close} dismissDisabled={pending}
		actions={<>
			<button className="ghost" disabled={pending} onClick={close}>Cancel</button>
			{unconfirmed ? <button disabled={!ready || pending} onClick={submit}>Check name</button> :
				<button disabled={disabled} onClick={submit}><Check aria-hidden />{pending ? "Saving…" : "Save"}</button>}
		</>}>
		<div className="rename-session">
			<label htmlFor={id}>Name</label>
			<small id={id + "-count"} aria-live="polite">{count} / 100</small>
			<input id={id} ref={field} data-restore-focus="" autoComplete="off" enterKeyHint="done"
				value={value} readOnly={pending} onChange={event => { edit(event.target.value); if (!unconfirmed) report(""); }}
				aria-describedby={id + "-count"} aria-invalid={tooLong}
				onKeyDown={event => {
					if (event.key !== "Enter" || event.nativeEvent.isComposing) return;
					event.preventDefault();
					if (!event.repeat && !unconfirmed) void submit();
				}} />
		</div>
		{tooLong && <p role="alert">Shorten the name to 100 characters or fewer.</p>}
		{current !== original && <p role="status">Name changed to “<bdi>{current}</bdi>”. Save to replace it.</p>}
		{unavailable ? <p role="alert">Update AO on the host to rename this session.</p> :
			!ready ? <p role="status">Reconnect and refresh this session to continue.</p> :
			error && <p role="alert">{error}</p>}
	</Sheet>;
}
