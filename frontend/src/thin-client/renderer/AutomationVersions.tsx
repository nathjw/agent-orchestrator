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
import { Loading, ReadError, rowClass, time } from "./AutomationShared";

const fields = {
	displayName: "Name", enabled: "Status", rrule: "Schedule", timezone: "Time zone",
	target: "Workspace", projectId: "Project", kind: "Agent type", mode: "Mode",
	harness: "Harness", accountId: "Account", model: "Model", effort: "Reasoning effort",
	templateId: "Template", useCase: "Use case", prompt: "Instructions",
};
type Field = keyof typeof fields;
const keys = Object.keys(fields) as Field[];

function value(version: Version, field: Field) {
	if (field === "enabled") return version.enabled ? "Active" : "Paused";
	if (field === "projectId" && version.target === "standalone") return "No project";
	return version[field] || "Unavailable";
}

export function SavedSettings({ version }: { version: Version }) {
	return <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
		{keys.filter(key => key !== "prompt").map(field => <div key={field} className="contents">
			<dt className="text-muted-foreground">{fields[field]}</dt>
			<dd className="min-w-0 select-text whitespace-pre-wrap">{value(version, field)}</dd>
		</div>)}
	</dl>;
}

function VersionRow({ version, previous, current }: { version: Version; previous?: Version; current: boolean }) {
	const changes = keys.filter(key => previous && previous[key] !== version[key]);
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
					<p className="select-text whitespace-pre-wrap">{value(previous, key)} → {value(version, key)}</p>
				</section>)}
				<details open={!previous} className="space-y-3 border-t pt-3">
					<summary className="cursor-pointer font-medium">Saved settings · v{version.revision}</summary>
					<SavedSettings version={version} />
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

export function Versions({ host, item }: { host: RemoteHost; item: Automation }) {
	const query = useAutomationVersions(host, item.id);
	const versions = query.data?.pages.flatMap(page => page.versions) ?? [];
	const online = host.status === "connected";
	return <div className="space-y-3">
		<p>Each run keeps its original settings. Changes apply to future triggers.</p>
		{query.isPending && (online ? <Loading label="versions" /> : <p>Reconnect to see versions.</p>)}
		{query.data && !versions.length && <p>No versions recorded.</p>}
		<div className="divide-y">{versions.map((version, i) => <VersionRow key={version.revision}
			version={version} current={item.revision === version.revision}
			previous={versions[i + 1]?.revision === version.revision - 1 ? versions[i + 1] : undefined} />)}</div>
		{online && query.error && <ReadError error={query.error} cached={!!query.data}
			retry={() => query.isFetchNextPageError ? void query.fetchNextPage() : void query.refetch()} />}
		{online && query.hasNextPage && !query.error && <Button variant="quiet" disabled={query.isFetching}
			onClick={() => void query.fetchNextPage()}><ChevronDown />Load older versions</Button>}
	</div>;
}
