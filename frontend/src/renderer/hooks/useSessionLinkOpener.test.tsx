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
 it.each(["Dockerfile", "Makefile", "LICENSE"])("opens the identified file %s without a workspace catalog", (path) => {
  const { result } = renderHook(() => useSessionLinkOpener(session));
  act(() => result.current.openFile(path));
  expect(Object.values(useUiStore.getState().inspectorSessions)[0]?.fileLinkRequest?.path).toBe(path);
  expect(postMock).not.toHaveBeenCalled();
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
