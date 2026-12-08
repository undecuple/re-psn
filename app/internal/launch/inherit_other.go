//go:build !linux

package launch

// closeInherited does nothing here: on Windows exec.Cmd passes the child only its standard handles, and the release
// builds for other systems are Linux only.
func closeInherited() {}
