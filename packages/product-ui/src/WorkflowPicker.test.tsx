import { act, renderHook, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { useWorkflowPicker, workflowLabel, type DiscoveryRequest } from "./WorkflowPicker";
import { issueOpened, openingReference, pullOpened, attemptReference, frozenAttempt, guidance, healthLabel, selectedWorkflow, workflowPermission, workflowSource } from "./workflow-source";

const health = { gaps: 0, more: false, succeededAt: "2026-01-01T00:00:00Z" };
const a = "a".repeat(64), b = "b".repeat(64);
const repositories = [{ id: "42", scope: a, name: "tools/app" }, { id: "43", scope: b, name: "tools/web" }];
const entries = repositories.map(r => ({ health, source: { id: workflowSource, scope: r.scope, resource: r.name,
	permission: workflowPermission, discoverWorkflows: true, examples: [{ id: "982/2", fields: { workflowId: { text: "1" } } }] } }));
const id = "9007199254740993";
function page(index: number, name: string) {
	const r = repositories[index];
	return { health, repositoryId: r.id, repository: r.name, workflows: [{ name, path: name + ".yml", id, scope: r.scope + "." + id }] };
}

it("keeps a late result out of another repository and rechecks the same ID after a rename", async () => {
	let resolve!: (data: ReturnType<typeof page>) => void;
	const late = new Promise<ReturnType<typeof page>>(done => { resolve = done; });
	let name = "Build";
	const read = vi.fn(async (request: DiscoveryRequest) => request.kind === "repositories" ? { health, repositories }
		: request.scope === a ? late : page(1, name));
	const owner = {};
	const { result, rerender } = renderHook((repository: string) =>
		useWorkflowPicker("host", entries, { connection: a, repository }, repository + "." + id, read, owner), { initialProps: a });
	await waitFor(() => expect(read).toHaveBeenCalledTimes(2));
	rerender(b);
	await waitFor(() => expect(result.current.selected?.label).toBe("Build · Build.yml"));
	await act(async () => resolve(page(0, "Stale")));
	expect(result.current.workflows.choices).toHaveLength(1);
	expect(result.current.selected?.value).toBe(b + "." + id);
	name = "Package";
	act(() => result.current.refresh());
	expect(result.current.selected).toBeUndefined();
	await waitFor(() => expect(result.current.selected?.label).toBe("Package · Package.yml"));
	expect(workflowLabel(owner, b + "." + id)).toBe("Package · Package.yml");
	expect(workflowLabel({}, b + "." + id)).toBeUndefined();
	const sample = selectedWorkflow(entries, b + "." + id)?.source.examples[0];
	expect(sample?.fields.workflowId.text).toBe(id);
	expect(entries[1].source.examples[0].fields.workflowId.text).toBe("1");
});

it("requires a connection and follows empty pages without accepting an inaccessible or replaced workflow", async () => {
	let mode = "empty";
	const read = vi.fn(async (request: DiscoveryRequest) => {
		if (request.kind === "repositories") return request.page === 1 ? { health, nextPage: 2 } : { health, repositories };
		if (mode === "empty") return { ...page(0, "Build"), workflows: [] };
		if (mode === "revoked") return { ...page(0, "Build"), health: { ...health, failure: "access_revoked" } };
		return { ...page(0, "Build"), repositoryId: "99" };
	});
	const { result, rerender } = renderHook((connected: boolean) =>
		useWorkflowPicker("host", connected ? entries : [], { connection: a, repository: a }, a + "." + id, read), { initialProps: false });
	expect(read).not.toHaveBeenCalled();
	rerender(true);
	for (mode of ["empty", "revoked", "replaced"]) {
		if (mode !== "empty") act(() => result.current.refresh());
		await waitFor(() => expect(result.current.repositories.more).toBeDefined());
		act(() => result.current.repositories.more!());
		await waitFor(() => expect(result.current.repository?.id).toBe("42"));
		await waitFor(() => expect(result.current.workflows.loading).toBe(false));
		expect(result.current.selected).toBeUndefined();
		if (mode === "revoked") expect(result.current.workflows.error).toContain("reconnect GitHub");
		if (mode === "replaced") expect(result.current.workflows.error).toContain("Discovery failed");
	}
	expect(guidance({ ...health, failure: "rate_limited" })).toContain("retry automatically");
});

it("only presents a canonical GitHub attempt reference from the matching frozen receipt", () => {
	const run = { id: "one", automationId: "build", revision: 2, source: "retry" };
	const link = "https://github.com/tools/app/actions/runs/982/attempts/2";
	const event = { source: workflowSource, scope: a + "." + id, id: "982/2", fields: {
		workflowId: { text: id }, runId: { text: "982" }, attempt: { integer: 2 }, runLink: { text: link }, conclusion: { text: "failure" },
	} };
	const brief = JSON.stringify({ trigger: { ...run, runId: run.id, event } });
	expect(frozenAttempt(run, brief)).toContain("Run 982 · Attempt 2\nfailure\n" + link);
	expect(frozenAttempt({ ...run, revision: 3 }, brief)).toBeUndefined();
	for (const text of [link + "?token=1", link.replace("github.com", "github.com.evil"), link.slice(0, -1) + "3", link.replace("app", "..")]) {
		expect(attemptReference({ ...event, fields: { ...event.fields, runLink: { text } } })).toBeUndefined();
	}
});

it("waits for the first poll after resync even with a previous successful check", () => {
	const acknowledged = { ...health, gaps: 2, nextPollAt: null };
	expect(healthLabel({ ...acknowledged, resyncRequired: true })).toBe("Coverage gap");
	expect(healthLabel(acknowledged)).toBe("Awaiting a successful check");
	expect(healthLabel(acknowledged, "ao.task.completed")).toBe("Healthy");
	const polled = { ...acknowledged, nextPollAt: "2026-01-02T00:01:00Z" };
	expect(healthLabel({ ...polled, failure: "access_revoked" })).toBe("Reconnect GitHub");
	expect(healthLabel({ ...polled, succeededAt: "2026-01-02T00:00:00Z" })).toBe("Healthy");
});

it("only presents canonical links for openings with a matching kind, number and receipt", () => {
	const run = { id: "one", automationId: "triage", revision: 2, source: "event" };
	for (const pull of [false, true]) {
		const link = "https://github.com/tools/app/" + (pull ? "pull" : "issues") + "/42";
		const event = { id: "9007199254740993/opened", source: pull ? pullOpened : issueOpened, scope: a, fields: {
			number: { integer: 42 }, kind: { text: pull ? "pull_request" : "issue" }, action: { text: "opened" }, link: { text: link },
		} };
		const brief = JSON.stringify({ trigger: { ...run, runId: run.id, event } });
		expect(frozenAttempt(run, brief)).toContain(link);
		expect(frozenAttempt({ ...run, id: "wrong" }, brief)).toBeUndefined();
		for (const text of [link + "?token=1", link.replace("github.com", "github.com.evil"), link + "3", link.replace("app", ".."),
			link.replace(pull ? "pull" : "issues", pull ? "issues" : "pull")]) {
			expect(openingReference({ ...event, fields: { ...event.fields, link: { text } } })).toBeUndefined();
		}
	}
});
