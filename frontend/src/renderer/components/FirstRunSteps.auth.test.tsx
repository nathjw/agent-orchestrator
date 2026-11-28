import { render } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ current: { isSuccess: true, isError: false, data: { satisfied: false } as { satisfied: boolean } | undefined, refetch: vi.fn() } }));

vi.mock("../hooks/useSystemRequirementsGate", () => ({
	useSystemRequirementsGate: () => ({ query: { refetch: vi.fn(), isSuccess: true, isError: false }, requirements: [{ id: "gh", satisfied: true }] }),
	useGitHubAuthRequirement: () => auth.current,
	useStartGitHubAuthTerminal: () => ({ mutate: vi.fn(), isPending: false, isError: false }),
	useGitHubAuthTerminal: () => ({ data: null, clear: vi.fn() }),
}));
vi.mock("../hooks/useShellTerminals", () => ({ useCloseShellTerminal: () => ({ mutate: vi.fn() }) }));
vi.mock("./InstallDependencyDialog", () => ({
	InstallAction: () => null,
	useInstallRunner: () => ({ inspect: vi.fn(), running: false, jobFor: () => undefined, inspectionFinished: () => false, target: null, start: vi.fn() }),
}));
vi.mock("./GitHubRepoPicker", () => ({ GitHubRepoPicker: () => null, preloadGitHubRepos: vi.fn() }));
vi.mock("./TerminalPane", () => ({ TerminalPane: () => null }));

import { GitHubSetupPanel } from "./FirstRunSteps";

describe("GitHub setup completion", () => {
	beforeEach(() => {
		window.localStorage.clear();
	});

	it("calls onReady once sign-in is complete", () => {
		auth.current = { ...auth.current, data: { satisfied: false } };
		const onReady = vi.fn();
		const { rerender } = render(<GitHubSetupPanel onReady={onReady} />);
		auth.current = { ...auth.current, data: { satisfied: true } };
		rerender(<GitHubSetupPanel onReady={onReady} />);
		expect(onReady).toHaveBeenCalled();
	});

	it("calls onReady when GitHub is already configured", () => {
		auth.current = { ...auth.current, data: { satisfied: true } };
		const onReady = vi.fn();
		render(<GitHubSetupPanel onReady={onReady} />);
		expect(onReady).toHaveBeenCalled();
	});
});
