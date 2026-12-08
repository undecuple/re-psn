package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// guideBlocks returns the fenced blocks of docs/sdk-guide.md by language, in order, each as its lines joined with newlines.
func guideBlocks(t *testing.T) (c []string) {
	t.Helper()
	data, err := os.ReadFile("../docs/sdk-guide.md")
	if err != nil {
		t.Fatal(err)
	}
	var cur []string
	var lang string
	open := false
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case !open && strings.HasPrefix(line, "```"):
			open, lang, cur = true, strings.TrimSpace(line[3:]), nil
		case open && strings.HasPrefix(line, "```"):
			open = false
			if lang == "c" {
				c = append(c, strings.Join(cur, "\n"))
			}
		case open:
			cur = append(cur, line)
		}
	}
	return c
}

// TestGuideExamplesMatchTheGuideAndBuild keeps the whole programs of the SDK guide in client/examples/guide: each file must be
// the guide's block text (psnr_util.h is the guide's parts 1 to 12 in order, a blank line between them, then #endif), each must
// compile with warnings on, the decoder test must run, and first.c must run against a live server. Skips without a C compiler.
// The same directory holds adapter.c, the example of docs/runtime-adapter.md, which that page links instead of quoting: it is
// built with -pthread and run against the same server (not on Windows, where it would need pthreads).
func TestGuideExamplesMatchTheGuideAndBuild(t *testing.T) {
	cc := ""
	for _, name := range []string{"cc", "gcc", "clang"} {
		if p, err := exec.LookPath(name); err == nil {
			cc = p
			break
		}
	}
	if cc == "" {
		t.Skip("no C compiler on PATH; the guide examples were not built")
	}
	blocks := guideBlocks(t)
	find := func(marker string) string {
		t.Helper()
		for _, b := range blocks {
			if strings.HasPrefix(b, marker) {
				return b
			}
		}
		t.Fatalf("the guide has no C block starting %q", marker)
		return ""
	}
	var header []string
	for _, b := range blocks {
		if strings.HasPrefix(b, "/* psnr_util.h, part ") {
			header = append(header, b)
		}
	}
	if len(header) != 12 {
		t.Fatalf("the guide has %d psnr_util.h parts, want 12", len(header))
	}
	want := map[string]string{
		"psnr_util.h":  strings.Join(header, "\n\n") + "\n\n#endif\n",
		"first.c":      find("/* first.c") + "\n",
		"lobby.c":      find("/* lobby.c */") + "\n",
		"join_async.c": find("/* join_async.c") + "\n",
		"follow.c":     find("/* follow.c */") + "\n",
		"scores.c":     find("/* scores.c */") + "\n",
		"unit_test.c":  find("/* unit: unit_test */") + "\n",
	}
	dir := "../client/examples/guide"
	// Programs that a page links instead of quoting, with the page that must link them.
	linked := map[string]string{"adapter.c": "../docs/runtime-adapter.md"}
	for name, page := range linked {
		text, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), "client/examples/guide/"+name) {
			t.Errorf("%s does not link client/examples/guide/%s", page, name)
		}
	}
	for name, text := range want {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		// A Windows checkout may turn line feeds into CR LF in the files and in the guide alike: compare without the CRs.
		if strings.ReplaceAll(string(got), "\r", "") != strings.ReplaceAll(text, "\r", "") {
			t.Errorf("client/examples/guide/%s differs from the guide's text: copy the guide's block into it", name)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if _, ok := want[e.Name()]; !ok && linked[e.Name()] == "" {
			t.Errorf("client/examples/guide/%s is not one of the guide's programs", e.Name())
		}
	}

	out := t.TempDir()
	// The guide builds the client library once as an object (gnu11, it uses POSIX names) and compiles each program against it.
	lib := filepath.Join(out, "psnr.o")
	if b, err := exec.Command(cc, "-std=gnu11", "-Wall", "-Wextra", "-c", "../client/psnr.c", "-o", lib).CombinedOutput(); err != nil {
		t.Fatalf("build psnr.o: %v\n%s", err, b)
	}
	build := func(prog, std string, extra ...string) string {
		t.Helper()
		exe := filepath.Join(out, prog)
		args := append([]string{"-std=" + std, "-Wall", "-Wextra", "-pedantic"}, extra...)
		args = append(args, "-I../client", "-I"+dir, filepath.Join(dir, prog+".c"), lib, "-o", exe)
		if runtime.GOOS == "windows" {
			args = append(args, "-lws2_32")
		}
		if b, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", prog, err, b)
		}
		return exe
	}
	first := build("first", "c11")
	adapter := ""
	// The four programs that include psnr_util.h call nanosleep, which MinGW does not declare, so on Windows only the two programs
	// without it are built; the guide's text is POSIX there.
	if runtime.GOOS != "windows" {
		for _, prog := range []string{"lobby", "join_async", "follow", "scores"} {
			build(prog, "gnu11")
		}
		adapter = build("adapter", "gnu11", "-pthread")
	}
	unit := build("unit_test", "gnu11")

	if b, err := exec.Command(unit).CombinedOutput(); err != nil || !strings.Contains(string(b), "decoder ok") {
		t.Fatalf("unit_test: %v\n%s", err, b)
	}
	_, addr := startTCPUDP(t)
	_, port, _ := net.SplitHostPort(addr)
	cmd := exec.Command(first, "127.0.0.1", port, "alice")
	done := make(chan struct{})
	var b []byte
	go func() { b, err = cmd.CombinedOutput(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		cmd.Process.Kill()
		<-done
		t.Fatalf("first exceeded its deadline\n%s", b)
	}
	if err != nil {
		t.Fatalf("first: %v\n%s", err, b)
	}
	for _, s := range []string{"user_id=", "public_ip=127.0.0.1", "caps=0x", "room(s) in total"} {
		if !strings.Contains(string(b), s) {
			t.Errorf("first printed no %q:\n%s", s, b)
		}
	}
	if adapter == "" {
		return
	}

	// The adapter: five adapters, each with its own worker thread (three connect), with every event delivered on the main thread.
	// It gets what the desktop app's Play sets: a title ID, and a room that does not exist, which it must pass over quietly.
	cmd = exec.Command(adapter)
	cmd.Env = append(os.Environ(), "PSNR_SERVER=127.0.0.1:"+port, "PSNR_TITLE=NPWR00001_00", "PSNR_ROOM=4294967295")
	done = make(chan struct{})
	go func() { b, err = cmd.CombinedOutput(); close(done) }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		cmd.Process.Kill()
		<-done
		t.Fatalf("adapter exceeded its deadline\n%s", b)
	}
	if err != nil {
		t.Fatalf("adapter: %v\n%s", err, b)
	}
	for _, s := range []string{"connected", "PSNR_ROOM 4294967295: game error 2, staying in the lobby", "created room", "joined as member 2", "message: hello", "score rank 1",
		"missing room: game error 2", "disconnected (reason 1)", "connect failed as expected",
		"queued call at shutdown: game error 12", "adapter ok"} {
		if !strings.Contains(string(b), s) {
			t.Errorf("adapter printed no %q:\n%s", s, b)
		}
	}
}
