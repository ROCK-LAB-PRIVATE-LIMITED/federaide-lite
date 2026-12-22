package selfupdate

import (
	"os"
	"path/filepath"
)

// Move the running image off PATH even when Windows defers deletion.
func retireBinary(dest string) error {
	backupDir, err := os.MkdirTemp(filepath.Dir(dest), ".fedlite-previous-*")
	if err != nil {
		return err
	}
	defer os.Remove(backupDir) // Only remove an empty directory.
	old := filepath.Join(backupDir, filepath.Base(dest))
	if err := os.Rename(dest, old); err != nil {
		return err
	}
	// Windows may keep the old image locked until the running process exits.
	_ = os.Remove(old)
	return nil
}
