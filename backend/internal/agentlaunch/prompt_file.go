package agentlaunch

// promptFileScript appends a file's text as one flag value, then becomes the
// agent. tmux refuses launch commands over 16 KiB, and AO's standing
// instructions are often longer.
const promptFileScript = `flag=$1; text=$(cat "$2") || exit 1; shift 2; exec "$@" "$flag" "$text"`

// promptFileArgs is how many arguments come before the agent's own command.
const promptFileArgs = 6

// WithPromptFile wraps an agent command so a POSIX shell reads the prompt file
// at launch and passes its text as flag. LaunchBinary still finds the agent.
func WithPromptFile(argv []string, flag, file string) []string {
	return append([]string{"/bin/sh", "-c", promptFileScript, "ao-prompt-file", flag, file}, argv...)
}

func unwrapPromptFile(argv []string) []string {
	if len(argv) > promptFileArgs && argv[0] == "/bin/sh" && argv[2] == promptFileScript {
		return argv[promptFileArgs:]
	}
	return argv
}
