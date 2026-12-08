package launch

import (
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// openFDs lists /proc/self/fd with plain system calls, leaving out the descriptor used to read it and the cgroup cpu.max
// file the Go runtime itself opens at start (Go 1.25 and later read it to size GOMAXPROCS). Each descriptor above 2 is
// listed with where it leads.
func openFDs() ([]string, error) {
	dir, err := syscall.Open("/proc/self/fd", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(dir)
	var names []string
	buf := make([]byte, 8192)
	for {
		n, err := syscall.ReadDirent(dir, buf)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			break
		}
		_, _, names = syscall.ParseDirent(buf[:n], -1, names)
	}
	var fds []int
	for _, name := range names {
		if fd, err := strconv.Atoi(name); err == nil && fd != dir {
			fds = append(fds, fd)
		}
	}
	sort.Ints(fds)
	var out []string
	for _, fd := range fds {
		line := strconv.Itoa(fd)
		if fd > 2 {
			buf := make([]byte, 4096)
			if n, err := syscall.Readlink("/proc/self/fd/"+line, buf); err == nil {
				target := string(buf[:n])
				if strings.HasPrefix(target, "/sys/fs/cgroup/") && strings.HasSuffix(target, "/cpu.max") {
					continue
				}
				line += " " + target
			}
		}
		out = append(out, line)
	}
	return out, nil
}
