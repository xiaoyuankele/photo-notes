//go:build !windows

package editing

import (
	"os"
	"syscall"
)

// CheckBackupFile rejects aliases to unrelated files, including originals.
func CheckBackupFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || stat.Nlink != 1 {
		return badPath
	}
	return nil
}
