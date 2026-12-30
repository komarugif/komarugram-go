// SPDX-License-Identifier: Unlicense OR MIT

// Command cli is the messenger in a terminal: chats and settings drawn as
// text (internal/messenger/cli), on the accounts, the cache and the settings
// of cmd/messenger. It opens windows for what a terminal does not show: the
// media viewer, and the browser of the Mini Apps for the sites the user trusts.
//
// The accounts are signed in to with cmd/messenger. One account is connected
// by one client at a time: see account.ErrInUse. Where the local data are
// protected, the client asks for the master password first.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"komarugram/internal/appwindow"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/accountrun"
	"komarugram/internal/messenger/cli"
	"komarugram/internal/messenger/langpack"
	"komarugram/internal/messenger/miniapps"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/security"
	"komarugram/internal/messenger/ui"
	"komarugram/internal/messenger/wasmcache"
	"komarugram/internal/terminal"
	"komarugram/internal/traffic"
	"komarugram/pkg/miniapp"
	"komarugram/pkg/program"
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
		options.Proxies = proxy.NewStore("", nil)
		options.Open = func(id string, changed func()) (*cli.Session, error) {
			store := mockstore.New(time.Now(), *demoChats)
			if err := store.UseStickers(mockstore.DemoStickers); err != nil {
				log.Printf("the demo's stickers: %v", err)
			}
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
		stopTraffic := func() {}
		closeAccounts = func() error {
			stopTraffic()
			return host.manager.Close()
		}
		options.Preferences, options.Open = host.prefs, host.open
		options.Protection, options.Proxies, options.Ping, options.Storage = host.protection, host.proxies, proxy.Ping, host
		if *list {
			if err := host.list(); err != nil {
				fail(err)
			}
			return
		}
		// The messenger with windows has the settings and counts the traffic
		// too, and what one changes the other takes.
		host.prefs.Follow()
		traffic.App.Share()
		stopTraffic = traffic.App.Start(host.prefs.DataDir(""))
		unlocked := func() ([]cli.Account, string, error) {
			if err := host.load(); err != nil {
				return nil, "", err
			}
			go host.keepStorage()
			id, err := host.choose(*accountID)
			return host.accounts(), id, err
		}
		if host.locked() {
			options.Unlocked = unlocked
		} else if options.Accounts, first, err = unlocked(); err != nil {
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
	useBrowser := func() { miniapp.SetBrowser(prefs.Global().BrowserPath) }
	useBrowser()
	prefs.Subscribe(useBrowser)

	// The windows' loop has the main goroutine, as macOS needs, and the hold
	// keeps the process for the terminal: windows come and go.
	windows := new(appwindow.Host)
	release := windows.Hold()
	options.View = viewer(windows, prefs)
	options.OpenURL = openURL
	options.Open = closingWindows(windows, openingSites(prefs, !*demo, func(link string) {
		if c := client.Load(); c != nil {
			c.AskLink(link)
		}
	}, options.Open))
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

// openURL opens an address in the user's browser.
func openURL(target string) error {
	if !hasDisplay() {
		return cli.ErrNoDisplay
	}
	return program.OpenURL(target)
}

// openingSites is open with the accounts it opened given the browser of the
// Mini Apps, for the sites the user trusts: with what these keep for the
// account in the client with windows, when kept is set. ask is told of the
// links their pages open. A site cannot log in with Telegram, or connect the
// wallet, from here: there is nobody to ask about it.
func openingSites(prefs *preferences.Store, kept bool, ask func(string), open func(string, func()) (*cli.Session, error)) func(string, func()) (*cli.Session, error) {
	var move sync.Once
	return func(id string, changed func()) (*cli.Session, error) {
		s, err := open(id, changed)
		if err != nil {
			return nil, err
		}
		store, ok := s.Store.(model.WebViewStore)
		if !ok {
			return s, nil
		}
		sites := miniapps.New(store, miniapps.Hooks{
			Link:   ask,
			Failed: func(err error) { log.Printf("open a site: %v", err) },
		}, func() miniapp.Storage { return prefs.Global().MiniAppStorage }, ui.MiniAppRoot())
		s.SiteBrowser = func() bool { return hasDisplay() && miniapps.SitesAvailable() }
		s.OpenSite = func(link string) {
			go func() {
				defer crash.Recover("open a site", nil)
				if kept {
					move.Do(func() {
						if err := miniapp.MoveSites(ui.MiniAppRoot()); err != nil {
							log.Printf("%v", err)
						}
					})
				}
				sites.OpenSite(link, id)
			}()
		}
		stop := s.Close
		s.Close = func() {
			sites.Close()
			if stop != nil {
				stop()
			}
		}
		return s, nil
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

// openAccounts reads the settings cmd/messenger keeps, and opens its accounts
// for load.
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
	if h.proxies, err = accountrun.OpenProxies(manager, protection, proxyLink); err != nil {
		manager.Close()
		return nil, err
	}
	return h, nil
}
