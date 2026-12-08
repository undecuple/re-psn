package main

import (
	"bytes"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
)

func restoreStartupHooks(t *testing.T) {
	t.Helper()
	tty, tui, desktop, ui := isTerminal, startTUI, launchDesktop, startUI
	t.Cleanup(func() { isTerminal, startTUI, launchDesktop, startUI = tty, tui, desktop, ui })
	launchDesktop = func() error { return errors.New("run in a terminal") }
	startUI = func([]string, io.Writer, io.Writer) int { return 2 }
}
func TestRun(t *testing.T) {
	restoreStartupHooks(t)
	isTerminal = func() bool { return false }
	startTUI = func(io.Writer) int { t.Fatal("CLI unexpectedly opened TUI"); return 0 }
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	ln.Close()
	for _, c := range []struct {
		args []string
		code int
		out  string
	}{
		{[]string{"version"}, 0, "re-psn-app " + version + "\n"}, {nil, 2, ""}, {[]string{"--no-tui"}, 2, ""}, {[]string{"unknown"}, 2, ""}, {[]string{"check"}, 2, ""}, {[]string{"check", "-timeout", "2s", closed}, 1, "FAIL dial " + closed},
	} {
		var out, errs bytes.Buffer
		if code := run(c.args, &out, &errs); code != c.code || !strings.HasPrefix(out.String(), c.out) {
			t.Fatalf("run%q code%d stdout%q stderr%q", c.args, code, out.String(), errs.String())
		}
	}
}
func TestExplicitTUIRequiresTerminal(t *testing.T) {
	restoreStartupHooks(t)
	calls := 0
	startTUI = func(io.Writer) int { calls++; return 0 }
	for _, tty := range []bool{false, true} {
		isTerminal = func() bool { return tty }
		var out, errs bytes.Buffer
		code := run([]string{"tui"}, &out, &errs)
		if tty && (code != 0 || calls != 1) || !tty && (code != 2 || calls != 0 || !strings.Contains(errs.String(), "not a terminal")) {
			t.Fatalf("explicit TUI tty%t code%d calls%d %s", tty, code, calls, errs.String())
		}
	}
}
func TestRunDesktopStartup(t *testing.T) {
	restoreStartupHooks(t)
	startTUI = func(io.Writer) int { t.Fatal("desktop default opened terminal"); return 0 }
	launchDesktop = func() error { t.Fatal("desktop default relaunched a terminal"); return nil }
	for _, tty := range []bool{false, true} {
		isTerminal = func() bool { return tty }
		for _, args := range [][]string{nil, {"--"}, {"ui"}} {
			calls := 0
			startUI = func(got []string, _ io.Writer, _ io.Writer) int {
				calls++
				if len(got) != 0 {
					t.Fatal(got)
				}
				return 0
			}
			if run(args, io.Discard, io.Discard) != 0 || calls != 1 {
				t.Fatalf("GUI default did not run once tty%t args%q", tty, args)
			}
		}
	}
	startUI = func([]string, io.Writer, io.Writer) int { t.Fatal("noninteractive command opened UI"); return 0 }
	for _, args := range [][]string{{"version"}, {"--help"}, {"--no-tui"}, {"unknown"}, {"check"}} {
		run(args, io.Discard, io.Discard)
	}
}
func TestOpenURLPassesOnlyACheckedAddLink(t *testing.T) {
	restoreStartupHooks(t)
	var got [][]string
	startUI = func(args []string, _ io.Writer, _ io.Writer) int { got = append(got, args); return 0 }
	want := []string{"--add-link", "re-psn://add?server=play.example.org&port=36100&name=Friends"}
	for _, args := range [][]string{
		{"open-url", "re-psn://add?server=Play.Example.org&name=Friends"},
		{"re-psn://add?server=play.example.org&port=36100&name=Friends"},
		{"RE-PSN://add?name=Friends&server=play.example.org."},
	} {
		got = nil
		if code := run(args, io.Discard, io.Discard); code != 0 || len(got) != 1 || strings.Join(got[0], " ") != strings.Join(want, " ") {
			t.Fatalf("run%q code%d startUI%q", args, code, got)
		}
	}
	// Wrong use of the command line opens nothing.
	for _, args := range [][]string{
		{"open-url"},
		{"open-url", "re-psn://add?server=play.example.org", "--browser"},
		{"re-psn://add?server=play.example.org", "--browser"},
	} {
		got = nil
		var errs bytes.Buffer
		if code := run(args, io.Discard, &errs); code != 2 || got != nil || errs.Len() == 0 {
			t.Fatalf("run%q code%d startUI%q stderr%q", args, code, got, errs.String())
		}
	}
	// A refused link opens the app with only the refused note: the link's text is not passed on.
	for _, args := range [][]string{
		{"open-url", "https://play.example.org/"},
		{"open-url", "re-psn://join?server=play.example.org"},
		{"re-psn://connect?server=play.example.org"},
		{"re-psn://add?server=play.example.org&port=0"},
		{"re-psn://add?server=play.example.org/../x"},
	} {
		got = nil
		var errs bytes.Buffer
		if code := run(args, io.Discard, &errs); code != 2 || len(got) != 1 || strings.Join(got[0], " ") != "--link-refused" || errs.Len() == 0 {
			t.Fatalf("run%q code%d startUI%q stderr%q", args, code, got, errs.String())
		}
	}
	var errs bytes.Buffer
	run([]string{"re-psn://settings?server=play.example.org"}, io.Discard, &errs)
	if !strings.Contains(errs.String(), "ignored") || !strings.Contains(errs.String(), "only add") {
		t.Fatalf("unknown action message %q", errs.String())
	}
}

func TestOpenURLPassesOnlyACheckedJoinLink(t *testing.T) {
	restoreStartupHooks(t)
	var got [][]string
	startUI = func(args []string, _ io.Writer, _ io.Writer) int { got = append(got, args); return 0 }
	want := []string{"--join-link", "re-psn://join?server=play.example.org%3A36100&title=NPWR00860_00&room=7"}
	for _, args := range [][]string{
		{"open-url", "re-psn://join?server=play.example.org&title=npwr00860_00&room=7"},
		{"re-psn://join?server=Play.Example.org:36100&title=NPWR00860_00&room=7"},
		{"RE-PSN://JOIN?room=7&title=NPWR00860_00&server=play.example.org."},
	} {
		got = nil
		if code := run(args, io.Discard, io.Discard); code != 0 || len(got) != 1 || strings.Join(got[0], " ") != strings.Join(want, " ") {
			t.Fatalf("run%q code%d startUI%q", args, code, got)
		}
	}
	// A refused join link opens the app with only the refused note, like a refused add link; its text is not passed on.
	for _, args := range [][]string{
		{"re-psn://join?server=play.example.org&title=T"},
		{"re-psn://join?server=play.example.org&title=T&room=0"},
		{"re-psn://join?server=play.example.org&title=T&room=1&exec=x"},
		{"re-psn://join?server=play.example.org:0&title=T&room=1"},
		{"open-url", "re-psn://join?server=play.example.org&title=%3Cb%3E&room=1"},
	} {
		got = nil
		var errs bytes.Buffer
		if code := run(args, io.Discard, &errs); code != 2 || len(got) != 1 || strings.Join(got[0], " ") != "--link-refused" || !strings.Contains(errs.String(), "ignored") {
			t.Fatalf("run%q code%d startUI%q stderr%q", args, code, got, errs.String())
		}
	}
	// Wrong use of the command line opens nothing.
	got = nil
	var errs bytes.Buffer
	if code := run([]string{"open-url", "re-psn://join?server=play.example.org&title=T&room=1", "--browser"}, io.Discard, &errs); code != 2 || got != nil || errs.Len() == 0 {
		t.Fatalf("open-url with an extra argument code%d startUI%q", code, got)
	}
}
