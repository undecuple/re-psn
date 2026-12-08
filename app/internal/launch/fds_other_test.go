//go:build !linux

package launch

import "errors"

// openFDs is for Linux only; the test that uses it skips without /proc/self/fd.
func openFDs() ([]string, error) { return nil, errors.New("no /proc/self/fd") }
