package modelcatalog

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// openCodeManagedConfigDirs lists the system directories OpenCode reads
// managed (administrator) config from. Managed config outranks every user
// layer. A package variable so tests can point it at a temp dir.
var openCodeManagedConfigDirs = func() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Library/Application Support/opencode"}
	case "windows":
		if programData := strings.TrimSpace(os.Getenv("ProgramData")); programData != "" {
			return []string{filepath.Join(programData, "opencode")}
		}
		return nil
	default:
		return []string{"/etc/opencode"}
	}
}

// OpenCode searches the launch worktree and all its ancestors. Those files
// may override global settings, so only consider layers above project config.
func resolveOpenCodeModel(env map[string]string) string {
	dirs := openCodeManagedConfigDirs()
	for i := len(dirs) - 1; i >= 0; i-- {
		if model, found := managedModel(dirs[i]); found {
			return model
		}
	}
	return strings.TrimSpace(parseJSONCModelKey([]byte(envValue(env, "OPENCODE_CONFIG_CONTENT"))))
}

// Managed config outranks inline config. If sibling files disagree, the
// merge order is uncertain and no default can be inferred.
func managedModel(dir string) (string, bool) {
	var selected string
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		raw, err := readModelConfig(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		model := strings.TrimSpace(parseJSONCModelKey(raw))
		if model == "" {
			continue
		}
		if selected != "" && !strings.EqualFold(selected, model) {
			return "", true
		}
		selected = model
	}
	return selected, selected != ""
}
