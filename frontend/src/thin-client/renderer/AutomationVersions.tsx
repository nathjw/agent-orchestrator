import { draftPermission, runDraftPermission, sameGrant, type DraftRun } from "../../../../packages/product-ui/src/schedule-drafts";
import { ChevronDown, ChevronRight, GitBranch } from "../../renderer/components/app-icons";
import { Button } from "../../renderer/components/ui/button";
import {
	Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger,
	settingsDialogBodyClass, settingsDialogContentClass, settingsDialogFooterClass, settingsDialogHeaderClass,
} from "../../renderer/components/ui/dialog";
import { Pressable } from "../../renderer/components/ui/pressable";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { cn } from "../../renderer/lib/utils";
import { useAutomationVersions, type Automation, type Version } from "./automation-queries";
import { agentLabel } from "../../renderer/lib/agent-options";
import { policyLabel } from "./automation-draft";
import type { Entry } from "./automation-events";
import { eventFilters, eventSummary, Loading, ReadError, rowClass, time } from "./AutomationShared";

const fields = {
	displayName: "Name", enabled: "Status", trigger: "Event trigger", rrule: "Schedule", timezone: "Time zone",
	target: "Workspace", projectId: "Project", kind: "Agent type", mode: "Mode",
	harness: "Agent", accountId: "Account", model: "Model", effort: "Reasoning effort",
	continueConversation: "Conversation", compactAfterSuccess: "Compact after each run",
	draftGrant: "Draft creation", checkpointName: "Saved file", approvalMode: "Approval policy", useMemories: "AO memories", memoryScope: "Memory source",
	templateId: "Template", useCase: "Use case", prompt: "Instructions",
};
type Field = keyof typeof fields;
const keys = Object.keys(fields) as Field[];

function value(version: Version, field: Field, entries?: Entry[], run?: DraftRun) {
	if (field === "draftGrant") return run ? runDraftPermission(version, run) : draftPermission(version.draftGrant);
	if (field === "trigger") {
		const trigger = version.trigger;
		if (!trigger || trigger.kind === "timer") return "Timer";
		if (trigger.kind !== "event") return JSON.stringify(trigger);
		const filters = eventFilters(trigger);
		if (!filters.length) return eventSummary(trigger, entries);
		return [eventSummary(trigger, entries), trigger.match === "any" ? "Match any filter" : "Match all filters", ...filters].join("\n");
	}
	if (field === "enabled") return version.enabled ? "Active" : "Paused";
	if (field === "target" && version.target === "standalone") return "No repository";
	if (field === "target" && version.target === "worktree") return "Private worktree";
	if (field === "approvalMode" && version.approvalMode) return policyLabel(version.harness, version.approvalMode);
	if (field === "harness" && version.harness) return agentLabel(version.harness);
	if (field === "accountId") return version.accountId || "Default login";
	if (field === "effort") return version.effort || "Agent default";
	if (field === "model") return version.model || "Default model";
	if (field === "continueConversation") return version.continueConversation ? "Continue" : "New conversation";
	if (field === "compactAfterSuccess" || field === "useMemories") return version[field] ? "On" : "Off";
	if (field === "checkpointName") return version.checkpointName || "Off";
	if (field === "memoryScope") return version.memoryScope || "None";
	return version[field] || "Unavailable";
}

export function SavedSettings({ version, entries, run }: { version: Version; entries?: Entry[]; run?: DraftRun }) {
	const visible = keys.filter(key => {
		if (key === "prompt" || (key === "projectId" && version.target === "standalone") || (key === "mode" && !version.mode)) return false;
		return version.trigger && version.trigger.kind !== "timer" ? key !== "rrule" && key !== "timezone" : key !== "trigger";
	});
	return <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
		{visible.map(field => <div key={field} className="contents">
			<dt className="text-muted-foreground">{fields[field]}</dt>
			<dd className="min-w-0 select-text whitespace-pre-wrap">{value(version, field, entries, run)}</dd>
		</div>)}
	</dl>;
}

function VersionRow({ version, previous, current, entries }: { entries?: Entry[]; version: Version; previous?: Version; current: boolean }) {
	const changes = keys.filter(key => {
		if (!previous) return false;
		if (key === "draftGrant") return !sameGrant(previous.draftGrant, version.draftGrant);
		if (key === "trigger") return JSON.stringify(previous.trigger) !== JSON.stringify(version.trigger);
		return previous[key] !== version[key];
	});
	const summary = previous ? changes.map(key => fields[key]).join(", ") || "No settings changed"
		: version.revision === 1 ? "Initial settings" : "Saved settings";
	const saved = time(version.savedAt, version.timezone, true);
	return <Dialog>
		<DialogTrigger asChild>
			<Pressable className={rowClass}>
				<GitBranch className="size-4 shrink-0 text-muted-foreground" />
				<span className="min-w-0 flex-1">
					<strong className="block">Version {version.revision}</strong>
					<span className="block text-xs text-muted-foreground">{summary} · {saved}</span>
				</span>
				{current && <span className="text-xs text-muted-foreground">Current</span>}
				<ChevronRight className="size-4 shrink-0" />
			</Pressable>
		</DialogTrigger>
		<DialogContent className={settingsDialogContentClass} showCloseButton={false}>
			<DialogTitle className={settingsDialogHeaderClass}>Version {previous && <>{previous.revision} → </>}{version.revision}</DialogTitle>
			<div className={cn(settingsDialogBodyClass, "[overflow-wrap:anywhere]")}>
				<DialogDescription>Saved {saved}. Earlier runs keep their original settings.</DialogDescription>
				{previous && changes.map(key => key === "prompt" ? <section key={key} className="space-y-3">
					<strong>Previous instructions</strong>
					<p className="select-text whitespace-pre-wrap">{previous.prompt}</p>
					<strong>Updated instructions</strong>
					<p className="select-text whitespace-pre-wrap">{version.prompt}</p>
				</section> : <section key={key}>
					<strong>{fields[key]}</strong>
					<p className="select-text whitespace-pre-wrap">{value(previous, key, entries)} → {value(version, key, entries)}</p>
				</section>)}
				<details open={!previous} className="space-y-3 border-t pt-3">
					<summary className="cursor-pointer font-medium">Saved settings · v{version.revision}</summary>
					<SavedSettings version={version} entries={entries} />
					{!changes.includes("prompt") && <>
						<strong>Instructions</strong>
						<p className="select-text whitespace-pre-wrap">{version.prompt}</p>
					</>}
				</details>
			</div>
			<div className={settingsDialogFooterClass}><DialogClose asChild><Button>Done</Button></DialogClose></div>
		</DialogContent>
	</Dialog>;
}

export function Versions({ host, item, entries }: { host: RemoteHost; item: Automation; entries?: Entry[] }) {
	const query = useAutomationVersions(host, item.id);
	const versions = query.data?.pages.flatMap(page => page.versions) ?? [];
	const online = host.status === "connected";
	return <div className="space-y-3">
		<p>Each run keeps its original settings. Changes apply to future triggers.</p>
		{query.isPending && (online ? <Loading label="versions" /> : <p>Reconnect to see versions.</p>)}
		{query.data && !versions.length && <p>No versions recorded.</p>}
		<div className="divide-y">{versions.map((version, i) => <VersionRow key={version.revision} entries={entries}
			version={version} current={item.revision === version.revision}
			previous={versions[i + 1]?.revision === version.revision - 1 ? versions[i + 1] : undefined} />)}</div>
		{online && query.error && <ReadError error={query.error} cached={!!query.data}
			retry={() => query.isFetchNextPageError ? void query.fetchNextPage() : void query.refetch()} />}
		{online && query.hasNextPage && !query.error && <Button variant="quiet" disabled={query.isFetching}
			onClick={() => void query.fetchNextPage()}><ChevronDown />Load older versions</Button>}
	</div>;
}
