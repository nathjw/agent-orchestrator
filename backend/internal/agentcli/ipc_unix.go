//go:build !windows

package agentcli

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

func listenIPC(root string) (net.Listener, string, error) {
	path := filepath.Join(root, "api.sock")
	if len([]byte(path)) > 103 {
		return nil, "", fmt.Errorf("agent CLI socket path exceeds the Unix limit; use a shorter AO_DATA_DIR")
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, "", fmt.Errorf("agent CLI socket path is not a socket")
		}
		if conn, err := net.DialTimeout("unix", path, 100*time.Millisecond); err == nil {
			_ = conn.Close()
			return nil, "", fmt.Errorf("agent CLI socket is already in use")
		}
		if err := os.Remove(path); err != nil {
			return nil, "", err
		}
	} else if !os.IsNotExist(err) {
		return nil, "", err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, "", err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, "", err
	}
	return ln, path, nil
}

func dialIPC(ctx context.Context, address string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 300 * time.Millisecond}).DialContext(ctx, "unix", address)
}

func privateDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("not a private directory")
	}
	return nil
}
