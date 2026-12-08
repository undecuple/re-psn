package launch

import (
	"os"
	"strconv"
	"syscall"
)

// closeInherited marks every descriptor above 2 close-on-exec before a start. Descriptors the app opens itself already
// are; this also covers ones the app was given by whatever started it (a lock file, a terminal's helpers), so none of them
// reaches the game.
func closeInherited() {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return
	}
	for _, e := range entries {
		if fd, err := strconv.Atoi(e.Name()); err == nil && fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
}
