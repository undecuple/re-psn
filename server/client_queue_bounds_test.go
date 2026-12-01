package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestCClientQueueBounds checks the receive-side bounds of client/psnr.c. A child process plays a server that floods pushes:
// one psnr_poll must read only about PSNR_PUMP_MAX_BYTES, and a client that does not drain its queue must be marked dead with
// PSNR_DEAD_QUEUE_FULL at PSNR_MAX_QUEUED_MSGS messages or PSNR_MAX_QUEUED_BYTES bytes, with the queued messages still readable.
func TestCClientQueueBounds(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("queue-bounds fixture uses GNU linker wrappers and fork")
	}
	cc := ""
	for _, name := range []string{"cc", "gcc", "clang"} {
		if p, err := exec.LookPath(name); err == nil {
			cc = p
			break
		}
	}
	if cc == "" {
		t.Skip("no C compiler on PATH; client/test_queue_bounds.c not run")
	}
	exe := filepath.Join(t.TempDir(), "test_queue_bounds")
	args := []string{"-std=gnu11", "-Wall", "-Wextra", "-Werror", "-I../client", "../client/test_queue_bounds.c",
		"-Wl,--wrap=recv", "-o", exe}
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("build queue-bounds client: %v\n%s", err, out)
	}
	for _, mode := range []string{"pump", "msgs", "bytes"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if out, err := exec.CommandContext(ctx, exe, mode).CombinedOutput(); err != nil {
				t.Fatalf("queue-bounds client: %v\n%s", err, out)
			} else {
				t.Logf("%s", out)
			}
		})
	}
}
