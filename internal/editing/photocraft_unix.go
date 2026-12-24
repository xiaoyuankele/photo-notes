//go:build !windows && !darwin

package editing

import "syscall"

func pcProcess(pid int) (int64, bool) { return 0, syscall.Kill(pid, 0) != syscall.ESRCH }
