package main

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestCClientNotice builds client/test_notice.c and runs it against a live server with a notice set, then sends it a
// second notice once it says it is ready.
func TestCClientNotice(t *testing.T) {
	cc := ""
	for _, name := range []string{"cc", "gcc", "clang"} {
		if p, err := exec.LookPath(name); err == nil {
			cc = p
			break
		}
	}
	if cc == "" {
		t.Skip("no C compiler on PATH; client/test_notice.c not run")
	}
	exe := filepath.Join(t.TempDir(), "test_notice")
	args := []string{"-std=gnu11", "-Wall", "-Wextra", "-Werror", "-I../client", "../client/psnr.c", "../client/test_notice.c", "-o", exe}
	if runtime.GOOS == "windows" {
		args = append(args, "-lws2_32")
	}
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("build notice client: %v\n%s", err, out)
	}

	s, addr := startTCPUDP(t)
	if _, err := s.sendNotice(restartText, 300, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(addr)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, port)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		out.WriteString(lines.Text() + "\n")
		if lines.Text() == "ready" {
			if n, err := s.sendNotice("live", 0, time.Now()); err != nil || n != 1 {
				t.Errorf("live notice sent to %d players: %v", n, err)
			}
		}
	}
	err = cmd.Wait()
	if err != nil || !strings.Contains(out.String(), "notice test passed") {
		t.Fatalf("test_notice: %v\n%s%s", err, out.String(), stderr.String())
	}
}
