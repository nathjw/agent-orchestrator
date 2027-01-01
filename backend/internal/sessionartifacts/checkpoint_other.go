//go:build !unix && !windows

package sessionartifacts

import "os"

func ownedCheckpoint(*os.File, os.FileInfo) bool { return false }
