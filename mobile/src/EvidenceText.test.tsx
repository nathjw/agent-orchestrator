import "@testing-library/jest-dom/vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import type { Session } from "./client";
import { EvidenceText } from "./EvidenceText";
import { ReviewerRow } from "./ReviewerRows";
import type { Reviewer } from "./reviewers";
import type { Navigation } from "./Shell";
import { Workspace } from "./Workspace";

const port = { onmessage: null, postMessage: vi.fn() };
const lead = { projectId: "lab", id: "task", createdAt: "2026-12-01" } as Session;
const body = "**One.** _Two?_ `a.b` · 三！\n\nAnother paragraph.";
const view = (text: string, pin = "report", host = "home", task = lead) =>
	<Workspace port={port} handle={host}>
		<EvidenceText lead={task} text={text} kind="response" pin={pin} description="Evidence" />
	</Workspace>;
const read = () => screen.getByRole("button", { name: "Read full response", expanded: false });

it("omits missing and redundant disclosures and keeps only the visible version mounted", () => {
	const { container, rerender } = render(view("  "));
	expect(container.textContent).toBe("");
	rerender(view("**Short** response."));
	expect(container.textContent).toBe("Short response.");
	expect(screen.queryByRole("button")).toBeNull();
	rerender(view(body));
	expect(container.textContent).toBe("One. Two? a.b · 三！Read full response");
	fireEvent.click(read());
	expect(screen.getAllByText("One.")).toHaveLength(1);
	expect(screen.getByRole("article")).toHaveTextContent("Another paragraph.");
	fireEvent.click(screen.getByRole("button", { name: "Collapse response", expanded: true }));
	expect(screen.queryByRole("article")).toBeNull();
});

it("retains the choice only for that task instance, record and pairing", () => {
	const { rerender } = render(view(body));
	fireEvent.click(read());
	rerender(view(body, "other"));
	expect(read()).toBeVisible();
	rerender(view(body, "report", "home", { ...lead, createdAt: "2026-12-02" }));
	expect(read()).toBeVisible();
	rerender(view(body));
	expect(screen.getByRole("article")).toBeVisible();
	rerender(view(body, "report", "office"));
	expect(read()).toBeVisible();
});

it.each([
	["- **One**\n- Two", "One", "li"],
	["```ts\nconst value = 2;\n```", "const value = 2;", "pre code"],
	["A | B\n--|--\nC | D", "A", "table"],
	["[Map](https://example.org)\n\n![Trail](https://example.org/trail.png)", "Map", "button.document-link"],
	["# Heading\n\nMore", "Heading", "h3"],
])("keeps structured content and links out of the clipped preview (%s)", (text, excerpt, selector) => {
	const { container } = render(view(text));
	expect(container.querySelector(".excerpt")?.textContent).toBe(excerpt);
	expect(container.querySelector(selector)).toBeNull();
	fireEvent.click(read());
	expect(container.querySelector(selector)).toBeVisible();
	expect(container.querySelector("a, img, script")).toBeNull();
});

it("uses the bounded literal fallback without parsing or dropping oversized text", () => {
	const text = "x".repeat(102401);
	const { container } = render(view(text));
	expect(container.textContent).toBe("Read full response");
	fireEvent.click(read());
	expect(container.querySelector(".literal")?.textContent).toBe(text);
});

it.each(["Terminal only · Use Desktop", "Cancelled", "No recorded conversation"])(
	"keeps %s findings readable without a chat action", unavailable => {
		const open = vi.fn();
		const member = { pin: "pass", name: "Codex", role: "Primary", round: 1, unavailable, reviewId: "primary",
			run: { body, status: unavailable === "Cancelled" ? "cancelled" : "complete" } } as Reviewer;
		const { container } = render(<Workspace port={port} handle="phone">
			<ReviewerRow lead={lead} member={member} findings nav={{ open } as unknown as Navigation} />
		</Workspace>);
		container.querySelector("summary")?.click();
		expect(screen.queryByRole("button", { name: /Codex/ })).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "Read full review" }));
		expect(screen.getByRole("article")).toHaveTextContent("Another paragraph.");
		expect(open).not.toHaveBeenCalled();
	});
