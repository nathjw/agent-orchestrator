import { Bot, FileText, MessageSquare, Monitor, ShieldCheck } from "../../renderer/components/app-icons";
import { AgentModelCombobox } from "../../renderer/components/settings/AgentModelCombobox";
import { EffortPicker, formatEffortLabel } from "../../renderer/components/settings/EffortPicker";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { Button } from "../../renderer/components/ui/button";
import {
	Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger,
	settingsDialogBodyClass, settingsDialogContentClass, settingsDialogFooterClass, settingsDialogHeaderClass,
} from "../../renderer/components/ui/dialog";
import { agentLabel } from "../../renderer/lib/agent-options";
import { agentFor, matchingProfile, type Agent, type Profile } from "./automation-draft";
import { control, field } from "./AutomationSchedule";

export function AgentFields({ agent, profiles, change, hostId }: {
	agent: Agent;
	profiles: Profile[];
	change: (patch: Partial<Agent>) => void;
	hostId: string;
}) {
	const harnesses = [...new Set(profiles.map(p => p.harness))];
	const accounts = profiles.filter(p => p.harness === agent.harness);
	const models = accounts.filter(p => p.accountId === agent.accountId);
	const efforts = matchingProfile(models, agent)?.efforts ?? [];
	return <div className="grid gap-3 @sm:grid-cols-2">
		<div className={field}>Harness
			<SettingsOptionMenu aria-label="Harness" triggerClassName={control} placeholder={agent.harness || "Unavailable"}
				value={agent.harness} disabled={!harnesses.length}
				options={harnesses.map(value => ({ value, label: agentLabel(value) }))}
				onChange={value => value !== agent.harness && change(agentFor(profiles.find(p => p.harness === value)))} />
		</div>
		<div className={field}>Account
			<SettingsOptionMenu aria-label="Account" triggerClassName={control} placeholder={agent.accountId || "Unavailable"}
				value={agent.accountId} disabled={!accounts.length}
				options={[...new Set(accounts.map(p => p.accountId))].map(value => ({ value, label: value }))}
				onChange={value => value !== agent.accountId && change(agentFor(accounts.find(p => p.accountId === value)))} />
		</div>
		<div className={field}>Model
			<AgentModelCombobox aria-label="Model" hostId={hostId} agentId={agent.harness} compact
				triggerClassName={control} value={agent.model} disabled={!models.length}
				models={models.map(p => ({ id: p.model, label: p.model }))}
				onChange={value => value !== agent.model && change(agentFor(models.find(p => p.model === value)))} />
		</div>
		<div className={field}>Reasoning effort
			<EffortPicker label="Reasoning effort" disabled={!efforts.length} value={agent.effort} defaultValue={null}
				triggerClassName={control} choices={efforts.map(value => ({ value }))} onChange={effort => change({ effort })} />
		</div>
	</div>;
}

export function AgentSummary({ agent }: { agent: Partial<Agent> & { prompt: string } }) {
	return <div className="space-y-4 text-xs text-muted-foreground [&_svg]:size-4 [&_svg]:shrink-0 [&_strong]:block [&_strong]:text-sm [&_strong]:text-foreground">
		<div className="flex gap-2"><Bot /><div>
			<strong>{agent.model} · {formatEffortLabel(agent.effort ?? "")}</strong>
			{agent.harness && agentLabel(agent.harness)} · {agent.accountId}
		</div></div>
		<div className="flex gap-2"><Monitor /><div><strong>Standalone</strong>Temporary folder · No repository</div></div>
		<div className="flex gap-2"><MessageSquare /><div><strong>New conversation</strong>No previous files or memory · No tools</div></div>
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
					<p>Use only the supplied inputs. Each run starts with an empty temporary folder and a fresh conversation.
						Previous sessions, files and memories are unavailable. Do not delegate, publish, contact providers or change projects or queues.</p>
					<p>Return one text result with findings, evidence and limitations. Identify missing inputs and only report actions you performed.</p>
				</div>
				<div className={settingsDialogFooterClass}><DialogClose asChild><Button>Done</Button></DialogClose></div>
			</DialogContent>
		</Dialog>
	</div>;
}
