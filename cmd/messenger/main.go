// SPDX-License-Identifier: Unlicense OR MIT

// Command messenger is the desktop messenger client. It signs in with a phone
// number and keeps the session for the next start; it can also run on a real
// account imported from a Telegram Desktop tdata archive, or on demo data.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"gioui.org/io/system"
	"gioui.org/unit"
	"github.com/gotd/td/tg"

	"komarugram/internal/alert"
	"komarugram/internal/appwindow"
	"komarugram/internal/crash"
	"komarugram/internal/diagnostics"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/favicons"
	"komarugram/internal/messenger/historylog"
	"komarugram/internal/messenger/install"
	"komarugram/internal/messenger/langpack"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/peerbadges"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/security"
	"komarugram/internal/messenger/tgstore"
	"komarugram/internal/messenger/ui"
	"komarugram/internal/messenger/wallet"
	"komarugram/internal/miniappprefs"
	"komarugram/internal/notify"
	"komarugram/internal/traffic"
	"komarugram/internal/tray"
	"komarugram/pkg/hwvideo"
	"komarugram/pkg/miniapp"
	"komarugram/pkg/program"
	"komarugram/pkg/sandbox"
)

type pathsFlag []string

func (p *pathsFlag) String() string { return strings.Join(*p, ",") }
func (p *pathsFlag) Set(value string) error {
	*p = append(*p, value)
	return nil
}

func main() {
	useTimeZone()
	useTempDir()
	miniapp.EnableWebKit()
	demo := flag.Bool("demo", false, "run on demo data instead of signing in")
	demoChats := flag.Int("demo-chats", 0, "run on demo data with this many generated chats added")
	demoPanic := flag.Bool("demo-panic", false, "show the recovered-panic dialog once on demo data")
	demoNotify := flag.Duration("demo-notify", 0, "on demo data, receive a message this often, to try notifications")
	demoOpen := flag.String("demo-open", "", "on demo data, open a chat at a message: CHAT or CHAT/MESSAGE by their IDs, ephemeral for private bot replies, gigagroup for the three broadcast group roles, or a message of the demo's history by name ("+strings.Join(mockstore.Landmarks(), ", ")+")")
	demoQuiet := flag.Bool("demo-quiet", false, "on demo data, skip the emoji pack offer")
	demoDir := flag.String("demo-dir", os.Getenv("KOMARUGRAM_DEMO_DIR"), "on demo data, show the files of this directory: in a chat of their own (-demo-open dir), its stickers in the picker, and a file named as one of the demo's (stickers/sample.tgs, stickers/circle.webm, video.mp4) in its place (default: $KOMARUGRAM_DEMO_DIR)")
	demoSettings := flag.String("demo-settings", "", "on demo data, take the settings from this JSON file over the defaults, in memory alone: settings.json's form, {\"global\": {...}, \"accounts\": {\"\": {...}}} (the demo's account is \"\"), with only what it changes; -demo-settings-defaults prints them all")
	demoSettingsDefaults := flag.Bool("demo-settings-defaults", false, "print the settings out of the box as JSON, the form -demo-settings takes, and exit")
	demoSignInFlag := flag.Bool("demo-signin", false, "on demo data, first go through everything before an account is added: the offers to install and to protect local data, the QR code, the phone number, the code ("+demoCode+") and the cloud password ("+demoPassword+"); nothing is installed or saved")
	demoSIM := flag.Bool("demo-sim", false, "with -demo-signin, ask for the phone number before the QR code, as on a phone with a SIM card")
	walletTestnetDir := flag.String("wallet-testnet", "", "open the TON testnet Money window, reading a custody tar from standard input and saving the journal in this directory")
	var tdataPaths pathsFlag
	flag.Var(&tdataPaths, "tdata", "import a Telegram Desktop tdata zip or every zip in a directory; may be repeated")
	check := flag.Bool("check", false, "import/load accounts without windows, print counts and exit")
	proxyLink := flag.String("proxy", os.Getenv("KOMARUGRAM_PROXY"), "connect through this proxy, over the ones kept in the settings: tg://proxy?server=…&port=…&secret=… for MTProto, socks5://user:pass@host:port or socks5://host:port for SOCKS5, wss://web.telegram.org for Telegram over WebSocket (default: $KOMARUGRAM_PROXY)")
	profile := flag.Bool("profile", false, "open performance profiler in a separate window")
	profileDir := flag.String("profile-dir", profilesDir, "directory for explicitly exported profiler artifacts")
	profileExport := flag.Duration("profile-export", 0, "automatically export JSON at this interval (e.g. 2s); enables collection without profiler UI")
	profileCapture := flag.String("profile-capture", "", "capture profiles without GUI: comma-separated cpu,heap,allocs,trace,goroutine,snapshot")
	readOnly := flag.Bool("read-only", false, "send Telegram only requests that read: nothing is marked as read, no status is told, and what would send, edit or delete fails; for measurements on a real account")
	scrollLog := flag.String("scroll-log", "", "write every scroll event of the lists to this file, for measuring what the wheel and the touchpad send")
	historyLog := flag.String("history-log", os.Getenv("KOMARUGRAM_HISTORY_LOG"), "add to this file how the histories load: each page asked for and what it changed, and why the history view asked for none (default: $KOMARUGRAM_HISTORY_LOG)")
	notified := flag.String("notified", "", "open the chat of the notification with this tag in the running messenger; Haiku's notifications start it so when clicked")
	noIntegrations := flag.Bool("no-integrations", false, "do not look for FFmpeg, mpv, VLC or a browser on the system; only the paths set in the settings are used, as on a machine without them")
	uninstall := flag.Bool("uninstall", false, "show the window that uninstalls the program installed into the system; the system's list of programs runs it so")
	installSystem := flag.String(install.FlagInstallSystem, "", "used by the installation itself, with the administrator's rights: copy the program to this folder and register it for every user")
	videoDecoder := flag.Bool(hwvideo.Flag, false, "used by the client itself: decode the videos sent on the standard input with the graphics card, and answer on the standard output")
	uninstallSystem := flag.String(install.FlagUninstallSystem, "", "used by the uninstallation itself, with the administrator's rights: remove the program registered for every user from this folder")
	flag.Parse()
	if err := parseDemoArgs(flag.CommandLine, demoArgs()); err != nil {
		log.Printf("the demo's arguments: %v", err)
	}
	switch {
	case *videoDecoder:
		// The helper of hardware decoding: no window, no account, nothing
		// but the streams on its input (docs/HW_VIDEO.md).
		if err := hwvideo.Serve(os.Stdin, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	case *installSystem != "":
		if err := install.InstallSystem(*installSystem); err != nil {
			log.Fatal(err)
		}
		return
	case *uninstallSystem != "":
		if err := install.UninstallSystem(*uninstallSystem); err != nil {
			log.Fatal(err)
		}
		return
	case *uninstall:
		runUninstall()
		return
	}
	if *noIntegrations {
		program.SetSearching(false)
	}
	useWasmCache()
	if config, err := os.UserConfigDir(); err == nil {
		langpack.Configure(filepath.Join(config, "komarugram-go", "language"))
	}
	if *scrollLog != "" {
		if err := logScroll(*scrollLog); err != nil {
			log.Printf("scroll log: %v", err)
		}
	}
	if *historyLog != "" {
		if err := historylog.Open(*historyLog); err != nil {
			log.Printf("history log: %v", err)
		}
	}
	// fail ends the process telling why: in the log and, as a program
	// without a console shows no log, in a message box. -check is run from a
	// console, and has only the log.
	catalog := localization.For("")
	fail := func(v ...any) {
		text := fmt.Sprint(v...)
		log.Print(text)
		if !*check {
			alert.Error(catalog.T("app.title"), catalog.T("fatal.start")+"\n\n"+text)
		}
		os.Exit(1)
	}
	if *profileExport < 0 || *profileExport > 0 && *profileExport < 100*time.Millisecond {
		fail("-profile-export must be zero or at least 100ms")
	}
	captures := []string{}
	for _, kind := range strings.Split(*profileCapture, ",") {
		kind = strings.TrimSpace(kind)
		if kind == "" {
			continue
		}
		switch kind {
		case "cpu", "heap", "allocs", "trace", "goroutine", "snapshot":
			captures = append(captures, kind)
		default:
			wrongDemoArg(fail, "-profile-capture", fmt.Errorf("unknown profile capture %q", kind))
		}
	}
	profiling := *profile || *profileExport > 0 || len(captures) > 0
	if profiling && *check {
		fail("-profile requires a window; cannot be combined with -check")
	}
	if *demoSettingsDefaults {
		b, err := preferences.DefaultJSON()
		if err != nil {
			fail(err.Error())
		}
		os.Stdout.Write(append(b, '\n'))
		return
	}
	demoMode := *demo || *demoChats > 0 || *demoPanic || *demoNotify > 0 || *demoSignInFlag || *demoSettings != ""
	if *walletTestnetDir != "" {
		if demoMode || *check || len(tdataPaths) != 0 || profiling {
			fail("-wallet-testnet requires a standalone window")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		source, err := wallet.OpenTestnetWallet(ctx, os.Stdin, *walletTestnetDir)
		cancel()
		if err != nil {
			fail(err)
		}
		process := newProcess(false, "", catalog, nil)
		process.Open(ui.TestnetWalletSpec(source, catalog, source.SetChanged, source.Close))
		process.Main()
		return
	}
	if demoMode && (*check || len(tdataPaths) > 0) {
		fail("-demo runs without accounts; cannot be combined with -check or -tdata")
	}
	if profiling {
		if runtime.GOOS == "windows" {
			// Go's CPU profiler on Windows cannot walk a thread stopped in
			// the machine code wazero compiles, and the process dies: the
			// sandboxed decoders are interpreted while it profiles.
			sandbox.Interpret(true)
			log.Print("profiling: wasm modules run in wazero's interpreter")
		}
		r := diagnostics.Enable()
		if *profileExport > 0 {
			exporter, err := r.StartAutoExport(*profileDir, *profileExport)
			if err != nil {
				fail(err)
			}
			log.Printf("automatic profiler export: %s", exporter.Directory)
		}
		if len(captures) > 0 {
			go func() {
				defer crash.Recover("profile capture", nil)
				makeProfilesDir()
				for _, kind := range captures {
					path, err := r.Capture(*profileDir, kind)
					if err != nil {
						log.Printf("profile %s: %v", kind, err)
						return
					}
					log.Printf("profile %s saved: %s", kind, path)
				}
			}()
		}
	}

	if demoMode {
		reportLastCrash(catalog)
		runDemo(*demoChats, *profile, *profileDir, *demoPanic, *demoNotify, *demoSignInFlag, *demoSIM, *demoOpen, *demoQuiet, *demoSettings, *demoDir)
		return
	}
	// A second start brings the running instance back from the tray.
	var windows atomic.Pointer[accountWindows]
	releaseInstance := func() {}
	if !*check {
		var err error
		notice := *notified
		if notice == "" {
			notice = launchNotice()
		}
		releaseInstance, err = claimInstance(notice, func(token string) {
			if w := windows.Load(); w != nil {
				w.ShowAll(token)
			}
		}, func(tag string) {
			if w := windows.Load(); w != nil {
				w.openNotice(tag)
			}
		})
		if errors.Is(err, errRunning) && len(tdataPaths) > 0 {
			fail("the messenger is already running; quit it from the tray to import tdata")
		}
		if errors.Is(err, errRunning) {
			log.Print(err)
			return
		}
		if err != nil {
			log.Printf("single instance: %v", err)
		}
	}
	// The settings come first: they tell the language of what follows.
	stopTraffic := func() {}
	var sharedPreferences *preferences.Store
	if !*check {
		var err error
		if sharedPreferences, err = preferences.Open(); err != nil {
			fail("settings: ", err)
		}
		stopTraffic = traffic.App.Start(sharedPreferences.DataDir(""))
		defer stopTraffic()
		followLanguage(sharedPreferences)
		ui.ApplyGraphics(sharedPreferences.Global().Graphics)
		catalog = localization.For(sharedPreferences.Global().Language)
		reportLastCrash(catalog)
		go func() {
			defer crash.Recover("move the profile of sites", nil)
			if err := miniapp.MoveSites(ui.MiniAppRoot()); err != nil {
				log.Printf("%v", err)
			}
		}()
	}

	protection, err := security.Open()
	if err != nil {
		fail(err)
	}
	manager, err := newManager(*proxyLink, protection)
	if err != nil {
		fail(err)
	}
	defer manager.Close()
	if *readOnly {
		manager.SetReadOnly()
	}
	if sharedPreferences != nil {
		manager.SetLanguage(func() string { return sharedPreferences.Global().Language })
		manager.SetPremiumMedia(sharedPreferences.PremiumMediaOf)
	}
	proxies, err := newProxies(manager, protection, *proxyLink)
	if err != nil {
		fail(err)
	}
	var imports []*account.TData
	if len(tdataPaths) > 0 {
		paths, err := expandTDataPaths(tdataPaths)
		if err != nil {
			fail(err)
		}
		for _, path := range paths {
			archive, err := os.ReadFile(path)
			if err != nil {
				fail(err)
			}
			imported, err := account.ReadTData(archive)
			if err != nil {
				fail(filepath.Base(path), ": ", err)
			}
			imports = append(imports, imported)
		}
	}
	if *check {
		if err := checkAccounts(manager, imports); err != nil {
			fail(err)
		}
		return
	}
	sharedMiniApps := miniApps(sharedPreferences)
	process := newProcess(*profile, *profileDir, catalog, func() {
		if w := windows.Load(); w != nil {
			w.Quit()
		}
	})
	followAppIcon(process, sharedPreferences, true)
	accounts := newAccountWindows(process, windowOptions(sharedPreferences), manager, proxies, protection, sharedPreferences, sharedMiniApps, imports)
	accounts.readOnly = *readOnly
	accounts.favicons = openFavicons()
	accounts.peerBadges = openPeerBadges(sharedPreferences, func() []string {
		var ids []string
		for _, a := range manager.Accounts() {
			ids = append(ids, a.ID)
		}
		return ids
	})
	balloon := &trayBalloon{}
	notifier := notify.New(catalog.T("app.title"), balloon)
	accounts.notifier = notifier
	if inBrowser {
		onTabLeft(accounts.lockHidden)
		accounts.unread = &unreadCounter{tell: func() { showUnread(accounts.unreadChats()) }}
		sharedPreferences.Subscribe(accounts.unread.Changed)
	}
	if shade, ok := notifier.(notify.Shade); ok {
		accounts.keepNotices(shade)
	}
	media, closeMedia := startMediaControls(sharedPreferences, catalog.T("app.title"))
	accounts.media = media
	icon, err := tray.Start(tray.Options{
		ID:       "komarugram-go",
		Title:    catalog.T("app.title"),
		Activate: accounts.ShowAll,
		Notified: notifier.Clicked,
		Items: []tray.Item{
			{Label: catalog.T("tray.open"), Action: accounts.ShowAll},
			{Separator: true},
			{Label: catalog.T("tray.quit"), Action: func(string) { accounts.Quit() }},
		},
	})
	switch {
	case err == nil:
		accounts.tray = icon
	case !errors.Is(err, tray.ErrUnsupported):
		log.Print(err)
	}
	balloon.icon.Store(icon)
	flush := process.BeforeExit
	process.BeforeExit = func() {
		closeMedia()
		notifier.Close()
		if icon != nil {
			icon.Close()
		}
		stopTraffic()
		releaseInstance()
		if flush != nil {
			flush()
		}
		// The installed copy starts once this one has let the instance go.
		if exe := accounts.relaunched(); exe != "" {
			if err := program.Command(exe).Start(); err != nil {
				log.Printf("start the installed program: %v", err)
			}
		}
	}
	windows.Store(accounts)
	if sharedPreferences != nil {
		go accounts.keepStorage()
		accounts.followAutoDownload()
	}
	process.Open(accounts.startSpec())
	process.Main()
}

// runUninstall shows the window that uninstalls the program. On Windows the
// installed copy cannot remove itself while it runs: it starts a copy of
// itself outside its folder to do it, and that copy removes itself after.
func runUninstall() {
	catalog := localization.For("")
	if moved, err := install.Relocate("-uninstall"); moved || err != nil {
		if err != nil {
			alert.Error(catalog.T("app.title"), fmt.Sprintf(catalog.T("uninstall.failed"), err))
		}
		return
	}
	process := new(appwindow.Host)
	process.EnableCrashDialogs()
	// The process ends as its window closes, in BeforeExit's wake.
	process.BeforeExit = func() {
		if err := install.RemoveLater(); err != nil {
			log.Print(err)
		}
	}
	process.Open(appwindow.Spec{
		Options: appwindow.Options{Title: catalog.T("uninstall.title"), Width: 520, Height: 420},
		Build: func(w *appwindow.Window) appwindow.Content {
			return ui.NewUninstaller(w, catalog, process.CloseAll)
		},
	})
	process.Main()
}

// reportLastCrash makes the runtime keep a report of what kills the process,
// and tells of the one the previous run left: that run could show nothing.
func reportLastCrash(catalog localization.Catalog) {
	previous, err := crash.CaptureFatal()
	if err != nil {
		log.Printf("crash reports: %v", err)
	}
	if previous == "" {
		return
	}
	log.Printf("the previous run crashed: %s", previous)
	go alert.Error(catalog.T("app.title"), catalog.T("fatal.crashed")+"\n\n"+previous)
}

// runDemo shows demo data with settings kept in memory only: the demo
// neither reads nor changes the user's settings, accounts or local-data
// protection. With signIn the window starts at the sign-in that comes before
// the first account (demo_signin.go), and the demo's data show once it is done.
func runDemo(chats int, profile bool, profileDir string, panicDemo bool, receive time.Duration, signIn, sim bool, open string, quiet bool, settings, dir string) {
	prefs, err := demoPreferences(settings)
	if err != nil {
		wrongDemoArg(log.Fatal, "-demo-settings", err)
		prefs = preferences.Memory()
	}
	followLanguage(prefs)
	ui.ApplyGraphics(prefs.Global().Graphics)
	process := newProcess(profile, profileDir, localization.For(prefs.Global().Language), nil)
	followAppIcon(process, prefs, false)
	var protection *security.Manager
	if signIn {
		manager, remove, err := demoProtection()
		if err != nil {
			log.Fatalf("demo sign-in: %v", err)
		}
		protection = manager
		flush := process.BeforeExit
		process.BeforeExit = func() {
			remove()
			if flush != nil {
				flush()
			}
		}
	}
	opts := windowOptions(prefs)
	opts.ProfileName = "demo"
	opts.DemoPanic = panicDemo
	store := mockstore.New(time.Now(), chats)
	store.ProfileVideos = true
	if dir != "" {
		if err := store.UseDir(dir); err != nil {
			wrongDemoArg(log.Fatal, "-demo-dir", err)
		}
	}
	openAt, err := demoMessage(store, open)
	if err != nil {
		wrongDemoArg(log.Fatal, "-demo-open", err)
	}
	var window atomic.Pointer[appwindow.Window]
	var app atomic.Pointer[ui.App]
	catalog := localization.For(prefs.Global().Language)
	// Windows shows notifications as balloons of the tray's icon: with
	// -demo-notify the demo has one, so that they can be tried there too.
	var balloon notify.Balloon
	if receive > 0 {
		balloon = &trayBalloon{}
	}
	notifier := notify.New(catalog.T("app.title"), balloon)
	if b, ok := balloon.(*trayBalloon); ok {
		activate := func(token string) {
			if w := window.Load(); w != nil {
				w.Activate(token)
			}
		}
		icon, err := tray.Start(tray.Options{
			ID:       "komarugram-go-demo",
			Title:    catalog.T("app.title"),
			Activate: activate,
			Notified: notifier.Clicked,
			Items: []tray.Item{
				{Label: catalog.T("tray.open"), Action: activate},
				{Separator: true},
				{Label: catalog.T("tray.quit"), Action: func(string) {
					if w := window.Load(); w != nil {
						w.PerformLater(system.ActionClose)
					}
				}},
			},
		})
		switch {
		case err == nil:
			b.icon.Store(icon)
			flush := process.BeforeExit
			process.BeforeExit = func() {
				icon.Close()
				if flush != nil {
					flush()
				}
			}
		case !errors.Is(err, tray.ErrUnsupported):
			log.Print(err)
		}
	}
	openChat := func(chat int64, token string) {
		if a, w := app.Load(), window.Load(); a != nil && w != nil {
			a.OpenChat(chat)
			w.Activate(token)
		}
	}
	store.SetNotices(func(n model.MessageNotice) {
		chat := n.Chat.ID
		showNotice(notifier, prefs.Global(), demoAccountID, viewOf(app.Load(), false), n, func() image.Image { return noticeAvatar(chat, store.Avatar, store.Media) }, func(token string) { openChat(chat, token) })
	})
	var unread *unreadCounter
	if shade, ok := notifier.(notify.Shade); ok {
		shade.Opens(func(tag string) {
			_, chat, ok := readNoticeTag(tag)
			switch {
			case !ok:
			case app.Load() == nil:
				// Its touch started the client: the first window opens it.
				openAt = model.MessageKey{ChatID: chat}
			default:
				openChat(chat, "")
			}
		})
		unread = &unreadCounter{tell: func() {
			shade.Withdraw(func(tag string) bool {
				_, chat, ok := readNoticeTag(tag)
				return ok && chatRead(store.Chats(), chat)
			})
		}}
		// The demo's messages come only with -demo-notify.
		keep := func() { shade.Keep(standing(prefs.Global(), receive > 0)) }
		prefs.Subscribe(keep)
		keep()
	}
	if inBrowser {
		onTabLeft(func() bool {
			content := app.Load()
			return content != nil && content.LockHidden()
		})
		unread = &unreadCounter{tell: func() { showUnread(ui.UnreadChats(store.Chats())) }}
		unread.Changed()
	}
	store.SetChanged(func() {
		unread.Changed()
		if w := window.Load(); w != nil {
			w.Invalidate()
		}
	})
	store.StartActivities()
	if receive > 0 {
		go func() {
			defer crash.Recover("demo receive", nil)
			for range time.Tick(receive) {
				store.Receive()
				unread.Changed()
				if w := window.Load(); w != nil {
					w.Invalidate()
				}
			}
		}()
	}
	// The proxies of the demo are kept in memory, and measured by no one.
	proxies := proxy.NewStore("", nil)
	media, closeMedia := startMediaControls(prefs, catalog.T("app.title"))
	flushMedia := process.BeforeExit
	process.BeforeExit = func() {
		closeMedia()
		if flushMedia != nil {
			flushMedia()
		}
	}
	accounts := &demoAccounts{
		process: process, options: opts, phoneFirst: sim || hasSIM(),
		services: ui.Services{
			Quit:          process.CloseAll,
			Preferences:   prefs,
			Proxies:       proxies,
			PingProxy:     demoPing,
			MiniApps:      miniApps(prefs),
			Security:      protection,
			WindowLocked:  new(atomic.Bool),
			OpenWindow:    process.Open,
			OneWindow:     process.Overlay,
			OfferEmoji:    !quiet,
			MediaControls: media,
			// The demo's messages come only with -demo-notify.
			OfferNotifications: asksToNotify && receive > 0 && !quiet,
		},
		opened: func(a *demoAccount, w *appwindow.Window, content *ui.App) {
			window.Store(w)
			if a.store != store {
				a.store.SetChanged(w.Invalidate)
				return
			}
			app.Store(content)
			if openAt.ChatID != 0 {
				// The first window only: one opened again from the tray
				// stays where the user is.
				content.OpenMessage(openAt.ChatID, openAt.MessageID)
				openAt = model.MessageKey{}
			}
		},
		closed: func(w *appwindow.Window) { window.CompareAndSwap(w, nil) },
	}
	first := &demoAccount{id: demoAccountID, store: store}
	if !signIn {
		accounts.list = []*demoAccount{first}
	}
	process.Open(accounts.spec(first, signIn))
	process.Main()
}

// miniApps returns the Mini App settings kept in prefs.
func miniApps(prefs *preferences.Store) *miniappprefs.Settings {
	settings := miniappprefs.New(prefs.Global().MiniAppStorage)
	settings.SetPreferenceChanged(func(storage miniapp.Storage) {
		if err := prefs.SetMiniAppStorage(storage); err != nil {
			log.Printf("save settings: %v", err)
		}
	})
	return settings
}

func windowOptions(prefs *preferences.Store) appwindow.Options {
	global := prefs.Global()
	catalog := localization.For(global.Language)
	opts := ui.WindowEffectOptions(global)
	opts.Title = catalog.T("app.title")
	opts.Width = unit.Dp(1200)
	opts.Height = unit.Dp(760)
	opts.Locale = ui.WindowLocale(catalog)
	return opts
}

// newProcess returns the window host, which with diagnostics enabled quits on
// a signal, so that profiles are flushed, and opens the profiler window if
// asked, in the language of catalog. quit ends the process, nil for closing
// every window.
func newProcess(profile bool, profileDir string, catalog localization.Catalog, quit func()) *appwindow.Host {
	process := &appwindow.Host{Overlay: runtime.GOOS == "android"}
	process.EnableCrashDialogs()
	process.BeforeExit = ui.WaitForRecordings
	if quit == nil {
		quit = process.CloseAll
	}
	if r := diagnostics.Current(); r != nil {
		process.BeforeExit = func() { ui.WaitForRecordings(); r.Close() }
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
		go func() { <-signals; quit() }()
		if profile {
			process.Open(ui.ProfilerSpec(r, profileDir, catalog))
		}
	}
	return process
}

func expandTDataPaths(values []string) ([]string, error) {
	var paths []string
	for _, value := range values {
		info, err := os.Stat(value)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			paths = append(paths, value)
			continue
		}
		entries, err := os.ReadDir(value)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".zip") {
				paths = append(paths, filepath.Join(value, entry.Name()))
			}
		}
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil, errors.New("no tdata zip archives found")
	}
	return paths, nil
}

// checkAccounts adds the imports, loads every account without a window and
// prints what it loaded.
func checkAccounts(manager *account.Manager, imports []*account.TData) error {
	if err := manager.Load(); errors.Is(err, security.ErrLocked) {
		return errors.New("-check: local data is protected; unlock it in the window, -check cannot ask for the password")
	} else if err != nil {
		return err
	}
	for _, t := range imports {
		if _, err := manager.ImportTData(context.Background(), t); err != nil {
			return err
		}
	}
	accounts := manager.Accounts()
	if len(accounts) == 0 {
		return errors.New("-check needs an imported or saved account")
	}
	fmt.Printf("accounts: %d\n", len(accounts))
	for i, a := range accounts {
		store := tgstore.New(nil)
		if err := manager.Run(context.Background(), a, func(ctx context.Context, api *tg.Client) error {
			return store.Load(ctx, api)
		}); err != nil {
			return fmt.Errorf("account %d: %w", i+1, err)
		}
		fmt.Printf("account %d: ", i+1)
		printSummary(store)
	}
	return nil
}

// openFavicons returns the icons of the sites the client opens in the
// browser of its Mini Apps, kept beside the settings.
func openFavicons() *favicons.Store {
	dir := ""
	if config, err := os.UserConfigDir(); err == nil {
		dir = filepath.Join(config, "komarugram-go", "favicons")
	}
	return favicons.New(dir)
}

// openPeerBadges returns the marks of exteraGram, AyuGram and KomaruGram, which
// read their lists unless the settings hide them.
func openPeerBadges(prefs *preferences.Store, accounts func() []string) *peerbadges.Registry {
	dir := ""
	if config, err := os.UserConfigDir(); err == nil {
		dir = filepath.Join(config, "komarugram-go", "peer_badges")
	}
	reg := peerbadges.New(dir)
	reg.Start(context.Background(), func() (arrows, faces bool) {
		if prefs == nil {
			return true, true
		}
		return prefs.PeerMarksWanted(accounts())
	})
	return reg
}

// newManager returns an account manager that connects through the proxy the
// link names, or directly if it is empty.
func newManager(link string, protection *security.Manager) (*account.Manager, error) {
	manager, err := account.NewManager(account.TDesktop(), protection)
	if err != nil {
		return nil, err
	}
	if link == "" {
		return manager, nil
	}
	p, err := proxy.Parse(link)
	if err != nil {
		return nil, fmt.Errorf("-proxy: %w", err)
	}
	if err := manager.UseProxy(&p); err != nil {
		return nil, err
	}
	return manager, nil
}

// newProxies returns the proxies the user keeps, which the manager connects
// through, the one in use at any time. The link of the command line or of the
// environment is the one in use, over the list's, and is not kept in it.
func newProxies(manager *account.Manager, protection *security.Manager, link string) (*proxy.Store, error) {
	path, err := proxy.DefaultPath()
	if err != nil {
		return nil, err
	}
	store := proxy.NewStore(path, protection)
	if link != "" {
		p, err := proxy.Parse(link)
		if err != nil {
			return nil, fmt.Errorf("-proxy: %w", err)
		}
		if err := store.Force(&p); err != nil {
			return nil, err
		}
	}
	follow := func() {
		var use *proxy.Proxy
		if p, ok := store.Active(); ok {
			use = &p
		}
		if err := manager.UseProxy(use); err != nil {
			log.Printf("proxy: %v", err)
		}
	}
	follow()
	store.Subscribe(follow)
	return store, nil
}

// printSummary tells what was loaded without printing anything personal.
func printSummary(store *tgstore.Store) {
	me := store.Me()
	kinds := map[model.ChatKind]int{}
	unread, pinned, muted := 0, 0, 0
	chats := store.Chats()
	for _, c := range chats {
		kinds[c.Kind]++
		if c.Unread > 0 {
			unread++
		}
		if c.Pinned {
			pinned++
		}
		if c.Muted {
			muted++
		}
	}
	fmt.Printf("profile: name %v, username %v, bio %v\n", me.FirstName != "", me.Username != "", me.Bio != "")
	fmt.Printf("chats: %d (users %d, saved %d, bots %d, groups %d, channels %d), pinned %d, unread %d, muted %d\n",
		len(chats), kinds[model.KindUser], kinds[model.KindSaved], kinds[model.KindBot],
		kinds[model.KindGroup], kinds[model.KindChannel], pinned, unread, muted)
	candidates := store.FolderDialogs()
	for i, f := range store.Folders() {
		n := 0
		for _, c := range candidates {
			if f.Contains(c) {
				n++
			}
		}
		fmt.Printf("folder %d: %d chats\n", i+1, n)
	}
}

// trayBalloon shows notifications by the tray icon once there is one.
type trayBalloon struct{ icon atomic.Pointer[tray.Tray] }

func (b *trayBalloon) Notify(title, text string, sound bool, avatar image.Image) error {
	if icon := b.icon.Load(); icon != nil {
		return icon.Notify(title, text, sound, avatar)
	}
	return tray.ErrUnsupported
}

// followLanguage words what windows show by themselves on failures in the
// language of the settings, as it changes.
func followLanguage(p *preferences.Store) {
	appwindow.SetLanguage(p.Global().Language)
	p.Subscribe(func() { appwindow.SetLanguage(p.Global().Language) })
}

// demoMessage is the message -demo-open names: "CHAT", "CHAT/MESSAGE", "dir",
// the chat of -demo-dir's files, or a landmark of the demo's history; none for
// an empty value.
func demoMessage(store *mockstore.Store, value string) (model.MessageKey, error) {
	if value == "" {
		return model.MessageKey{}, nil
	}
	chat, message, hasMessage := strings.Cut(value, "/")
	if id, err := strconv.ParseInt(chat, 10, 64); err == nil {
		key := model.MessageKey{ChatID: id}
		if hasMessage {
			n, err := strconv.Atoi(message)
			if err != nil || n <= 0 {
				return model.MessageKey{}, fmt.Errorf("%q is not a message ID", message)
			}
			key.MessageID = model.MessageID(n)
		}
		return key, nil
	}
	if value == "ephemeral" {
		store.AddEphemeral()
		return model.MessageKey{ChatID: mockstore.DemoEphemeral}, nil
	}
	if value == "gigagroup" {
		store.AddGigagroups()
		return model.MessageKey{ChatID: mockstore.DemoLargeGroup}, nil
	}
	if value == "dir" {
		if !store.HasDir() {
			return model.MessageKey{}, errors.New("dir is the chat of -demo-dir, which is not given")
		}
		return model.MessageKey{ChatID: mockstore.DemoDirChat}, nil
	}
	if key, ok := store.Landmark(value); ok {
		return key, nil
	}
	return model.MessageKey{}, fmt.Errorf("%q is neither CHAT/MESSAGE nor one of %s", value, strings.Join(mockstore.Landmarks(), ", "))
}

// demoPreferences are the demo's settings, in memory: those out of the box,
// with what the JSON file at path changes over them, for none but "".
func demoPreferences(path string) (*preferences.Store, error) {
	if path == "" {
		return preferences.Memory(), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return preferences.MemoryFrom(b)
}
