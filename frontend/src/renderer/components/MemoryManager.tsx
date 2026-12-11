import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { useQuery } from "@tanstack/react-query";
import { useBlocker } from "@tanstack/react-router";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { useDefaultLayout } from "react-resizable-panels";
import type { components } from "../../api/schema";
import { clientForHost, labelForHost } from "../lib/host-clients";
import { apiErrorMessage } from "../lib/api-client";
import { useHostConnection } from "../hooks/useHostConnection";
import { useMemoryEditorStore, type MemoryEditorTarget } from "../stores/memory-editor-store";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { BookOpen, GitBranch, Plus, RefreshCw, Search, Trash2, Info, Save, Loader2, WrapText } from "./app-icons";
import { MarkdownEditor } from "./MarkdownEditor";
import { ConfirmDialog } from "./ConfirmDialog";
import { WorkspaceEntryIcon } from "./WorkspaceEntryIcon";
import { Pressable } from "./ui/pressable";
import { CloseButton } from "./ui/close-button";
import { Tabs, TabsList, TabsTrigger, TabsContent } from "./ui/tabs";
import { ResizableHandle, ResizablePanel, ResizablePanelGroup } from "./ui/resizable";
import { NAV_ROW_HIGHLIGHT_HOST_CLASS, NavRowHighlight } from "./NavRowHighlight";
import { cn } from "../lib/utils";
import { Dialog, DialogContent, DialogTitle, DialogDescription, settingsDialogContentClass, settingsDialogHeaderClass, settingsDialogFooterClass } from "./ui/dialog";
import { MarkdownExternalLink } from "./markdown/MarkdownExternalLink";
import { stripMarkdownFrontmatter } from "../lib/markdown-frontmatter";
import "github-markdown-css/github-markdown.css";
import "./markdown/markdown-file.css";

type MemoryFile = components["schemas"]["ManagedMemoryFileResponse"];

export function MemoryManagerButton({ hostId, projectId, disabled }: MemoryEditorTarget & { disabled?: boolean }) {
 const { t } = useTranslation();
 const open = useMemoryEditorStore(state => state.open);
 return <Button variant="secondary" disabled={disabled} onClick={() => open({ hostId, projectId })}>{t("memories.manager.manage")}</Button>;
}

export function MemoryManager() {
 const target = useMemoryEditorStore(state => state.target);
 const close = useMemoryEditorStore(state => state.close);
 return target ? <MemoryEditor key={`${target.hostId}/${target.projectId ?? ""}`} target={target} close={close} /> : null;
}

export function MemoryEditor({ target: { hostId, projectId: requestedProjectId }, close }: { target: MemoryEditorTarget; close: () => void }) {
 const { t } = useTranslation();
 const { baseUrl } = useHostConnection(hostId);
 const connected = Boolean(baseUrl);
 const [file, setFile] = useState<MemoryFile | null>(null);
 const [draft, setDraft] = useState("");
 const [name, setName] = useState("");
 const [creating, setCreating] = useState(false);
 const [search, setSearch] = useState("");
 const [wrapNames, setWrapNames] = useState(false);
 const { defaultLayout, onLayoutChanged } = useDefaultLayout({ id: "memory-editor-layout", onlySaveAfterUserInteractions: true });
 const [editorVersion, setEditorVersion] = useState(0);
 const [operation, setOperation] = useState<"load" | "save" | "delete" | "sync">("load");
 const [preview, setPreview] = useState(false);
 const [busy, setBusy] = useState(false);
 const [error, setError] = useState("");
 const [confirmation, setConfirmation] = useState<{ text: string; delete?: boolean; accept: () => void; cancel?: () => void } | null>(null);
 const dirty = creating || (file !== null && draft !== file.content);
 const collection = useQuery({
  queryKey: ["memories", hostId, requestedProjectId ?? ""], enabled: connected,
  queryFn: async () => {
   const { data, error } = await clientForHost(hostId).GET("/api/v1/memories", { params: { query: { projectId: requestedProjectId } } });
   if (error) throw error;
   return data;
  },
  refetchOnMount: "always",
  refetchInterval: 30_000,
 });
 // A menu can reopen immediately after settings changed. Do not expose a
 // cached collection for editing until this opening confirms its current root.
 // Failed refetches also set isFetchedAfterMount and retain cached data.
 const refreshedSuccessfully = collection.isFetchedAfterMount && collection.isSuccess;
 const [scopeValidated, setScopeValidated] = useState(false);
 useEffect(() => {
  if (refreshedSuccessfully) setScopeValidated(true);
 }, [refreshedSuccessfully]);
 // Once confirmed, keep the opened collection/draft through later failures.
 const root = scopeValidated || refreshedSuccessfully ? collection.data : undefined;
 // Inherited and physically shared folders are managed at host scope, even
 // when opened from a project's menu. The daemon decides physical identity.
 const projectId = root?.scope === "host" ? undefined : requestedProjectId;
 // Capture the root with the opened file: changing settings cannot redirect Save.
 const [openedDirectory, setOpenedDirectory] = useState("");
 const rootChanged = Boolean(openedDirectory && root && openedDirectory !== root.directory);
 const editable = Boolean(root?.directory && (!projectId || root.scope === "project"));
 const canWrite = connected && editable && !busy && !rootChanged;
 const guard = (action: () => void) => {
  if (busy) return;
  if (dirty) setConfirmation({ text: t("memories.manager.discardPrompt"), accept: action });
  else action();
 };
 useBlocker({
  disabled: !dirty && !busy,
  enableBeforeUnload: dirty || busy,
  shouldBlockFn: () => busy ? true : new Promise<boolean>(resolve => {
   setConfirmation({ text: t("memories.manager.leavePrompt"), accept: () => { close(); resolve(false); }, cancel: () => resolve(true) });
  }),
 });
 const load = async (path: string) => {
  if (!root?.directory || !connected) return;
  setOperation("load"); setBusy(true); setError("");
  try {
   const { data, error } = await clientForHost(hostId).GET("/api/v1/memories/file", { params: { query: { projectId, directory: root.directory, path } } });
   if (error) throw error;
   if (!data) throw new Error(t("memories.manager.loadFailed"));
   setEditorVersion(version => version + 1); setFile(data); setName(data.path); setDraft(data.content); setCreating(false); setOpenedDirectory(root.directory);
  } catch (error) { setError(apiErrorMessage(error)); }
  finally { setBusy(false); }
 };
 const create = (path = "") => guard(() => {
  setEditorVersion(version => version + 1); setCreating(true); setFile(null); setName(path); setDraft(""); setPreview(false); setOpenedDirectory(root?.directory ?? ""); setError("");
 });
 const save = async () => {
  if (!canWrite) return;
  setOperation("save"); setBusy(true); setError("");
  try {
   const { data, error } = await clientForHost(hostId).PUT("/api/v1/memories/file", {
    body: { projectId, directory: openedDirectory, path: name, content: draft, revision: file?.revision ?? "" },
   });
   if (error) throw error;
   if (!data) throw new Error(t("memories.manager.saveFailed"));
   setFile(data); setDraft(data.content); setName(data.path); setCreating(false);
   await collection.refetch();
  } catch (error) { setError(apiErrorMessage(error)); }
  finally { setBusy(false); }
 };
 const remove = async () => {
  if (!file || !canWrite) return;
  setOperation("delete"); setBusy(true); setError("");
  try {
   const { error } = await clientForHost(hostId).POST("/api/v1/memories/delete", { body: { projectId, directory: openedDirectory, path: file.path, revision: file.revision } });
   if (error) throw error;
   setFile(null); setDraft(""); setName(""); setOpenedDirectory("");
   await collection.refetch();
  } catch (error) { setError(apiErrorMessage(error)); }
  finally { setBusy(false); }
 };
 const sync = async () => {
  if (!root || !canWrite) return;
  setOperation("sync"); setBusy(true); setError("");
  try {
   const { error } = await clientForHost(hostId).POST("/api/v1/memories/sync", { body: { projectId, directory: root.directory } });
   if (error) throw error;
   if (file) await load(file.path);
  } catch (error) { setError(apiErrorMessage(error)); }
  finally { await collection.refetch(); setBusy(false); }
 };
 const filteredFiles = root?.files.filter(path => path.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase())) ?? [];
 const leaveConfirmation = () => { confirmation?.cancel?.(); setConfirmation(null); };
 return <>
  <Dialog open onOpenChange={open => { if (!open) guard(close); }}>
   <DialogContent
    className={cn(settingsDialogContentClass, "h-[calc(100svh-var(--space-4))] max-h-[calc(100svh-var(--space-4))] w-[calc(100vw-var(--space-4))]")}
    showCloseButton={false}
    onInteractOutside={event => event.preventDefault()}
    onKeyDownCapture={event => {
     if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "s") {
      event.preventDefault();
      if (canWrite && dirty && name.trim()) void save();
     }
    }}
   >
    <div className={cn(settingsDialogHeaderClass, "gap-2 border-b-0 pb-4")}>
     <div className="flex items-center gap-3">
      <BookOpen aria-hidden="true" className="size-5 shrink-0 text-muted-foreground" />
      <DialogTitle className="settings-dialog-title flex-1">{projectId ? t("memories.manager.projectTitle") : t("memories.manager.hostTitle")}</DialogTitle>
      <span className="text-xs text-muted-foreground">{labelForHost(hostId) ?? hostId}</span>
      <CloseButton disabled={busy} aria-label={t("common.close")} onClick={() => guard(close)} />
     </div>
     <DialogDescription>{t("memories.manager.description")}</DialogDescription>
     {root?.directory && <p className="truncate font-mono text-xs text-muted-foreground" title={root.directory}>{root.directory}</p>}
    </div>
    <div className="space-y-2 px-(--size-modal-padding) text-sm" aria-live="polite">
     {!connected && <p role="alert" className="pb-3 text-muted-foreground">{t("memories.manager.disconnected")}</p>}
     {collection.error && <p role="alert" className="pb-3 text-error">{apiErrorMessage(collection.error)}</p>}
     {error && <p role="alert" className="pb-3 text-error">{error}</p>}
     {rootChanged && <p role="alert" className="pb-3 text-error">{t("memories.manager.rootChanged")}</p>}
     {requestedProjectId && root?.scope === "host" && <p className="pb-3 text-muted-foreground">{t("memories.manager.hostScope")}</p>}
    </div>
    {collection.isLoading || (!collection.isFetchedAfterMount && collection.isFetching) ? <div className="flex flex-1 items-center justify-center gap-2 text-sm text-muted-foreground"><Loader2 aria-hidden="true" className="size-4 animate-spin" />{t("memories.manager.loading")}</div> : root?.directory ? <>
     <ResizablePanelGroup className="min-h-0 flex-1 border-y border-border" defaultLayout={defaultLayout} onLayoutChanged={onLayoutChanged}>
      <ResizablePanel id="memory-files" defaultSize="30%" minSize="20%" maxSize="60%">
      <nav aria-label={t("memories.manager.files")} className="flex h-full min-w-0 flex-col bg-muted/30">
       <div className="space-y-3 border-b border-border p-3">
        <Button variant="secondary" className="w-full" disabled={!canWrite} onClick={() => create()}><Plus aria-hidden="true" />{t("memories.manager.new")}</Button>
        <div className="flex items-center gap-2"><div className="relative min-w-0 flex-1"><Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" /><Input className="h-control-form pl-8 text-xs" aria-label={t("memories.manager.search")} placeholder={t("memories.manager.search")} value={search} onChange={event => setSearch(event.target.value)} /></div><Button variant="quiet" size="icon" aria-label={t("memories.manager.wrapNames")} title={t("memories.manager.wrapNames")} aria-pressed={wrapNames} onClick={() => setWrapNames(value => !value)}><WrapText aria-hidden="true" /></Button></div>
       </div>
       <div className="settings-thin-scrollbar min-h-0 flex-1 space-y-0.5 overflow-y-auto p-2">
        {!root.files.includes("MEMORY.md") && <Button variant="quiet" className="w-full justify-start" disabled={!canWrite} onClick={() => create("MEMORY.md")}><BookOpen aria-hidden="true" />{t("memories.manager.createIndex")}</Button>}
        {filteredFiles.map(path => <Pressable key={path} aria-current={file?.path === path ? "page" : undefined} className={cn(NAV_ROW_HIGHLIGHT_HOST_CLASS, "flex w-full items-center gap-2 rounded-md px-2.5 py-2 text-sm disabled:opacity-50")} disabled={busy || !connected} title={path} onClick={() => guard(() => void load(path))}>
         <NavRowHighlight active={file?.path === path} disabled={busy || !connected} />
         <span className="relative z-[1] flex min-w-0 flex-1 items-center gap-2"><WorkspaceEntryIcon kind="file" name={path} /><span className={cn("min-w-0 text-left", wrapNames ? "whitespace-normal break-all" : "truncate")}>{path === "MEMORY.md" ? t("memories.manager.indexTitle") : path}</span>{file?.path === path && dirty && <span aria-hidden="true" className="ml-auto size-1.5 shrink-0 rounded-full bg-foreground" />}</span>
        </Pressable>)}
        {filteredFiles.length === 0 && search && <p className="px-2.5 py-4 text-xs text-muted-foreground">{t("memories.manager.noMatches")}</p>}
       </div>
      </nav>
      </ResizablePanel>
      <ResizableHandle withHandle aria-label={t("memories.manager.resizeSidebar")} className="focus-visible:ring-2 focus-visible:ring-ring focus-visible:z-10" />
      <ResizablePanel id="memory-document" minSize="40%">
      <div className="flex h-full min-w-0 flex-col bg-background">
       {file || creating ? <>
        <div className="flex min-h-12 items-center gap-3 px-4 py-3">
         <WorkspaceEntryIcon kind="file" name={name || "memory.md"} />
         {creating ? <Input className="max-w-sm" aria-label={t("memories.manager.filename")} placeholder={t("memories.manager.filenameExample")} value={name} disabled={busy} onChange={event => setName(event.target.value)} /> : <h3 className="min-w-0 flex-1 truncate text-sm font-medium" title={name}>{name}</h3>}
         {dirty && <span className="ml-auto flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground"><span aria-hidden="true" className="size-1.5 rounded-full bg-foreground" />{t("memories.manager.unsavedLabel")}</span>}
        </div>
        <Tabs className="flex min-h-0 flex-1 flex-col" value={preview ? "preview" : "raw"} onValueChange={value => setPreview(value === "preview")}>
         <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 pb-3">
          <TabsList aria-label={t("memories.manager.view")} className="h-control-form"><TabsTrigger value="raw" className="text-xs">{t("memories.manager.raw")}</TabsTrigger><TabsTrigger value="preview" className="text-xs">{t("memories.manager.preview")}</TabsTrigger></TabsList>
          <div className="ml-auto flex items-center gap-1">
           {file && <>
            <Button variant="quiet" size="icon" aria-label={t("memories.manager.reload")} title={t("memories.manager.reload")} disabled={!connected || busy || rootChanged} onClick={() => guard(() => void load(file.path))}><RefreshCw aria-hidden="true" /></Button>
            <Button variant="destructive-ghost" size="icon" aria-label={t("memories.manager.delete")} title={t("memories.manager.delete")} disabled={!canWrite} onClick={() => setConfirmation({ delete: true, text: t(dirty ? "memories.manager.deleteDirtyPrompt" : "memories.manager.deletePrompt", { path: file.path }), accept: () => void remove() })}><Trash2 aria-hidden="true" /></Button>
           </>}
           <Button className="ml-1" title={t("memories.manager.saveShortcut")} aria-keyshortcuts="Control+S Meta+S" disabled={!canWrite || !dirty || !name.trim()} onClick={() => void save()}>{busy && operation === "save" ? <Loader2 aria-hidden="true" className="animate-spin" /> : <Save aria-hidden="true" />}{t("memories.manager.save")}</Button>
          </div>
         </div>
         <TabsContent value="raw" forceMount hidden={preview} className="min-h-0 flex-1 overflow-hidden data-[state=inactive]:hidden">
          <MarkdownEditor key={editorVersion} filePath={file?.path ?? "memory.md"} ariaLabel={t("memories.manager.markdown")} value={draft} onChange={setDraft} readOnly={!editable || busy || rootChanged} />
         </TabsContent>
         <TabsContent value="preview" data-markdown-full-width="true" className="settings-thin-scrollbar min-h-0 flex-1 overflow-auto bg-(--document-canvas)">
          <div className="markdown-body ao-markdown min-h-full" aria-label={t("memories.manager.previewLabel")}><Markdown remarkPlugins={[remarkGfm]} components={{
           img: ({ alt }) => <span>{alt ?? t("memories.manager.image")}</span>,
           a: ({ href, children }) => {
            let path: string | undefined;
            try { const url = new URL(href ?? "", `https://memories.invalid/${name}`); if (url.origin === "https://memories.invalid") path = decodeURIComponent(url.pathname.slice(1)); } catch { /* Invalid links render as text. */ }
            return path && root.files.includes(path) ? <button className="text-(--color-text-markdown-link) underline underline-offset-2 hover:text-(--color-text-markdown-link-hover)" onClick={() => guard(() => void load(path!))}>{children}</button> : (href && /^https?:\/\//i.test(href) ? <MarkdownExternalLink href={href}>{children}</MarkdownExternalLink> : <span>{children}</span>);
           },
          }}>{stripMarkdownFrontmatter(draft)}</Markdown></div>
         </TabsContent>
        </Tabs>
        <p className="border-t border-border px-4 py-2 text-xs leading-relaxed text-muted-foreground">{t("memories.manager.indexHelp")}</p>
       </> : <div className="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center text-muted-foreground"><BookOpen aria-hidden="true" className="size-8 opacity-60" /><p className="max-w-xs text-sm leading-relaxed">{t("memories.manager.select")}</p></div>}
      </div>
      </ResizablePanel>
     </ResizablePanelGroup>
     <div className={cn(settingsDialogFooterClass, "items-center justify-start gap-3 border-t-0 py-3")}>
      {root.repository ? <>
       <GitBranch aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
       <div className="min-w-0 flex-1 space-y-1 text-xs text-muted-foreground"><p>{t("memories.manager.automaticSync")}</p><p>{root.lastSync ? t("memories.manager.lastSync", { time: new Date(root.lastSync).toLocaleString() }) : t("memories.manager.noSync")}</p>{root.syncError && <p role="alert" className="text-error">{t("memories.manager.syncError", { error: root.syncError })}</p>}</div>
       <Button variant="secondary" disabled={!canWrite || dirty} onClick={() => void sync()}><RefreshCw aria-hidden="true" className={busy && operation === "sync" ? "animate-spin" : undefined} />{t("memories.manager.sync")}</Button>
      </> : <><Info aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" /><p className="flex-1 text-xs leading-relaxed text-muted-foreground">{t("memories.manager.privateRepo")}</p></>}
     </div>
    </> : <div className="flex flex-1 items-center justify-center p-8 text-sm text-muted-foreground">{t(collection.error ? "memories.manager.loadFailed" : "memories.manager.configure")}</div>}
   </DialogContent>
  </Dialog>
  <ConfirmDialog open={Boolean(confirmation)} title={t(confirmation?.delete ? "memories.manager.deleteTitle" : "memories.manager.confirm")} description={confirmation?.text} confirmLabel={t(confirmation?.delete ? "memories.manager.deleteConfirm" : "memories.manager.discard")} cancelLabel={t("memories.manager.keepEditing")} destructive onConfirm={() => { const action = confirmation?.accept; setConfirmation(null); action?.(); }} onOpenChange={open => { if (!open) leaveConfirmation(); }} />
 </>;
}
