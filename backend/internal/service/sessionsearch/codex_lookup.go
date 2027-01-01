package sessionsearch

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A rollout filename normally ends in a thread UUID. Older sessions can
// have a non-UUID identifier and may have text after the identifier.
var codexThreadID = regexp.MustCompile("(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}")

type codexTranscriptPath struct {
	root, path string
}

type codexTranscriptIndex struct {
	paths []codexTranscriptPath
	byID  map[string][]codexTranscriptPath
}

func (roots TranscriptRoots) indexCodexTranscripts() (*codexTranscriptIndex, error) {
	index := &codexTranscriptIndex{byID: make(map[string][]codexTranscriptPath)}
	for _, root := range []string{roots.CodexSessions, roots.CodexArchived} {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		paths, err := filepath.Glob(filepath.Join(root, "*", "*", "*", "*.jsonl"))
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			index.paths = append(index.paths, codexTranscriptPath{root, path})
		}
	}
	// Preserve the first usable match in lexical order across both roots.
	slices.SortFunc(index.paths, func(a, b codexTranscriptPath) int {
		return strings.Compare(a.path, b.path)
	})
	for _, candidate := range index.paths {
		for _, id := range codexThreadID.FindAllString(filepath.Base(candidate.path), -1) {
			index.byID[id] = append(index.byID[id], candidate)
		}
	}
	return index, nil
}

func (s *nativePlanner) locateCodexTranscript(nativeID string) (string, error) {
	if nativeID == "" {
		return "", nil
	}
	index, err := s.codexFiles()
	if err != nil {
		return "", err
	}
	candidates := index.paths
	if len(nativeID) == 36 && codexThreadID.MatchString(nativeID) {
		candidates = index.byID[nativeID]
	}
	for _, candidate := range candidates {
		if !strings.Contains(strings.TrimSuffix(filepath.Base(candidate.path), ".jsonl"), nativeID) {
			continue
		}
		// The index only records names. Recheck containment and file type
		// at use time, including when a path was replaced since enumeration.
		if safe, ok := withinRoot(candidate.root, candidate.path); ok && regularFile(safe) {
			return safe, nil
		}
	}
	return "", nil
}
