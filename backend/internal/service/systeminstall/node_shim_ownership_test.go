package systeminstall

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestManagerOwnsBinaryTracesSymlinkIntoNPMPackage(t *testing.T) {
	root := t.TempDir()
	packageDir := filepath.Join(root, "node_modules", "@openai", "codex", "bin")
	if err := os.MkdirAll(packageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	actual := filepath.Join(packageDir, "codex.js")
	if err := os.WriteFile(actual, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "codex")
	if err := os.Symlink(actual, link); err != nil {
		t.Fatal(err)
	}
	lookup := managerOwnsBinary(commandRunnerFunc(func(_ context.Context, argv []string, stdout, _ io.Writer) error {
		if len(argv) != 3 || argv[0] != "npm" || argv[1] != "root" || argv[2] != "-g" {
			t.Fatalf("argv=%v", argv)
		}
		_, err := io.WriteString(stdout, filepath.Join(root, "node_modules")+"\n")
		return err
	}))
	owned, err := lookup(context.Background(), link, "npm", "@openai/codex", false)
	if err != nil || !owned {
		t.Fatalf("owned=%t err=%v", owned, err)
	}
	owned, err = lookup(context.Background(), actual, "npm", "@anthropic-ai/claude-code", false)
	if err != nil || owned {
		t.Fatalf("wrong package owned=%t err=%v", owned, err)
	}
}
