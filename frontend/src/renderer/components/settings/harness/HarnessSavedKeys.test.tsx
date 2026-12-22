import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { removeProviderKey, type ProviderKey } from "../../../hooks/useProviderKeys";
import { HarnessSavedKeys } from "./HarnessSavedKeys";

vi.mock("../../../hooks/useProviderKeys", async (importOriginal) => ({ ...(await importOriginal<typeof import("../../../hooks/useProviderKeys")>()), removeProviderKey: vi.fn() }));

const xaiKey: ProviderKey = { name: "XAI_API_KEY", label: "xAI API key", configured: true, hint: "abcd", device: true, deviceAvailable: true, checkable: false, agents: ["opencode-v2"] };
const openAIKey: ProviderKey = { name: "OPENAI_API_KEY", label: "OpenAI API key", configured: true, hint: "wxyz", device: false, deviceAvailable: true, checkable: true, agents: ["codex"] };
const unsavedKey: ProviderKey = { ...xaiKey, name: "UNSAVED_API_KEY", label: "Unsaved API key", configured: false, hint: undefined, device: false, agents: ["opencode-v2"] };

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe("HarnessSavedKeys", () => {
	it("lists only the saved keys this harness reads", () => {
		render(<HarnessSavedKeys agentId="opencode-v2" providerKeys={[xaiKey, openAIKey, unsavedKey]} />);
		expect(screen.getByText("API keys")).toBeVisible();
		expect(screen.getByText("xAI API key")).toBeVisible();
		expect(screen.getByText("Saved, ending abcd · Also set outside AO")).toBeVisible();
		expect(screen.queryByText("OpenAI API key")).toBeNull();
		expect(screen.queryByText("Unsaved API key")).toBeNull();
	});

	it("lets a user remove a host key without a sign-in panel", async () => {
		const user = userEvent.setup();
		const key = { ...openAIKey, agents: [], checkable: false, device: true };
		vi.mocked(removeProviderKey).mockResolvedValue({ ...key, configured: false, device: false });
		render(<HarnessSavedKeys hostId="host-2" providerKeys={[xaiKey, key, unsavedKey]} />);
		expect(screen.getByText("Other saved API keys on this host")).toBeVisible();
		expect(screen.getByText("OpenAI API key")).toBeVisible();
		expect(screen.queryByText("xAI API key")).toBeNull();
		await user.click(screen.getByRole("button", { name: "Remove" }));
		await user.click(screen.getByRole("button", { name: "Confirm remove" }));
		expect(removeProviderKey).toHaveBeenCalledWith(key.name, "host-2");
	});

	it("renders nothing when the harness has no saved key", () => {
		const { container } = render(<HarnessSavedKeys agentId="opencode-v2" providerKeys={[openAIKey, unsavedKey]} />);
		expect(container).toBeEmptyDOMElement();
	});

	// A harness that isn't installed has no sign-in panel, so its page is the
	// only place to remove a key saved for it and withdraw AO's shared copy.
	it("removes a saved key only after a second, confirming click", async () => {
		const user = userEvent.setup();
		const onProviderKeysChanged = vi.fn();
		vi.mocked(removeProviderKey).mockResolvedValue({ ...xaiKey, configured: false, hint: undefined, device: false });
		const { rerender } = render(<HarnessSavedKeys agentId="opencode-v2" hostId="host-1" providerKeys={[xaiKey]} onProviderKeysChanged={onProviderKeysChanged} />);
		await user.click(screen.getByRole("button", { name: "Remove" }));
		expect(removeProviderKey).not.toHaveBeenCalled();
		await user.click(screen.getByRole("button", { name: "Confirm remove" }));
		expect(removeProviderKey).toHaveBeenCalledWith("XAI_API_KEY", "host-1");
		expect(onProviderKeysChanged).toHaveBeenCalled();
		// The notice stays once the reloaded list no longer has the key.
		rerender(<HarnessSavedKeys agentId="opencode-v2" hostId="host-1" providerKeys={[{ ...xaiKey, configured: false }]} onProviderKeysChanged={onProviderKeysChanged} />);
		expect(await screen.findByText("Removed. Copies an agent saved in its own settings stay there.")).toBeVisible();
		expect(screen.queryByRole("button", { name: "Remove" })).toBeNull();
	});

	it("warns when AO's copy is still in the user environment", async () => {
		const user = userEvent.setup();
		vi.mocked(removeProviderKey).mockResolvedValue({ ...xaiKey, configured: false, withdrawFailed: true });
		render(<HarnessSavedKeys agentId="opencode-v2" providerKeys={[xaiKey]} />);
		await user.click(screen.getByRole("button", { name: "Remove" }));
		await user.click(screen.getByRole("button", { name: "Confirm remove" }));
		expect(await screen.findByText("Removed, but apps outside AO can still see this key until you log out.")).toBeVisible();
	});

	it("keeps the key and shows why when removal fails", async () => {
		const user = userEvent.setup();
		const onProviderKeysChanged = vi.fn();
		vi.mocked(removeProviderKey).mockRejectedValue(new Error("daemon unavailable"));
		render(<HarnessSavedKeys agentId="opencode-v2" providerKeys={[xaiKey]} onProviderKeysChanged={onProviderKeysChanged} />);
		await user.click(screen.getByRole("button", { name: "Remove" }));
		await user.click(screen.getByRole("button", { name: "Confirm remove" }));
		expect(await screen.findByRole("alert")).toHaveTextContent("daemon unavailable");
		expect(screen.getByRole("button", { name: "Remove" })).toBeEnabled();
		expect(onProviderKeysChanged).not.toHaveBeenCalled();
	});
});
