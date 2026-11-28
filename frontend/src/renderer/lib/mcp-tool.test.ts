import { describe, expect, it } from "vitest";
import type { ConversationActivity } from "../types/conversation";
import { aoToolView, isShownAORender, mcpResultTexts, mcpToolArguments, mcpToolName } from "./mcp-tool";

// The shapes below are copied from rows the two harnesses recorded in a dev app.

function activity(overrides: Partial<ConversationActivity> = {}): ConversationActivity {
	return {
		kind: "activity",
		id: "a1",
		sequence: 1,
		revision: 1,
		createdAt: "2026-11-08T00:00:00Z",
		activityKind: "mcp_tool",
		status: "completed",
		summary: "",
		...overrides,
	};
}

/** Claude Code over ACP: internal name as the title, arguments under `input`. */
function claude(tool: string, input: unknown, content: string[], status: ConversationActivity["status"] = "completed") {
	return activity({
		status,
		summary: `mcp__ao__${tool}`,
		detail: {
			protocol: "acp",
			toolKind: "other",
			providerToolName: `mcp__ao__${tool}`,
			input,
			content: content.map((text) => ({ type: "content", content: { type: "text", text } })),
		} as ConversationActivity["detail"],
	});
}

/** Codex: server and tool sent apart, the MCP result under `result`. A tool error still arrives completed. */
function codex(tool: string, args: unknown, texts: string[]) {
	return activity({
		summary: `Called ao/${tool}`,
		detail: {
			server: "ao",
			toolName: tool,
			arguments: args,
			result: { content: texts.map((text) => ({ type: "text", text })), structuredContent: null, _meta: null },
		},
	});
}

const REPORT = JSON.stringify({
	width: 720,
	contentHeight: 87,
	consoleMessages: [
		{ level: "error", text: "test error" },
		{ level: "warning", text: "Electron Security Warning (Insecure Content-Security-Policy)" },
	],
	note: "The check ran without network access, as your sandbox has none. Remote resources did not load.",
});
const CLEAN_REPORT = JSON.stringify({ width: 720, contentHeight: 87, consoleMessages: [] });

describe("mcpToolName", () => {
	it("reads Claude Code's internal name and Codex's summary the same way", () => {
		expect(mcpToolName(claude("html_preview", {}, []))).toEqual({ server: "ao", tool: "html_preview" });
		expect(mcpToolName(codex("html_preview", {}, []))).toEqual({ server: "ao", tool: "html_preview" });
		expect(mcpToolName(activity({ summary: "Called linear/create_issue" }))).toEqual({
			server: "linear",
			tool: "create_issue",
		});
		expect(mcpToolName(activity({ summary: "mcp__claude_ai_Claude_Docs__guide" }))).toEqual({
			server: "claude_ai_Claude_Docs",
			tool: "guide",
		});
	});

	it("leaves a built-in tool with its own name and no server", () => {
		expect(mcpToolName(activity({ summary: "ToolSearch", detail: { providerToolName: "ToolSearch" } }))).toEqual({
			tool: "ToolSearch",
			server: undefined,
		});
	});
});

describe("mcpToolArguments", () => {
	it("reads Codex's arguments and Claude Code's input", () => {
		expect(mcpToolArguments(codex("html_render", { title: "A" }, []))).toEqual({ title: "A" });
		expect(mcpToolArguments(claude("html_render", { title: "B" }, []))).toEqual({ title: "B" });
	});
});

describe("mcpResultTexts", () => {
	it("drops Claude Code's saved-image line and unfences its error text", () => {
		const call = claude("html_preview", {}, [
			"[Image: source: /Users/x/.claude/projects/p/tool-results/mcp-ao-blob-1.png]",
			"```\ninvalid render: the page is empty (RENDER_INVALID)\n```",
		]);
		expect(mcpResultTexts(call)).toEqual(["invalid render: the page is empty (RENDER_INVALID)"]);
	});
});

describe("aoToolView: pages", () => {
	it("names a clean preview and nothing else", () => {
		const view = aoToolView(claude("html_preview", { html: "<p>x</p>" }, [CLEAN_REPORT]));
		expect(view).toMatchObject({ label: "Previewed the page", state: "completed" });
		expect(view?.note).toBeUndefined();
		expect(view?.lines).toBeUndefined();
	});

	it("counts console errors, lists them, and leaves out sizes, warnings and the note to the agent", () => {
		const view = aoToolView(codex("html_preview", { width: 720 }, [REPORT]));
		expect(view).toMatchObject({ label: "Previewed the page", note: "1 console error" });
		expect(view?.lines).toEqual([{ tone: "error", text: "test error" }]);
		expect(JSON.stringify(view)).not.toMatch(/720|87|sandbox|Electron/);
	});

	it("treats a Codex preview that came back without its report as failed", () => {
		const view = aoToolView(codex("html_preview", {}, ["UnknownVizError (RENDER_CHECK_FAILED) [request host/abc-000927]"]));
		expect(view).toMatchObject({ label: "Couldn't preview the page", state: "failed", error: "UnknownVizError" });
	});

	it("hides a shown page and keeps a failed one, in both harnesses", () => {
		const shown = "Shown above your reply (render 75b1). Do not describe the page; add only what it does not say.";
		expect(isShownAORender(claude("html_render", {}, [shown]))).toBe(true);
		expect(isShownAORender(codex("html_render", {}, [shown]))).toBe(true);

		const claudeFailed = claude("html_render", { html: "" }, ["```\ninvalid render: the page is empty (RENDER_INVALID) [request h/x-1]\n```"], "failed");
		const codexFailed = codex("html_render", { html: "" }, ["invalid render: the page is empty (RENDER_INVALID) [request h/x-2]"]);
		for (const call of [claudeFailed, codexFailed]) {
			expect(isShownAORender(call)).toBe(false);
			expect(aoToolView(call)).toMatchObject({
				label: "Couldn't show the page",
				state: "failed",
				error: "Invalid render: the page is empty",
			});
		}
	});

	it("says what is happening while a page call runs", () => {
		expect(aoToolView(claude("html_preview", {}, [], "running"))?.label).toBe("Previewing the page");
		const rendering = claude("html_render", {}, [], "running");
		expect(aoToolView(rendering)?.label).toBe("Showing the page");
		expect(isShownAORender(rendering)).toBe(false);
	});
});

describe("aoToolView: generic fallback", () => {
	it("leaves an ao tool this build does not know to the generic row", () => {
		expect(aoToolView(claude("zoom", {}, []))).toBeUndefined();
		expect(aoToolView(activity({ summary: "Called linear/create_issue" }))).toBeUndefined();
	});
});
