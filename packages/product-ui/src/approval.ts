export type ApprovalMode = "default" | "accept-edits" | "auto" | "bypass-permissions";

/** AO's generic approval modes, used by harnesses without a native vocabulary. */
const APPROVAL_COPY: Record<ApprovalMode, { label: string; description: string }> = {
	default: { label: "Use agent permissions", description: "Follows the agent's own permission settings" },
	"accept-edits": { label: "Accept edits", description: "File edits apply without asking" },
	auto: { label: "Auto-approve", description: "Approves routine actions and asks about risky ones" },
	"bypass-permissions": { label: "Bypass permissions", description: "Never asks before acting" },
};

const DSH_APPROVAL_COPY: typeof APPROVAL_COPY = {
	default: { label: "Use agent permissions", description: "Preserves DSH's native sandbox and approval settings" },
	"accept-edits": { label: "Accept edits", description: "Allows workspace writes; approves file edits and asks about other approval requests" },
	auto: { label: "Auto-approve", description: "Allows workspace writes and automatically approves native permission requests" },
	"bypass-permissions": { label: "Bypass permissions", description: "Disables DSH filesystem confinement and automatically approves native permission requests" },
};

export const approvalOrder: ApprovalMode[] = [
	"default",
	"accept-edits",
	"auto",
	"bypass-permissions",
];

// Intersect this ceiling with the host's unattended offer. In particular,
// DeepSeek Auto needs a provider guarantee that it cannot ask a person.
export function unattendedPolicy(harness: string, mode: ApprovalMode) {
	return harness === "codex" && mode === "default" ||
		harness === "deepseek-harness" && (mode === "auto" || mode === "bypass-permissions") ||
		harness === "claude-code" && mode === "bypass-permissions";
}

// Codex has three distinct permission profiles. Its default is already full
// access in AO's isolated worktree posture, so expose it as that rather than a
// fourth, ambiguous "default" option.
const CODEX_APPROVAL_COPY: Record<ApprovalMode, { label: string; description: string }> = {
	default: { label: "Full access", description: "Edits files and runs commands without asking" },
	"accept-edits": { label: "Ask for approval", description: "Asks before edits and commands that need it" },
	auto: { label: "Approve for me", description: "Only asks about actions detected as potentially unsafe" },
	"bypass-permissions": { label: "Bypass permissions", description: "Never asks before acting" },
};

const OPENCODE_APPROVAL_COPY: typeof APPROVAL_COPY = {
	...APPROVAL_COPY,
	auto: { label: "Auto-approve", description: "Approves every request that offers Allow once, including commands" },
};

export function approvalCopyFor(harness?: string) {
	if (harness === "opencode-v2") return OPENCODE_APPROVAL_COPY;
	return harness === "codex" ? CODEX_APPROVAL_COPY : harness === "deepseek-harness" ? DSH_APPROVAL_COPY : APPROVAL_COPY;
}

export function permissionLook(harness: string | undefined, mode: ApprovalMode): ApprovalMode {
	if (harness !== "codex") return mode;
	return mode === "default" ? "bypass-permissions" : mode === "accept-edits" ? "default" : mode;
}
