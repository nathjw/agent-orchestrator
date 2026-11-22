import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { GlobalToast } from "../../renderer/components/GlobalToast";
import { errorDetails } from "../../renderer/lib/error-details";
import { useUiStore } from "../../renderer/stores/ui-store";

afterEach(() => { cleanup(); vi.unstubAllEnvs(); vi.useRealTimers(); useUiStore.setState({ globalToasts: [], globalToast: null }); });

it("preserves refusal diagnostics through switch wrappers without exposing transport fields", () => {
	const details = errorDetails({ reason: { message: "Account store is unsafe", code: "CODEX_ACCOUNT_SETUP_INCOMPLETE", requestId: "request-123", details: { reasonCode: "account_storage_unsafe", apiKey: "secret-value" }, headers: { authorization: "private-header" } } });
	expect(details).toContain("account_storage_unsafe");
	expect(details).toContain("request-123");
	expect(details).not.toContain("secret-value");
	expect(details).not.toContain("private-header");
});

it("keeps a thin-client switch failure visible and exposes expandable details until dismissed", () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1"); vi.useFakeTimers();
	useUiStore.getState().showGlobalToast("Could not switch agents", "The previous agent was restored.", { tone: "error", details: '{"requestId":"request-123"}', placement: "top-center" });
	render(<GlobalToast />);
	expect(screen.getByRole("alert")).toHaveTextContent("The previous agent was restored.");
	act(() => vi.advanceTimersByTime(60000));
	expect(screen.getByRole("alert")).toBeVisible();
	fireEvent.click(screen.getByText("Error details"));
	expect(screen.getByText('{"requestId":"request-123"}')).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: /dismiss/i }));
	expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});
