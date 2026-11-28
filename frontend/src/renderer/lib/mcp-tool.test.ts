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

describe("mcpToolName", () => {
	it("reads Claude Code's internal name and Codex's summary the same way", () => {
		expect(mcpToolName(claude("html_render", {}, []))).toEqual({ server: "ao", tool: "html_render" });
		expect(mcpToolName(codex("html_render", {}, []))).toEqual({ server: "ao", tool: "html_render" });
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
		const call = claude("html_render", {}, [
			"[Image: source: /Users/x/.claude/projects/p/tool-results/mcp-ao-blob-1.png]",
			"```\ninvalid render: the page is empty (RENDER_INVALID)\n```",
		]);
		expect(mcpResultTexts(call)).toEqual(["invalid render: the page is empty (RENDER_INVALID)"]);
	});
});

describe("aoToolView: pages", () => {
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
