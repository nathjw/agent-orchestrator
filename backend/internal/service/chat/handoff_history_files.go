package chat

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// handoffHistoryFileLimit caps how many of one agent's files the note names.
const handoffHistoryFileLimit = 3

// handoffHistoryFiles points the next agent at Kimi's history when AO has
// no recorded answer from it in this session.
func (s *Service) handoffHistoryFiles(record domain.SessionRecord, turns []domain.HandoffTurn) []domain.HandoffHistoryFile {
	workspace := strings.TrimSpace(record.Metadata.WorkspacePath)
	if workspace == "" {
		return nil
	}
	asked := false
	for _, turn := range turns {
		if turn.Harness != domain.HarnessKimi {
			continue
		}
		if strings.TrimSpace(turn.AgentResponse) != "" {
			return nil
		}
		asked = true
	}
	var files []domain.HandoffHistoryFile
	for _, path := range kimiSessionWires(filepath.Join(s.dataDir, "kimi"), workspace) {
		// A chat untouched since the session began belongs to another session.
		if info, err := os.Stat(path); err != nil || info.ModTime().Before(record.CreatedAt) {
			continue
		}
		files = append(files, domain.HandoffHistoryFile{
			Harness: domain.HarnessKimi, Path: path, RequestsOnly: asked,
			Read: "JSON lines: the messages are the `agent.message.appended` lines, with `message.message.role` user or assistant.",
		})
	}
	return files
}

// kimiSessionWires reads Kimi Code's session index, which maps each working
// directory to its session folders and marks deleted sessions.
func kimiSessionWires(kimiHome, workspace string) []string {
	index, err := os.Open(filepath.Join(kimiHome, "session_index.jsonl")) //nolint:gosec // AO's own Kimi home.
	if err != nil {
		return nil
	}
	defer func() { _ = index.Close() }()
	dirs := map[string]string{}
	var order []string
	scanner := bufio.NewScanner(index)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		var entry struct {
			SessionID  string `json:"sessionId"`
			SessionDir string `json:"sessionDir"`
			WorkDir    string `json:"workDir"`
			Deleted    bool   `json:"deleted"`
		}
		if json.Unmarshal(scanner.Bytes(), &entry) != nil || entry.SessionID == "" {
			continue
		}
		if entry.Deleted {
			delete(dirs, entry.SessionID)
		} else if filepath.Clean(entry.WorkDir) == filepath.Clean(workspace) && entry.SessionDir != "" {
			dirs[entry.SessionID] = entry.SessionDir
			order = append(order, entry.SessionID)
		}
	}
	var paths []string
	for index := len(order) - 1; index >= 0 && len(paths) < handoffHistoryFileLimit; index-- {
		dir, ok := dirs[order[index]]
		delete(dirs, order[index])
		if wire := filepath.Join(dir, "agents", "main", "wire.jsonl"); ok && regularFile(wire) {
			paths = append(paths, wire)
		}
	}
	return paths
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
