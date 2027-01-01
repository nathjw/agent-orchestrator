//go:build unix

package sessionartifacts

import (
	"os"
	"syscall"
)

func ownedCheckpoint(_ *os.File, info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink == 1 && int(st.Uid) == os.Geteuid()
}
