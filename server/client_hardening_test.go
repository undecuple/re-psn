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

// TestCClientHardening builds client/test_hardening.c, which checks with fake wall and monotonic clocks and a child
// process as the server that the automatic heartbeat follows the monotonic clock, that replies to psnr_send refresh
// the round trip and old samples stop being reported, that psnr_connect_error is per thread, that every function taking
// a client accepts NULL, that the room, room-list and ranking decoders refuse another message type, and that
// psnr_connect_timeout's budget bounds the HELLO write.
func TestCClientHardening(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("hardening fixture uses GNU linker wrappers")
	}
	cc := ""
	for _, name := range []string{"cc", "gcc", "clang"} {
		if p, err := exec.LookPath(name); err == nil {
			cc = p
			break
		}
	}
	if cc == "" {
		t.Skip("no C compiler on PATH; client/test_hardening.c not run")
	}
	exe := filepath.Join(t.TempDir(), "test_hardening")
	args := []string{"-std=gnu11", "-Wall", "-Wextra", "-Werror", "-pthread", "-I../client", "../client/test_hardening.c",
		"-Wl,--wrap=send,--wrap=time,--wrap=clock_gettime", "-o", exe}
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("build hardening client: %v\n%s", err, out)
	}
	for _, mode := range []string{"heartbeat", "rtt", "threads", "nulls", "types", "hello-budget"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, exe, mode).CombinedOutput()
			if err != nil || !strings.Contains(string(out), mode+": passed") {
				t.Fatalf("hardening client %s: %v\n%s", mode, err, out)
			}
			t.Logf("%s", out)
		})
	}
}
