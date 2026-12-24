//go:build !windows

package editing

import (
	"os/exec"
)

func hidePhotoCraftCLI(*exec.Cmd) {}
func allowPCFocus(int)            {}

// The session is created with mode 0600 in a 0700 configuration directory.
func pcProtect(b []byte) ([]byte, error)   { return b, nil }
func pcUnprotect(b []byte) ([]byte, error) { return b, nil }
