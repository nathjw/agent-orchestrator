package preview

import (
	"path"
	"strings"
)

const artifactEntryPrefix = "__ao_artifacts__"

// ArtifactEntryPath encodes an artifact-relative path as a stored preview
// entry.
func ArtifactEntryPath(rel string) (string, bool) {
	clean, ok := CleanWorkspacePath(rel)
	if !ok {
		return "", false
	}
	return path.Join(artifactEntryPrefix, clean), true
}

// ArtifactEntryRelative decodes an artifact-relative path from a stored preview
// entry.
func ArtifactEntryRelative(raw string) (string, bool) {
	clean, ok := CleanWorkspacePath(raw)
	if !ok || clean == artifactEntryPrefix {
		return "", false
	}
	prefix := artifactEntryPrefix + "/"
	if !strings.HasPrefix(clean, prefix) {
		return "", false
	}
	return strings.TrimPrefix(clean, prefix), true
}
