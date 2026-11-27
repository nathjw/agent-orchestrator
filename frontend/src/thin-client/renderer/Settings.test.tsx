import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { aoBridge } from "../../renderer/lib/bridge";
import { useUiStore } from "../../renderer/stores/ui-store";
import { ThinSettings } from "./Settings";

beforeEach(() => {
	localStorage.clear();
	useUiStore.setState({ settingsModal: null, themePreference: "system" });
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); localStorage.clear(); });

function setup(hosts: Parameters<typeof ThinSettings>[0]["hosts"] = []) {
	const onSaved = vi.fn();
	render(<TooltipProvider><button>Underlying session</button><ThinSettings hosts={hosts} onSaved={onSaved} /></TooltipProvider>);
	return { user: userEvent.setup(), onSaved };
}

it("opens desktop settings with only Appearance and Remote hosts, and applies appearance preferences", async () => {
	useUiStore.getState().openGlobalSettings("general");
	const { user } = setup();
	const dialog = screen.getByRole("dialog", { name: "Appearance" });
	expect(dialog).toHaveAccessibleDescription("Manage appearance and remote hosts for this desktop.");
	expect(within(dialog).getByRole("navigation")).toHaveTextContent("AppearanceRemote hosts");
	expect(within(dialog).queryByText("Project settings")).toBeNull();
	await user.click(within(dialog).getByRole("button", { name: "dark" }));
	expect(useUiStore.getState().themePreference).toBe("dark");
	await user.click(within(dialog).getByRole("button", { name: "Chat width" }));
	await user.click(await screen.findByRole("menuitem", { name: "Wide" }));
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
	await user.type(within(dialog).getByLabelText("Name", { exact: true }), "ASB");
	await user.type(within(dialog).getByLabelText("Address"), "http://127.0.0.1:3011");
	await user.type(within(dialog).getByLabelText("Pairing code or password"), "fixture-credential");
	await user.click(within(dialog).getByRole("button", { name: "Add host" }));
	await waitFor(() => expect(onSaved).toHaveBeenCalledOnce());
	expect(add).toHaveBeenCalledWith({ label: "ASB", url: "http://127.0.0.1:3011", password: "fixture-credential" });
	expect(dialog).toBeVisible();
	expect(within(dialog).getByLabelText("Name", { exact: true })).toHaveValue("");
	await user.click(within(dialog).getByRole("button", { name: "Appearance" }));
	expect(screen.getByRole("dialog", { name: "Appearance" })).toBeVisible();
});

it("opens Remote hosts directly for offline hosts and returns to covered project settings on close", async () => {
	useUiStore.getState().openProjectSettings("project-a", "host-a");
	useUiStore.getState().openGlobalSettings("remoteHosts", { preserveProject: true });
	const { user } = setup([{ hostId: "host-a", label: "ASB", url: "http://127.0.0.1:3011", status: "offline" }]);
	expect(screen.getByRole("dialog", { name: "Remote hosts" })).toHaveTextContent("offline");
	expect(screen.getByRole("button", { name: "Edit" })).toBeEnabled();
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
