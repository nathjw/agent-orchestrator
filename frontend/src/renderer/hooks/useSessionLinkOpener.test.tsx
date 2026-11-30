import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { aoBridge } from "../lib/bridge";
import { useUiStore } from "../stores/ui-store";
import type { WorkspaceSession } from "../types/workspace";
import { useSessionLinkOpener } from "./useSessionLinkOpener";

const { getMock, postMock } = vi.hoisted(() => ({ getMock: vi.fn(), postMock: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => ({ GET: getMock, POST: postMock }) }));
const session = { id: "sess-1", status: "working", hostId: "remote-a" } as WorkspaceSession;

describe("useSessionLinkOpener", () => {
 beforeEach(() => {
  vi.clearAllMocks();
  getMock.mockResolvedValue({ data: { files: [] } });
  useUiStore.setState({ inspectorSessions: {}, isInspectorOpen: false });
 });
 it("opens http and https links externally without contacting preview", () => {
  const external = vi.spyOn(aoBridge.app, "openExternal").mockResolvedValue(undefined);
  const { result } = renderHook(() => useSessionLinkOpener(session));
  act(() => { result.current.openLink("https://example.com"); result.current.openLink("http://localhost:3000"); });
  expect(external).toHaveBeenCalledWith("https://example.com");
  expect(external).toHaveBeenCalledWith("http://localhost:3000");
  expect(postMock).not.toHaveBeenCalled();
  expect(useUiStore.getState().isInspectorOpen).toBe(false);
 });
 it("opens a relative workspace file in Files with host identity", () => {
  const { result } = renderHook(() => useSessionLinkOpener(session, ["docs/report.md"]));
  act(() => result.current.openLink("docs/report.md"));
  expect(Object.values(useUiStore.getState().inspectorSessions)).toEqual([expect.objectContaining({ view: "files", filesChangedOnly: false, fileLinkRequest: { path: "docs/report.md", key: 1 } })]);
  expect(Object.keys(useUiStore.getState().inspectorSessions)[0]).toContain("remote-a");
  expect(useUiStore.getState().isInspectorOpen).toBe(true);
  expect(postMock).not.toHaveBeenCalled();
 });
 it.each(["Dockerfile", "Makefile", "LICENSE"])("opens the identified file %s without a workspace catalog", async (path) => {
  const { result } = renderHook(() => useSessionLinkOpener(session));
  act(() => result.current.openFile(path));
  await waitFor(() => expect(Object.values(useUiStore.getState().inspectorSessions)[0]?.fileLinkRequest?.path).toBe(path));
  expect(postMock).not.toHaveBeenCalled();
 });
 it.each([
  ["notes.txt", ["docs/notes.txt"], "docs/notes.txt"],
  ["docs/notes.txt", ["packages/site/docs/notes.txt"], "packages/site/docs/notes.txt"],
 ])("matches the unique catalog path for explicit file %s", (reference, paths, expected) => {
  const { result } = renderHook(() => useSessionLinkOpener(session, paths));
  act(() => result.current.openFile(reference, 80));
  expect(Object.values(useUiStore.getState().inspectorSessions)[0]?.fileLinkRequest).toMatchObject({ path: expected, line: 80 });
  expect(getMock).not.toHaveBeenCalled();
 });
 it("resolves a cold-cache basename from the source session manifest", async () => {
  getMock.mockResolvedValue({ data: { files: [{ path: "docs/notes.txt" }] } });
  const { result } = renderHook(() => useSessionLinkOpener(session, [], undefined, "parent-session"));
  act(() => result.current.openFile("notes.txt#L80"));
  await waitFor(() => expect(Object.values(useUiStore.getState().inspectorSessions)[0]?.fileLinkRequest).toMatchObject({ path: "docs/notes.txt", line: 80 }));
  expect(getMock).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/workspace/manifest", { params: { path: { sessionId: session.id } } });
  expect(Object.keys(useUiStore.getState().inspectorSessions)[0]).toContain("parent-session");
  expect(postMock).not.toHaveBeenCalled();
 });
 it.each([
  ["docs/notes.txt", ["docs/notes.txt", "other/notes.txt"], "docs/notes.txt"],
  ["notes.txt", ["docs/notes.txt", "other/notes.txt"], "notes.txt"],
  ["docs/new.txt", [], "docs/new.txt"],
  ["Dockerfile", [], "Dockerfile"],
  ["docs/notes.txt", ["packages/site/docs/notes.txt", "other/notes.txt"], "packages/site/docs/notes.txt"],
 ])("preserves exact or direct targets and only resolves unique manifest matches: %s / %j", async (reference, paths, expected) => {
  getMock.mockResolvedValue({ data: { files: paths.map((path) => ({ path })) } });
  const { result } = renderHook(() => useSessionLinkOpener(session));
  act(() => result.current.openFile(reference));
  await waitFor(() => expect(Object.values(useUiStore.getState().inspectorSessions)[0]?.fileLinkRequest?.path).toBe(expected));
 });
 it("opens the supplied file when the manifest cannot load", async () => {
  getMock.mockRejectedValue(new Error("Manifest unavailable"));
  const { result } = renderHook(() => useSessionLinkOpener(session));
  act(() => result.current.openFile("docs/new.txt", 40));
  await waitFor(() => expect(Object.values(useUiStore.getState().inspectorSessions)[0]?.fileLinkRequest).toMatchObject({ path: "docs/new.txt", line: 40 }));
 });
 it("does not let a delayed manifest replace a more recent file navigation", async () => {
  let finish!: (value: unknown) => void;
  getMock.mockReturnValue(new Promise((resolve) => { finish = resolve; }));
  const { result } = renderHook(() => useSessionLinkOpener(session, ["docs/latest.txt"]));
  act(() => result.current.openFile("notes.txt"));
  act(() => result.current.openFile("docs/latest.txt"));
  await act(async () => finish({ data: { files: [{ path: "docs/notes.txt" }] } }));
  expect(Object.values(useUiStore.getState().inspectorSessions)[0]?.fileLinkRequest?.path).toBe("docs/latest.txt");
 });
 it("discards a pending manifest after changing sessions", async () => {
  let finish!: (value: unknown) => void;
  getMock.mockReturnValue(new Promise((resolve) => { finish = resolve; }));
  const { result, rerender } = renderHook(({ target }) => useSessionLinkOpener(target), { initialProps: { target: session } });
  act(() => result.current.openFile("notes.txt"));
  rerender({ target: { ...session, id: "sess-2" } });
  await act(async () => finish({ data: { files: [{ path: "docs/notes.txt" }] } }));
  expect(useUiStore.getState().inspectorSessions).toEqual({});
 });
 it("uses the daemon's workspace-relative result for an absolute path", async () => {
  getMock.mockResolvedValue({ data: { kind: "workspace", path: "docs/report.md" } });
  const { result } = renderHook(() => useSessionLinkOpener(session));
  act(() => result.current.openLink("/workspace/docs/report.md"));
  await waitFor(() => expect(Object.values(useUiStore.getState().inspectorSessions)[0]?.fileLinkRequest?.path).toBe("docs/report.md"));
  expect(postMock).not.toHaveBeenCalled();
 });
 it("hands unowned absolute paths to the caller without guessing a matching tail", async () => {
  getMock.mockResolvedValue({ data: { kind: "outside", path: "" } });
  const unowned = vi.fn();
  const { result } = renderHook(() => useSessionLinkOpener(session, ["docs/report.md"], unowned));
  act(() => result.current.openLink("/outside/docs/report.md"));
  await waitFor(() => expect(unowned).toHaveBeenCalledWith("/outside/docs/report.md", undefined));
  expect(useUiStore.getState().inspectorSessions).toEqual({});
  expect(postMock).not.toHaveBeenCalled();
 });
 it.each([
  ["/outside/child-owned.ts:80", undefined, 80],
  ["/outside/child-owned.ts#L80", 120, 120],
 ] as const)("forwards the line for recorded-change fallback %s", async (uri, line, expectedLine) => {
  getMock.mockResolvedValue({ data: { kind: "recorded_change", path: "/outside/child-owned.ts" } });
  const fallback = vi.fn();
  const { result } = renderHook(() => useSessionLinkOpener(session, [], fallback));
  act(() => result.current.openFile(uri, line));
  await waitFor(() => expect(fallback).toHaveBeenCalledWith("/outside/child-owned.ts", expectedLine));
  expect(useUiStore.getState().inspectorSessions).toEqual({});
 });
 it("discards a pending path lookup after switching sessions", async () => {
  let finish!: (value: unknown) => void;
  getMock.mockReturnValue(new Promise((resolve) => { finish = resolve; }));
  const { result, rerender } = renderHook(({ target }) => useSessionLinkOpener(target), { initialProps: { target: session } });
  act(() => result.current.openLink("/workspace/report.md"));
  rerender({ target: { ...session, id: "sess-2" } });
  await act(async () => finish({ data: { kind: "workspace", path: "report.md" } }));
  expect(useUiStore.getState().inspectorSessions).toEqual({});
 });
 it("falls back from a legacy Browser view to Summary", () => {
  useUiStore.setState({ inspectorSessions: { "sess-1": { view: "browser", initialized: true } as never } });
  act(() => useUiStore.getState().initializeInspectorSession("sess-1", true));
  expect(useUiStore.getState().inspectorSessions["sess-1"].view).toBe("summary");
 });
});
