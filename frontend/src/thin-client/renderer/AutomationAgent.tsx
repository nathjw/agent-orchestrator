import { Bot, FileText, MessageSquare, Monitor, ShieldCheck } from "../../renderer/components/app-icons";
import { formatEffortLabel } from "../../renderer/components/settings/EffortPicker";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { Button } from "../../renderer/components/ui/button";
import {
	Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger,
	settingsDialogBodyClass, settingsDialogContentClass, settingsDialogFooterClass, settingsDialogHeaderClass,
} from "../../renderer/components/ui/dialog";
import { agentLabel } from "../../renderer/lib/agent-options";
import { agentFor, type Agent, type Profile } from "./automation-draft";
import { control, field } from "./AutomationSchedule";

export function AgentFields({ agent, profiles, change }: {
	agent: Agent;
	profiles: Profile[];
	change: (patch: Partial<Agent>) => void;
}) {
	const harnesses = [...new Set(profiles.filter(p => p.approvalModes.includes("auto") || p.harness === agent.harness).map(p => p.harness))];
	return <div className="grid gap-3 @sm:grid-cols-2">
		<div className={field}>Harness
			<SettingsOptionMenu aria-label="Harness" triggerClassName={control} placeholder={agent.harness || "Unavailable"}
				value={agent.harness} disabled={!harnesses.length}
				options={harnesses.map(value => ({ value, label: agentLabel(value) }))}
				onChange={value => value !== agent.harness && change(agentFor(profiles.find(p => p.harness === value)))} />
		</div>
		<div className={field}>Approval policy<strong>{agent.approvalMode === "default" ? "Full access" : agent.approvalMode}</strong></div>
	</div>;
}

export function AgentSummary({ agent }: { agent: Partial<Agent> & { prompt: string } }) {
	return <div className="space-y-4 text-xs text-muted-foreground [&_svg]:size-4 [&_svg]:shrink-0 [&_strong]:block [&_strong]:text-sm [&_strong]:text-foreground">
		<div className="flex gap-2"><Bot /><div>
			<strong>{agent.model || "Default model"} {agent.effort && formatEffortLabel(agent.effort)}</strong>
			{agent.harness && agentLabel(agent.harness)} · {agent.accountId || "Default login"}
		</div></div>
		<div className="flex gap-2"><Monitor /><div><strong>Standalone</strong>Temporary folder · No repository</div></div>
		<div className="flex gap-2"><MessageSquare /><div><strong>New conversation</strong>No previous files · Standard Chat tools</div></div>
		<div className="flex gap-2"><ShieldCheck />No work items · Auto Review and Auto Merge off</div>
		<Dialog>
			<DialogTrigger asChild><Button variant="ghost" disabled={!agent.prompt.trim()}><FileText />Preview full brief</Button></DialogTrigger>
			<DialogContent className={settingsDialogContentClass} showCloseButton={false}>
				<DialogTitle className={settingsDialogHeaderClass}>Agent brief</DialogTitle>
				<div className={settingsDialogBodyClass}>
					<DialogDescription>Each run receives your instructions and its schedule details.</DialogDescription>
					<strong>Your instructions</strong>
					<p className="select-text whitespace-pre-wrap [overflow-wrap:anywhere]">{agent.prompt.trim()}</p>
					<strong className="border-t pt-4">Added by AO</strong>
					<p>AO supplies the run ID, automation ID, saved revision, scheduled instant and time zone as untrusted data.</p>
					<p>Local files are discarded. Only explicitly enabled AO memories carry over. Registered artifacts and run results are retained.</p>
					<p>Return one text result with findings, evidence and limitations. Identify missing inputs and only report actions you performed.</p>
				</div>
				<div className={settingsDialogFooterClass}><DialogClose asChild><Button>Done</Button></DialogClose></div>
			</DialogContent>
		</Dialog>
	</div>;
}
