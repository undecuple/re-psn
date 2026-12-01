package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestCClientCallDeadline checks that psnr_call's reply wait starts after the request has been sent, as client/psnr.h says.
// The fixture links wrappers over send, poll and clock_gettime: each send advances a fake clock by 400 ms, so a deadline taken
// before the send would already have passed; with a 200 ms budget a reply that arrives later (late) must still be returned, and
// a reply that never comes (silent) must be reported only after the whole budget has run after the send.
func TestCClientCallDeadline(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("call-deadline fixture uses GNU linker wrappers")
	}
	cc := ""
	for _, name := range []string{"cc", "gcc", "clang"} {
		if p, err := exec.LookPath(name); err == nil {
			cc = p
			break
		}
	}
	if cc == "" {
		t.Skip("no C compiler on PATH; client/test_call_deadline.c not run")
	}
	exe := filepath.Join(t.TempDir(), "test_call_deadline")
	args := []string{"-std=gnu11", "-Wall", "-Wextra", "-Werror", "-I../client", "../client/test_call_deadline.c",
		"-Wl,--wrap=send,--wrap=poll,--wrap=clock_gettime", "-o", exe}
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("build call-deadline client: %v\n%s", err, out)
	}
	for _, mode := range []string{"late", "silent"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if out, err := exec.CommandContext(ctx, exe, mode).CombinedOutput(); err != nil {
				t.Fatalf("call-deadline client: %v\n%s", err, out)
			} else {
				t.Logf("%s", out)
			}
		})
	}
}
