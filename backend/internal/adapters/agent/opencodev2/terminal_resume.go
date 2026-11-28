package opencodev2

// SupportsExactTerminalResume declares exact-conversation terminal restore.
// Restore selects the captured native conversation and preserves session options.
func (*Plugin) SupportsExactTerminalResume() bool { return true }
