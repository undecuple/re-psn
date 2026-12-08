//go:build unix && !linux

package games

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
)

// fileIdentity names the file itself: its device and inode. (Release builds are for Linux and Windows, which add the
// change time; the field that holds it is named differently on other Unix systems.)
func fileIdentity(_ string, fi fs.FileInfo) (string, error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("no file details")
	}
	return fmt.Sprintf("dev %d ino %d", st.Dev, st.Ino), nil
}
