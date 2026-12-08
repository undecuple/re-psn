package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestCClientEnv builds client/test_env.c, which checks the helpers that read
// what the desktop app gives a game on Play (PSNR_SERVER, PSNR_TITLE and
// PSNR_ROOM): valid, edge, invalid, empty and unset values. It needs no server.
func TestCClientEnv(t *testing.T) {
	cc := ""
	for _, name := range []string{"cc", "gcc", "clang"} {
		if p, err := exec.LookPath(name); err == nil {
			cc = p
			break
		}
	}
	if cc == "" {
		t.Skip("no C compiler on PATH; client/test_env.c not run")
	}
	exe := filepath.Join(t.TempDir(), "test_env")
	args := []string{"-std=gnu11", "-Wall", "-Wextra", "-Werror", "-I../client", "../client/psnr.c", "../client/test_env.c", "-o", exe}
	if runtime.GOOS == "windows" {
		args = append(args, "-lws2_32")
	}
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("build environment helpers test: %v\n%s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "environment helpers passed") {
		t.Fatalf("environment helpers test: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
