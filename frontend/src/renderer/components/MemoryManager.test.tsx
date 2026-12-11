import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MemoryEditor } from "./MemoryManager";

const mocks = vi.hoisted(() => ({
 get: vi.fn(), put: vi.fn(), post: vi.fn(), connected: true,
 blocker: undefined as undefined | { disabled: boolean; enableBeforeUnload: boolean; shouldBlockFn: () => Promise<boolean> | boolean },
 root: { directory: "/memories", scope: "host", files: ["MEMORY.md", "fact.md"], repository: false, syncError: "", lastSync: "" },
}));
vi.mock("../lib/host-clients", () => ({ clientForHost: (host: string) => {
 expect(host).toBe("host-a"); return { GET: mocks.get, PUT: mocks.put, POST: mocks.post };
}, labelForHost: () => "Host A" }));
vi.mock("../hooks/useHostConnection", () => ({ useHostConnection: () => ({ baseUrl: mocks.connected ? "http://host-a" : undefined }) }));
vi.mock("@tanstack/react-router", () => ({ useBlocker: (options: typeof mocks.blocker) => { mocks.blocker = options; } }));
vi.mock("./MarkdownEditor", () => ({ MarkdownEditor: ({ value, onChange, readOnly, ariaLabel }: { value: string; onChange: (value: string) => void; readOnly: boolean; ariaLabel: string }) => <textarea aria-label={ariaLabel} value={value} readOnly={readOnly} onChange={event => onChange(event.target.value)} /> }));
vi.mock("./markdown/MarkdownExternalLink", () => ({ MarkdownExternalLink: ({ children }: { children: React.ReactNode }) => <span>{children}</span> }));

beforeEach(() => {
 // JSDOM places every element at (0, 0); keep the resize hit area away from
 // synthetic button clicks. Actual drag/keyboard resizing is covered in Electron.
 const rect = HTMLElement.prototype.getBoundingClientRect;
 vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
  return this.dataset.slot === "resizable-handle" ? new DOMRect(400, 0, 1, 600) : rect.call(this);
 });
 vi.clearAllMocks(); mocks.connected = true;
 mocks.root = { directory: "/memories", scope: "host", files: ["MEMORY.md", "fact.md"], repository: false, syncError: "", lastSync: "" };
 mocks.get.mockImplementation(async (path, options) => path === "/api/v1/memories" ? { data: { ...mocks.root } } : { data: { path: options.params.query.path, content: "# Original", revision: "version-1" } });
 mocks.put.mockImplementation(async (_path, { body }) => ({ data: { path: body.path, content: body.content, revision: "version-2" } }));
 mocks.post.mockResolvedValue({});
});
afterEach(() => vi.restoreAllMocks());
function setup(projectId?: string, cache = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })) {
 const close = vi.fn();
 const view = render(<QueryClientProvider client={cache}><MemoryEditor target={{ hostId: "host-a", projectId }} close={close} /></QueryClientProvider>);
 return { close, cache, ...view };
}
async function openIndex() { await userEvent.click(await screen.findByRole("button", { name: "MEMORY.md · Index" })); return screen.findByRole("textbox", { name: "Memory Markdown" }); }

it("reads the host index, previews draft Markdown and writes only on Save", async () => {
 setup(); const editor = await openIndex();
 expect(screen.getByText(/recommend a private Git repository/)).toBeVisible();
 fireEvent.change(editor, { target: { value: "# Draft" } });
 expect(mocks.put).not.toHaveBeenCalled();
 expect(mocks.blocker?.enableBeforeUnload).toBe(true);
 await userEvent.click(screen.getByRole("tab", { name: "Preview" }));
 expect(screen.getByRole("heading", { name: "Draft" })).toBeVisible();
 await userEvent.click(screen.getByRole("button", { name: "Save" }));
 await waitFor(() => expect(mocks.put).toHaveBeenCalledWith("/api/v1/memories/file", { body: { directory: "/memories", path: "MEMORY.md", content: "# Draft", revision: "version-1", projectId: undefined } }));
 await waitFor(() => expect(mocks.blocker?.enableBeforeUnload).toBe(false));
});
it("guards file switching, dialog close and route navigation without losing edits", async () => {
 const { close } = setup(); fireEvent.change(await openIndex(), { target: { value: "unsaved" } });
 await userEvent.click(screen.getByRole("button", { name: "fact.md" }));
 expect(screen.getByText("Discard unsaved memory changes?")).toBeVisible();
 await userEvent.click(screen.getByRole("button", { name: "Keep editing" }));
 expect(screen.getByRole("textbox", { name: "Memory Markdown" })).toHaveValue("unsaved");
 await userEvent.click(screen.getByRole("button", { name: "Close" }));
 expect(close).not.toHaveBeenCalled();
 await userEvent.click(screen.getByRole("button", { name: "Keep editing" }));
 let decision: Promise<boolean> | boolean = false;
 act(() => { decision = mocks.blocker!.shouldBlockFn(); });
 await userEvent.click(screen.getByRole("button", { name: "Keep editing" }));
 expect(await decision).toBe(true);
 expect(close).not.toHaveBeenCalled();
 await userEvent.click(screen.getByRole("button", { name: "fact.md" }));
 await userEvent.click(screen.getByRole("button", { name: "Discard changes" }));
 await waitFor(() => expect(screen.getByRole("heading", { name: "fact.md" })).toBeVisible());
});
it("preserves a rejected save and disconnected draft", async () => {
 const { rerender, cache, close } = setup(); fireEvent.change(await openIndex(), { target: { value: "my draft" } });
 mocks.put.mockResolvedValue({ error: { message: "File changed on disk" } });
 await userEvent.click(screen.getByRole("button", { name: "Save" }));
 expect(await screen.findByText("File changed on disk")).toBeVisible();
 expect(screen.getByRole("textbox", { name: "Memory Markdown" })).toHaveValue("my draft");
 mocks.connected = false;
 rerender(<QueryClientProvider client={cache}><MemoryEditor target={{ hostId: "host-a" }} close={close} /></QueryClientProvider>);
 expect(screen.getByRole("textbox", { name: "Memory Markdown" })).toHaveValue("my draft");
 expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
 expect(mocks.blocker?.enableBeforeUnload).toBe(true);
});
it("creates only after Save and deletes only after confirmation", async () => {
 setup(); await userEvent.click(await screen.findByRole("button", { name: "New memory" }));
 await userEvent.type(screen.getByRole("textbox", { name: "Memory filename" }), "new.md");
 fireEvent.change(screen.getByRole("textbox", { name: "Memory Markdown" }), { target: { value: "fact" } });
 expect(mocks.put).not.toHaveBeenCalled();
 await userEvent.click(screen.getByRole("button", { name: "Save" }));
 await waitFor(() => expect(mocks.put).toHaveBeenCalledWith("/api/v1/memories/file", { body: expect.objectContaining({ path: "new.md", revision: "", content: "fact" }) }));
 await userEvent.click(await screen.findByRole("button", { name: "Delete" }));
 expect(mocks.post).not.toHaveBeenCalled();
 await userEvent.click(screen.getByRole("button", { name: "Delete memory" }));
 await waitFor(() => expect(mocks.post).toHaveBeenCalledWith("/api/v1/memories/delete", { body: expect.objectContaining({ path: "new.md", revision: "version-2" }) }));
});
it("opens inherited project memories at host scope", async () => {
 setup("project-a"); fireEvent.change(await openIndex(), { target: { value: "shared fact" } });
 expect(screen.getByRole("dialog", { name: "Host memories" })).toBeVisible();
 expect(screen.getByText(/You are editing host memories/)).toBeVisible();
 await userEvent.click(screen.getByRole("button", { name: "Save" }));
 await waitFor(() => expect(mocks.put).toHaveBeenCalledWith("/api/v1/memories/file", { body: expect.objectContaining({ projectId: undefined, directory: "/memories", content: "shared fact" }) }));
});
it("rechecks a cached host collection before opening a project's new folder", async () => {
 const cache = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0, staleTime: Infinity } } });
 cache.setQueryData(["memories", "host-a", "project-a"], { ...mocks.root });
 mocks.root = { ...mocks.root, scope: "project", directory: "/new-project-memories" };
 setup("project-a", cache); await openIndex();
 expect(screen.getByRole("dialog", { name: "Project memories" })).toBeVisible();
 expect(mocks.get).toHaveBeenCalledWith("/api/v1/memories/file", { params: { query: { projectId: "project-a", directory: "/new-project-memories", path: "MEMORY.md" } } });
});
it("keeps cached host files inaccessible after a rejected opening scope refresh until recovery", async () => {
 const cache = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0, staleTime: Infinity } } });
 const queryKey = ["memories", "host-a", "project-a"];
 cache.setQueryData(queryKey, { ...mocks.root });
 mocks.root = { ...mocks.root, scope: "project", directory: "/new-project-memories" };
 mocks.get.mockResolvedValueOnce({ error: { message: "Project folder unavailable" } });
 setup("project-a", cache);
 expect(await screen.findByText("Project folder unavailable")).toBeVisible();
 expect(screen.queryByRole("button", { name: "MEMORY.md · Index" })).not.toBeInTheDocument();
 expect(screen.queryByRole("button", { name: "New memory" })).not.toBeInTheDocument();
 expect(screen.queryByRole("textbox", { name: "Memory Markdown" })).not.toBeInTheDocument();
 fireEvent.keyDown(screen.getByRole("dialog"), { key: "s", ctrlKey: true });
 expect(mocks.get).toHaveBeenCalledTimes(1);
 expect(mocks.put).not.toHaveBeenCalled();
 expect(mocks.post).not.toHaveBeenCalled();

 await act(async () => { await cache.refetchQueries({ queryKey }); });
 fireEvent.change(await openIndex(), { target: { value: "project draft" } });
 expect(mocks.get).toHaveBeenCalledWith("/api/v1/memories/file", { params: { query: { projectId: "project-a", directory: "/new-project-memories", path: "MEMORY.md" } } });
 await userEvent.click(screen.getByRole("button", { name: "Save" }));
 await waitFor(() => expect(mocks.put).toHaveBeenCalledWith("/api/v1/memories/file", { body: expect.objectContaining({ projectId: "project-a", directory: "/new-project-memories", content: "project draft" }) }));
});
it("preserves a validated collection and unsaved draft through later refresh failures", async () => {
 const { cache } = setup("project-a");
 const editor = await openIndex();
 fireEvent.change(editor, { target: { value: "keep this draft" } });
 mocks.get.mockRejectedValueOnce(new Error("Refresh unavailable"));
 await act(async () => { await cache.refetchQueries({ queryKey: ["memories", "host-a", "project-a"] }); });
 expect(await screen.findByText("Refresh unavailable")).toBeVisible();
 expect(screen.getByRole("textbox", { name: "Memory Markdown" })).toBe(editor);
 expect(editor).toHaveValue("keep this draft");
 expect(mocks.blocker?.enableBeforeUnload).toBe(true);
 expect(mocks.put).not.toHaveBeenCalled();
 await userEvent.click(screen.getByRole("button", { name: "Save" }));
 await waitFor(() => expect(mocks.put).toHaveBeenCalledWith("/api/v1/memories/file", { body: expect.objectContaining({ projectId: undefined, directory: "/memories", content: "keep this draft" }) }));
});
it("uses a distinct project root for edits and explicit Git sync", async () => {
 mocks.root = { ...mocks.root, scope: "project", directory: "/project-memories", repository: true };
 setup("project-a"); fireEvent.change(await openIndex(), { target: { value: "project fact" } });
 expect(screen.getByRole("button", { name: "Commit & sync now" })).toBeDisabled();
 await userEvent.click(screen.getByRole("button", { name: "Save" }));
 await waitFor(() => expect(screen.getByRole("button", { name: "Commit & sync now" })).toBeEnabled());
 await userEvent.click(screen.getByRole("button", { name: "Commit & sync now" }));
 await waitFor(() => expect(mocks.post).toHaveBeenCalledWith("/api/v1/memories/sync", { body: { projectId: "project-a", directory: "/project-memories" } }));
});
