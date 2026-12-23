//go:build !windows

package editing

import "os/exec"

func hidePhotoCraftCLI(*exec.Cmd) {}
