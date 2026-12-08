//go:build !windows

package launch

import (
	"os/exec"
	"syscall"
)

// detach starts the program in its own session, apart from the app's terminal and its signals.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
