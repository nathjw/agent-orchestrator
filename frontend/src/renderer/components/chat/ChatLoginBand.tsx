import { Check, CircleAlert } from "@/components/app-icons";
import { AgentAvatar } from "../AgentAvatar";
import { Button } from "../ui/button";

/**
 * Where a refused login stands: still signed out, the Harness page left open
 * without a login, logged in and sending the message again, logged in with
 * nothing sent again, or the send refused, before or after the login.
 */
export type ChatLoginState = "signedOut" | "waiting" | "sending" | "loggedIn" | "failed";

export interface ChatLoginBandProps {
	/** The agent whose mark leads the band. */
	harness: string;
	/** The agent's display name. */
	agent: string;
	/** The remote host whose login it is; omitted for this computer. */
	host?: string;
	state: ChatLoginState;
	/** The refused message sends again by itself once the login takes. */
	queued: boolean;
	onLogin: () => void;
	/** Send the refused message again; offered before and while the login is pending, and once the user is in and it was not sent. */
	onSendAgain?: () => void;
	/** Why sending it again failed. */
	error?: string;
	/** No login has taken yet: a send says only that it is sending, and a failed one keeps Log in on offer. */
	signedOut?: boolean;
}

/**
 * The login a refused chat needs, as a band over the chat box: what is wrong
 * and what to do about it, then how the login is going. It sits where the user was
 * about to write, so the timeline keeps only a quiet line under the message.
 */
export function ChatLoginBand({ harness, agent, host, state, queued, onLogin, onSendAgain, error, signedOut }: ChatLoginBandProps) {
	let mark;
	let title: string;
	let detail: string | undefined;
	let action;
	if (state === "waiting") {
		// Nothing runs while the app waits on the user, so the mark stays still.
		mark = <AgentAvatar provider={harness} decorative className="size-4 shrink-0" />;
		title = `Finish logging in on the Harness page`;
		detail = queued ? "your message is waiting" : undefined;
		// A login finished somewhere this chat does not watch (a terminal, another
		// app) is the user's to confirm by sending the message again.
		action = (
			<>
				<Button type="button" variant="ghost" size="sm" onClick={onLogin} className="px-3">Open again</Button>
				{onSendAgain ? <Button type="button" variant="ghost" size="sm" onClick={onSendAgain} className="px-3">Send again</Button> : null}
			</>
		);
	} else if (state === "failed") {
		mark = <CircleAlert aria-hidden="true" className="size-4 shrink-0 text-destructive" />;
		title = "Couldn’t send your message";
		detail = error;
		// Still signed out, the band keeps the signed-out band's actions: the login
		// is what the user most likely needs.
		action = signedOut
			? (
				<>
					{onSendAgain ? <Button type="button" variant="ghost" size="sm" onClick={onSendAgain} className="px-3">Send again</Button> : null}
					<Button type="button" variant="primary" size="sm" onClick={onLogin} className="px-3">Log in</Button>
				</>
			)
			: onSendAgain ? <Button type="button" variant="primary" size="sm" onClick={onSendAgain} className="px-3">Send again</Button> : undefined;
	} else if (state === "sending" && signedOut) {
		// Sent again before any login took: nothing says the user is in yet.
		mark = <AgentAvatar provider={harness} decorative className="size-4 shrink-0" />;
		title = "Sending…";
	} else if (state === "sending" || state === "loggedIn") {
		mark = <Check aria-hidden="true" className="size-4 shrink-0 text-status-ready" />;
		title = `Logged in to ${agent}`;
		detail = state === "sending" ? "sending your message" : "send your message again";
		action = state === "loggedIn" && onSendAgain
			? <Button type="button" variant="primary" size="sm" onClick={onSendAgain} className="px-3">Send again</Button>
			: undefined;
	} else {
		mark = <AgentAvatar provider={harness} decorative className="size-4 shrink-0" />;
		title = host ? `${agent} is signed out on ${host}` : `${agent} is signed out`;
		detail = queued ? "your message sends once you’re in" : "send your message again once you’re in";
		// A login fixed before the daemon looks again (a terminal, a token that
		// refreshed) is sent from here, without a trip through the Harness page.
		action = (
			<>
				{onSendAgain ? <Button type="button" variant="ghost" size="sm" onClick={onSendAgain} className="px-3">Send again</Button> : null}
				<Button type="button" variant="primary" size="sm" onClick={onLogin} className="px-3">Log in</Button>
			</>
		);
	}
	return (
		<div data-testid="login-band" data-login-state={state} className="flex min-h-10 min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 py-1.5 pr-2.5 pl-3 text-sm leading-5">
			{mark}
			{/* The sentence keeps room to be read: on a narrow chat, actions that would
			    squeeze it move under it instead. */}
			<p role="status" className="min-w-48 flex-1 text-pretty">
				<span className="text-foreground">{title}</span>
				{detail ? <span className="text-muted-foreground"> · {detail}</span> : null}
			</p>
			{action ? <div className="ml-auto flex shrink-0 items-center gap-1">{action}</div> : null}
		</div>
	);
}
