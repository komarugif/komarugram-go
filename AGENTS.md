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
| `cmd/cli` | The messenger in a terminal: chats, a chat's history with sending, settings (all but those of the windows alone, and its own), on the accounts and settings of `cmd/messenger`; `-demo`, `-read-only`. Shows pictures over the chat, and opens the media viewer in a window, or videos in the external player; `-tags nogio` leaves the viewer and all of Gio out |
| `cmd/render-all` | Renders every screen of the render tests into one directory |
| `cmd/test-failures` | Reads `go test -json` and tells what failed: each test with its own output, the tests a dying package was running, builds that failed ("Tests") |
| `cmd/test-full` | The run before a push: fetches the decoders' modules and, where the system has none, FFmpeg, then runs every test without `-short` and tells what failed as `cmd/test-failures` ("Tests") |
| `cmd/haiku-build` | Builds the messenger on Haiku itself, patching the modules that need it (`docs/BUILD_HAIKU.md`) |
| `cmd/msix-build` | Builds the Windows client as an MSIX package and signs it, by default with a self-signed certificate it keeps (`docs/BUILD_MSIX.md`) |
| `cmd/web-build` | Builds the messenger for a browser (js/wasm) with its page, and serves it (`docs/BUILD_WEB.md`) |
| `.github/workflows/android.yml` | Builds the APKs for Android on GitHub, at a push to `main` (`docs/BUILD_ANDROID.md`) |
| `web` | The page that runs the messenger in a browser: its loader, and the file system Go's `os` writes to there, the client's home kept on the browser's disk (`docs/BUILD_WEB.md`, "Storage") |
| `cmd/uinput-pointer` | Moves the pointer and clicks through `/dev/uinput`, for live checks under Wayland, where nothing may warp it (Linux; `docs/TESTING_LIVE.md`) |
| `cmd/registration-table` | Smooths user ids with the days their accounts were registered into the table the info estimates a registration by; the points are kept out of the repository |
| `cmd/hint-images` | Draws the handwritten hints the client shows as pictures (text in a font given, an arrow drawn by hand), so that it carries no handwritten font |
| `cmd/launcher-icons` | Draws the layers of Android's launcher icons as vector drawables (`internal/appicon/android_res`) from the SVGs of `assets` (`docs/BUILD_ANDROID.md`, "The launcher's icon") |
| `cmd/language-names` | Writes the names of the languages Telegram translates into, in every language CLDR names them in, packed with zstd (`internal/messenger/langnames/names.zst`), from `golang.org/x/text`'s tables, which the client does not link |
| `cmd/script-fonts` | Makes the catalog of the Noto fonts a browser's client downloads for scripts its own fonts lack (`internal/messenger/scriptfonts/index.json`), pinned to commits |
| `cmd/speech-models` | Writes the catalog of the models that recognize speech (`internal/messenger/speech/models.json`), pinned to a commit |
| `cmd/translation-models` | Writes the catalog of the languages translated on the device (`internal/messenger/translation/languages.json`), pinned to a commit; downloads 1.5 GB to hash, and keeps none |
| `cmd/emoji-pack` | Makes the catalog of emoji packs built into the client (`official`: Telegram Desktop's emoji sets, pinned to commits), and catalogs of a directory |
| `internal/messenger/ui` | All messenger UI. Components: `docs/UI_COMPONENTS.md` |
| `internal/messenger/cli`, `internal/terminal` | The interface of `cmd/cli`, on [tview](https://github.com/rivo/tview) with tcell v2, and the terminal under it: today's and old ones, their character sets, the focus, pictures by kitty's graphics protocol or by sixels, text cleaned for it. What others wrote is drawn through `terminal.Clean`, or it could drive the terminal, and given to tview's widgets through `tview.Escape`, or its brackets are tags. A frame (`view.Draw`) holds tview's lock: nothing in it may move the focus or switch `Pages` |
| `internal/messenger/{accountrun,storeprefs,filters}`, `internal/instance` | What the clients in windows and in a terminal share: running an account, giving a store its settings, message filters, the single instance |
| `internal/messenger/extplayer` | Playing a message's file in the external player (`pkg/player`), for both clients |
| `internal/messenger/secretview` | Secret chats as both clients show them: what they ask of the store, a private message as an ordinary one, sending, what the picker offers, the texts of a state |
| `internal/messenger/schedule` | Sending later, for both clients: the dates and the periods to choose from, who can wait for the other to come online, the texts |
| `internal/messenger/settingrules` | What the settings of both clients share but for the drawing: choices, what goes with what, texts. A setting both offer is described here, not in `ui` or `cli` |
| `internal/messenger/emojis` | The ordinary emoji of both clients' pickers: their sections, and the search by names and keywords. Written by `cmd/emoji-sections` |
| `internal/filelock` | A lock between processes on a file of its own |
| `internal/messenger/tgstore` | `model.Store` backed by Telegram (gotd): chats, history, search, updates |
| `internal/messenger/historycache` | Per-account SQLite cache: messages (JSON), media, layouts, FTS5 search index |
| `internal/messenger/{fonts,emojipacks}` | Font files of the user's own; emoji packs of a catalog, installed beside the settings |
| `internal/messenger/scriptfonts` | In a browser, which shows no font of the system: which fonts the text needs, their download and cache (`docs/BUILD_WEB.md`, "Fonts") |
| `internal/messenger/account` | Registry, sign-in, tdata import, one client per auth key |
| `internal/messenger/proxy` | The proxies the user keeps (MTProto, SOCKS5, Telegram over WebSocket): links, the resolvers that connect through them, ping, the saved list |
| `internal/messenger/model` | Data types and the interfaces the UI reads |
| `internal/messenger/speech` | Models that recognize speech on the device, downloaded by the user, and the recognizer while it is used (`pkg/asr`; `docs/EXTERNAL_INTEGRATIONS.md`, "Speech recognition") |
| `internal/messenger/translation` | Languages translated on the device, downloaded by the user, and the translator while it is used (`pkg/mt`; `docs/EXTERNAL_INTEGRATIONS.md`, "Translation on the device") |
| `internal/messenger/modelstore` | The files of both: downloaded by a catalog pinned with hashes, kept unpacked, deleted |
| `internal/messenger/stills` | Decodes still pictures at the size shown; in a browser a worker does it (`web/stills.js`) |
| `internal/pagevideo` | Videos of the page under the window's canvas, in a browser: GIFs, video messages, avatars (`docs/BUILD_WEB.md`) |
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
- What plays media and which programs the client starts, on each system
  (Settings → External integrations): `docs/EXTERNAL_INTEGRATIONS.md`. A card, a
  default or a fallback changed is changed there too.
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
# every run of tests goes through cmd/test-failures ("Tests"), -short
# between commits; the whole set before a push is cmd/test-full
go test -json -short ./internal/... ./cmd/... ./pkg/... | go run ./cmd/test-failures
go run ./cmd/test-full                          # before a push: every test, what they need fetched
gofmt -l internal cmd pkg
go vet gioui.org/app                           # the Gio fork, by its import path
go run ./cmd/messenger -demo                   # no account needed
go run ./cmd/cli -demo                         # the same in a terminal
go run ./cmd/render-all [dir]                  # every render test, into one directory
```

Commands here are for a POSIX shell; in PowerShell, set a variable with
`$env:NAME = "value"` before the command.

These cross-builds must keep working:

```sh
go build -tags nowayland ./cmd/messenger       # also nox11, novulkan
CGO_ENABLED=0 go build -tags nogio -o /dev/null ./cmd/cli   # the terminal's client without the viewer, and without Gio
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o /dev/null ./cmd/messenger ./cmd/kitchen
GOOS=windows GOARCH=arm64 CGO_ENABLED=0 go build -o /dev/null ./cmd/messenger
```

On Windows systems that do not support cgo, build only the Windows version of the application;
it does not require cgo, whereas the other builds do—though they are not mandatory.

Render tests save PNGs when their variable is set, and are skipped
otherwise, so `go test` never runs them: `STATS_PNG_DIR` (channel statistics),
`BOOST_PNG_DIR` (boosting a channel or a group, its refusals, asking for boosts, the button in place of the message field, the boosts beside a name, and the admins' page of boosts),
`COMPOSER_PNG` (with
`COMPOSER_VIEW`), `COMPOSER_MOTION_PNG`, `SETTINGS_PNG` (with
`SETTINGS_SECTION`), `PANEL_PNG_DIR` (the panel of commands, by F1: what it finds, the pointer over a line, a phone's width, a setting it went to), `WALLET_PNG` (with `WALLET_SECTION`), `ACCOUNTS_PNG_DIR`, `PHONE_PNG_DIR`, `SESSION_PNG_DIR`, `SESSIONS_PNG`, `DOWNLOADS_PNG`, `DOWNLOAD_MARK_PNG_DIR` (videos on their way into the downloads, the pointer over the ring, and what comes into the cache on its own or waits for a click), `NEWS_SETTINGS_PNG_DIR` (the feed's settings and hidden channels), `NEWS_TRANSLATE_PNG` (a post of the feed translated), `TRANSLATE_PNG_DIR` (the automatic translation: For You's offer, a post the feed translated, the feed's settings, a chat's bar and its menu, the language picker), `DEVICE_TRANSLATE_PNG_DIR` (translation on the device: the languages and the choice in the settings, the offer to download one, a message being translated where it is, and translated, text selected), `FORUM_PNG`, `ONE_COLUMN_PNG_DIR` (a phone's window), `MINIAPP_PNG_DIR` (a Mini App in the client's own window, as on Android), `COMMUNITY_PNG`, `CHAT_PREVIEW_PNG`,
`STICKER_SET_PNG_DIR`, `GHOST_ICON_PNG` (the ghost of Ghost Mode beside Material's icons, at the menus' sizes and large), `KEYBOARD_PNG_DIR` (where the keyboard is: a row, a menu, the search, the settings, a dialog), `MENU_PNG`, `REACTED_PNG`, `VIEWER_PNG` (with
`VIEWER_ZOOM`, `VIEWER_PROFILE`, `VIEWER_GIFS`, `VIEWER_STORIES`, `VIEWER_SAVE_GIF`, `VIEWER_BOX`, `VIEWER_EDIT`, `VIEWER_TIP`, `VIEWER_AVATAR`, `VIEWER_DARK`, `VIEWER_BLUR`, `VIEWER_HOVER`, `VIEWER_SPEED`, `VIEWER_PHONE`, `VIEWER_SWIPE`, `VIEWER_MORE`), `PLAYER_PNG`, `COMMENTS_PNG`, `CHANNEL_MANAGE_PNG_DIR` (channel management, including phone widths and English),
`GROUP_MANAGE_PNG_DIR` (basic group management and conversion, supergroup management by role, type, who can send, linked channel, history visibility, topics, reactions, invites, join requests, member and admin lists, the non-admin directory and own tag, member tag previews and removal, rights, hidden members, anti-spam, group permissions, slow mode, boosts, member restrictions, terms, exceptions, removed users and confirmations), `JOURNAL_PNG_DIR` (the account journal and the chat's device and Telegram pages), `EDITS_PNG_DIR` (the history of a message's edits: a text, a bot's buttons, an album, nothing kept), `UNWRAPPED_PNG`,
`SERVICE_PNG`, `INLINE_PNG_DIR` (inline bot results), `FORWARD_SEVERAL_PNG_DIR` (forwarding to several chats: the chats picked, their avatars, the preview), `CHAT_MOTION_PNG_DIR` (with `CHAT_MOTION`: the animations of a chat's window, each a sheet of its frames: the header's bars, the pages that slide over it, a message sent, the way to a message, what is selected, the counters), `SEARCH_FIELDS_PNG_DIR` (the fields of search with text in them, the pointer over the button that clears it), `VIEWER_PLACES_PNG_DIR` (a picture on its way into the media viewer from each place it opens from), `GIFT_PNG_DIR` (gifts, locations and contacts in the history), `GIFT_SEND_PNG_DIR` (sending a gift: the gifts, the dialog that sends one, its refusals, the places it is opened from), `GIFT_MARKET_PNG_DIR` (the Gift Market: the grid, its filters, a listing, buying it for Stars, for Grams and by the wallet, for another, the refusals), `SPEECH_PNG_DIR` (speech recognized on the device: the models and the choice in the settings, the text over the composer, a voice and a video message), `POLL_PNG`, `JUMP_PNG_DIR`, `RESERVE_PNG`, `SKELETON_PNG_DIR`, `PLAIN_PNG_DIR` (others' messages without bubbles: a group, a chat with one person, a bot, a channel, the pointer over a reply, messages selected, the classic composer), `TILE_FIT_PNG`, `PROFILER_PNG_DIR`, `PINNED_PNG`, `BUBBLE_FIT_PNG`, `MEDIA_INSET_PNG`, `MEDIA_BACKDROP_PNG_DIR` (bubbles wider than their media: the blurred picture beside a photo, a GIF, a video, an album, under a spoiler, in a link preview, and the color of a frame going on), `MEDIA_TIME_PNG`, `CHAT_SEARCH_PNG`, `SHOT_PNG`, `PROFILE_PNG_DIR`,
`SAVED_EMPTY_PNG`, `SHARED_PNG`, `REGISTRATION_OFFER_PNG`, `NOTIFY_PNG_DIR` (a browser's permission for notifications: the offer and the settings), `STORAGE_PNG_DIR`, `USAGE_PNG_DIR` (Data and Storage → Storage Usage: themes, widths, a chat, selection, the states, the Mini App profiles, the rules of automatic removal and their dialogs, clearing messages, the pointer over the ring, a legend row, a chat and a file), `TOAST_PNG_DIR`, `AUDIO_PNG_DIR`,
`EFFECTS_PNG_DIR` (the spoilers' particles and a deleted message leaving, frame by frame),
`FRAME_PNG_DIR` (the window's own frame, in `internal/appwindow`), `PANIC_PNG_DIR` (the window of a panic and the contents shown over the main window on Android, there too) (see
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
variant, into one directory (several minutes; `komarugram-renders` in the
system's temporary directory by default; `-only composer` for some of
them). The screens a phone shows are drawn once more
at a phone's width, into its `phone` directory: `RENDER_PHONE=1` does the
same for one test (`docs/UI_COMPONENTS.md`, "A phone's width"). Two runs draw the same pixels, so `-compare DIR` lists the renders
that differ from an earlier run's in `DIR`, each with the box of what
changed. It takes two full runs, one of them of the code before, and is
not a step of every change: looking at the renders of the places a
change touches is. Compare only when that cannot answer: to find which
commit brought a regression, or what a change to a shared component
reached when the places it touches cannot be named. Nothing keeps
references: the project is in active development, and a difference is
for looking at, not a failure.
A render test draws inside `rendering` (`render_clock_test.go`): a clock
of the test's own from 2000-01-01 UTC, no programs of the system, no
D-Bus. What a new one draws must not hang on the world outside the
clock, or on chance: see `docs/UI_COMPONENTS.md`, "Renders that
compare".

When a change reaches much of the UI at once (a shared component such as
`surface`, `modal`, `toast` or `pill`, the theme, typography, spacing,
the history's layout), run `cmd/render-all`, look over the PNGs of the
places it touches, and remind the maintainer to look them over too.

`cmd/test-full` makes all of these ready by itself; the variables are for
a run of `go test` of its own, or for a build of one's own.
`pkg/h264`'s test needs `KOMARUGRAM_AVCDEC` set to the absolute path of an
`avcdec.wasm` ([libavcodec-wasm](https://github.com/komarugif/libavcodec-wasm)),
`pkg/aac`'s and the M4A voice message's `KOMARUGRAM_AACDEC`, of an
`aacdec.wasm` ([fdk-aac-wasm](https://github.com/komarugif/fdk-aac-wasm)),
`pkg/asr`'s `KOMARUGRAM_ASR`, of a `tinyasr.wasm`
([tinyasr](https://github.com/dkaraush/tinyasr), `web`), `pkg/mt`'s
`KOMARUGRAM_MT`, of a `tinytranslate.wasm`
([tinytranslate](https://github.com/dkaraush/tinytranslate), `web`), and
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
- **Before a push or a pull request:** the whole set: `go run
  ./cmd/test-full`, which fetches what the integration tests need (the
  modules of the decoders and the wallet, and FFmpeg with ffprobe where
  the system has none) and runs every test without `-short`, then
  `go run ./cmd/render-all` and a look at the renders of the places
  touched. Nothing is to be set up by hand: what it could not make
  ready it lists first. Where memory is short, with the settings of
  `docs/BUILD_LOW_MEMORY.md`.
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
  `cmd/test-failures` (or `cmd/test-full`, which reads them the same
  way), whatever its flags and packages, the whole set and one package
  alike:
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
- **A test leaves nothing behind, and opens nothing of the user's.** What
  it writes is under `t.TempDir()`, and what a program it starts writes
  elsewhere is removed in a `t.Cleanup`: a snap browser keeps a profile
  among the snap's own files, 100 MB each (`TempRoot` and
  `removeSnapRoots` in `pkg/miniapp`'s tests). A default directory of the
  client's (`Profile{}` without a `Root`) is the user's own.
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
- **What must be checked live is checked on the operating system you
  work on** (what a render test shows is not: "Testing the app live").
  The project is developed on Linux, Windows and macOS alike: keep code and tools portable (Go,
  not shell, for tools in `cmd`), and say which systems a change touches
  and was not checked on, for someone who uses them. macOS is
  supported as well.
- **A QR code's style is not changed because a script did not read it.**
  A library given a raw screenshot fails on round modules and colored
  finder patterns that phones read (`docs/UI_COMPONENTS.md`, "Checking UI
  changes").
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
  testing; never send, edit or delete: run the client with `-read-only`, which
  refuses all else (`docs/TESTING_LIVE.md`). Don't search public posts: each search
  spends one of the day's free searches.
- **The client's local data is not moved, copied or deleted from an
  agent's shell.** Under Claude Desktop on Windows such a shell writes
  into a layer of its own over `%AppData%` and `%LocalAppData%`, which the
  maintainer's programs do not see (`docs/TESTING_LIVE.md`): give the
  steps instead.
- **Two processes may share the local data**, `cmd/messenger` and `cmd/cli`.
  Whatever switches or unlocks their protection does it in its turn
  (`internal/messenger/security/turn.go`), and nothing is switched while
  another process has an account open: it would write the session with a key
  that is gone, and the sign-in would be lost.
- **A file both clients write is read again before each change, under a lock**
  (`internal/filelock`), and looked at every second: `preferences.Store`,
  `proxy.Store`, `traffic.Meter` do it once told to `Share`. So a setting is
  changed through the store's setters, and acted on in `Subscribe` or from
  frame to frame, never only where it was clicked: the other client may have
  changed it.
- **An account is one process's at a time, its connection and its cache
  alike.** Whatever connects it or opens its cache to write holds it first
  (`account.Manager.Hold`): a store from before its cache opens until it is
  closed (`tgstore.Store.Hold`), the cleanup of an account that does not run
  for as long as it works. Two stores on one cache write over each other: each
  saves whole what it keeps in memory, as the index of the large media.
  `cmd/cli` takes the account from the running messenger and gives it back
  (`internal/instance/loan.go`, `cmd/messenger/lend.go`). While it is lent the
  window reads the cache, opened by `historycache.OpenReadOnly`, through
  `tgstore.Follower`: a method that writes, sends or asks Telegram for
  something has no place there, as the interface would offer it.
- **Found messages are not saved to history.** The cache keeps each chat's
  history without gaps; single messages from search would break that.
- **A change to how high messages are laid out bumps `rendererRevision`**
  (`internal/messenger/ui/send_state.go`): the cache keeps each row's
  height under its `RenderEnvironment`, and the history is placed by the
  heights kept. Paddings, wraps, what goes on a line of its own: a height
  kept from before is wrong, and the history jumps when the row is laid
  out. Both of its values change, to ones not used before.
- **A database of the client only grows, for builds of before to read it.**
  Tables get columns with defaults, never lose or change them, and every
  `INSERT` names its columns (`TestInsertsNameTheirColumns`): one without
  failed once its table had a column more, in every build of before, after
  a newer one had opened the cache.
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

What a render test can check, check with the render test, not live: a
screen in its states, both themes, widths, the pointer over an element
(`cmd/render-all`, "Commands"; `docs/UI_COMPONENTS.md`). Live checks are
for what only the running client shows: its windows, real input, the
system's integrations (tray, notifications, players, browsers), a
platform's own behaviour. How to run and drive the client on Linux under
X11 and under Wayland, the demo's flags and its settings by file, and
where the client keeps its data (with Claude Desktop's layer over
`%AppData%` on Windows) are in [`docs/TESTING_LIVE.md`](docs/TESTING_LIVE.md):
read it when a check must be live.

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
