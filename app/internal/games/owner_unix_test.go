//go:build unix

package games

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileOwnerIsTheAppUser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "game")
	os.WriteFile(path, []byte("x"), 0o755)
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if uid, ok := fileOwner(fi); !ok || uid != os.Getuid() {
		t.Fatalf("owner %d %v, want %d", uid, ok, os.Getuid())
	}
	if _, ok := fileOwner(fakeInfo{}); ok {
		t.Fatal("a file with no details reported an owner")
	}
}
