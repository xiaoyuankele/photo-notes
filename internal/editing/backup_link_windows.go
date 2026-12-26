package editing

import (
	"os"

	"golang.org/x/sys/windows"
)

// CheckBackupFile rejects aliases to unrelated files, including originals.
// Inspect the open handle, not a second lookup by name.
func CheckBackupFile(f *os.File) error {
	var info windows.ByHandleFileInformation
	handle, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var queryErr error
	if err = handle.Control(func(fd uintptr) {
		queryErr = windows.GetFileInformationByHandle(windows.Handle(fd), &info)
	}); err != nil {
		return err
	}
	if queryErr != nil {
		return queryErr
	}
	if info.NumberOfLinks != 1 || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return badPath
	}
	return nil
}
