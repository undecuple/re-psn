package main

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sp00nznet/psnr/server/store"
)

func recordOver(t *testing.T, c *tc, board uint32, score int64) uint32 {
	t.Helper()
	w := &writer{}
	w.u32(board)
	w.u8(0)
	w.u64(uint64(score))
	w.blob([]byte("gg"))
	rt, r := c.call(msgRecordScore, w.b)
	if rt != msgScoreRecorded {
		t.Fatalf("record: 0x%02X", rt)
	}
	return r.u32()
}

// rankingOver reads the top ten of a board as "name=score" lines.
func rankingOver(t *testing.T, c *tc, board uint32) []string {
	t.Helper()
	w := &writer{}
	w.u32(board)
	w.u32(1)
	w.u16(10)
	rt, r := c.call(msgGetRanking, w.b)
	if rt != msgRanking {
		t.Fatalf("ranking: 0x%02X", rt)
	}
	r.u32()
	n := r.u16()
	var out []string
	for range n {
		r.u32()
		name, score := r.str(16), int64(r.u64())
		r.blob()
		r.u64()
		out = append(out, name+"="+strconv.FormatInt(score, 10))
	}
	return out
}

// The file backend is picked by -db file:PATH, from the flag, the variable or
// a -db-file, and keeps the scores across a restart of the server.
func TestScoresSurviveRestart(t *testing.T) {
	clearDBEnv(t)
	p := filepath.Join(t.TempDir(), "scores.json")
	t.Setenv("RE_PSN_DB", "file:"+p)
	st, err := openStore(lookupSetting("db", "", false), lookupSetting("db-file", "", false))
	if err != nil {
		t.Fatal(err)
	}
	if st.Name() != "file" || st.(store.Persistent).Path() != p {
		t.Fatalf("backend %q", st.Name())
	}
	s, addr, _ := logged(t)
	s.scores = st
	a := dial(t, addr, "NPWR00002_00", "alice", 0)
	b := dial(t, addr, "NPWR00002_00", "bob", 0)
	recordOver(t, a, 1, 100)
	recordOver(t, b, 1, 200)
	if err := s.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// a new server on the same file, this time named by -db-file
	clearDBEnv(t)
	st2, err := openStore(lookupSetting("db", "", false), lookupSetting("db-file", writeFile(t, "file:"+p+"\n"), true))
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	s2, addr2, _ := logged(t)
	s2.scores = st2
	c := dial(t, addr2, "NPWR00002_00", "carol", 0)
	if got := strings.Join(rankingOver(t, c, 1), " "); got != "bob=200 alice=100" {
		t.Fatalf("after the restart: %s", got)
	}
	if snap := s2.snapshot(); len(snap.Boards) != 1 {
		t.Fatalf("status page boards: %+v", snap.Boards)
	}
}

func TestDBFileSettingErrors(t *testing.T) {
	clearDBEnv(t)
	_, err := openStore(lookupSetting("db", "file:relative.json", true), lookupSetting("db-file", "", false))
	if err == nil || !strings.Contains(err.Error(), "-db: file: needs an absolute path") {
		t.Fatalf("relative path: %v", err)
	}
	p := filepath.Join(t.TempDir(), "scores.json")
	os.WriteFile(p, []byte("{not json"), 0o600)
	t.Setenv("RE_PSN_DB", "file:"+p)
	_, err = openStore(lookupSetting("db", "", false), lookupSetting("db-file", "", false))
	if err == nil || !strings.Contains(err.Error(), "RE_PSN_DB: score file "+p+" is not usable") {
		t.Fatalf("corrupt file: %v", err)
	}
}

// TestScoresSavedOnStop runs the real server with the file backend, records a
// score and stops it with SIGTERM: the score is in the file before it exits,
// though the background save has not run yet.
func TestScoresSavedOnStop(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the server in a subprocess")
	}
	if runtime.GOOS == "windows" {
		t.Skip("stops the server with SIGTERM")
	}
	p := filepath.Join(t.TempDir(), "scores.json")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMainProcess$")
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "RE_PSN_") && !strings.HasPrefix(e, "PSNR_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "RE_PSN_TEST_MAIN=1", "RE_PSN_ADDR=127.0.0.1:0", "RE_PSN_DB=file:"+p)
	out, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout = cmd.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(out)
	addrRE := regexp.MustCompile(`msg=started .*clients=(127\.0\.0\.1:\d+)`)
	var log []string
	addr := ""
	for addr == "" && lines.Scan() {
		log = append(log, lines.Text())
		if m := addrRE.FindStringSubmatch(lines.Text()); m != nil {
			addr = m[1]
		}
	}
	if addr == "" {
		cmd.Process.Kill()
		t.Fatalf("server did not start:\n%s", strings.Join(log, "\n"))
	}
	if started := strings.Join(log, "\n"); !strings.Contains(started, `msg=storage backend=file path=`) || !strings.Contains(started, `boards=0 entries=0 save_every=30s`) {
		t.Errorf("no storage line naming the file:\n%s", strings.Join(log, "\n"))
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	a := helloConn(t, conn, "NPWR00002_00", "alice", 0)
	recordOver(t, a, 3, 4242)
	cmd.Process.Signal(syscall.SIGTERM)
	for lines.Scan() {
		log = append(log, lines.Text())
	}
	err = cmd.Wait()
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		t.Fatal(err)
	}
	if err != nil {
		t.Fatalf("exit: %v\n%s", err, strings.Join(log, "\n"))
	}
	if !strings.Contains(strings.Join(log, "\n"), `msg="scores saved"`) {
		t.Errorf("no saved line:\n%s", strings.Join(log, "\n"))
	}
	st, err := store.OpenFile(p)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, rows, err := st.Range(context.Background(), store.Key{Title: "NPWR00002_00", Board: 3}, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].OnlineID != "alice" || rows[0].Score != 4242 {
		t.Fatalf("file after the stop: %+v %v", rows, err)
	}
}
