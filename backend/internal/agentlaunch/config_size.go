package agentlaunch

import "fmt"

// ValidateConfigEnv includes the key, separator and terminating NUL in the
// Linux 4-KiB-page MAX_ARG_STRLEN limit. Check serialized JSON, not source text:
// escaping and repeated agent definitions can multiply a prompt's byte count.
func ValidateConfigEnv(key, content string) error {
	const maxEntryBytes = 128 * 1024
	if len(key)+1+len(content)+1 > maxEntryBytes {
		return fmt.Errorf("%s exceeds the 128 KiB launch transport limit after encoding (%d bytes); shorten MEMORY.md or standing instructions", key, len(key)+1+len(content)+1)
	}
	return nil
}
