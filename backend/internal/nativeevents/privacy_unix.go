//go:build !windows

package nativeevents

import (
	"errors"
	"os"
)

func secureSpool(_ string, info os.FileInfo) error {
	if info.Mode().Perm()&0o077 != 0 {
		return errors.New("native event spool must be a private directory")
	}
	return nil
}

func privateReceipt(_ *os.File, info os.FileInfo) bool {
	return info.Mode().Perm()&0o077 == 0
}
