package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/undecuple/re-psn/app/internal/client"
)

var serverBuild struct {
	once              sync.Once
	path, dir, output string
	err               error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if serverBuild.dir != "" {
		_ = os.RemoveAll(serverBuild.dir)
	}
	os.Exit(code)
}

// Every required lifecycle test uses the actual standalone server. A build
// failure is a failure, never an optional-tool skip or a successful mock host.
func realServer(t *testing.T) string {
	t.Helper()
	serverBuild.once.Do(func() {
		serverBuild.dir, serverBuild.err = os.MkdirTemp("", "re-psn-host-test-build-")
		if serverBuild.err != nil {
			return
		}
		name := "re-psn"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		serverBuild.path = filepath.Join(serverBuild.dir, name)
		// Go test starts in the package source directory. Walk upward rather
		// than relying on runtime.Caller paths, which -trimpath can rewrite.
		root, err := os.Getwd()
		if err != nil {
			serverBuild.err = err
			return
		}
		for {
			_, serverErr := os.Stat(filepath.Join(root, "server", "main.go"))
			_, appErr := os.Stat(filepath.Join(root, "app", "go.mod"))
			if serverErr == nil && appErr == nil {
				break
			}
			parent := filepath.Dir(root)
			if parent == root {
				serverBuild.err = fmt.Errorf("cannot locate required server source")
				return
			}
			root = parent
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", serverBuild.path, "./server")
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		serverBuild.output = string(out)
		serverBuild.err = err
	})
	if serverBuild.err != nil {
		t.Fatalf("required real server build failed: %v\n%s", serverBuild.err, serverBuild.output)
	}
	return serverBuild.path
}

// freeGameAddress finds a loopback port that is free for both TCP and UDP. It alternates which protocol picks the port:
// Windows reserves port ranges per protocol (excluded port ranges), so a port the system hands out for TCP can keep
// landing in a range that is reserved for UDP, and the other way round.
func freeGameAddress(t *testing.T) string {
	t.Helper()
	var last error
	for attempt := 0; attempt < 64; attempt++ {
		var address string
		if attempt%2 == 0 {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			address = ln.Addr().String()
			udp, err := net.ListenPacket("udp4", address)
			ln.Close()
			if err != nil {
				last = err
				continue
			}
			udp.Close()
		} else {
			udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			address = udp.LocalAddr().String()
			ln, err := net.Listen("tcp4", address)
			udp.Close()
			if err != nil {
				last = err
				continue
			}
			ln.Close()
		}
		return address
	}
	t.Fatalf("could not reserve a free TCP/UDP game address in 64 tries; last error: %v", last)
	return ""
}

// errBindPorts is the error Start returns when the child server exits before it is ready, which is what it does when it
// cannot bind its game or status ports.
const errBindPorts = "server could not bind its game/status ports"

// startAttempts bounds the retries of a start whose child could not bind its ports. Between picking a port and the child
// binding it, another process can take it, or (on Windows) the port can sit in an excluded range; Start also picks its
// own status port the same way, so even a game address that was just released can meet a refused status port.
const startAttempts = 16

// startManager starts m on address, the same address on every try (a restart on the port the test just released). It
// retries only on the bind error, which a status port taken in the meantime causes; any other error fails at once.
func startManager(t *testing.T, m *Manager, address string, relay bool) {
	t.Helper()
	var last error
	for attempt := 0; attempt < startAttempts; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		last = m.Start(ctx, address, relay)
		cancel()
		if last == nil {
			return
		}
		if last.Error() != errBindPorts {
			t.Fatal(last)
		}
	}
	t.Fatalf("manager did not start on %s in %d tries; last error: %v", address, startAttempts, last)
}

// startManagerFresh starts m on a fresh free game address and returns it, picking a new address after each bind error.
func startManagerFresh(t *testing.T, m *Manager, relay bool) string {
	t.Helper()
	var last error
	for attempt := 0; attempt < startAttempts; attempt++ {
		address := freeGameAddress(t)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		last = m.Start(ctx, address, relay)
		cancel()
		if last == nil {
			return address
		}
		if last.Error() != errBindPorts {
			t.Fatal(last)
		}
	}
	t.Fatalf("manager did not start on a fresh address in %d tries; last error: %v", startAttempts, last)
	return ""
}
func hello(t *testing.T, address string) client.HelloAck {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := client.Dial(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ack, err := c.Hello(ctx, client.Hello{CommID: "SYNTHETIC", OnlineID: "host_fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SearchRooms(ctx, 0, 10); err != nil {
		t.Fatal(err)
	}
	return ack
}
func requireReleased(t *testing.T, address string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second) // a killed child's sockets can take a few seconds to free on Windows
	a, err := net.ResolveUDPAddr("udp4", address)
	if err != nil {
		t.Fatal(err)
	}
	for {
		c, err := net.DialTimeout("tcp4", address, 100*time.Millisecond)
		if err == nil {
			c.Close()
		} else if udp, e := net.ListenUDP("udp4", a); e == nil {
			udp.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("owned TCP/UDP listeners survived stop")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func statusRequest(t *testing.T, origin, token string) (int, []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/stats", nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	res, err := (&http.Client{Transport: transport, Timeout: time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, b
}

func TestManagerRealLifecycleAuthenticatedStatusAndRestart(t *testing.T) {
	binary := realServer(t)
	// A managed host must not inherit unrelated server controls or a shared token.
	t.Setenv("RE_PSN_ADDR", "192.0.2.1:1")
	t.Setenv("RE_PSN_RELAY", "true")
	t.Setenv("PSNR_HTTP", "192.0.2.1:1")
	t.Setenv("RE_PSN_HTTP_TOKEN", "synthetic-inherited-token")
	t.Setenv("RE_PSN_ADMIN", "192.0.2.1:1")
	t.Setenv("RE_PSN_REPLACE", "true")
	m := New(binary)
	defer m.Close()
	if v := m.View(); !v.Available || v.Running {
		t.Fatal(v)
	}
	before := time.Now().UnixMilli()
	address := startManagerFresh(t, m, false)
	v := m.View()
	if !v.Running || v.Address != address || v.StartedAt < before {
		t.Fatal("false readiness", v)
	}
	origin, tokenPath := m.StatusSource()
	if !strings.HasPrefix(origin, "http://127.0.0.1:") || tokenPath == "" {
		t.Fatal("missing private status source")
	}
	token, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != 64 || string(token) == "synthetic-inherited-token" {
		t.Fatal("status token not fresh")
	}
	if st, err := os.Stat(tokenPath); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0) {
		t.Fatal("status token permissions", err)
	}
	if code, _ := statusRequest(t, origin, ""); code != 401 {
		t.Fatal("status did not require private credential", code)
	}
	if code, _ := statusRequest(t, origin, "wrong-synthetic-token"); code != 401 {
		t.Fatal("wrong token admitted", code)
	}
	code, body := statusRequest(t, origin, string(token))
	var stats struct {
		Version string `json:"version"`
		Relay   bool   `json:"relay"`
	}
	if code != 200 || json.Unmarshal(body, &stats) != nil || stats.Version == "" || stats.Relay {
		t.Fatal("authenticated source/overrides failed", code)
	}
	if hello(t, address).Relay() {
		t.Fatal("inherited relay option escaped sanitization")
	}
	// Stop waits up to 3 s for the child to exit, then kills it; a loaded Windows runner needs room beyond that, so a slow stop is
	// not a failure and only a real hang is.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if m.View().Running {
		t.Fatal("stop left running state")
	}
	if a, b := m.StatusSource(); a != "" || b != "" {
		t.Fatal("stopped source remained exposed")
	}
	if _, err := os.Stat(tokenPath); !os.IsNotExist(err) {
		t.Fatal("private token survived stop", err)
	}
	requireReleased(t, address)
	startManager(t, m, address, true)
	if !hello(t, address).Relay() {
		t.Fatal("explicit relay restart not applied")
	}
	_, newPath := m.StatusSource()
	fresh, err := os.ReadFile(newPath)
	if err != nil || bytes.Equal(fresh, token) {
		t.Fatal("restart reused status authority", err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	requireReleased(t, address)
	if err := m.Start(ctx, address, false); err == nil {
		t.Fatal("closed manager started a new process")
	}
}

func TestManagerStopsOnlyItsOwnedServer(t *testing.T) {
	binary := realServer(t)
	owned, other := New(binary), New(binary)
	defer owned.Close()
	defer other.Close()
	one := startManagerFresh(t, owned, false)
	two := startManagerFresh(t, other, false)
	hello(t, one)
	hello(t, two)
	if err := owned.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	requireReleased(t, one)
	if !other.View().Running {
		t.Fatal("another manager's host was stopped")
	}
	hello(t, two)
}

func TestManagerOccupiedPortsFailWithoutReplacingOwners(t *testing.T) {
	binary := realServer(t)
	t.Run("TCP", func(t *testing.T) {
		original := New(binary)
		defer original.Close()
		address := startManagerFresh(t, original, false)
		m := New(binary)
		defer m.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := m.Start(ctx, address, false); err == nil || m.View().Running {
			t.Fatal("occupied TCP port reported ready")
		}
		if !original.View().Running {
			t.Fatal("same-name server was replaced")
		}
		hello(t, address)
	})
	t.Run("UDP", func(t *testing.T) {
		// The test's own UDP owner binds a port picked earlier, so it can meet the same refusal; it takes a fresh one.
		var address string
		var a *net.UDPAddr
		var listener *net.UDPConn
		var last error
		for attempt := 0; attempt < startAttempts && listener == nil; attempt++ {
			address = freeGameAddress(t)
			var err error
			if a, err = net.ResolveUDPAddr("udp4", address); err != nil {
				t.Fatal(err)
			}
			listener, last = net.ListenUDP("udp4", a)
		}
		if listener == nil {
			t.Fatalf("could not hold a UDP port in %d tries; last error: %v", startAttempts, last)
		}
		defer listener.Close()
		m := New(binary)
		defer m.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := m.Start(ctx, address, false); err == nil || m.View().Running {
			t.Fatal("occupied UDP port reported ready")
		}
		sender, err := net.DialUDP("udp4", nil, a)
		if err != nil {
			t.Fatal(err)
		}
		defer sender.Close()
		if _, err := sender.Write([]byte("synthetic-owner")); err != nil {
			t.Fatal(err)
		}
		listener.SetReadDeadline(time.Now().Add(time.Second))
		var b [64]byte
		n, _, err := listener.ReadFromUDP(b[:])
		if err != nil || string(b[:n]) != "synthetic-owner" {
			t.Fatal("existing UDP owner was disturbed", err)
		}
		if c, err := net.DialTimeout("tcp4", address, 100*time.Millisecond); err == nil {
			c.Close()
			t.Fatal("failed child left game TCP listening")
		}
	})
}

func TestManagerUnexpectedExitIsNotAnIntentionalStop(t *testing.T) {
	source := realServer(t)
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	name := "synthetic-server-copy"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	copyPath := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(copyPath, data, 0700); err != nil {
		t.Fatal(err)
	}
	m := New(copyPath)
	defer m.Close()
	address := startManagerFresh(t, m, false)
	_, tokenPath := m.StatusSource()
	m.mu.Lock()
	process, done := m.cmd.Process, m.done
	m.mu.Unlock()
	if err := process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("unexpected exit was not observed")
	}
	view := m.View()
	if view.Running || !strings.Contains(strings.ToLower(view.Message), "exited") || strings.Contains(strings.ToLower(view.Message), "stopped") {
		t.Fatal("crash mislabeled", view)
	}
	if a, b := m.StatusSource(); a != "" || b != "" {
		t.Fatal("crashed source still published")
	}
	if _, err := os.Stat(tokenPath); !os.IsNotExist(err) {
		t.Fatal("crash did not clean private state", err)
	}
	requireReleased(t, address)
	startManager(t, m, address, false)
	hello(t, address)
}

func TestManagerParentDeathClosesLinuxChild(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux parent-death signal control; Windows ownership is exercised by the lifecycle tests")
	}
	if os.Getenv("RE_PSN_HOST_TEST_PARENT_HELPER") == "1" {
		// Only this owned helper reuses the binary built by the parent test.
		binary := os.Getenv("RE_PSN_HOST_TEST_SERVER")
		if binary == "" {
			t.Fatal("parent helper has no owned server binary")
		}
		m := New(binary)
		startManager(t, m, os.Getenv("RE_PSN_HOST_TEST_ADDRESS"), false)
		_, tokenPath := m.StatusSource()
		// Write beside the ready file and rename it into place, so the test never reads a file that exists but is
		// still empty or half written.
		ready := os.Getenv("RE_PSN_HOST_TEST_READY")
		if err := os.WriteFile(ready+".tmp", []byte(tokenPath), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(ready+".tmp", ready); err != nil {
			t.Fatal(err)
		}
		select {}
	}
	binary := realServer(t)
	address := freeGameAddress(t)
	ready := filepath.Join(t.TempDir(), "ready")
	cmd := exec.Command(os.Args[0], "-test.run=^TestManagerParentDeathClosesLinuxChild$")
	cmd.Env = append(os.Environ(), "RE_PSN_HOST_TEST_PARENT_HELPER=1", "RE_PSN_HOST_TEST_SERVER="+binary, "RE_PSN_HOST_TEST_ADDRESS="+address, "RE_PSN_HOST_TEST_READY="+ready)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() { waitErr = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	})
	deadline := time.Now().Add(8 * time.Second)
	var tokenPath []byte
	for {
		var err error
		tokenPath, err = os.ReadFile(ready)
		if err == nil {
			break
		}
		select {
		case <-done:
			t.Fatalf("helper exited before readiness: %v\n%s", waitErr, output.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("parent helper did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	privateDir := filepath.Dir(string(tokenPath))
	if !strings.HasPrefix(filepath.Base(privateDir), "re-psn-host-") {
		t.Fatal("unexpected helper state location")
	}
	t.Cleanup(func() { _ = os.RemoveAll(privateDir) })
	hello(t, address)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("helper did not die")
	}
	requireReleased(t, address)
}
