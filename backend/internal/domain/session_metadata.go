package domain

// MergeLaunchMetadata applies launch-owned facts to a current session without
// replacing independently maintained metadata.
func MergeLaunchMetadata(base, in SessionMetadata) SessionMetadata {
	if in.ImportSource != nil {
		source := *in.ImportSource
		base.ImportSource = &source
	}
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&base.Branch, in.Branch)
	set(&base.WorkspacePath, in.WorkspacePath)
	set(&base.WorkspaceRepoPath, in.WorkspaceRepoPath)
	set(&base.DiffBaseSHA, in.DiffBaseSHA)
	set(&base.DiffBaseRef, in.DiffBaseRef)
	set(&base.RuntimeHandleID, in.RuntimeHandleID)
	base.RuntimeLaunchID = in.RuntimeLaunchID
	set(&base.AgentSessionID, in.AgentSessionID)
	set(&base.AgentSessionIDLaunchID, in.AgentSessionIDLaunchID)
	set(&base.Prompt, in.Prompt)
	set(&base.LatestUserPrompt, in.LatestUserPrompt)
	if !in.LatestUserPromptAt.IsZero() {
		base.LatestUserPromptAt = in.LatestUserPromptAt
	}
	if !in.LatestAssistantUpdateAt.IsZero() {
		base.LatestAssistantUpdateAt = in.LatestAssistantUpdateAt
	}
	if !in.NativeIdentityObservedAt.IsZero() {
		base.NativeIdentityObservedAt = in.NativeIdentityObservedAt
	}
	set(&base.LatestAssistantUpdate, in.LatestAssistantUpdate)
	set(&base.NativeTranscriptPath, in.NativeTranscriptPath)
	set(&base.Model, in.Model)
	set(&base.Effort, in.Effort)
	set(&base.BrowserCapabilityVerifier, in.BrowserCapabilityVerifier)
	// The chat controller's resume handle. Without this a restart has no thread to
	// resume and the conversation is stranded — the provider still holds it, but
	// AO no longer knows its id.
	set(&base.ProviderConversationID, in.ProviderConversationID)
	// Assigned rather than set: a relaunch rotates the generation, and the whole
	// point is that the new value replaces the old one so events from the
	// controller this one superseded can be told apart.
	base.ControllerGeneration = in.ControllerGeneration
	return base
}
