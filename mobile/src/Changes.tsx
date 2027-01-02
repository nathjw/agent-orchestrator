import { Check, ChevronLeft, ChevronRight, FileCode2, FileMinus, FilePlus, Files, Folder, GitMerge, Info, Maximize2, Search, WrapText, X } from "lucide-react";
import { Pull, useRefreshRead } from "./Pull";
import { HeaderOptions } from "./Header";
import { useCallback, useContext, useEffect, useLayoutEffect, useRef, useState } from "react";
import { ArrowUpRightIcon, ChevronIcon, GitBranchIcon, GitPullRequestIcon, MessageSquareIcon } from "../../packages/product-ui/src/icons";
import { CompanionChat } from "./Chat";
import { type PairedClient, type Session } from "./client";
import { instance, presentation, useLive } from "./discovery";
import { usePullRequests, changeDownloads, manifest, providerPage, prStatus, readFile, same, short, type FileDetail, type FileSummary, type Manifest, type PR, type Revision, type Source } from "./changeModel";
import { DownloadDialog } from "./Download";
import { Diff, Pages } from "./Diff";
import { Checks, Reviews } from "./ReviewDetails";
import { Companion, type Detail, type Navigation } from "./Shell";
import { Sheet } from "./Surface";
import { QueryState } from "./TaskList";
import { ReadingPane, useClearView, useView, type Scope } from "./Workspace";
import { useWideTask } from "./window";
import "./changes.css";

type Props = { recovery?: React.ReactNode; lead: Session; client?: PairedClient; handle: string; stale: boolean; nav: Navigation; refreshTask: () => void };
type Context = Props & { source: Source; scope: Scope; epoch: number };
const workspace = { url: "", number: 0 };
const tabs = ["Files", "Checks", "Reviews"] as const;

function ProviderLink({ pr, client }: { pr: Parameters<typeof providerPage>[0]; client?: PairedClient }) {
	const [failed, fail] = useState(false);
	const url = providerPage(pr);
	if (!url) return <p>External link unavailable. Open #{pr.number} on Desktop.</p>;
	return <>
		<button className="inline-action" disabled={!client} onClick={() => client?.openPullRequest(url).catch(() => fail(true))}>
			<ArrowUpRightIcon />Open #{pr.number} outside AO · {new URL(url).host}</button>
		{failed && <p role="alert">Couldn’t open provider. Use Desktop.</p>}
	</>;
}

export function Counts({ file }: { file: Pick<FileSummary, "additions" | "deletions"> }) {
	if (!Number.isFinite(file.additions) || !Number.isFinite(file.deletions)) return null;
	return <span className="counts"><span>+{file.additions.toLocaleString()}</span> <span>−{file.deletions.toLocaleString()}</span></span>;
}

function directory(path: string) {
	return path.slice(0, Math.max(0, path.lastIndexOf("/")));
}

function FileList({ list, scope, current, choose, dual }: {
	list: Manifest; scope: Scope; current: string; choose: (path: string) => void; dual: boolean;
}) {
	const [search, filter] = useView(scope, "filter", "");
	const [index, move] = useView(scope, "index", 0);
	const paths = list.files.filter(f => !search || [f.path, f.previousPath].some(v => v?.toLowerCase().includes(search.toLowerCase())));
	const pages = Math.ceil(paths.length / 40);
	const page = Math.max(0, Math.min(index, pages - 1));
	const visible = paths.slice(page * 40, page * 40 + 40);
	const root = useRef<HTMLDivElement>(null);
	useLayoutEffect(() => {
		if (!dual || !current) return;
		const selected = paths.findIndex(f => f.path === current);
		if (selected < 0) return;
		if (Math.floor(selected / 40) !== page) move(Math.floor(selected / 40));
		const id = requestAnimationFrame(() => root.current?.querySelector('[aria-current]')?.scrollIntoView?.({ block: "nearest" }));
		return () => cancelAnimationFrame(id);
	}, [dual, current]);
	return <div className="changed-files" ref={root}>
		<div className="file-count"><strong>{list.summary.files} {list.summary.files === 1 ? "file" : "files"}</strong>
			<Counts file={list.summary} /></div>
		<div className="file-search"><Search />
			<input aria-label="Find changed file" type="search" placeholder="Find a file" value={search} maxLength={200}
				onChange={e => { filter(e.target.value); move(0); }} />
		</div>
		<Pages page={page} pages={pages} select={move} noun="files" />
		<ReadingPane scope={{ ...scope, form: "files/" + page }} label="Changed files">
			{!paths.length && <div className="no-files">No matching files.
				<button className="inline-action" onClick={() => { filter(""); move(0); }}><X />Clear search</button></div>}
			{visible.map((f, i) => {
				const dir = directory(f.path);
				const Icon = f.status === "added" ? FilePlus : f.status === "deleted" ? FileMinus : FileCode2;
				const status = f.status === "added" ? "Added" : f.status === "deleted" ? "Deleted" : f.status === "renamed" ? "Renamed" : "";
				const note = [status, f.previousPath && "from " + f.previousPath, f.binary && "Binary"].filter(Boolean).join(" · ");
				return <div key={f.path} data-anchor={f.path}>
					{(i ? dir !== directory(visible[i - 1].path) : !!dir) && <div className="file-dir"><Folder />{dir || "Root"}</div>}
					<button className="ghost changed-row" aria-current={dual && current === f.path ? "true" : undefined}
						aria-label={[f.path, note, f.additions + " additions", f.deletions + " deletions"].filter(Boolean).join(" · ")}
						onClick={() => choose(f.path)}>
						<Icon className={status.toLowerCase()} /><span>{f.path.split("/").at(-1)}{note && <small className={status.toLowerCase()}>{note}</small>}</span><Counts file={f} />
					</button>
				</div>;
			})}
		</ReadingPane>
	</div>;
}

function FileView({ handle, entry, lead, source, client, nav, scope, revision, path, epoch, notice, refresh, full, close, wrap, navigation }: Context & {
	entry?: FileSummary; revision: Revision; path: string; full: boolean; close: () => void; notice: string; refresh: () => void; wrap: boolean; navigation?: React.ReactNode;
}) {
	const [recent, pin] = useView(scope, "fingerprint", "");
	// A recreated view may only have a newer PR manifest. Keep the old
	// selected row alongside its patch pin until a different version is loaded.
	const [savedEntry, rememberEntry] = useView<FileSummary | undefined>(scope, "selected-entry", undefined);
	useLayoutEffect(() => {
		if (source.url && entry && entry.fileFingerprint !== savedEntry?.fileFingerprint) rememberEntry(entry);
	}, [entry]);
	// A long patch can outlive its cached positions. Keep the selected
	// mutable file pinned even when its earliest pages have been evicted.
	const [active, protect] = useView<{ version: string; fingerprint: string } | undefined>(
		{ ...scope, version: undefined }, "workspace-file", undefined);
	const fingerprint = active && active.version === scope.version ? active.fingerprint : recent;
	const [held, hold] = useState<FileDetail>();
	const query = useLive(client, scope.project, JSON.stringify([scope, path]),
		(api, signal) => readFile(api, signal, lead.id, source, revision, path), { epoch, watch: !source.url });
	useRefreshRead(query.refreshIfIdle);
	const latest = query.value;
	const changed = !!latest && !!fingerprint && fingerprint !== latest.fileFingerprint;
	const workspaceMoved = !source.url && !!notice;
	const file = changed || workspaceMoved ? held : latest;
	useLayoutEffect(() => {
		if (!file || workspaceMoved) return;
		hold(file);
		pin(file.fileFingerprint);
		if (!source.url && scope.version && (active?.version !== scope.version || active.fingerprint !== file.fileFingerprint))
			protect({ version: scope.version, fingerprint: file.fileFingerprint });
	}, [file, workspaceMoved]);
	const target = useContext(DownloadDialog);
	const dialog = useCallback((el: HTMLElement | null) => target?.(el?.closest("dialog") ?? null), [target]);
	const content = <div className="diff-reader" ref={full ? dialog : undefined}>
		{full && notice && <small className="partial">{notice}</small>}
		<QueryState query={query} name="this patch" />
		{query.error && <button className="secondary" disabled={!client} onClick={query.refresh}>Retry patch</button>}
		{changed && !workspaceMoved && <p role="status">File changed. {held ? "Showing the saved comparison." : "Earlier content unavailable."}
			<button className="ghost" onClick={() => { pin(undefined); protect(undefined); refresh(); }}>Refresh file</button></p>}
		{workspaceMoved && !held && <p role="status">Load the latest workspace to inspect this file.</p>}
		{file && <Diff {...{ file, lead, source, revision, nav, client, refresh, wrap }} navigation={full ? undefined : navigation}
			downloads={changed || workspaceMoved ? [] : changeDownloads(handle, lead, source, revision, entry ?? savedEntry, file)}
			scope={{ ...scope, version: JSON.stringify([scope.version, file.fileFingerprint]) }} />}
	</div>;
	const subtitle = (source.url ? "PR #" + source.number : "Workspace") + " · " + short(revision.head || file?.fileFingerprint);
	return full ? <Sheet title={path} subtitle={subtitle} close={close}>
		{content}
		<Pull name="patch" read={query.refreshIfIdle} />
	</Sheet> : content;
}

type Area = typeof tabs[number];

function Comparison(props: Context & {
	pr?: PR; prs: PR[]; choose: (source: Source) => void; refresh: () => void; tab: Area; select: (tab: Area) => void;
}) {
	const { client, lead, scope, source, pr, prs, choose, epoch, refresh, tab, select, nav } = props;
	const sessionId = lead.id;
	const dual = useWideTask(nav.divided);
	const [inspecting, inspect] = useView(scope, "inspecting", false);
	const [wrap, toggleWrap] = useView(scope, "wrap", true);
	const [sheet, show] = useView(scope, "sheet", "");
	const [pin, save] = useView<Revision | undefined>(scope, "revision", undefined);
	const [path, setPath] = useView(scope, "path", "");
	const [held, hold] = useState<Manifest>();
	const [savedPR, keep] = useState<PR>();
	const head = source.url ? undefined : lead.branchState?.head;
	const query = useLive(client, scope.project, JSON.stringify([scope, source, head]),
		(api, signal) => manifest(api, signal, sessionId, source, head), { epoch });
	const stack = useLive(source.url && pr?.provider === "github" ? client : undefined, scope.project, source.url,
		async (api, signal) => (await api.read("getPRStack", { id: String(source.number), prUrl: source.url }, signal)).body, { epoch, watch: false });
	useRefreshRead(() => Promise.all([query.refreshIfIdle(), stack.refreshIfIdle()]));
	const latest = query.value;
	const mismatch = !!pr?.headSha && !!latest && pr.headSha !== latest.head;
	const headOnly = !!source.url && !!pin && !pin.base;
	const moved = !!pin && (!!latest && (headOnly ? pin.head !== latest.head : !same(pin, latest)) ||
		!!pr?.headSha && pr.headSha !== pin.head);
	const notice = mismatch ? "Provider and host revisions differ." : moved ?
		(source.url ? "New PR revision available." : "Workspace changed.") : "";
	const list = pin && latest && !same(pin, latest) ? held : latest;
	const summary = moved || mismatch ? savedPR : pr;
	const pending = source.url && pr?.headSha && !pin && !latest;
	const loadHead = !latest && moved && pr?.headSha && query.error;
	function adopt(next: Manifest) {
		save({ head: next.head, base: next.base, workspace: next.workspace });
		hold(next);
		setPath(next.files.find(f => f.path === path)?.path ?? next.files[0]?.path ?? "");
	}
	useLayoutEffect(() => {
		// A missing Git snapshot must not leave Checks or Reviews following
		// a moving provider head across recreation.
		if (pending) save({ head: pr.headSha, base: "" });
		if (!latest || mismatch) return;
		if (!pin || headOnly && !moved) adopt(latest);
		else if (same(pin, latest)) hold(latest);
	}, [latest, mismatch, pin, pending, moved]);
	useLayoutEffect(() => { if (!moved && !mismatch && pr) keep(pr); }, [pr, moved, mismatch]);
	const revision = pin?.head || summary?.headSha;
	const version = JSON.stringify([source.url, pin?.head, pin?.base, pin?.workspace]);
	const position = list?.files.findIndex(f => f.path === path) ?? -1;
	const file = list?.files[position];
	const count = list?.files.length;
	const group = stack.value?.stack;
	const status = summary && prStatus(summary, lead.scmStatus === "mergeable" && lead.prs.length === 1 &&
		lead.prs[0].url === source.url && !notice && !props.stale);
	const branch = lead.branchState?.branch || lead.branch;
	const name = source.url ? "PR #" + source.number + " · " + (summary?.title || "Pull request") : "Task workspace";
	const branches = source.url ? [summary?.sourceBranch, summary?.targetBranch].filter(Boolean).join(" → ") : branch;
	const hasPatch = tab === "Files" && pin && !headOnly && path && (dual || inspecting || sheet === "full");
	// Keep the visible patch when folding or switching into companion chat.
	useLayoutEffect(() => {
		if (dual && hasPatch && !inspecting) inspect(true);
	}, [dual, hasPatch, inspecting]);
	const showFiles = tab === "Files" && !!list?.files.length && (dual || !hasPatch);
	const fileRoot = useRef<HTMLDivElement>(null);
	function openList() {
		if (dual) fileRoot.current?.querySelector("input")?.focus();
		else inspect(false);
	}
	useLayoutEffect(() => {
		if (!nav.fileBack || !hasPatch || dual || !list?.files.length || nav.foldedReply) return;
		nav.fileBack.current = () => inspect(false);
		return () => { if (nav.fileBack) nav.fileBack.current = null; };
	}, [nav.fileBack, hasPatch, dual, !!list?.files.length, nav.foldedReply, scope.form]);
	const context = revision ? short(revision) : source.url ? "Head unavailable" : pin?.workspace ? short(pin.workspace) : "Working files";
	const unavailable = !list;
	const label = [name, branches, context, status].filter(Boolean).join(" · ");
	const fileScope = { ...scope, version };
	const [, clearSearch, search] = useView(fileScope, "filter", "");
	function openFile(path: string) {
		setPath(path);
		inspect(true);
	}
	function jump(offset: number) {
		if (!list || position < 0) return;
		const next = list.files[(position + offset + list.files.length) % list.files.length];
		if (search() && ![next.path, next.previousPath].some(path => path?.toLowerCase().includes(search().toLowerCase()))) clearSearch(undefined);
		openFile(next.path);
	}
	const navigation = !unavailable && !notice && position >= 0 && count && count > 1 ? <div className="file-step">
		<button className="ghost" aria-label="Previous file" onClick={() => jump(-1)}><ChevronLeft /></button>
		<button className="ghost" aria-label="Next file" onClick={() => jump(1)}><ChevronRight /></button>
	</div> : null;
	const SourceIcon = source.url ? status === "Merged" ? GitMerge : GitPullRequestIcon : GitBranchIcon;
	return <>
		<div className={"change-context" + (dual ? " wide" : "")}>
			<div className="source-line">
				<button className="ghost change-source" onClick={() => show("source")}
					aria-label={"Choose comparison · " + label}>
					<SourceIcon className={status === "Merged" ? "merged" : ""} />
					<span><strong>{source.url ? "PR #" + source.number : "Workspace"}
						<small className={status === "Merged" ? "merged" : ""}>{source.url ? status : context}</small>
					</strong>
					<small className="change-subtitle">{source.url ? summary?.title || branches : branch}</small></span>
					<ChevronIcon direction="down" />
				</button>
				<button className="ghost" aria-label="Comparison details" onClick={() => show("info")}><Info /></button>
			</div>
			{!!source.url && <div className="review-tabs" role="group" aria-label="Review view">
				{tabs.map(value => <button key={value} className="ghost" aria-pressed={value === tab} onClick={() => select(value)}>
					{value}
				</button>)}
			</div>}
		</div>
		{notice && <div className="change-tools partial" role="status">{notice} {pin && "Pinned to " + short(pin.head)}
			{loadHead && pr && <button className="ghost" disabled={!client} onClick={() => {
				save({ head: pr.headSha, base: "" });
				hold(undefined);
				refresh();
			}}>Load {short(pr.headSha)}</button>}
			{!mismatch && latest && <button className="ghost" disabled={!client || !!query.error} onClick={() => adopt(latest)}>
				Load {source.url ? short(latest.head) : "latest workspace"}</button>}</div>}
		{source.url && !pr && <small>Provider details unavailable. Check the task on Desktop.</small>}
		{tab === "Files" ? <>
			<QueryState query={query} name="changed files" />
			{query.error && <button className="inline-action retry-files" disabled={!client || query.loading} onClick={query.refresh}>Retry changed files</button>}
			{list?.stale && <small className="partial">Stale file list · Host refreshing</small>}
			{list?.fallback && <small className="partial">Base unavailable · Compared to HEAD</small>}
			{list?.degraded && <small className="partial">Partial workspace data</small>}
			{list?.truncated && !hasPatch && <small className="partial">File list truncated by host</small>}
			{list && !list.files.length && <p>No changes in this comparison.</p>}
			<div className={"file-browser" + (dual && showFiles && hasPatch ? " split-files" : "")} ref={fileRoot}>
				{showFiles && <FileList list={list} current={path} scope={fileScope} choose={openFile} dual={dual} />}
				{hasPatch && pin && <div className="file-preview">
					<div className="diff-heading">
						<button className="ghost change-file" onClick={() => unavailable ? show("info") : openList()}
							aria-label={[unavailable ? "Inspect pinned file" : "Choose changed file", path, file?.previousPath && "from " + file.previousPath,
								file && (position + 1) + " of " + count, file && "+" + file.additions + " −" + file.deletions,
								context, list?.truncated && "File list truncated by host"].filter(Boolean).join(" · ")}>
							{!dual && <Files />}
							<span><strong>{path.split("/").at(-1)}</strong><small>
								{file && <>{position + 1} of {count} · <Counts file={file} /></>}
								{list?.truncated && <span className="partial"> · Partial list</span>}
							</small></span>
						</button>
						<button className="ghost" aria-label="Wrap lines" aria-pressed={wrap} onClick={() => toggleWrap(!wrap)}><WrapText /></button>
						<button className="ghost" aria-label="Full screen" onClick={() => show("full")}><Maximize2 /></button>
					</div>
					<FileView entry={list?.stale ? undefined : file} full={sheet === "full"} close={() => show("")} {...props}
						key={version + path} revision={pin} path={path} scope={{ ...scope, version: JSON.stringify([version, path]) }}
						wrap={wrap} navigation={navigation} notice={notice} refresh={refresh} />
				</div>}
			</div>
		</> : <ReadingPane label={tab} scope={{ ...scope, version, form: tab }}>
			<section className={tab === "Reviews" ? "review-details reviews" : "review-details"}>
				{tab === "Checks" ? summary ? <Checks pr={summary} /> : <p>Checks unavailable for this revision.</p> :
					<Reviews nav={props.nav} lead={lead} client={client} pr={summary} url={source.url} head={revision} epoch={epoch} />}
			</section>
		</ReadingPane>}
		{sheet === "source" && <Sheet title="Choose comparison" close={() => show("")} small>
			<div className="comparison-list">
				<button className="ghost" aria-pressed={!source.url} onClick={() => { show(""); choose(workspace); }}>
					<GitBranchIcon /><span>Task workspace<small>{branch || sessionId}</small></span>{!source.url && <Check />}</button>
				{prs.filter(p => !group?.layers.some(layer => layer.url === p.url)).map(p =>
					<button className="ghost" key={p.url} aria-pressed={source.url === p.url}
						onClick={() => { show(""); choose({ url: p.url, number: p.number }); }}>
						{p.state === "merged" ? <GitMerge className="merged" /> : <GitPullRequestIcon />}
						<span>PR #{p.number} <small className={p.state === "merged" ? "merged" : ""}>{prStatus(p, false)} · {p.repo}</small>
							<span>{p.title}</span></span>{source.url === p.url && <Check />}</button>)}
				<QueryState query={stack} name="the PR stack" />
				{stack.value?.parent && <p>Possible parent · #{stack.value.parent.number}</p>}
				{group && <>
					<strong>Stack #{group.number} · Merge order into {group.baseBranch}{!group.open && " · Closed"}</strong>
					{group.layers.map((layer, i) => {
						const own = prs.find(p => p.url === layer.url);
						return <button key={layer.url} className="ghost" disabled={!own} aria-pressed={source.url === layer.url}
							onClick={() => { show(""); choose({ url: layer.url, number: layer.number }); }}>
							{layer.state === "merged" ? <GitMerge className="merged" /> : <GitPullRequestIcon />}
							<span>{i + 1}. #{layer.number} · {layer.headBranch}
								<small className={layer.state === "merged" ? "merged" : ""}>{layer.state} · {short(layer.headSha)}{!own && " · Outside task"}</small>
								<span>{layer.title}</span></span>{source.url === layer.url && <Check />}</button>;
					})}
				</>}
			</div>
		</Sheet>}
		{sheet === "info" && <Sheet title="Comparison details" close={() => show("")} small>
			<small>Read only · Merge and provider actions stay on Desktop.</small>
			<strong>{name}{status && <span className={status === "Merged" ? "merged" : ""}> · {status}</span>}{group && pin && " · Reviewing pinned revision"}</strong>
			<p>{branches}</p>
			{path && <p>File · {path}</p>}
			{list && <strong>{list.summary.files} files · <Counts file={list.summary} /></strong>}
			<p>Head · {revision || "Unavailable"}</p>
			{!source.url && lead.branchState && <p>{lead.branchState.commits} commits · {lead.branchState.behind} behind · {lead.branchState.unpushed} unpushed</p>}
			{pin?.workspace && <p>Workspace version · {pin.workspace}</p>}
			{pin && <p>Base · {pin.base || "Unavailable"}</p>}
			{summary && <>
				<p>Mergeability · {[summary.mergeability?.state || "unknown", ...summary.mergeability?.reasons ?? []].join(" · ")}</p>
				<p>Auto Review · {typeof lead.autoReviewEnabled !== "boolean" ? "Unavailable" : lead.autoReviewEnabled ? "On" : "Off"}</p>
			</>}
			{pr && <ProviderLink pr={pr} client={client} />}
		</Sheet>}
	</>;
}

type LinkedPR = Extract<Detail, { kind: "task" }>["pr"];
function comparisonScope(project: string, instance: string, linked: LinkedPR) {
	return { project, instance, form: "changes", version: linked && JSON.stringify(linked) };
}

// Reset only on an explicit Inbox or Overview selection. Remounts within the visit
// (including Android recreation) keep the user's chosen comparison and tab.
export function useOpenComparison() {
	const clear = useClearView();
	return (project: string, detail: Detail) => {
		if (detail.kind !== "task" || !detail.pr) return;
		const scope = comparisonScope(project, detail.agentInstance ?? detail.instance, detail.pr);
		clear(scope, "source");
		const target = { ...scope, form: "changes/" + detail.pr.url };
		clear(target, "revision");
		clear(scope, "tab");
		clear(target, "path");
		clear(target, "inspecting");
		clear(target, "sheet");
	};
}

export function Changes(props: Props) {
	const { client, lead, handle, stale, nav, refreshTask } = props;
	const linked = nav.route.detail?.kind === "task" ? nav.route.detail.pr : undefined;
	const scope = comparisonScope(lead.projectId ?? "", instance(lead), linked);
	const [source, choose] = useView<Source | undefined>(scope, "source", undefined);
	const [beside, show] = useView(scope, "beside", false);
	const [epoch, advance] = useState(0);
	const slot = useContext(Companion);
	const pane = beside && lead.mode === "chat" && slot?.pane;
	const visible = pane && (slot?.split || nav.route.reply);
	useLayoutEffect(() => {
		if (!visible || !slot) return;
		slot.show(() => () => show(false));
		return () => slot.show(undefined);
	}, [visible]);
	const query = usePullRequests(client, lead, epoch);
	const [area, select] = useView<Area>(scope, "tab", !linked || linked.files ? "Files" : linked.checks ? "Checks" : "Reviews");
	const prs = query.value?.prs ?? [];
	const first = prs.find(p => p.state === "open") ?? prs[0] ?? lead.prs.find(p => p.url);
	useEffect(() => {
		if (source || !query.value && !query.error) return;
		choose(linked ?? (first ? { url: first.url, number: first.number } : workspace));
	}, [source, query.value, query.error]);
	const pr = prs.find(p => p.url === source?.url && p.number === source.number);
	function refresh() { refreshTask(); advance(n => n + 1); }
	const task = presentation(lead);
	return <div className="changes">
		<Pull name="comparison" scope={source?.url} read={() => Promise.all([refreshTask(), query.refreshIfIdle()])}>
			<QueryState query={query} name="pull requests" />
			{query.error && <button className="inline-action retry-files" disabled={!client || query.loading} onClick={query.refresh}>Retry pull requests</button>}
			{!client && <small>Offline · Last checked {query.synced && new Date(query.synced).toLocaleString()}</small>}
			{task.needs && <small className="partial">Needs you · {task.label} · Check {lead.mode === "chat" ? "Chat" : "Desktop"}</small>}
			{(!!query.value || !!query.error) && lead.prs.filter(p => !prs.some(row => row.url === p.url)).map(p =>
				<small key={p.url || p.number} className={p.state === "merged" ? "merged" : ""}>PR #{p.number} · {p.state} · CI {p.ci}</small>)}
			{!!query.value?.linkedPrs?.length && <details className="reported">
				<summary>Reported links · {query.value.linkedPrs.length} untracked</summary>
				{query.value.linkedPrs.map(ref => <ProviderLink key={ref.url} pr={ref} client={client} />)}
			</details>}
			{linked && query.value && source?.url === linked.url && !pr && props.recovery}
			{source && <Comparison {...props} key={source.url} stale={stale || !!query.error || !client} source={source} pr={pr} prs={prs} choose={choose}
				tab={source.url ? area : "Files"} select={select}
				scope={{ ...scope, form: "changes/" + source.url }} epoch={epoch} refresh={refresh} />}
		</Pull>
		{slot && lead.mode === "chat" && !nav.foldedReply && <HeaderOptions more>
			<button className="ghost" onClick={() => {
				slot.reply(!slot.split);
				show(!visible);
			}}><MessageSquareIcon />{visible ? "Close chat" : slot.split ? "Beside chat" : "Reply in Chat"}</button>
		</HeaderOptions>}
		{beside && <CompanionChat pane={pane || null} lead={lead} handle={handle} nav={nav} client={client} hidden={!visible} stale={stale} />}
	</div>;
}
