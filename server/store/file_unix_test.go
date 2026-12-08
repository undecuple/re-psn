//go:build unix

package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A score file or folder that group or others can write is refused: another
// user could put scores in it. Read access is allowed.
func TestFilePermissionsRefused(t *testing.T) {
	for _, mode := range []os.FileMode{0o620, 0o602, 0o666} {
		p := scorePath(t)
		os.WriteFile(p, []byte(`{"version":1,"boards":[]}`), 0o600)
		os.Chmod(p, mode)
		if _, err := openFile(p, nil, nil); err == nil || !strings.Contains(err.Error(), "can be written by group or others") {
			t.Errorf("file mode %v: %v", mode, err)
		}
	}
	for _, mode := range []os.FileMode{0o720, 0o702, 0o777, 0o1777} {
		dir := t.TempDir()
		os.Chmod(dir, mode)
		p := filepath.Join(dir, "scores.json")
		if _, err := openFile(p, nil, nil); err == nil || !strings.Contains(err.Error(), "folder") || !strings.Contains(err.Error(), "group or others") {
			t.Errorf("folder mode %v: %v", mode, err)
		}
		if _, err := os.Stat(p); err == nil {
			t.Errorf("folder mode %v: the file was created", mode)
		}
	}
	// readable by others is fine (scores are public on the status page); the save makes it 0600 again
	p := scorePath(t)
	os.WriteFile(p, []byte(`{"version":1,"boards":[]}`), 0o600)
	os.Chmod(p, 0o644)
	f, err := openFile(p, nil, nil)
	if err != nil {
		t.Fatalf("mode 0644: %v", err)
	}
	f.mu.Lock()
	f.changes++ // as a Put would
	f.mu.Unlock()
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("after a save the mode is %v, want 0600", fi.Mode().Perm())
	}
}

// A file that cannot be read stops the start with a clear message.
func TestFileUnreadableRefused(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	p := scorePath(t)
	os.WriteFile(p, []byte(`{"version":1,"boards":[]}`), 0o000)
	if _, err := openFile(p, nil, nil); err == nil || !strings.Contains(err.Error(), p) {
		t.Fatalf("got %v", err)
	}
}

// A symbolic link at the score path is refused, whether its target exists or
// not: the first save would rename a regular file over the link and the
// target would silently stop being updated.
func TestFileSymlinkRefused(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.json")
	os.WriteFile(target, []byte(`{"version":1,"boards":[]}`), 0o600)
	for _, tc := range []struct{ name, target string }{
		{"existing target", target},
		{"missing target", filepath.Join(dir, "missing.json")},
	} {
		link := filepath.Join(dir, "scores-"+strings.ReplaceAll(tc.name, " ", "-")+".json")
		if err := os.Symlink(tc.target, link); err != nil {
			t.Fatal(err)
		}
		f, err := openFile(link, nil, nil)
		if err == nil {
			f.mu.Lock()
			f.changes++
			f.mu.Unlock()
			f.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "symbolic link") || !strings.Contains(err.Error(), link) {
			t.Errorf("%s: got %v", tc.name, err)
		}
		if fi, lerr := os.Lstat(link); lerr != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s: the link was replaced (%v)", tc.name, lerr)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("the missing target was created")
	}
}
