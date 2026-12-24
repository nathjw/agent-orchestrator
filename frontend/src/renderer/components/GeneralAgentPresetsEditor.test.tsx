import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useState } from "react";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { GeneralAgentPresetsEditor, generalAgentPresetsError, type AgentPreset } from "./GeneralAgentPresetsEditor";

vi.mock("../hooks/useSettings", () => ({useSettings: () => ({settings:{memoryDirectory:"/host/memories"}})}));
vi.mock("../hooks/useAgentReadinessQuery", () => ({ useAgentReadinessQuery: () => ({ data: { agents: [] }, isFetching: false }) }));
vi.mock("./CreateProjectAgentSheet", () => ({ RequiredAgentField: ({ value, label, onChange }: { value: string; label: string; onChange: (v: string) => void }) => <select aria-label={label} value={value} onChange={(e) => onChange(e.target.value)}><option value="">Choose</option><option value="opencode-v2">OpenCode</option><option value="claude-code">Claude Code</option></select> }));
vi.mock("./settings/ProjectAgentRoleControls", () => ({ AgentModelField: ({ model, onModelChange, onModeChange, onEffortChange }: { model: string; onModelChange: (v: string) => void; onModeChange: (v: string) => void; onEffortChange: (v: string) => void }) => <><button type="button" onClick={() => { onModelChange("local/deepseek"); onModeChange(""); }}>Select model {model}</button><button type="button" onClick={() => onEffortChange("max")}>Max effort</button></> }));
vi.mock("./settings/ProjectRolePermissions", () => ({ ProjectRolePermissions: ({ value, onChange }: { value: string; onChange: (v: string) => void }) => <select aria-label="General approval" value={value} onChange={(e) => onChange(e.target.value)}><option value="auto">Auto</option><option value="bypass-permissions">Bypass</option></select> }));

const inherited: AgentPreset[] = [{ name: "Deepseek", harness: "opencode-v2", agentConfig: { model: "local/deepseek", effort: "high", permissions: "auto" } }];

function setup(scope: "global" | "project", initial: AgentPreset[] | undefined, defaults = inherited) {
	const validity = vi.fn();
	function Host() {
		const [value, setValue] = useState(initial);
		return <><GeneralAgentPresetsEditor value={value} inherited={defaults} scope={scope} hostId="box-a" onChange={setValue} onValidityChange={validity} /><output aria-label="Saved presets">{JSON.stringify(value) ?? "inherit"}</output></>;
	}
	render(<QueryClientProvider client={new QueryClient({defaultOptions:{queries:{retry:false}}})}><Host /></QueryClientProvider>);
	return { validity, saved: () => screen.getByLabelText("Saved presets").textContent! };
}

describe("General agent presets", () => {
	it("shows a readable inherited model and keeps the encoded route on customization", async () => {
		const model = '["litellm","deepseek-v4.1-flash"]';
		const { saved } = setup("project", undefined, [
			{ name: "Deepseek Max", harness: "deepseek-harness", agentConfig: { model, effort: "max", permissions: "auto" } },
		]);
		const name = "DeepSeek V4.1 Flash (LiteLLM)";
		expect(screen.getByText(name)).toHaveAttribute("title", name);
		expect(screen.queryByText(model)).not.toBeInTheDocument();
		await userEvent.click(screen.getByRole("button", { name: "Customize" }));
		expect(JSON.parse(saved())[0].agentConfig.model).toBe(model);
	});

	it("inherits until customization, supports an empty override, and returns to global defaults", async () => {
		const { saved } = setup("project", undefined);
		expect(screen.getByText("Using project defaults")).toBeInTheDocument();
		expect(screen.queryByLabelText("General agent 1 name")).not.toBeInTheDocument();
		await userEvent.click(screen.getByRole("button", { name: "Customize" }));
		fireEvent.change(screen.getByLabelText("General agent 1 name"), { target: { value: "Project review" } });
		expect(inherited[0].name).toBe("Deepseek");
		expect(saved()).toContain("Project review");
		await userEvent.click(screen.getByRole("button", { name: "Remove General agent 1" }));
		expect(saved()).toBe("[]");
		expect(screen.getByText("Custom for this project")).toBeInTheDocument();
		await userEvent.click(screen.getByRole("button", { name: "Use project defaults" }));
		expect(saved()).toBe("inherit");
		expect(screen.getByText("Deepseek")).toBeInTheDocument();
	});

	it("retains model and effort across batched picker callbacks, saves approvals, and resets tuning on harness change", async () => {
		const { saved, validity } = setup("global", []);
		await userEvent.click(screen.getByRole("button", { name: "Add agent" }));
		await waitFor(() => expect(validity).toHaveBeenLastCalledWith(false));
		const row = within(screen.getByRole("group", { name: "General agent 1" }));
		fireEvent.change(row.getByLabelText("General agent 1 name"), { target: { value: "Cross check" } });
		await userEvent.selectOptions(row.getByLabelText("General agent 1 harness"), "opencode-v2");
		await userEvent.click(row.getByRole("button", { name: /Select model/ }));
		await userEvent.click(row.getByRole("button", { name: "Max effort" }));
		await userEvent.selectOptions(row.getByLabelText("General approval"), "bypass-permissions");
		expect(JSON.parse(saved())[0]).toMatchObject({ name: "Cross check", harness: "opencode-v2", agentConfig: { model: "local/deepseek", effort: "max", permissions: "bypass-permissions" } });
		await waitFor(() => expect(validity).toHaveBeenLastCalledWith(true));
		await userEvent.selectOptions(row.getByLabelText("General agent 1 harness"), "claude-code");
		expect(JSON.parse(saved())[0].agentConfig).toEqual({ permissions: "bypass-permissions" });
		await waitFor(() => expect(validity).toHaveBeenLastCalledWith(false));
	});

	it("rejects ambiguous names and incomplete presets", () => {
		expect(generalAgentPresetsError([inherited[0], { ...inherited[0], name: "deepseek" }])).toMatch(/different name/);
		expect(generalAgentPresetsError([{ ...inherited[0], agentConfig: { permissions: "auto" } }])).toMatch(/model/);
		expect(generalAgentPresetsError([{ ...inherited[0], name: "\n" }])).toMatch(/name/);
	});
});

it("shows one local name error after editing instead of duplicate section errors",async()=>{
 const {validity}=setup("global",[inherited[0],{...inherited[0],name:"deepseek"}]);
 expect(screen.queryAllByRole("alert")).toHaveLength(0);
 fireEvent.blur(screen.getByLabelText("General agent 2 name"));
 expect(screen.getAllByRole("alert")).toHaveLength(1);
 expect(screen.getByRole("alert")).toHaveTextContent("Choose a unique name");
 fireEvent.change(screen.getByLabelText("General agent 2 name"),{target:{value:"Claude"}});
 await waitFor(()=>expect(validity).toHaveBeenLastCalledWith(true));
 expect(screen.queryAllByRole("alert")).toHaveLength(0);
});

it("defaults preset memories on and preserves explicit opt-out through other edits", async () => {
 const {saved}=setup("global",[inherited[0]]);
 const toggle=screen.getByRole("checkbox",{name:"Use memories"});
 expect(toggle).toBeChecked();
 await userEvent.click(toggle);
 expect(JSON.parse(saved())[0].useMemories).toBe(false);
 await userEvent.click(screen.getByRole("button",{name:"Max effort"}));
 expect(JSON.parse(saved())[0].useMemories).toBe(false);
 await userEvent.click(toggle);
 expect(JSON.parse(saved())[0].useMemories).toBe(true);
});
