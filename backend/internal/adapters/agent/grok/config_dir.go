package grok

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// NativeSessionConfigDir resolves the provider state root used by a launch.
func (*Plugin) NativeSessionConfigDir(ctx context.Context, env map[string]string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	lookup := func(key string) string {
		if v, ok := env[key]; ok {
			return v
		}
		return os.Getenv(key)
	}
	if root := strings.TrimSpace(lookup("GROK_HOME")); root != "" {
		return root, nil
	}
	home := lookup("HOME")
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(home, ".grok"), nil
}
