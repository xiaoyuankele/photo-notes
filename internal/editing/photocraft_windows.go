package editing

import (
	"errors"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func hidePhotoCraftCLI(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

func allowPCFocus(pid int) {
	if pid <= 0 || uint64(pid) >= 0xffffffff {
		return
	}
	user32 := windows.NewLazySystemDLL("user32.dll")
	user32.NewProc("AllowSetForegroundWindow").Call(uintptr(pid))
}

func pcProcess(pid int) (int64, bool) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer windows.CloseHandle(h)
	status, err := windows.WaitForSingleObject(h, 0)
	if err == nil && status == windows.WAIT_OBJECT_0 {
		return 0, false
	}
	var started, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &started, &exited, &kernel, &user) != nil {
		return 0, true
	}
	return started.Nanoseconds(), true
}

// DPAPI binds the persisted authentication key to this Windows user. Go's
// 0600 file creation alone doesn't override inherited Windows ACLs.
func pcProtect(b []byte) ([]byte, error)   { return pcSeal(b, true) }
func pcUnprotect(b []byte) ([]byte, error) { return pcSeal(b, false) }
func pcSeal(b []byte, encrypt bool) ([]byte, error) {
	if len(b) == 0 {
		return nil, errSession
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
