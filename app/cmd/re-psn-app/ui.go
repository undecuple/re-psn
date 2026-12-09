package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/undecuple/re-psn/app/internal/addlink"
	"github.com/undecuple/re-psn/app/internal/appinstance"
	"github.com/undecuple/re-psn/app/internal/config"
	"github.com/undecuple/re-psn/app/internal/desktop"
	"github.com/undecuple/re-psn/app/internal/host"
	"github.com/undecuple/re-psn/app/internal/webui"
)

var startUI = runUI

// uiStdin is what --exit-with-parent watches; tests replace it.
var uiStdin io.Reader = os.Stdin

// cancelWhenClosed calls cancel once r reports end of input or an error. A
// parent that owns the other end of the pipe closes it to ask for a clean stop,
// and the system closes it if that parent dies, so no signal is needed (Windows
// has none that stops a console-less process cleanly).
func cancelWhenClosed(r io.Reader, cancel func()) {
	go func() {
		_, _ = io.Copy(io.Discard, r)
		cancel()
	}()
}

// launchFileText is what --url-file holds: the one-use launch link on its own line and, with --window, the window key on
// a second line (empty when a running app from before window keys gave none).
func launchFileText(link string, window bool, key string) string {
	if !window {
		return link + "\n"
	}
	return link + "\n" + key + "\n"
}

func runUI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "per-user app settings file")
	profile := fs.String("profile-dir", "", "private local profile directory")
	binary := fs.String("server-binary", "", "trusted local server component (default beside app)")
	noOpen := fs.Bool("no-open", false, "serve without opening a browser; requires --url-file")
	exitWithParent := fs.Bool("exit-with-parent", false, "stop cleanly when standard input closes; for a window shell that owns this process")
	browser := fs.Bool("browser", false, "open a browser tab even when re-psn-window is installed beside this program")
	urlFile := fs.String("url-file", "", "new private file for the one-use launch link")
	window := fs.Bool("window", false, "for re-psn-window: also write a window key into --url-file; an app started this way takes actions only from a window holding a key")
	addLink := fs.String("add-link", "", "fill in the Add server form from a re-psn://add link; nothing is saved until you press Add server")
	joinLink := fs.String("join-link", "", "preselect a server, title ID and room on Play from a re-psn://join link; nothing is saved and the link's server is not contacted until you press a button")
	linkRefused := fs.Bool("link-refused", false, "open the app with a note that a re-psn:// link was refused")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return 2
	}
	if *linkRefused && (*addLink != "" || *joinLink != "") {
		fmt.Fprintln(stderr, "re-psn-app: give one link at a time")
		return 2
	}
	var offer *addlink.Offer
	if *addLink != "" {
		o, err := addlink.Parse(*addLink)
		if err != nil {
			fmt.Fprintln(stderr, "re-psn-app: this link was ignored:", err)
			return 2
		}
		offer = &o
	}
	var join *addlink.Join
	if *joinLink != "" {
		if offer != nil {
			fmt.Fprintln(stderr, "re-psn-app: give one link at a time")
			return 2
		}
		j, err := addlink.ParseJoin(*joinLink)
		if err != nil {
			fmt.Fprintln(stderr, "re-psn-app: this link was ignored:", err)
			return 2
		}
		join = &j
	}
	if *window && (*urlFile == "" || !*noOpen) {
		fmt.Fprintln(stderr, "re-psn-app: --window requires --no-open and a private --url-file")
		return 2
	}
	if *noOpen && *urlFile == "" {
		fmt.Fprintln(stderr, "re-psn-app: --no-open requires a private --url-file")
		return 2
	}
	if handled, code := delegateToWindow(args, *browser, *noOpen, *urlFile, stdout, stderr); handled {
		return code
	}
	var err error
	if *configPath == "" {
		*configPath, err = config.Path()
		if err != nil {
			fmt.Fprintln(stderr, "re-psn-app: settings location unavailable")
			return 1
		}
	}
	if *profile == "" {
		*profile = filepath.Join(filepath.Dir(*configPath), "profile")
	}
	for _, path := range []*string{configPath, profile, binary} {
		if *path != "" {
			*path, err = filepath.Abs(*path)
			if err != nil {
				fmt.Fprintln(stderr, "re-psn-app: invalid local path")
				return 2
			}
			*path = appinstance.Canonical(*path)
		}
	}
	instance, owner, err := appinstance.Acquire(*configPath)
	if err != nil {
		fmt.Fprintln(stderr, "re-psn-app:", err)
		return 1
	}
	defer instance.Close()
	if !owner {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		pass := ""
		if offer != nil {
			pass = offer.Link()
		} else if join != nil {
			pass = join.Link()
		} else if *linkRefused {
			pass = appinstance.RefusedLink
		}
		var link, key string
		keyed := false
		if *window {
			link, key, err = instance.ReopenWindow(ctx, *profile, *binary, pass)
			keyed = err == nil
			if err != nil {
				// A running app from before window keys refuses the request; it does not ask a window for a key either.
				fmt.Fprintln(stderr, "re-psn-app: the running app gave no window key:", err)
			}
		}
		if !keyed {
			key = ""
			link, err = instance.ReopenWith(ctx, *profile, *binary, pass)
			if err != nil && pass != "" {
				// An older running app does not take links or the refused note: open it without one rather than nothing.
				fmt.Fprintln(stderr, "re-psn-app: the running app did not take the link:", err)
				link, err = instance.ReopenWith(ctx, *profile, *binary, "")
			}
		}
		if err == nil && *urlFile != "" {
			_, err = createPrivate(*urlFile, func(w io.Writer) error { _, e := io.WriteString(w, launchFileText(link, *window, key)); return e })
		}
		if err == nil && !*noOpen {
			err = desktop.OpenBrowser(link)
		}
		if err != nil {
			fmt.Fprintln(stderr, "re-psn-app:", err)
			return 1
		}
		fmt.Fprintln(stdout, "Opened the existing app; its owned server keeps running")
		return 0
	}
	s, err := webui.New(webui.Options{ConfigPath: *configPath, ProfileDir: *profile, ServerBinary: *binary, Version: version, WindowOnly: *window})
	if err != nil {
		fmt.Fprintln(stderr, "re-psn-app:", err)
		return 1
	}
	defer s.Close()
	windowKey := ""
	if *window {
		if windowKey, err = s.NewWindowKey(); err != nil {
			fmt.Fprintln(stderr, "re-psn-app:", err)
			return 1
		}
	}
	if *linkRefused {
		s.OfferRefused()
	}
	if offer != nil {
		if err := s.OfferAdd(*offer); err != nil {
			fmt.Fprintln(stderr, "re-psn-app: this link was ignored:", err)
			return 2
		}
	}
	if join != nil {
		if err := s.OfferJoin(*join); err != nil {
			fmt.Fprintln(stderr, "re-psn-app: this link was ignored:", err)
			return 2
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(stderr, "re-psn-app: private UI port unavailable")
		return 1
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if *exitWithParent {
		cancelWhenClosed(uiStdin, cancel)
	}
	cleanup := func() {}
	defer func() { cleanup() }()
	err = s.Serve(ctx, ln, func(link string) error {
		if err := instance.Publish(s.Locator()); err != nil {
			return errors.New("private app reopen information could not be saved")
		}
		if *urlFile != "" {
			var e error
			remove, e := createPrivate(*urlFile, func(w io.Writer) error { _, e := io.WriteString(w, launchFileText(link, *window, windowKey)); return e })
			if e != nil {
				return e
			}
			cleanup = remove
		}
		fmt.Fprintln(stdout, "re-psn app UI ready at http://"+ln.Addr().String()+" (private launch link)")
		if !*noOpen {
			return desktop.OpenBrowser(link)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintln(stderr, "re-psn-app:", err)
		return 1
	}
	return 0
}
func runHost(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("host", flag.ContinueOnError)
	fs.SetOutput(stderr)
	address := fs.String("listen", "127.0.0.1:36100", "literal game TCP/UDP bind address")
	relay := fs.Bool("relay", false, "enable game relay for the owned server")
	binary := fs.String("server-binary", "", "trusted local server component")
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return 2
	}
	m := host.New(*binary)
	defer m.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := m.Start(ctx, *address, *relay); err != nil {
		fmt.Fprintln(stderr, "re-psn-app:", err)
		return 1
	}
	fmt.Fprintln(stdout, "Hosting game TCP/UDP on", m.View().Address, "until this app stops")
	<-ctx.Done()
	if err := m.Close(); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(stderr, "re-psn-app: host shutdown failed")
		return 1
	}
	return 0
}
