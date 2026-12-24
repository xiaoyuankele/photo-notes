package editing

import (
	"syscall"

	"golang.org/x/sys/unix"
)

func pcProcess(pid int) (int64, bool) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err == nil && info != nil {
		return info.Proc.P_starttime.Nano(), info.Proc.P_pid == int32(pid)
	}
	return 0, syscall.Kill(pid, 0) != syscall.ESRCH
}
