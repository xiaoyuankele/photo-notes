package editing

import (
	"os/exec"
	"syscall"
)

func hidePhotoCraftCLI(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
