package claudecode

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LocalOAuthTokenPath is where AO's Claude login menu saves the setup-token the
// user signed in with. Written by the login menu; read here at launch.
func LocalOAuthTokenPath(dataDir string) string {
	return filepath.Join(dataDir, "harnesses", "claude-code", "setup-token")
}

func readLocalOAuthToken(dataDir string) string {
	data, err := os.ReadFile(LocalOAuthTokenPath(dataDir))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// SaveLocalOAuthToken writes the setup-token readable by the owner only. It
// replaces the file by rename, so a launch reading it concurrently sees the old
// token or the new one, never a truncated one.
func SaveLocalOAuthToken(dataDir string, token []byte) (err error) {
	path := LocalOAuthTokenPath(dataDir)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create Claude credential directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".setup-token-*")
	if err != nil {
		return fmt.Errorf("save Claude setup token: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("protect Claude setup token: %w", err)
	}
	if _, err := tmp.Write(token); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save Claude setup token: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("save Claude setup token: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("save Claude setup token: %w", err)
	}
	return nil
}

// RemoveLocalOAuthToken forgets the setup-token chosen in the login menu. AO's
// other Claude sign-in methods call it so the most recent login is the one
// sessions use.
func RemoveLocalOAuthToken(dataDir string) error {
	if err := os.Remove(LocalOAuthTokenPath(dataDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove saved Claude setup token: %w", err)
	}
	return nil
}

// AugmentRuntimeEnv signs local sessions in with a setup-token AO saved,
// injected as CLAUDE_CODE_OAUTH_TOKEN. The token chosen in AO's login menu
// applies even when Claude Code also has its own login; signing in through
// another menu option removes it again.
//
// Provider keys AO holds back from Claude Code are not this adapter's to
// decide: the session manager applies them to launches, and callers pass
// them to probes through ports.WithAuthEnvironment.
func (p *Plugin) AugmentRuntimeEnv(env map[string]string, dataDir string) {
	p.augmentCredential(env, dataDir)
}

// augmentCredential adds the setup-token credential. It is inert unless AO
// saved a token: no token on disk -> immediate return.
func (p *Plugin) augmentCredential(env map[string]string, dataDir string) {
	// An account launch signs in through its own config folder only.
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(env[claudeConfigDirEnv]) != "" {
		return
	}
	// A credential set explicitly for this launch (project environment) is
	// more specific than the machine-wide login.
	for _, name := range claudeCredentialEnv {
		if strings.TrimSpace(env[name]) != "" {
			return
		}
	}
	if token := readLocalOAuthToken(dataDir); token != "" {
		env["CLAUDE_CODE_OAUTH_TOKEN"] = token
	}
}

// RuntimeCredentialEnv is base plus the setup-token AugmentRuntimeEnv gives a
// session with that environment, or nil when both are empty.
func (p *Plugin) RuntimeCredentialEnv(dataDir string, base map[string]string) map[string]string {
	env := make(map[string]string, len(base)+1)
	for name, value := range base {
		env[name] = value
	}
	p.AugmentRuntimeEnv(env, dataDir)
	if len(env) == 0 {
		return nil
	}
	return env
}
