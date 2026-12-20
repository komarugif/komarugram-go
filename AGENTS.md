# AGENTS.md

Start here. This file is for AI agents working in this repository: what to
read, what to run, and what not to break. `docs/README_FULL.md` is the human
documentation of the same things at length; read its sections only when a
task needs them.

## What this is

A Telegram desktop client in Go on Gio (module `komarugram`), a replacement for
Telegram Desktop (tdesktop) that works offline from its local cache, plus
`kitchen`, a demo of widgets. The maintainer writes in Russian: answer in
Russian; code, comments and docs are in English.

| Path | What |
|---|---|
| `cmd/messenger` | Entry point; `account_host.go` runs accounts, windows and their stores |
| `cmd/render-all` | Renders every screen of the render tests into one directory |
| `cmd/test-failures` | Reads `go test -json` and tells what failed: each test with its own output, the tests a dying package was running, builds that failed ("Tests") |
| `cmd/haiku-build` | Builds the messenger on Haiku itself, patching the modules that need it (`docs/BUILD_HAIKU.md`) |
| `cmd/msix-build` | Builds the Windows client as an MSIX package and signs it, by default with a self-signed certificate it keeps (`docs/BUILD_MSIX.md`) |
| `cmd/uinput-pointer` | Moves the pointer and clicks through `/dev/uinput`, for live checks under Wayland, where nothing may warp it (Linux; "Testing the app live") |
| `cmd/registration-table` | Smooths user ids with the days their accounts were registered into the table the info estimates a registration by; the points are kept out of the repository |
| `cmd/hint-images` | Draws the handwritten hints the client shows as pictures (text in a font given, an arrow drawn by hand), so that it carries no handwritten font |
| `cmd/language-names` | Writes the names of the languages Telegram translates into, in every language CLDR names them in, packed with zstd (`internal/messenger/langnames/names.zst`), from `golang.org/x/text`'s tables, which the client does not link |
| `cmd/emoji-pack` | Makes the catalog of emoji packs built into the client (`official`: Telegram Desktop's emoji sets, pinned to commits), and catalogs of a directory |
| `internal/messenger/ui` | All messenger UI. Components: `docs/UI_COMPONENTS.md` |
| `internal/messenger/tgstore` | `model.Store` backed by Telegram (gotd): chats, history, search, updates |
| `internal/messenger/historycache` | Per-account SQLite cache: messages (JSON), media, layouts, FTS5 search index |
| `internal/messenger/{fonts,emojipacks}` | Font files of the user's own; emoji packs of a catalog, installed beside the settings |
| `internal/messenger/account` | Registry, sign-in, tdata import, one client per auth key |
| `internal/messenger/proxy` | The proxies the user keeps (MTProto, SOCKS5, Telegram over WebSocket): links, the resolvers that connect through them, ping, the saved list |
| `internal/messenger/model` | Data types and the interfaces the UI reads |
| `internal/messenger/photoedit` | The media editor without its interface: what was done to a picture, and how it is drawn, the same for the view, a photo and FFmpeg |
| `internal/messenger/{security,securedb}` | TPM-sealed key, encrypted SQLite (Adiantum VFS) |
| `internal/messenger/mockstore` | Demo store for `-demo` |
| `pkg/*` | Reusable parts: `dcpool` (download connections), `tdata`, media decoders |
| `third_party/gio-mw` | Fork, wired with `replace`; changes go in its `LOCAL_CHANGES.md` (`third_party/gio-mw/…`) |
| Gio fork | Not in the tree: [github.com/komarugif/gio](https://github.com/komarugif/gio), wired with `replace gioui.org => github.com/komarugif/gio <version>` in `go.mod`; changes go in its `LOCAL_CHANGES.md` (paths like `komarugif/gio/app/…` in the docs are in that repository). To change it see "Changing the Gio fork" |
| `tdesktop`, `ayugram`, `materialgram`, `komarugram`, `telegram-android` | Not in the repository, and ignored by git: local clones of Telegram Desktop, three of its forks and Telegram for Android, made when needed (see "Telegram sources") |

## Read before

- Where we stand: `docs/ARE_WE_TDESKTOP_YET.md` — an honest, section-by-section inventory of what the client covers against the current Telegram Desktop, and where it does not. Porting rules now live in `docs/TECH_DEBT.md`; so do the open tails.
- The wallet (should it ever come in): `docs/GRAM_WALLET.md` — what Telegram's Money/Gram wallet is, how `wallet-engine` and the `wallet.*`/`toncenter.*` TL layer work, and what porting it here would take.
- Inline bots (`@bot query`): `docs/INLINE_BOTS.md` — the protocol, how Telegram Desktop, Android, iOS and WebK differ, what the client has, and the plan in stages.
- UI work: `docs/UI_COMPONENTS.md`. Reuse `surface`, `tabRow`, `folderChip`,
  `modal`… instead of new widgets; check the result by looking at it.
- Telegram behavior (errors, limits, flows): how Telegram Desktop and the
  forks do it, in `*/Telegram/SourceFiles`, widgets in `*/Telegram/lib_ui`,
  and https://core.telegram.org/api. Clone what you need first, without
  asking: see "Telegram sources". Look at both forks for a feature
  to port: it may be one fork's own, as AyuGram's snapshots are.
  Telegram for Android is the second reference, for what Telegram Desktop
  lacks or does differently (`TMessagesProj/src/main/java/org/telegram`;
  its strings in `TMessagesProj/src/main/res/values/strings.xml`).
  Texts shown to the user are keys of `internal/messenger/localization`,
  in its `languages/*.strings`, and map to tdesktop's `lng_…` keys in its
  `telegram_keys.strings`: `docs/LOCALIZATION.md`.
- Performance or memory: `docs/PROFILING.md`; README "Pitfalls".

## Commands

```sh
go build -o /dev/null ./cmd/messenger          # never leave binaries in the tree
go vet ./internal/... ./cmd/... ./pkg/...
# every run of tests goes through cmd/test-failures ("Tests"):
# -short between commits, without it before a push
go test -json -short ./internal/... ./cmd/... ./pkg/... | go run ./cmd/test-failures
gofmt -l internal cmd pkg
go vet gioui.org/app                           # the Gio fork, by its import path
go run ./cmd/messenger -demo                   # no account needed
go run ./cmd/render-all [dir]                  # every render test, into one directory
```

Commands here are for a POSIX shell; in PowerShell, set a variable with
`$env:NAME = "value"` before the command.

These cross-builds must keep working:

```sh
go build -tags nowayland ./cmd/messenger       # also nox11, novulkan
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o /dev/null ./cmd/messenger ./cmd/kitchen
GOOS=windows GOARCH=arm64 CGO_ENABLED=0 go build -o /dev/null ./cmd/messenger
```

On Windows systems that do not support cgo, build only the Windows version of the application;
it does not require cgo, whereas the other builds do—though they are not mandatory.

Render tests save PNGs when their variable is set, and are skipped
otherwise, so `go test` never runs them: `COMPOSER_PNG` (with
`COMPOSER_VIEW`), `COMPOSER_MOTION_PNG`, `SETTINGS_PNG` (with
`SETTINGS_SECTION`), `WALLET_PNG` (with `WALLET_SECTION`), `ACCOUNTS_PNG_DIR`, `PHONE_PNG_DIR`, `SESSION_PNG_DIR`, `SESSIONS_PNG`, `DOWNLOADS_PNG`, `NEWS_SETTINGS_PNG_DIR` (the feed's settings and hidden channels), `NEWS_TRANSLATE_PNG` (a post of the feed translated), `TRANSLATE_PNG_DIR` (the automatic translation: For You's offer, a post the feed translated, the feed's settings, a chat's bar and its menu, the language picker), `FORUM_PNG`, `COMMUNITY_PNG`, `CHAT_PREVIEW_PNG`,
`STICKER_SET_PNG_DIR`, `MENU_PNG`, `REACTED_PNG`, `VIEWER_PNG` (with
`VIEWER_ZOOM`, `VIEWER_PROFILE`, `VIEWER_GIFS`, `VIEWER_STORIES`, `VIEWER_SAVE_GIF`, `VIEWER_BOX`, `VIEWER_EDIT`, `VIEWER_TIP`, `VIEWER_AVATAR`, `VIEWER_DARK`, `VIEWER_BLUR`, `VIEWER_HOVER`, `VIEWER_SPEED`), `PLAYER_PNG`, `COMMENTS_PNG`, `UNWRAPPED_PNG`,
`SERVICE_PNG`, `INLINE_PNG_DIR` (inline bot results), `GIFT_PNG_DIR` (gifts, locations and contacts in the history), `POLL_PNG`, `JUMP_PNG_DIR`, `RESERVE_PNG`, `SKELETON_PNG_DIR`, `TILE_FIT_PNG`, `PROFILER_PNG_DIR`, `PINNED_PNG`, `BUBBLE_FIT_PNG`, `MEDIA_INSET_PNG`, `MEDIA_TIME_PNG`, `CHAT_SEARCH_PNG`, `SHOT_PNG`, `PROFILE_PNG_DIR`,
`SAVED_EMPTY_PNG`, `SHARED_PNG`, `REGISTRATION_OFFER_PNG`, `STORAGE_PNG_DIR`, `USAGE_PNG_DIR` (Data and Storage → Storage Usage: themes, widths, a chat, selection, the states, the Mini App profiles, the pointer over the ring, a legend row and a chat), `TOAST_PNG_DIR`, `AUDIO_PNG_DIR`,
`EFFECTS_PNG_DIR` (the spoilers' particles and a deleted message leaving, frame by frame),
`FRAME_PNG_DIR` (the window's own frame, in `internal/appwindow`), `PANIC_PNG_DIR` (the window of a panic, there too) (see
`docs/UI_COMPONENTS.md`). Run the one of the screen you changed, and look
at the PNG. `SEMANTICS_DIR` saves the semantic trees of the window's
screens as text, the way tests and screen readers find controls
(`docs/UI_COMPONENTS.md`, "Semantics"). `KOMARUGRAM_FONT`, `KOMARUGRAM_FONT_EXTRA`,
`KOMARUGRAM_FONT_MONO` and `KOMARUGRAM_FONT_EMOJI` name a font file for the
text, for what it lacks, for code and for emoji, over the settings: in the
client and in the render tests alike (`internal/messenger/fonts`).
`KOMARUGRAM_EMOJI_SET` names the directory of an emoji pack to draw emoji
with, there too, and `KOMARUGRAM_EMOJI_PACKS` a catalog of packs for the
settings to offer in place of the one built in, a directory or a URL
(`cmd/emoji-pack` makes both). `KOMARUGRAM_MASCOT` is where the
settings' About section takes the mascot's scenes, a folder or a URL with
`index.json`, over their repository
([clawd-animations](https://github.com/komarugif/clawd-animations)).
`go run ./cmd/render-all [dir]` renders all of them, every
variant, into one directory (about a minute; `komarugram-renders` in the
system's temporary directory by default; `-only composer` for some of
them). Two runs draw the same pixels, so `-compare DIR` lists the renders
that differ from an earlier run's in `DIR`, each with the box of what
changed: the renders of a change against those of the commit before it
show what the change reached. Nothing keeps references: the project is in
active development, and a difference is for looking at, not a failure.
A render test draws inside `rendering` (`render_clock_test.go`): a clock
of the test's own from 2000-01-01 UTC, no programs of the system, no
D-Bus. What a new one draws must not hang on the world outside the
clock, or on chance: see `docs/UI_COMPONENTS.md`, "Renders that
compare".

When a change reaches much of the UI at once (a shared component such as
`surface`, `modal`, `toast` or `pill`, the theme, typography, spacing,
the history's layout), run `cmd/render-all`, look over the PNGs of the
places it touches, and remind the maintainer to look them over too.

`pkg/h264`'s test needs `KOMARUGRAM_AVCDEC` set to the absolute path of an
`avcdec.wasm` ([libavcodec-wasm](https://github.com/komarugif/libavcodec-wasm)),
`pkg/aac`'s and the M4A voice message's `KOMARUGRAM_AACDEC`, of an
`aacdec.wasm` ([fdk-aac-wasm](https://github.com/komarugif/fdk-aac-wasm)), and
`pkg/langid`'s `KOMARUGRAM_LANGID`, of a `langid.wasm`
([fasttext-wasm](https://github.com/komarugif/fasttext-wasm)): these
modules are not in this repository, and the client fetches them
(`internal/messenger/wasmmodule`; the client also takes them as `.wasm.zst`,
the tests as they are).

## Tests

Agents run what a change needs, and work out the command for it; the
maintainer runs the whole set, on a machine faster than an agent's.

- **Between local commits:** the build (and the cross-builds that code of
  a platform needs), `go vet`, `go test -short` (through
  `cmd/test-failures`, as every run below), and the tests and the
  renders of the place changed, by name (`-run`, `SETTINGS_SECTION=…`).
  Not the whole set.
- **Before a push or a pull request:** the whole set: `go test` without
  `-short`, `go run ./cmd/render-all` and a look at the renders of the
  places touched, and the integration tests by their variables. Where
  memory is short, with the settings of `docs/BUILD_LOW_MEMORY.md`.
- **`-short` skips what is dear.** A test that draws frames, starts a
  program of the system (a browser, FFmpeg, a player) or waits on the
  clock skips itself when `testing.Short()`, in its harness's constructor
  rather than in each test: `skipFrames(t)` in the UI's harnesses,
  `testenv.Integration(t, …)` and `testenv.Waits(t, …)`
  (`internal/testenv`) elsewhere. A test that takes over about a second
  needs a reason.
- **Read the failures from events, not from the tail of the text.** A run
  of many packages prints thousands of lines, tests in parallel interleave
  them, and a package killed by a panic in a goroutine or a timeout says
  why under the test it was running, not under `--- FAIL`: `tail`, `head`
  and a `grep` of the text lose it, and the run must then be made again,
  often without failing again. Every run of tests goes through
  `cmd/test-failures`, whatever its flags and packages, the whole set
  and one package alike:
  `go test -json [flags] [packages] | go run ./cmd/test-failures`
  (in a POSIX shell and in PowerShell alike). It prints each failed test
  with all it printed, the output of the tests a dying package was
  running, the builds that failed and a line of counts, exits 1 on a
  failure, and keeps the whole stream in a file of the system's
  temporary directory, which its last line names (`-o` names another,
  outside the tree): read that file again rather than run again. Do not
  cut its output. Only `-v` of one test, read as it runs, goes without
  it. A test that failed once and passed after is flaky, not fixed:
  name it, with what it printed, and find why.

Writing them:

- **A test of a breakage is for one that reached `main` or a user.** One
  made and mended in the same session is the work, and needs none. Such a
  test fails without the fix: break the code, run, restore.
- **Test behaviour, not the geometry of the moment.** What the user sees
  or does, and what must hold (no panic, no leak, the right request to
  Telegram). The look is for the renders, which a person looks at; pixels
  and clicks at fixed coordinates only for what broke for real.
- **A new component with elements that react to hover gets renders with
  the pointer over them.** A render with no pointer shows no hover, so a
  state layer that spills past its row's inset or corners goes unseen.
  Move the pointer onto each kind of such element (`hoverLabel`, after
  the component has stopped moving: a pointer resting where a row slides
  in later is not over it), draw the frame that sees the hover and the
  ones its layer fades in over, save the PNG and look at it. A design
  ported from elsewhere is drawn with the components already here
  (`surface` with its `area` and `radius`), not with code of its own.
- **Tests are not kept for ever.** A feature redone has its tests rewritten
  or deleted in the same change.
- **A harness builds what it tests the way the client does**, one for an
  area, not one for each test: `newSettingsApp` is `New` on the demo's
  store. A harness of its own drifts from the client.
- **Frames run on a clock of the test's, a frame's time at a time, with one
  theme for the test (`testTheme`).** A theme made for each frame makes a
  text shaper each frame, and lays all text out from scratch, five times as
  slow. A frame on the real clock passes or fails by how fast frames are
  drawn; some harnesses still draw on it.
- **A test waits for what it needs, not for a number of frames**
  (`waitFor`): what a goroutine does comes when it comes, later on a
  machine of one core. Check a test that waits with `GOMAXPROCS=1`.

## Rules

- **OpenAI Codex must generate a description for each commit** and append
  `Co-authored-by: codex <codex@openai.com>` as the final line of the commit
  message, separated from the description by a blank line. This rule is
  Codex's own: it does not mean that only Codex may write commits. Other
  agents write their commits' descriptions themselves and end them with
  the `Co-authored-by` line their own rules give, not Codex's.
- **The README files in the root (`README.md`, `README_RU.md`) change only
  with the maintainer's consent.** Propose the text instead; when a change
  is agreed, make it in both languages.
- **Third-party licenses are in `docs/THIRD_PARTY_LICENSES.md`**, not in
  the READMEs: a dependency, embedded file or downloaded module gets its
  row there when it comes in.
- **`assets/dependencies.txt` names the versions the settings' About
  section shows** (Gio, gotd, wazero): when go.mod changes one of them,
  change it there too. `go test ./assets` compares the two.
- **Dependencies are the maintainer's choice.** Do not add a Go module, a
  library or a tool the build or the app needs on your own. Propose the
  options with their trade-offs — for a decoder of media from strangers,
  a C library compiled to wasm and run in `pkg/sandbox` beside a pure-Go
  one, saying which runs outside the sandbox — and wait for the choice. A
  direction agreed ("a small audio library") still leaves the library to
  choose.
- **Root causes, not workarounds.** Measure before and after; say what was
  verified and what was not.
- **Live-test on the operating system you work on.** The project is
  developed on Linux, Windows and macOS alike: keep code and tools portable (Go,
  not shell, for tools in `cmd`), and say which systems a change touches
  and was not checked on, for someone who uses them. macOS is
  supported as well.
- **Memory is a feature.** The app must give memory back to the OS (hidden
  windows drop their GPU context, `malloc_trim` after a window closes). When
  RSS grows but the Go heap does not, look at the native side.
- **Binary size.** Compare stripped builds (`-ldflags='-s -w'`) after adding
  a dependency. Nothing may call `reflect.Type.Method`/`MethodByName` (godbus
  `Export` did, and doubled the binary through gotd's `tg`).
- **One connection per auth key, main sessions only on the main DC.** Two
  clients on one key, or parallel sessions to the main DC's non-media
  addresses, make Telegram kill the key with `AUTH_KEY_DUPLICATED`. `dcpool`
  sends downloads from the home DC to its media-only addresses for this.
- **Accounts on a developer's machine are their real ones.** Read-only calls are fine for
  testing; never send, edit or delete. Don't search public posts: each search
  spends one of the day's free searches.
- **Found messages are not saved to history.** The cache keeps each chat's
  history without gaps; single messages from search would break that.
- **A change to how high messages are laid out bumps `rendererRevision`**
  (`internal/messenger/ui/send_state.go`): the cache keeps each row's
  height under its `RenderEnvironment`, and the history is placed by the
  heights kept. Paddings, wraps, what goes on a line of its own: a height
  kept from before is wrong, and the history jumps when the row is laid
  out. Both of its values change, to ones not used before.
- **SQLite payloads are JSON BLOBs:** `json_extract(CAST(payload AS TEXT), …)`.
  FTS5 is registered for every connection in `historycache` (`AutoExtension`);
  its triggers need it.
- **The overlays drawn over the whole window join `newsPage.placeSite`'s
  visibility check** (`internal/messenger/ui/news_site.go`): the site panel
  beside the news feed hosts a webview in a child window of the
  application's own, and a child window covers everything the application
  draws — so an overlay that covers the panel too (the news preview, the
  feed's settings, the interests: all drawn in the window's overlay layer)
  hides the webview while it is shown, while an overlay clipped to the
  feed column (the feed's own menus) cannot reach the panel and leaves the
  webview alone. The tests of the panel (`news_site_test.go`) assert both.
- **Tests follow "Tests" above:** what to run when, and which to write.
- **Programs are started with `program.Command`**, not `os/exec`: on
  Windows a console program started otherwise flashes a console window.
- **The build scripts run with no flags added, and are the maintainer's.**
  `cmd/appimage-build`, `cmd/haiku-build`, `cmd/msix-build`, `cmd/windows-build` and
  `cmd/haiku-setup.sh` are what users are told to run: `go run ./cmd/<name>`
  works as it stands, and a flag, a variable or a step users must now add
  is a break. Do not change what a script does, needs or is called with
  without the maintainer's approval.

## Changing the Gio fork

The fork is a repository of its own, so a change to it is two steps. Clone it
beside this one (`git clone https://github.com/komarugif/gio ../gio`), and
work with `go.work` at the parent of both, or with a temporary
`replace gioui.org => ../gio`; do not commit that line. Commit and push the
change in the fork (with its `LOCAL_CHANGES.md`), then point this repository
at the commit:

```sh
V=$(go list -m -f '{{.Version}}' github.com/komarugif/gio@<commit>)
go mod edit -replace=gioui.org=github.com/komarugif/gio@$V
go mod tidy
```

and commit `go.mod` and `go.sum` here with the change that needs it. Its
sources are read-only in the module cache (`go list -m -f '{{.Dir}}' gioui.org`).

## Gio in short

- Handle input at the top of `Layout` (or in `Update`), before drawing what it
  changes; otherwise nothing redraws until the next event.
- Zero `gtx.Constraints.Min` before content that should take its own size.
- Each window has its own goroutine and GPU context; stores are shared and
  must be safe for concurrent use.
- On X11, `Window.Run`/`Option` run on the caller's goroutine: anything a
  driver method uses must be set before `SetDriver`.
- Never call another window's `Option`, `Perform` or `Run` from a window's
  goroutine and wait: on macOS one main thread serves every window, and
  while it hands an event to one it runs only that window's calls, so both
  hang. Use `appwindow`'s `SetTitle` and `PerformLater`.

The full list, with the story behind each item, is README_FULL.md "Pitfalls met while
working on this code".

## Panics

A panic in a frame is caught (`crash.Guard` in `internal/appwindow`): the
frame is dropped, the panic reported, and the window draws again. What
keeps it from coming back:

- **A goroutine starts with `defer crash.Recover(where, handle)`**, and
  `handle` tells whoever waits that the work failed: it sends the
  `*crash.Panic` (an `error`) where the result would go. Unrecovered, a
  panic in a goroutine ends the process; recovered without a word, it
  leaves the UI waiting for ever.
- **No lock held across a call that may panic.** Take what the lock guards,
  unlock, then act (show a toast, call the playback); or unlock in a
  `defer`, in a closure when the function goes on. A lock left held hangs
  every frame after the panic.
- **What a frame leaves half done must be safe to meet in the next one.**
  A flag set for the length of a layout (`layingOut`) is cleared after it,
  not in a `defer`, so that `App.RecoverFrame` (`recovery.go`) knows where
  the panic was.
- **An overlay that can fail on what it shows closes itself on a panic**,
  from `App.RecoverFrame`, as the media viewer and a settings subsection
  do. Elsewhere the window tries the frame once more, then closes all
  over its list of chats.
- **Calls on the content from the window's loop outside a frame** (focus,
  suspension, drops of files) go through its `tell`, which guards them.
- **Data from Telegram and from files can lack anything**: a video without
  a thumbnail, media without a size. Check before dereferencing it.
- **Test a recovery with a fault injected in the real layout**
  (`recovery_test.go`), and draw the frames after it: a test that only
  calls `RecoverFrame` misses state the panic left behind.

## Testing the app live

- `-demo` runs on made-up data, without an account; nothing it does
  reaches Telegram. `-demo-open` opens a chat at a message, by
  `CHAT/MESSAGE` or by the name of one of the demo's (`album`, `sticker`,
  `voice`… : `mockstore.Landmarks`), at the top of the history; `-demo-quiet`
  skips the demo's emoji pack offer:
  `messenger -demo -demo-quiet -demo-open sticker`.
- **Set the demo's settings with a file, not through its Settings page:**
  `-demo-settings FILE` takes JSON of `settings.json`'s form over the
  defaults, in memory alone (nothing is saved), with only what it
  changes: `{"global": {"theme": 2, "language": "en", "video_player":
  "internal"}}`; the demo's account is `""` under `"accounts"`.
  `messenger -demo-settings-defaults` prints every setting at its
  default, in that form, to copy from; what each means is in
  `internal/messenger/preferences` (`Global`, its comments and
  constants). A field the client does not know, a value it does not
  take, or a bad version stops the demo with the reason (inside
  `ghost`, whose reader is its own, an unknown field passes unseen).
  The demo starts with them, as a user's saved settings would; the
  settings it changes while it runs are lost when it ends.
- `-no-integrations` makes the client find no FFmpeg, player or browser on
  the system, only the paths set in the settings: the way to see it as on a
  machine without them.
- Run the built binary from a scratch directory in the background. The
  demo's sticker and video, and the kitchen's pages, read `assets/` from
  the working directory: start those from the repository's root, the
  binary still built outside the tree.
- Local data is in the user's configuration directory, `komarugram-go` in
  it (accounts, sessions, `history.db.*`), crash reports in the cache
  directory's `komarugram-go/crashes`: `~/.config` and `~/.cache` on Linux,
  `%AppData%` and `%LocalAppData%` on Windows.
- **Claude Desktop on Windows sees `%AppData%` and `%LocalAppData%` through a
  layer of its own.** It is an MSIX package, and a shell it starts reads the
  real profile but writes, renames and deletes into
  `%LocalAppData%\Packages\Claude_*\LocalCache`: what an agent did to
  `%AppData%\komarugram-go` is there only, and the maintainer's Explorer and
  programs do not see it (a "moved" account was a fresh profile to the
  maintainer, and `sign-in returned no user`). Do not move, copy or delete
  the client's local data from an agent's shell, and do not take your own
  listing of it for the maintainer's: give the steps, or put the files in a
  folder outside AppData (the Desktop, the repository) to move. An auth key
  left in the layer is a copy of the real one: remove it. The same goes for
  `-tdata` imports and live checks with the maintainer's account run from
  an agent's shell: they write there too.

On Linux under X11 (checked on XFCE):

- Stop the client with `pkill -x messenger`: `pkill -f <path>` also
  matches, and kills, the shell that runs it.
- Drive a window with `xdotool mousemove --window <id> x y click 1` (client
  coordinates) and `xdotool type`; find it by its title with `wmctrl -l`
  (Gio's windows carry no PID there, `wmctrl -lp` shows 0); screenshot the
  active window with `xfce4-screenshooter -w -s file.png`. The screenshot
  has the window's title bar, about 24 px, above the client area: take it
  off a point read from it before clicking there.
- What the client saves goes into the user's downloads and pictures, which
  `user-dirs.dirs` names: run it with `XDG_CONFIG_HOME` at a directory
  whose `user-dirs.dirs` names scratch ones (`XDG_DOWNLOAD_DIR`,
  `XDG_PICTURES_DIR`).
- Close windows with `wmctrl -i -c <id>`, not `xdotool windowclose`: Gio never
  sees a `DestroyEvent` then.
- The tray (SNI) can be called over D-Bus: `busctl --user call
  org.kde.StatusNotifierItem-<pid>-1 /StatusNotifierItem
  org.kde.StatusNotifierItem Activate ii 0 0`.
- The instance socket is `$XDG_RUNTIME_DIR/komarugram-go.sock`; a path over 107
  bytes fails, so point `XDG_RUNTIME_DIR` at a short symlink when needed.

On KDE Plasma under Wayland (checked on Plasma 6.8, KDE neon, in a VM): the
points above on stopping the client, scratch downloads, the tray and the
socket hold here too. Find out which session you are in with
`echo $XDG_SESSION_TYPE $XDG_CURRENT_DESKTOP`. The tools come from the
distribution: `sudo apt install xdotool wmctrl imagemagick ydotool kdotool`
(`kdotool` from KDE neon's repository; `spectacle`, `qdbus6` and
`kscreen-doctor` come with Plasma).

- **Drive the client through XWayland by default**: started without
  `WAYLAND_DISPLAY`, Gio opens an X11 window, and the X11 tools above
  work on it; XTEST's input reaches XWayland's clients only, not the
  user's Wayland windows:
  `env -u WAYLAND_DISPLAY <binary> -demo -demo-quiet`. A crash leaves a
  report in `~/.cache/komarugram-go/crashes`, which the next start shows
  in a dialog: remove the reports of your own runs.
- Its window: `xdotool search --classname '^messenger$'` (Gio's X11
  windows carry no PID: with other agents' clients open, yours is the
  one not in the list taken before starting it). Activate it
  before typing (`xdotool windowactivate --sync <id>`), click in client
  coordinates (`xdotool mousemove --window <id> x y click 1`, `click 4`
  and `5` for the wheel), and screenshot its client area, without the
  title bar, with `import -window <id> file.png` (ImageMagick): a point
  read from the PNG is the point to click. `xwininfo -id <id>` gives its
  place and size, and `wmctrl -i -c <id>` closes it.
- `xdotool type` of Cyrillic switches the session's layout to the
  Russian one, and what it types before the switch comes out as Latin
  keys (`привет` as `ghbdtn`, `Анна` as `Fyyf`), at `--delay 30` and at
  `--delay 150` alike; typed again, it comes out right. Look at the
  result, and put the layout back afterwards: see the layout point
  below.
- XTEST's input goes to whatever X window is under it: once the client's
  window is gone, `windowactivate` fails, and what follows lands
  elsewhere. Check that the window is there (`wmctrl -l`) before a run
  of clicks and keys.
- `-demo` is one window with no account host behind it: closing the main
  window ends the process, the music player's window too.
  What must go on without the main window is checked by the tests, not
  in the demo.
- **Natively under Wayland**, for what depends on it (the surface's size,
  scaling, the clipboard, decorations): `kdotool` finds windows through
  KWin (`kdotool search --all --pid <pid> --class messenger`, by the PID
  of the client you started: other agents' clients may be open too;
  `getwindowgeometry`, `windowactivate`, `windowclose`,
  `getmouselocation`), and
  `spectacle -b -n -a -e -S -o file.png` saves the active window's client
  area. KWin draws the title bar, 28 px here: the client's origin on the
  screen is the window's position from `getwindowgeometry` plus that
  bar's height.
- Native input goes through `/dev/uinput`, which the user's session may
  write to (`getfacl /dev/uinput`), as a real device, in screen
  coordinates, with the user's own pointer: say so before using it.
  `ydotool key` and `ydotool type` work; `ydotool mousemove` of Ubuntu's
  0.1.8 does not: it moves the pointer to the corner and then by x, y,
  and KWin keeps only the first move, so the pointer stays at (1, 1).
  `cmd/uinput-pointer` moves and clicks instead: a uinput mouse of
  absolute position, the size of the screen (`kscreen-doctor -o`), that
  does the actions given and goes. Build it outside the tree, and give
  points of the client with `-origin` at its origin on the screen:
  `uinput-pointer -origin 360,87 move 250 258 click`; `glide X Y MS`
  between `down` and `up` drags, `click right`, `wheel N` (up for N > 0).
  Each run adds a mouse, which KWin takes ~100 ms to use (it waits
  500 ms): give a run all the actions of a step.
- `ydotool` sends key codes, which the active layout turns into text:
  with the Russian layout `hello` came out as `руддщ`. The layout is
  `qdbus6 org.kde.keyboard /Layouts org.kde.KeyboardLayouts.getLayout`
  (an index into the layouts in `~/.config/kxkbrc`) and `setLayout <n>`;
  put back the layout found.
- Not tried here, and said not to work on KWin: `grim` (wlroots' screen
  capture only) and `wtype` (a virtual keyboard protocol KWin does not
  offer to clients).

## Telegram sources

Telegram Desktop is the reference for Telegram's behavior, texts and UI,
AyuGram, materialgram and KomaruGram are the forks features are ported from
(`docs/ARE_WE_TDESKTOP_YET.md`), and Telegram for Android is the second reference, for
what Telegram Desktop lacks or does differently. WebK (`tweb`) is the
third, for what a client does inside a browser — the wallet engine in WASM,
TON Connect (`docs/GRAM_WALLET.md`). They are not in the
repository. When a task needs one, clone it into the root under the name
below, without asking, and without its history: a shallow clone, then
remove every `.git` in it. `.gitignore` keeps these directories out of
KomaruGram's commits. Of Telegram Desktop and its forks only the
submodules `Telegram/lib_ui`, `lib_base` and `lib_tl` are needed; the
others, and `ThirdParty`, are large and can stay empty.

| Directory | Repository |
|---|---|
| `tdesktop` | https://github.com/telegramdesktop/tdesktop |
| `ayugram` | https://github.com/AyuGram/AyuGramDesktop (adds features such as message snapshots, `ayu/features/message_shot`) |
| `materialgram` | https://github.com/kukuruzka165/materialgram (restyles the UI) |
| `komarugram` | https://github.com/SvatoshGPT/komarugram (KomaruGram for Desktop, a fork of AyuGram: the Komaru faces beside names, `ayu/features/komaru`) |
| `telegram-android` | https://github.com/DrKLO/Telegram (Telegram for Android) |
| `tweb` | https://github.com/morethanwords/tweb (WebK, the web client: what a client can do in a browser — the wallet engine in WASM, TON Connect) |

```sh
git clone --depth 1 https://github.com/AyuGram/AyuGramDesktop ayugram
git -C ayugram submodule update --init --depth 1 Telegram/lib_ui Telegram/lib_base Telegram/lib_tl
# then delete ayugram/.git and the .git of each submodule
```

Of Telegram for Android only the code is kept: after the clone, delete
`TMessagesProj/src/main/assets`, everything in `TMessagesProj/src/main/res`
but `values*` and `xml`, `TMessagesProj_AppTests`, the native libraries
in `TMessagesProj/jni` (`prebuild`, `voip`, `third_party`, `sqlite`,
`openssl`; `tgnet` stays), and images, fonts, sounds and archives
(about 77 MB left of 350).

A clone that is there already may be old: pull a new one when the code it
describes has to be current.
