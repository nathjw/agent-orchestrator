import { supportsFile } from "./schedule-file";
export type Conversation = { continueConversation?: boolean; compactAfterSuccess?: boolean };
type Support = Conversation & { continuationUnavailable?: string; compactionUnavailable?: string };
type Selection = Conversation & { savedFile?: string | null; accountId?: string; harness?: string; model?: string; projectId?: string | null };
type Ref = { providerTurnId?: string; runId: string; turnCount: number; sessionId: string; turnId: string; model: string; driver: string; accountId: string };
export type ConversationManifest = {
	status: string; generation: number; conversationInput?: Ref; conversationOutput?: Ref;
	compaction?: { status: string; recovered?: boolean };
};
type Definition = Selection & { checkpointName?: string; checkpoint?: ConversationManifest; checkpointGeneration?: number };
type Run = { id: string; status: string; stage?: string; checkpoint?: ConversationManifest };

export function conversationPolicy(draft: Conversation, saved?: Conversation) {
	return {
		continueConversation: draft.continueConversation ?? !!saved?.continueConversation,
		compactAfterSuccess: draft.compactAfterSuccess ?? !!saved?.compactAfterSuccess,
	};
}

// Omit unsupported options for fresh runs, and preserve explicit false on PATCH.
export function conversationChanges(next: Conversation, saved?: Conversation) {
	return {
		...(!!next.continueConversation !== !!saved?.continueConversation && { continueConversation: !!next.continueConversation }),
		...(!!next.compactAfterSuccess !== !!saved?.compactAfterSuccess && { compactAfterSuccess: !!next.compactAfterSuccess }),
	};
}

export function conversationSupport(agent?: Support) {
	return {
		continuation: agent?.continueConversation === true ? undefined :
			agent?.continuationUnavailable || "Continuation is unavailable for this agent. New conversations are still available.",
		compaction: agent?.compactAfterSuccess === true ? undefined :
			agent?.compactionUnavailable || "Compaction is unavailable. Leave it off to continue without compacting.",
	};
}

export const incompatible = "Choose a compatible agent, login and model or explicitly clear run context. AO won’t switch to a new conversation automatically.";
export const memoryHistory = "Turning off Use memories stops loading AO memories into future runs. It cannot erase earlier messages in this conversation.";
export const compactHelp = "Summarize after successful work. Earlier details may be lost. Turning this off cannot restore them.";

export type ConversationProblem = { message: string; advice?: string; canReset: boolean };

export function conversationError(code?: string, message?: string): ConversationProblem | undefined {
	switch (code) {
		case "CONTINUATION_UNAVAILABLE":
			return { message: message || "Continuation is unavailable.", canReset: false,
				advice: "Switch to a compatible agent or choose New conversation." };
		case "COMPACTION_UNAVAILABLE":
			return { message: message || "Compaction is unavailable.", canReset: false,
				advice: "Switch to a compatible agent or turn off Compact after each run." };
		case "CHECKPOINT_MISSING":
			return { message: message || "Retained state unavailable. Restore it or clear run context before continuing.", canReset: true };
		case "CONVERSATION_INCOMPATIBLE":
			return { message: message || incompatible, advice: message ? incompatible : undefined, canReset: true };
		default: return undefined;
	}
}

export function conversationProblem(agent: Support | undefined, next: Selection, saved?: Definition) {
	if (!next.continueConversation) return;
	const support = conversationSupport(agent);
	if (support.continuation) return conversationError("CONTINUATION_UNAVAILABLE", support.continuation);
	if (next.compactAfterSuccess && support.compaction) return conversationError("COMPACTION_UNAVAILABLE", support.compaction);
	if (!saved || saved.projectId !== next.projectId || !saved.continueConversation) return;
	// A missing manifest may only mean the named file failed to load. When
	// replacing that file, let the daemon verify the retained turn on its own.
	const replacingFile = saved.checkpointName && next.savedFile !== undefined && next.savedFile !== saved.checkpointName;
	if (saved.checkpoint?.status === "missing" && !replacingFile) return conversationError("CHECKPOINT_MISSING");
	if (saved.checkpoint?.conversationInput && (["harness", "accountId", "model"] as const)
		.some(key => (next[key] || "") !== (saved[key] || ""))) return conversationError("CONVERSATION_INCOMPATIBLE");
	return undefined;
}

export function conversationIssue(agent: Support | undefined, next: Selection, saved?: Definition) {
	return conversationProblem(agent, next, saved)?.message;
}

export function conversationLabel(row: Conversation) {
	return row.continueConversation ? "Continue conversation · Compact after each run " + (row.compactAfterSuccess ? "on" : "off") : "New conversation";
}

export function cleanRun(row: Conversation & { useMemories?: boolean; checkpointName?: string }) {
	if (!row.continueConversation && !row.useMemories && !row.checkpointName)
		return "Clean start · No prior conversation, AO memories or saved file will be loaded.";
	return undefined;
}

// Only a matching successful output can establish how this checkpoint was
// saved. Today's compaction preference says nothing about the previous run.
export function conversationSource<T extends Run>(ref: Ref, run?: T) {
	const output = run?.checkpoint?.conversationOutput;
	return run?.status === "completed" && run.id === ref.runId && run.checkpoint?.status === "saved" &&
		output?.runId === ref.runId && output.providerTurnId === ref.providerTurnId && output.sessionId === ref.sessionId && output.turnId === ref.turnId &&
		output.turnCount === ref.turnCount && output.model === ref.model && output.driver === ref.driver && output.accountId === ref.accountId
		? run : undefined;
}

export function nextConversation(row: Definition, source?: Run, reset = false) {
	if (!row.continueConversation) return;
	const m = row.checkpoint;
	const ref = m?.conversationInput;
	const generation = row.checkpointGeneration ?? 0;
	if (reset) return "First run · Starts without earlier messages.";
	if (!m || !Number.isSafeInteger(generation) || generation < 0 || m.generation !== generation || !["empty", "ready"].includes(m.status))
		return "Conversation checkpoint unavailable. Refresh or review run context.";
	if (!ref) return "First run · No previous conversation.";
	if (m.status !== "ready" || typeof ref.runId !== "string" || !ref.runId || !Number.isSafeInteger(ref.turnCount) || ref.turnCount < 1)
		return "Conversation checkpoint unavailable.";
	const receipt = conversationSource(ref, source);
	const status = receipt?.checkpoint?.compaction?.status;
	const state = !receipt || status && status !== "compacted" ? "Conversation checkpoint · Compaction status unavailable" : status === "compacted"
		? "Compacted conversation" : "Intact conversation";
	const model = typeof ref.model === "string" && ref.model ? " · " + ref.model : "";
	return `${state} · Run ${ref.runId} · ${ref.turnCount} turn${ref.turnCount === 1 ? "" : "s"} · Generation ${generation}${model}`;
}

export function compactionResult(run: Run) {
	const m = run.checkpoint;
	const op = m?.compaction;
	if (run.status === "running" && (run.stage === "compacting" || op?.status === "compacting"))
		return "Compacting conversation · Work finished. The next run waits for the checkpoint save.";
	if (op?.status === "compacted")
		return "Conversation compacted" + (op.recovered ? " · Completion verified after recovery" : "") +
			(run.status === "completed" && m?.status === "saved" ? " · Checkpoint saved." : " · This result has not been saved.");
	if (op?.status === "failed" && run.stage === "checkpoint-compaction")
		return "Compaction failed. The previous checkpoint was preserved.";
	return undefined;
}

export function supportsContext(c?: { checkpointMaxBytes?: number; agents?: Support[] }) {
	return supportsFile(c) || Array.isArray(c?.agents) && c.agents.some(a => a?.continueConversation === true);
}
