package games

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
)

// fileIdentity names the file itself: its device, inode and change time (which any write or chmod moves, and which no
// ordinary call can set back).
func fileIdentity(_ string, fi fs.FileInfo) (string, error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("no file details")
	}
	return fmt.Sprintf("dev %d ino %d ctime %d.%09d", st.Dev, st.Ino, st.Ctim.Sec, st.Ctim.Nsec), nil
}
