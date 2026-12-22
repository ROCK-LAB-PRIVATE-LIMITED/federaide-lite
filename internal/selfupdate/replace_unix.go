//go:build !windows

package selfupdate

import "os"

func retireBinary(dest string) error {
	return os.Remove(dest)
}
