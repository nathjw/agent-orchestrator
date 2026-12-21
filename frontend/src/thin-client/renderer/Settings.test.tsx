import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { aoBridge } from "../../renderer/lib/bridge";
import { useUiStore } from "../../renderer/stores/ui-store";
import { ThinSettings } from "./Settings";

beforeEach(() => {
	localStorage.clear();
	useUiStore.setState({ settingsModal: null, themePreference: useUiStore.getInitialState().themePreference });
});
afterEach(() => { cleanup(); delete aoBridge.app.clientUpdate; vi.restoreAllMocks(); localStorage.clear(); });

function setup(hosts: Parameters<typeof ThinSettings>[0]["hosts"] = []) {
	const onSaved = vi.fn();
	render(<TooltipProvider><button>Underlying session</button><ThinSettings hosts={hosts} onSaved={onSaved} /></TooltipProvider>);
	return { user: userEvent.setup(), onSaved };
}

it("opens desktop settings with Appearance, Remote hosts and Client updates, and applies appearance preferences", async () => {
	useUiStore.getState().openGlobalSettings("general");
	const { user } = setup();
	const dialog = screen.getByRole("dialog", { name: "Appearance" });
	expect(dialog).toHaveAccessibleDescription("Manage appearance, remote hosts and client updates for this desktop.");
	expect(within(dialog).getByRole("navigation")).toHaveTextContent("AppearanceRemote hostsClient updates");
	expect(within(dialog).queryByText("Project settings")).toBeNull();
	const theme = within(dialog).getByRole("group", { name: "Theme" });
	expect(within(theme).getByRole("radio", { name: "Dark" })).toBeChecked();
	await user.click(within(theme).getByRole("radio", { name: "System" }));
	expect(useUiStore.getState().themePreference).toBe("system");
	expect(localStorage.getItem("ao.theme")).toBe("system");
	const width = within(dialog).getByRole("group", { name: "Chat width" });
	expect(within(width).getByRole("radio", { name: "Wider" })).toBeChecked();
	await user.click(within(width).getByRole("radio", { name: "Wide" }));
	expect(localStorage.getItem("ao.thin.chat-width.v1")).toBe("wide");
	expect(screen.getByRole("dialog", { name: "Appearance" })).toBeVisible();
	await user.keyboard("{Escape}");
	await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	expect(useUiStore.getState().settingsModal).toBeNull();
	expect(screen.getByRole("button", { name: "Underlying session" })).toBeVisible();
});

it("pairs a host in the dialog and keeps host settings available after saving", async () => {
	useUiStore.getState().openGlobalSettings("general");
	const add = vi.spyOn(aoBridge.remotes, "add").mockResolvedValue("online");
	const { user, onSaved } = setup();
	await user.click(screen.getByRole("button", { name: "Remote hosts" }));
	const dialog = screen.getByRole("dialog", { name: "Remote hosts" });
	expect(within(dialog).getAllByRole("heading")).toHaveLength(1);
	const trigger = within(dialog).getByRole("button", { name: "Add host" });
	expect(within(dialog).queryByRole("textbox")).toBeNull();
	await user.click(trigger);
	const editor = within(screen.getByRole("dialog", { name: "Add remote host" }));
	expect(editor.getByLabelText("Name")).toHaveFocus();
	await user.keyboard("ASB");
	await user.type(editor.getByLabelText("Address"), "http://127.0.0.1:3011");
	await user.type(editor.getByLabelText("Pairing code or password"), "fixture-credential");
	await user.click(editor.getByRole("button", { name: "Add host" }));
	await waitFor(() => expect(onSaved).toHaveBeenCalledOnce());
	expect(add).toHaveBeenCalledWith({ label: "ASB", url: "http://127.0.0.1:3011", password: "fixture-credential" });
	expect(dialog).toBeVisible();
	await waitFor(() => expect(trigger).toHaveFocus());
	expect(screen.queryByLabelText("Name")).toBeNull();
	await user.click(within(dialog).getByRole("button", { name: "Appearance" }));
	expect(screen.getByRole("dialog", { name: "Appearance" })).toBeVisible();
});

it("edits only the selected host and drops the draft and credential on Escape or Cancel", async () => {
	useUiStore.getState().openGlobalSettings("remoteHosts");
	const update = vi.spyOn(aoBridge.remotes, "update").mockResolvedValue("online");
	const url = "http://localhost:3012";
	const { user, onSaved } = setup([
		{ hostId: "host-a", label: "ASB", url: "http://127.0.0.1:3011", status: "connected" },
		{ hostId: "host-b", label: "Mini", url, status: "offline" },
	]);
	const edit = screen.getByRole("button", { name: "Edit Mini" });
	expect(screen.queryByLabelText("Name")).toBeNull();
	await user.click(edit);
	expect(screen.getByRole("dialog", { name: "Edit Mini" })).toBeVisible();
	expect(screen.getByLabelText("Name")).toHaveFocus();
	expect(screen.getByLabelText("Address")).toHaveValue(url);
	await user.type(screen.getByLabelText(/New pairing/), "discarded");
	await user.keyboard("{Escape}");
	await waitFor(() => expect(edit).toHaveFocus());
	await user.click(edit);
	expect(screen.getByLabelText(/New pairing/)).toHaveValue("");
	await user.clear(screen.getByLabelText("Name"));
	await user.click(screen.getByRole("button", { name: "Cancel" }));
	await waitFor(() => expect(edit).toHaveFocus());
	expect(update).not.toHaveBeenCalled();

	await user.click(edit);
	expect(screen.getByLabelText("Name")).toHaveValue("Mini");
	await user.clear(screen.getByLabelText("Address"));
	await user.keyboard("http://localhost:3013{Enter}");
	await waitFor(() => expect(edit).toHaveFocus());
	expect(update).toHaveBeenCalledWith(url, { label: "Mini", url: "http://localhost:3013" });
	expect(onSaved).toHaveBeenCalledOnce();
});

it("keeps Forget in the host menu and confirms the selected host before removal", async () => {
	useUiStore.getState().openGlobalSettings("remoteHosts");
	const remove = vi.spyOn(aoBridge.remotes, "remove").mockResolvedValue(undefined);
	const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
	const url = "http://localhost:3012";
	const { user } = setup([{ hostId: "host-b", label: "Mini", url, status: "offline" }]);
	for (const count of [0, 1]) {
		await user.click(screen.getByRole("button", { name: "Actions for Mini" }));
		await user.click(await screen.findByRole("menuitem", { name: "Forget host" }));
		expect(confirm).toHaveBeenCalledWith(expect.stringContaining("Forget Mini?"));
		expect(remove).toHaveBeenCalledTimes(count);
	}
	expect(remove).toHaveBeenCalledWith(url);
	expect(screen.getByRole("dialog", { name: "Remote hosts" })).toBeVisible();
});

it("opens Remote hosts directly for offline hosts and returns to covered project settings on close", async () => {
	useUiStore.getState().openProjectSettings("project-a", "host-a");
	useUiStore.getState().openGlobalSettings("remoteHosts", { preserveProject: true });
	const { user } = setup([{ hostId: "host-a", label: "ASB", url: "http://127.0.0.1:3011", status: "offline" }]);
	expect(screen.getByRole("dialog", { name: "Remote hosts" })).toHaveTextContent("offline");
	expect(screen.getByRole("button", { name: "Edit ASB" })).toBeEnabled();
	await user.click(screen.getByRole("button", { name: "Appearance" }));
	await user.click(screen.getByRole("button", { name: "Close settings" }));
	expect(useUiStore.getState().settingsModal).toMatchObject({ scope: "project", projectId: "project-a", hostId: "host-a" });
	expect(screen.queryByRole("dialog")).toBeNull();
});

it("leaves host harness settings to their existing surface", () => {
	useUiStore.getState().openGlobalSettings("harness", { hostId: "host-a" });
	setup();
	expect(screen.queryByRole("dialog")).toBeNull();
	act(() => useUiStore.getState().openGlobalSettings("remoteHosts"));
	expect(screen.getByRole("dialog", { name: "Remote hosts" })).toBeVisible();
});

it("shows client discovery before pairing, including background failures and recovery", async () => {
	let report!: (value: import("../../shared/client-update").ClientCheck) => void;
	const initial = { mode: "managed" as const, installedTag: "v0.1.1" };
	const bridge = {
		status: vi.fn(async () => initial), onStatus: vi.fn(listener => { report = listener; return vi.fn(); }),
		checkNow: vi.fn(async () => report({ ...initial, checking: true })),
		onChange: vi.fn(), restoreDrafts: vi.fn(), ready: vi.fn(), later: vi.fn(), apply: vi.fn(),
	};
	aoBridge.app.clientUpdate = bridge;
	useUiStore.getState().openGlobalSettings("general");
	const { user } = setup();
	await user.click(screen.getByRole("button", { name: "Client updates" }));
	expect(await screen.findByText(/Last successful check · Never/)).toBeVisible();
	expect(screen.getByText(/Desktop v0.1.1/)).toBeVisible();
	act(() => report({ ...initial, error: "login", nextCheckAt: 5000 }));
	expect(screen.getByText(/gh auth login/)).toBeVisible();
	expect(screen.getByText(/Next retry/)).toBeVisible();
	const check = screen.getByRole("button", { name: "Check for updates now" });
	await user.click(check);
	expect(screen.getByText(/Checking for updates/)).toBeVisible();
	expect(check).toBeDisabled();
	act(() => report({ ...initial, checkedAt: 5000, nextCheckAt: 6000 }));
	expect(screen.getByText(/Up to date/)).toBeVisible();
	expect(screen.getByText(/Next check/)).toBeVisible();
	act(() => report({ ...initial, mode: "unmanaged" }));
	expect(screen.getByText(/Unmanaged installation/)).toBeVisible();
	expect(check).toBeDisabled();
	expect(bridge.apply).not.toHaveBeenCalled();
});
