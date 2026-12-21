import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { HostsForm } from "./HostsForm";

vi.mock("../../renderer/lib/bridge", () => ({
	aoBridge: { remotes: { add: vi.fn().mockResolvedValue("device-limit") } },
}));

it("explains how to free a device slot and replace a spent pairing code", async () => {
	const saved = vi.fn();
	render(<HostsForm hosts={[]} onSaved={saved} />);
	fireEvent.click(screen.getByRole("button", { name: "Add host" }));
	fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Host" } });
	fireEvent.change(screen.getByLabelText("Address"), { target: { value: "http://127.0.0.1:3011" } });
	fireEvent.change(screen.getByLabelText("Pairing code or password"), { target: { value: "Code1234" } });
	fireEvent.click(screen.getByRole("button", { name: "Add host" }));
	const error = await screen.findByRole("alert");
	expect(error).toHaveTextContent(/device limit/i);
	expect(error).toHaveTextContent(/revoke an unused device/i);
	expect(error).toHaveTextContent(/ao remote-host devices revoke <id>.*one-time code.*ao remote-host pair.*enter the new code/i);
	expect(error).not.toHaveTextContent(/credential/i);
	expect(saved).not.toHaveBeenCalled();
	expect(screen.getByLabelText("Name")).toHaveValue("Host");
	fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
	fireEvent.click(screen.getByRole("button", { name: "Add host" }));
	expect(screen.queryByRole("alert")).toBeNull();
	expect(screen.getByLabelText("Name")).toHaveValue("");
	expect(screen.getByLabelText("Pairing code or password")).toHaveValue("");
});
