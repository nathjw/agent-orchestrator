package workflow

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/github"
)

var unifiedHunk = regexp.MustCompile(`^@@ -[0-9]+(,[0-9]+)? \+([0-9]+)(,([0-9]+))? @@`)

// Only the new-file range of a unified hunk can anchor a RIGHT comment.
// A missing position keeps its requested location in the finding body.
func reviewComments(diff []byte, required []RequiredComment) []github.WorkflowComment {
	comments := make([]github.WorkflowComment, len(required))
	byFile := make(map[string][]int)
	for i, c := range required {
		comments[i] = github.WorkflowComment{Path: c.File, Body: ":robot: " + c.Body, Subject: "file"}
		if c.Line > 0 {
			byFile[c.File] = append(byFile[c.File], i)
		}
	}
	if len(byFile) == 0 {
		return comments
	}
	var indices []int
	header := false
	for line := range strings.SplitSeq(string(diff), "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			header, indices = true, nil
		case header && strings.HasPrefix(line, "+++ "):
			// Git quotes unusual path bytes and appends a tab to paths
			// containing spaces. Never parse added source as a file header.
			header = false
			path := strings.TrimSuffix(line[4:], "\t")
			if strings.HasPrefix(path, `"`) {
				path, _ = strconv.Unquote(path)
			}
			if name, ok := strings.CutPrefix(path, "b/"); ok {
				indices = byFile[name]
			}
		case len(indices) > 0 && strings.HasPrefix(line, "@@ "):
			m := unifiedHunk.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			start, err := strconv.Atoi(m[2])
			if err != nil || start < 1 {
				continue
			}
			count := 1
			if m[4] != "" {
				count, err = strconv.Atoi(m[4])
				if err != nil {
					continue
				}
			}
			for _, i := range indices {
				n := required[i].Line
				if n >= start && n-start < count {
					comments[i].Subject = ""
					comments[i].Line = n
					comments[i].Side = "RIGHT"
				}
			}
		}
	}
	return comments
}
