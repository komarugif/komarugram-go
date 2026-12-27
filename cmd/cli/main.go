// SPDX-License-Identifier: Unlicense OR MIT

// Command cli is the messenger in a terminal: chats and settings drawn as
// text (internal/messenger/cli), on the accounts, the cache and the settings
// of cmd/messenger. It opens windows for what a terminal does not show: the
// media viewer.
//
// The accounts are signed in to with cmd/messenger. One account is connected
// by one client at a time: see account.ErrInUse.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"

	"komarugram/internal/appwindow"
	"komarugram/internal/crash"
	"komarugram/internal/instance"
	"komarugram/internal/messenger/accountrun"
	"komarugram/internal/messenger/cli"
	"komarugram/internal/messenger/langpack"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/security"
	"komarugram/internal/messenger/ui"
	"komarugram/internal/messenger/wasmcache"
	"komarugram/internal/terminal"
)

func main() {
	demo := flag.Bool("demo", false, "run on demo data, without an account")
	demoChats := flag.Int("demo-chats", 0, "run on demo data with this many generated chats added")
	readOnly := flag.Bool("read-only", false, "send Telegram only requests that read: nothing is sent or marked as read, and no status is told")
	accountID := flag.String("account", "", "open this account, by its id as -accounts lists it, in place of the one used last")
	list := flag.Bool("accounts", false, "list the accounts kept, by id and name, and exit")
	proxyLink := flag.String("proxy", os.Getenv("KOMARUGRAM_PROXY"), "connect through this proxy, over the ones kept in the settings: tg://proxy?…, socks5://host:port or wss://web.telegram.org (default: $KOMARUGRAM_PROXY)")
	logPath := flag.String("log", "", "write the log to this file (default: cli.log in the client's cache directory)")
	flag.Parse()

	fail := func(v ...any) {
		fmt.Fprintln(os.Stderr, append([]any{"cli:"}, v...)...)
		os.Exit(1)
	}
	if flag.NArg() > 0 {
		fail("unexpected argument:", flag.Arg(0))
	}
	*demo = *demo || *demoChats > 0
	if *demo && (*list || *accountID != "") {
		fail("-demo runs without accounts")
	}

	options := cli.Options{ReadOnly: *readOnly, Demo: *demo, Viewable: ui.ViewerShows}
	var first string
	closeAccounts := func() error { return nil }
	if *demo {
		options.Preferences = preferences.Memory()
		options.Accounts = []cli.Account{{ID: "demo", Name: mockstore.New(time.Now(), 0).Me().Name()}}
		options.Open = func(id string, changed func()) (*cli.Session, error) {
			store := mockstore.New(time.Now(), *demoChats)
			store.SetChanged(changed)
			store.StartActivities()
			return &cli.Session{ID: id, Store: store}, nil
		}
		first = "demo"
	} else {
		host, err := openAccounts(*proxyLink, *readOnly)
		if err != nil {
			fail(err)
		}
		closeAccounts = host.manager.Close
		options.Preferences, options.Accounts, options.Open = host.prefs, host.accounts(), host.open
		options.SettingsBusy = instance.Running
		if *list {
			for _, a := range options.Accounts {
				fmt.Println(a.ID, terminal.CleanLine(a.Name))
			}
			return
		}
		if first, err = host.choose(*accountID); err != nil {
			fail(err)
		}
	}

	logFile, err := openLog(*logPath)
	if err != nil {
		fail(err)
	}
	// The terminal may tell something before there is a client to hear it:
	// the first frame asks for all of it.
	var client atomic.Pointer[cli.App]
	screen, err := terminal.Open(func(on bool) {
		if c := client.Load(); c != nil {
			c.Focused(on)
		}
	}, func() {
		if c := client.Load(); c != nil {
			c.Changed()
		}
	})
	if err != nil {
		fail(err)
	}
	// The log, and what the graphics' libraries write as a window opens,
	// would come over the screen.
	log.SetOutput(logFile)
	restoreStderr, err := terminal.RedirectStderr(logFile)
	if err != nil {
		log.Printf("standard error: %v", err)
		restoreStderr = func() {}
	}

	wasmcache.Use()
	prefs := options.Preferences
	appwindow.SetLanguage(prefs.Global().Language)
	prefs.Subscribe(func() { appwindow.SetLanguage(prefs.Global().Language) })
	ui.ApplyGraphics(prefs.Global().Graphics)

	// The windows' loop has the main goroutine, as macOS needs, and the hold
	// keeps the process for the terminal: windows come and go.
	windows := new(appwindow.Host)
	release := windows.Hold()
	options.View = viewer(windows, prefs)
	options.Open = closingWindows(windows, options.Open)
	code := 0
	windows.BeforeExit = func() {
		closeAccounts()
		// A window that failed to open is no failure of the client's.
		os.Exit(code)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP, os.Interrupt)
	go func() {
		defer release()
		var failure error
		func() {
			defer crash.Recover("terminal client", func(p *crash.Panic) { failure = p })
			c := cli.New(options, first)
			client.Store(c)
			failure = c.Run(ctx, screen)
		}()
		stop()
		screen.Fini()
		restoreStderr()
		if failure != nil {
			fmt.Fprintln(os.Stderr, "cli:", failure)
			code = 1
		}
		// What is open still, as after a panic, closes with the client.
		windows.CloseAll()
	}()
	windows.Main()
}

// viewer opens media in a window of the viewer's.
func viewer(windows *appwindow.Host, prefs *preferences.Store) func(cli.Store, model.Message, []model.Message) error {
	return func(store cli.Store, m model.Message, known []model.Message) error {
		if !hasDisplay() {
			return cli.ErrNoDisplay
		}
		windows.Open(ui.ViewerSpec(prefs, store, store, m, known))
		return nil
	}
}

// closingWindows is open with the windows closed before each account it
// opened: they read its store.
func closingWindows(windows *appwindow.Host, open func(string, func()) (*cli.Session, error)) func(string, func()) (*cli.Session, error) {
	return func(id string, changed func()) (*cli.Session, error) {
		s, err := open(id, changed)
		if err != nil {
			return nil, err
		}
		stop := s.Close
		s.Close = func() {
			windows.CloseAll()
			if stop != nil {
				stop()
			}
		}
		return s, nil
	}
}

// hasDisplay reports whether windows can open: over SSH, or on a text
// console, there is nowhere to.
func hasDisplay() bool {
	switch runtime.GOOS {
	case "windows", "darwin", "android", "js", "haiku":
		return true
	}
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != ""
}

// openLog opens the log anew: at path, or in the client's cache directory.
func openLog(path string) (*os.File, error) {
	if path == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(dir, "komarugram-go")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		path = filepath.Join(dir, "cli.log")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|os.O_APPEND, 0o600)
}

// openAccounts reads the settings and the accounts cmd/messenger keeps.
func openAccounts(proxyLink string, readOnly bool) (*accounts, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	// What is logged on the way is told by the errors.
	log.SetOutput(io.Discard)
	langpack.Configure(filepath.Join(config, "komarugram-go", "language"))
	prefs, err := preferences.Open()
	if err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	prefs.Share()
	protection, err := security.Open()
	if err != nil {
		return nil, err
	}
	manager, err := accountrun.OpenManager(proxyLink, protection)
	if err != nil {
		return nil, err
	}
	if readOnly {
		manager.SetReadOnly()
	}
	manager.SetPremiumMedia(prefs.PremiumMediaOf)
	h := &accounts{prefs: prefs, protection: protection, manager: manager, readOnly: readOnly}
	proxies, err := accountrun.OpenProxies(manager, protection, proxyLink)
	if err == nil {
		// The accounts connect through them.
		err = proxies.Load()
	}
	if err == nil {
		err = manager.Load()
	}
	if err == nil {
		h.cards, err = manager.Cards()
	}
	if err != nil {
		manager.Close()
		if errors.Is(err, security.ErrLocked) {
			return nil, errors.New(localization.For(prefs.Global().Language).T("cli.locked"))
		}
		return nil, err
	}
	return h, nil
}
