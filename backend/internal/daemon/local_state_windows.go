//go:build windows

package daemon

import "errors"

func prepareLocalStateDirectory(string) error {
	return errors.New("the private remote daemon currently supports Unix hosts")
}
