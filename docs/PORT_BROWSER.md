# Can KomaruGram Go run in a browser?

Feasibility study, 2026-12-13. Source [7442203](https://github.com/komarugif/komarugram-go/tree/7442203190ab44b3249a82b85c549ce30cb97ae9). No browser target ships with this revision.

## Where the MVP stands

The study below is as it was written; this section is what has been done
since. How to build and run it: [BUILD_WEB.md](BUILD_WEB.md).

**The goal of the MVP**: one tab, memory only, a text conversation with a
real account in Chrome. In order:

| Step | State |
|---|---|
| 1. The build for js/wasm | Done. `pkg/program` has a js variant that starts nothing; the WebSocket resolver's dial options are split by target; `account.lockFile` is a Web Lock (below). `cmd/messenger`, `cmd/kitchen`, `./internal/...` and `./pkg/...` build |
| 2. A page and a build tool | Done. `cmd/web-build` builds and serves; `web` holds the page, its loader (progress, errors outside the canvas, the demo's flags only) and a CSP |
| 3. Storage | Done, first in memory, then on the browser's disk: `/home/web` is in OPFS, written by a worker ([BUILD_WEB.md](BUILD_WEB.md#storage)). Differently from the study's proposal: rather than a memory connection under `historycache`, `web/memfs.js` is a file system in memory under Go's `os`, so every store (settings, account registry, `session.json`, SQLite with FTS5) runs its desktop code unchanged. SQLite is built with `sqlite3_dotlk`. The tests of `preferences` and `historycache` pass in Chrome |
| 4. The demo in Chrome | Done: chats, history, typing in Cyrillic, sending |
| 5. Direct transport | Telegram answered `auth.exportLoginToken` over `wss://*.web.telegram.org` from localhost. Chats loaded normally in the [post-merge retest](#after-sign-in) with a real account. Live updates remain unverified |
| 6. One tab per auth key | Done: a Web Lock per key, refused at once to a second tab (checked across two tabs), fail closed without Web Locks |
| 7. Leaving the page | The sign-in is kept, and the next page opens it. Where the browser gives no storage, the page asks before it is left: the session is lost with it, the authorization is not. The offer to protect local data is made only where they are kept |
| 8. Files and tdata | The client's file chooser opens the page's in a browser (`<input type=file>`), and the files chosen are copied into its memory, so whatever asks for a file gets a path as on the desktop. The sign-in's corner adds the accounts of a tdata zip, on the desktop as in a browser ([BUILD_WEB.md](BUILD_WEB.md#signing-in-with-a-real-account)) |

Not in the MVP, in the order the study gives: a built-in color emoji font, media
(players are programs of the system; thumbnails and photos are the next
step), proxies (only WebSocket ones can work), the
other fetches CORS and the CSP refuse, and Safari.

The web server relays the badges' lists, pinned external WASM modules
and HTTPS files of the built-in emoji catalog
([BUILD_WEB.md](BUILD_WEB.md#the-relay)).

Found on the way: Go's js/wasm port returns from a JavaScript callback
into Go only once every goroutine waits (`runtime.handleEvent`). A file
system that called Go back from inside the call, as the first `memfs.js`
did, made each file operation wait for all other goroutines, and hung for
good on one that polled without waiting (`historycache`'s
`TestOutgoingCopyLeavesTheCacheFree`). It calls back in a microtask, as
Node does, and that test takes 6 s, as against 9 s on Node's real files.

### After sign-in

**Post-merge retest (`885b5cd5`).** After merging `main` into
`browser-port`, the maintainer confirmed that chats loaded normally
and noticed no regression. Firefox showed rendering artifacts in the
virtual machine. On physical hardware the maintainer saw no such
artifacts and found Firefox as responsive as Chrome.

**Windows retest, 2026-12-21.** Both browsers stopped responding after
sign-in with a real account on the same build (`8b2b4f58`, Go 1.27.3,
`cmd/web-build -names`, decoder workers enabled).

- **Firefox 162.0.1** was the first run in which the maintainer saw the
  chat list on screen. The tab froze with the list visible. During the
  freeze a Firefox content process used 3.98 CPU seconds in 4.01 seconds
  of wall time. We could not map that process to the tab directly.
- **Chrome 159.0.8154.112** froze before the maintainer saw the chat list.
  A CDP probe went unanswered for at least 260 seconds. The renderer used
  2.97 CPU seconds in a three-second sample. The local server still
  returned HTTP 200. Chrome would not close normally and the maintainer
  ended it in Task Manager.

**Second Chrome run, same build.** The maintainer saw the chat list this
time. With CDP `Debugger.enable` issued before navigation, repeated
`Debugger.pause` samples during the stall showed gotd v0.177.0 creating
and discarding connections in `pool.(*DC).acquire`. A breakpoint on
`dcs.(*ws).MediaOnly` fired five times in 9 ms through
`mtproto.(*Conn).connect` and `telegram.(*Client).mediaOnlyDC.func1`.
These are debugger observation times, not a throughput measurement.

Before the fix, `pkg/dcpool` chose the home pool using only the DC's
advertised media-only addresses.
The WebSocket resolver rejects every media-only dial synchronously
(`telegram/dcs/websocket.go`). The pool can be created successfully
before the dial fails, so the fallback on a pool creation error misses
it. When the connection dies before becoming ready, `pool.(*DC).acquire`
retries without a delay. This can keep Go running without returning
control to the page. The Firefox run has no stack confirming the same
cause.

The browser now shares the existing main connection for home-DC
downloads. It skips media-only pool creation even when the server
advertises media-only addresses. Other DCs and native builds keep their
previous routing.

**Chrome verification, 2026-12-21.** On Windows with the same account
test, the maintainer confirmed the client stayed usable after sign-in.
The breakpoint on `dcs.(*ws).MediaOnly` recorded zero hits in 90 seconds.
The tab continued to answer CDP probes. Stickers timed out while the
debugger was pausing execution. After detaching it, the maintainer
confirmed that stickers worked. All 119 measured Lottie frame calls
succeeded, with a maximum round trip of 96 ms. The sandbox deadlines
were unchanged.

**Update, 2026-12-14.** The browser now executes the decoder modules in
[dedicated workers](BUILD_WEB.md#decoder-workers). The dependency graph
of the web messenger no longer includes wazero. Headless Chromium 156
ran the sample TGS and WebM, recovered from a worker stuck in a loop and
passed the in-memory audio range-read checks.

On the same Linux machine in headless Chromium 156, the mean time per
Lottie `FrameAt` call was 31.47 and 32.74 ms on `6b233fa`, and 0.83 and
0.69 ms with workers. Each run opened 14 instances of the sample animation
at 160 × 160 pixels and warmed each with frame zero. The timed loop
requested frames 1 through 10 at 30 fps timestamps, visiting all instances
sequentially for each timestamp (140 calls). This includes frame transfer
and alpha premultiplication but excludes startup and Gio drawing.

The following account report and measurements describe the previous build.

Signed in with a real account (2026-12-13, Chrome 159 on a VirtualBox VM,
SwiftShader), the client drew its first frame, offered the emoji pack, and
then the tab stopped answering: the page's thread was busy for minutes on
end, so long that the developer tools' `Debugger.enable` and
`Profiler.stop` were never served.

**Evidence from the previous build**

- **The sandboxed decoders are interpreted inside the WebAssembly.**
  `pkg/sandbox` asks wazero for its automatic engine, which on js falls
  back to the interpreter, and that interpreter itself runs as Go compiled
  to WebAssembly: an interpreter in an interpreter's place. A frame of the
  sample sticker (`pkg/lottie`'s `TestStickerGridCost`, 14 stickers at
  160 px) took **25.7 ms in Chrome against 0.25 ms natively**, a hundred
  times as much: 14 stickers at 30 fps would take eleven cores.
- **Nothing preempts a goroutine on js**, and the page draws, takes input
  and receives from Telegram only when every goroutine waits. A goroutine
  that decodes does not wait until it is done: the client draws the whole
  loop of an animation ahead (`chatmedia.drawLottieClip`, every frame of a
  sticker or custom emoji), which at that cost is seconds of the only
  thread for each one. After signing in there are many at once: emoji
  statuses, the badges' faces, custom emoji in names and last messages,
  stickers, voice messages' waveforms.
- **The time limits cannot fire.** `Limits.Slow` (300 ms a frame) is a
  timer, and a timer's goroutine runs only when the decoding one yields:
  each operation runs to its end. Interpreted on js, the limits are not
  even scaled by `interpreterSlowdown`, as `sandbox.Interpret` would.

In the demo the same is seen directly: with the function names kept
(`cmd/web-build -names`), stacks sampled with `Debugger.pause` were in
wazero's `interpreter.callEngine` under `drdec` (a voice message's
waveform, `ui.waveformOf`). With the real account the stacks could not be
taken: the tab never let the debugger in. That the account's hang is the
same work is therefore inferred from the above, not sampled.

The browser now runs the modules directly as proposed in the
[modules section](#running-modules-beside-go). The client still draws
animation loops ahead. Measure that work and memory under a large chat
list if the issue persists.

To sample a hang next time, enable the debugger before signing in
(DevTools open, or `Debugger.enable` over the protocol): only a few
methods, `Debugger.pause` among them, interrupt a busy page.

**Pursue a single-tab, memory-only text client first.** The pinned Gio fork
drew a WebGL frame, gotd constructed a client and SQLite searched an in-memory
FTS5 index in Chromium. The unmodified messenger fails to compile. Even after
the compiler errors are fixed, the current host requires a file-backed history
cache before connecting. Prove a working conversation before rolling out
persistent storage or full media playback.

The [WebK comparison](#what-webk-settles), [storage tests](#persistent-history-experiment)
and [direct module tests](#running-modules-beside-go) support a more
specific design. Keep Go and Gio for the client, run SQLite and optional
compute modules directly in browser workers, and use browser media APIs
first. All proposed changes below remain unimplemented in the client.

The target here is Go on `GOOS=js GOARCH=wasm` in a normal HTTPS page with
direct Telegram connections. No local companion, privileged browser extension
or server holding the user's session is assumed. WASI alone would supply
neither Gio's DOM nor the browser WebSocket API. Unlike [Haiku](BUILD_HAIKU.md),
this target has no ordinary process tree, listening sockets or home directory.

## Evidence and limits

Linux amd64 host, Go 1.27.3, CGO disabled, [module graph](../go.mod) unchanged.
Gio resolves to komarugif/gio at `5d668fbd84a7`, gio-mw and Oto to local
forks. gotd/td is v0.177.0, coder/websocket v1.8.15, go-sqlite3 v0.35.5
and wazero v1.12.0. Tests used headless Debian Chromium 156.0.8078.79,
SwiftShader enabled, localhost origin, Go's matching wasm_exec.js and
separate temporary programs outside the checkout. No credentials, account,
Telegram traffic or native helpers were used.

| Experiment | Observed result | Boundary of the result |
|---|---|---|
| Build cmd/messenger and, separately, internal/... plus pkg/... | Both reported the two errors below | A failing dependency hides errors in its callers |
| Build cmd/kitchen and internal/messenger/mockstore separately | Both hit pkg/program | A runtime demo flag cannot remove imports |
| Compile packages independently | gioui.org/app, gotd/td/telegram, Oto, pkg/dcpool, pkg/sandbox, model, localization, security, securedb and historycache passed | No proof of device access, file I/O or playback |
| Gio window, one solid fill | Frame event at 640×480, screenshot centre RGB (24,128,192) as requested. 10,403,576 bytes | No messenger widgets, IME or hardware GPU test |
| gotd constructor with dummy values | Default resolver type dcs.ws, client type *telegram.Client. 24,800,629 bytes | No Run, handshake, login or DC transfer |
| SQL driver with the project's FTS5 registration | One inserted row found by MATCH in memory. Opening /test.db failed at lstat with “not implemented on js”. 21,188,652 bytes | No migration, encryption or persistence test |
| Browser execution of Go test binaries | pkg/dcpool passed with -test.short. model passed with -test.short -test.run=^Test | With -test.short alone, model failed reading testdata/fuzz/FuzzTextRunsHostile (O_DIRECTORY). Keep native corpus tests |

Sizes are independent uncompressed linked probes. Shared runtime code and
linker reachability make their sum meaningless as an app estimate. Firefox,
Safari, mobile devices, real Telegram connectivity and the full UI remain unverified.

### What stops the build

1. [pkg/program/group_unix.go](../pkg/program/group_unix.go#L22) selects
   `!windows`, which includes js. The target's syscall.SysProcAttr lacks
   Setpgid. Restrict process-group code to supported systems and separate
   launch, discovery, termination and version queries behind a capability
   boundary. Return an explicit unsupported result where execution is
   impossible. Dropping this file alone also drops Group and other symbols.
2. [proxy/websocket.go](../internal/messenger/proxy/websocket.go#L138) sets
   HTTPClient on websocket.DialOptions. In coder/websocket's ws_js.go the
   struct has only Subprotocols. Split dial options by target, keep the
   binary subprotocol and native test transport, and let the browser supply
   the connection. A nil HTTPClient field still fails at compile time.
3. **Predicted next error from source and file selection.**
   [Manager.RunClient](../internal/messenger/account/account.go#L493)
   calls lockFile. Both lock_unix.go and lock_windows.go are ignored by
   js/wasm. Implement ownership before allowing a shared session. A no-op
   lock is unsafe. Rebuild after each change to discover further errors.

Of 83 local packages in the messenger's js dependency graph, 33 directly
import os, 8 os/exec and 11 pkg/program. These sets overlap. Some imports
are harmless. Trace the calls actually reached at startup. For example,
the panic dialog now opens its GitHub link through
[OpenURL](../pkg/program/open_js.go) on the web. The desktop's xdg-open
command is excluded from that build. mockstore imports sendfiles, miniapp and voice. Disabling the
buttons alone leaves all these packages in the build.

## First window and text conversation

- Follow [runDemo](../cmd/messenger/main.go#L407) for wiring only. A thin
  web entry point can supply preferences.Memory(), a bounded fixture store,
  one appwindow and [ui.New](../internal/messenger/ui/app.go). Keep
  localization, themes, layout, message entities and input state in Go.
  [model.Store](../internal/messenger/model/model.go#L255) only requires
  Me, Folders and Chats. A conversation also needs ConversationStore and
  the optional capabilities consumed by that screen. Use mockstore once
  its desktop imports have been separated.
- Replace [instance.go](../cmd/messenger/instance.go)'s Unix/TCP listener,
  signals, exit paths, file logging and process-wide window management.
  Route account selection, image viewer and settings inside one page.
  An unavailable native integration must disappear from settings too.
- The fork's app/os_js.go looks up **giowindow**, creates a canvas and text
  area, and uses text clipboard APIs. app/gl_js.go tries WebGL2 then WebGL.
  Give the container a real viewport size and visible error UI outside
  the canvas for unavailable WebGL or failed WASM startup. Test resize,
  device pixel ratio, context loss, touch scroll, mobile keyboard, Cyrillic,
  composition, emoji selection, Back and browser shortcut conflicts.
  Pasted and dropped files are done ([BUILD_WEB.md](BUILD_WEB.md#clipboard-dropped-files-and-hot-keys)). Check keyboard focus
  and screen-reader output explicitly. Canvas pixels convey no semantics.
- Keep Gio on the main thread initially. Return from JS callbacks promptly,
  dispatch asynchronous work and invalidate on completion. Waiting inside
  a syscall/js callback for a browser promise can deadlock the event loop.
  Go goroutines share that loop. Profile decoding, search and crypto before
  moving CPU-heavy work to a dedicated worker. A worker needs messages,
  cancellation and bounded transferable buffers. Gio requires the DOM.

### Direct Telegram transport

With no explicit resolver, gotd's telegram/options.go chooses
dcs.DefaultResolver. In telegram/dcs/resolver_js.go this is Websocket.
Its Primary path uses dcs.List.Domains (e.g. venus.web.telegram.org for
DC 2 in prod.go). MediaOnly and CDN return errors. Start with this path
for text. Check the actual domain list after DC migration and reconnect.

The project's [resolver](../internal/messenger/proxy/websocket.go) already
knows primary `kwsN.web.telegram.org/apiws`, media `kwsN-1`, Premium
`/apiws_premium`, fallback URLs, the signed media DC and obfuscated
intermediate framing. Preserve those semantics if enabling it for downloads.
Its CDN method also returns an error. [dcpool.homePool](../pkg/dcpool/dcpool.go)
falls back to the shared client on immediate MediaOnly creation errors.
Other DCs use DC. Test delayed dial failures as well as pool creation.
Keep CDN redirects off until a supported path is verified.

Verify WSS from the deployment origin with the browser's Origin header,
TLS and CSP connect-src for the selected hosts. HTTP fetch CORS and
WebSocket server origin checks are different mechanisms. Browser code cannot
set arbitrary handshake headers, open raw TCP, implement the existing SOCKS5
or TCP MTProxy dialers, or listen on loopback. Disable those options and
native ping checks. No relay is implied by the design. Revisit only if
real endpoint tests fail, with a separate privacy and operations review.

Use a new authorized test session. Review [identity.go](../internal/messenger/account/identity.go)
and [Telegram API registration](https://core.telegram.org/api/obtaining_api_id)
before distribution. Use an appropriate app identity, avoid importing
desktop tdata, and assume every embedded value is readable. Exercise QR
expiry and DC migration, phone/code, 2FA, cancellation and logout through
[signin.go](../internal/messenger/account/signin.go). Verify updates after
sleep and network changes, deduplicate pending sends and reconcile gaps.
A hidden or discarded tab cannot promise continuous delivery.

## Storage is on the critical path

[account_host.runClient](../cmd/messenger/account_host.go#L985) sets a media
directory and calls [Store.Configure](../internal/messenger/tgstore/history.go#L233)
before Manager.RunClient. Configure opens [historycache](../internal/messenger/historycache/cache.go#L76),
loads dialogs and peers and restores outgoing work and collections. The cache
creates directories and files. [securedb](../internal/messenger/securedb/securedb.go)
uses file URIs and Adiantum. Many callers take a concrete *historycache.Cache.
Passing an empty path or a nil cache is not a supported volatile mode.

| State | First browser implementation | Persistent option to evaluate |
|---|---|---|
| Account registry, pending login and session.json | One in-memory account, gotd session.Storage, no tdata or automatic restore. Replace concrete fileStorage, directory rename and accounts.db access together | IndexedDB transactions for versioned registry and encrypted session records. Commit a pending login atomically, isolate by account and clear on logout |
| History, peers, outgoing queue, FTS5 | Keep SQL and schema, inject a memory connection below Cache.open and skip file migration, compaction and media paths. Pin a live connection for the lifetime of a private :memory: database | Prototype SQLite WASM with opfs-sahpool in a dedicated worker. Validate migrations, encryption and recovery before rollout |
| Preferences, packs and fonts | preferences.Memory(), bundled defaults, explicit browser file selection | IndexedDB for small settings, quota-managed blobs for packs. Check font fallback, complex scripts and emoji coverage |
| Media and downloads | Thumbnails and small capped in-memory objects. Explicit user download | OPFS for disposable ranges with an indexed manifest. Revisit [sealed files](MEDIA_STORE.md), eviction, partial writes and integrity. Exported downloads leave origin storage |

The pinned driver uses go-sqlite3-wasm/v6. Register
`sqlite3.AutoExtension(fts5.Register)` as in [search.go](../internal/messenger/historycache/search.go#L28).
Without it the probe failed with “no such module: fts5”. This SQL result
is independent of the app's wazero decoder sandbox. Test the complete
schema, triggers and reconnect with the same open database next. IndexedDB
is asynchronous and cannot directly implement synchronous SQLite page I/O.
OPFS synchronous access handles require a dedicated worker. An alternative
SQLite engine would also need SQL, FTS, VFS and encryption compatibility tests.

### Session safety and browser lifecycle

- For the volatile prototype tell the user that reload loses the session,
  drafts, queue and cache. Closing a tab does not revoke a Telegram
  authorization. Provide explicit server logout and verify local purge
  even on failure, explaining any remaining server session.
- Before persistence, acquire an exclusive Web Lock per authorization
  before loading or using it. If unavailable, fail closed for shared
  sessions. BroadcastChannel can notify other tabs of logout or ownership
  changes. Test crashes, tab duplication and back/forward cache restore.
  Persist acknowledged state as it changes, never rely on unload.
- There is no direct equivalent of the desktop TPM or Keychain.
  Review [password sealing](../internal/messenger/security/password.go)
  for KDF cost and memory on mobile. Authenticate encrypted records,
  keep unlock material separate, and never write session keys to logs,
  URLs, localStorage or the service worker cache. Web Crypto cannot
  protect an unlocked client from malicious same-origin script.
- Serve from a dedicated HTTPS origin. Pin application assets, restrict
  script, worker, frame, media and connection sources, avoid third-party
  scripts, and test the minimum CSP including wasm-unsafe-eval where needed.
  Keep untrusted Mini Apps out of that origin. Ask for persistent storage
  only when useful, check quota and eviction, and handle private browsing,
  partial deletion and failed upgrades without retry loops.

## What WebK settles

Reference [morethanwords/tweb at a332a1f](https://github.com/morethanwords/tweb/tree/a332a1f60d7dcf166179f8b04fa07c216629d7db),
2026-12-12. This is a source comparison. Build flags and browser features
change which branches run. The browser experiments below used KomaruGram
assets, synthetic data and upstream SQLite, without running a WebK account.
Follow the behavior and implement independently under the project's
[porting rules](TECH_DEBT.md).

| Question | Evidence in WebK | Consequence for KomaruGram |
|---|---|---|
| Can several tabs reach one protocol owner? | [startMainWorker.ts](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/lib/mainWorker/startMainWorker.ts) selects SharedWorker or Worker, versions the message protocol and has other build modes | Start with one active tab and a dedicated storage worker. A future shared connection owner can multiplex tabs. OPFS synchronous handles still belong in a dedicated worker |
| Which DC URLs should be tried? | [dcConfigurator.ts](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/lib/mtproto/dcConfigurator.ts) validates DC IDs, uses the app prefix, `-1` for transfers and `_premium` on eligible transfer paths | Matches the project's production WebSocket URL pattern. Prefer testing it for transfers. Validate DC and account before constructing a URL from a worker request. Test the project's additional fallbacks separately |
| What survives reload? | [state.ts](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/config/databases/state.ts) defines common and per-account IndexedDB databases, including session, users, chats, dialogs, messages and encrypted store names. [storage.ts](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/lib/storage.ts) layers caching and optional encryption over [idb.ts](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/lib/files/idb.ts), which handles forced close and reopen | Reuse the split by lifetime and account. A messages object store alone says nothing about complete offline history, SQL joins or FTS parity |
| Can a video element seek in Telegram data? | [stream.ts](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/lib/serviceWorker/stream.ts) reads aligned parts from Cache Storage or requests them from the protocol worker, slices and returns HTTP 206. It handles Safari's initial range specially | For browser-playable files prefer a same-origin range route over remuxing. Keep small Blob URLs for first load without a controlling service worker |
| What if MediaRecorder cannot emit Ogg? | [nativeVoiceRecorder.ts](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/helpers/voiceRecorder/nativeVoiceRecorder.ts) uses AudioWorklet, WebCodecs AudioEncoder and [OggOpusWriter](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/helpers/voiceRecorder/oggOpusWriter.ts). [chatRecording.ts](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/components/chat/recording/chatRecording.ts) also checks for another recorder | Capture mono PCM, derive the waveform, encode Opus and mux Ogg. For playback WebK also has an [Opus worker fallback](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/lib/opusDecodeController.ts) |
| How are animated stickers bounded? | [tlottieWasm.ts](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/lib/lottie/tlottieWasm.ts) instantiates directly, retains animation sources, drops idle animations and replaces oversized instances | Keep immutable input, bound live instances and recycle workers. Freeing an animation does not shrink linear memory |

Two details affect the design immediately.

- **Streaming.** Replace player.Serve with a revocable stream ID scoped
  to a client and account. Let a service worker translate a single byte
  range into bounded reads from the active owner. Validate offsets, total
  size, MIME and authorization. Handle 200, 206, unsatisfiable ranges
  (416), cancellation, eviction, worker restart and a missing owner.
  Never put session material in URLs. Begin with memory-only chunks.
  Persistent Cache Storage entries need account isolation, a byte budget,
  deletion on lock/logout as appropriate and an encryption decision.
  Recheck access on cache hits. A range route preserves the original
  container and codec. It cannot make an unsupported codec playable.
- **Voice.** In Chromium 156 a dedicated worker accepted an Opus
  AudioEncoder configuration at 48 kHz mono, 32 kbit/s. Encoding 960
  silent float samples and flushing yielded two packets. This resolves
  the earlier MediaRecorder limitation at the encoder level. Still test
  microphone permission, actual sample rate, resampling, Ogg headers,
  pre-skip, granule positions, final trim, duration and playback in a
  second client. Probe isConfigSupported at runtime and handle failure.

## Persistent history experiment

**Recommendation for the first persistent prototype** — IndexedDB for
small settings and account records, SQLite WASM with `opfs-sahpool` for
history in one dedicated worker, bounded memory for media. Keep the
authorization volatile until the key-storage review. Use the same SQLite
worker with an in-memory database for the first session and as an explicit
temporary mode. Avoid two independent implementations of history initially.

[OPFS](https://developer.mozilla.org/en-US/docs/Web/API/File_System_API/Origin_private_file_system)
is the browser-managed file area private to a web origin. It has a quota
and can be cleared. It supplies neither SQL nor encryption. The official
[SQLite WASM distribution](https://sqlite.org/wasm/doc/trunk/index.md)
runs SQLite itself as a browser WebAssembly module. Its virtual filesystem
(VFS) maps SQLite file operations onto OPFS. The JavaScript binding and
the database run alongside Go. Selecting a different filename in the
current Go driver cannot install this VFS.

### Alternatives and deployment requirements

| Choice | What it preserves | Cost or limitation |
|---|---|---|
| [IndexedDB](https://developer.mozilla.org/en-US/docs/Web/API/IndexedDB_API) alone | Asynchronous atomic changes across stores within one database. Handles structured data, blobs and ordered compound keys. No isolation headers required | Implement ordered chat pages, span merging, partial media indexes, edits, outbox atomicity and search explicitly. No built-in FTS5. Enqueue related requests in a live transaction and wait for completion. Unrelated awaits can let the transaction close |
| SQLite `opfs-sahpool` | SQL, JSON expressions, indexes and triggers, without COOP/COEP. Tested here | Pre-acquires a pool of exclusive synchronous handles. Reserve enough slots for databases, journals and temporary files. Default capacity six files. Coordinate a single owner per pool directory before installation |
| SQLite `opfs` | Same SQL, cooperative access by multiple workers. Tested here | Uses a proxy worker and shared memory. Requires cross-origin isolation. Handle busy errors, keep transactions short and test competing writers |
| SQLite `opfs-wl` | Alternative locking using Web Locks | Also needs isolation and Atomics.waitAsync. Documented upstream, untested here. Consider only after measuring contention |

See SQLite's [persistence guide](https://sqlite.org/wasm/doc/trunk/persistence.md)
for VFS selection, locking and pool capacity. For the isolated test use
`Cross-Origin-Opener-Policy: same-origin` and
`Cross-Origin-Embedder-Policy: require-corp`. Verify crossOriginIsolated,
worker loading, third-party media, popups and embedded apps on the real
host. Keep the deployment choice stable. SAH pool virtual filenames and
ordinary OPFS paths have different layouts. Changing VFS requires a
controlled export/import and validation, even for the same logical name.

### What passed in Chromium

The [official 3.55.0 archive](https://sqlite.org/2026/sqlite-wasm-3550000.zip)
was unpacked outside the checkout. A temporary loopback HTTP server
served its unmodified jswasm directory and a dedicated module worker.
Both runs used the same origin and separate VFS namespaces. No Go driver,
Adiantum, existing user database or network account was involved.

| Check | No isolation headers | COOP + COEP |
|---|---|---|
| IndexedDB compound key with decimal chat ID and numeric message ID | Read “Привет” after reload | Same |
| SQLite binding | installOpfsSAHPoolVfs succeeded, regular OpfsDb unavailable | oo1.OpfsDb succeeded |
| Fresh schema and FTS triggers | Passed | Passed |
| Insert “Ёжик”, match “ежик”, edit to “Привет” | Match counts 1 then 0 and 1 | Same |
| Roll back a delete, close, reload page, create a fresh worker, reopen | Match count 1, integrity_check returned ok | Same |
| Mark deleted, restore, physically delete | Match counts 0, 1, 0 | Same |

To repeat, use a fresh browser profile, initialize sqlite3.mjs in the
worker and use either the returned pool utility's OpfsSAHPoolDb or
sqlite3.oo1.OpfsDb with create mode and the path `/history.db`. Execute
the fresh schema block from [cache.go](../internal/messenger/historycache/cache.go#L111)
including [heightsSchema](../internal/messenger/historycache/heights.go#L25)
and all three partial index predicates. Apply the virtual table and
triggers from [search.go](../internal/messenger/historycache/search.go#L71)
with the seven JSON fields expanded by searchText. Use JSON cast to BLOB,
message ID 1 and chat ID 9007199254740993 as a SQL integer literal.
Read the latter back with CAST AS TEXT. Both returned the exact string.
Send 64-bit identifiers as decimal strings or explicitly supported BigInt
bindings across JS boundaries. Number would lose precision here.

The IDB test covered persistence of one value. The SQLite test exercised
actual schema SQL, without the Go initialization path or historical
migrations. These are compatibility checks, not comparative timings.
A page reload does not establish crash durability, resistance to eviction,
multi-tab safety or compatibility with Firefox and Safari.

### Integration boundary

1. Keep schema versions and business rules in Go. Define operations for
   loading a page, merging messages and spans, searching, and committing
   an outgoing batch with its file parts. Use one worker request per
   transaction or page. A batch executes on one connection and rolls back
   on error. Use bound parameters, transfer BLOB buffers in chunks and
   acknowledge only after commit. Never hold a transaction across a
   network round trip.
2. Keep outbox data and its references together in SQLite. There is no
   atomic commit across SQLite, IDB and Cache Storage. For logout, mark
   the account revoked first, deny reads, close its owner, purge stores
   and retry interrupted cleanup on boot. Use an account generation to
   reject stale replies. Avoid storing plaintext search tokens under a
   promise of encrypted history. Current Adiantum support does not carry
   over to upstream SQLite WASM.
3. Distinguish unsupported APIs, quota exhaustion, busy ownership and
   corrupt storage. Offer a labeled volatile mode for missing capabilities.
   On contention route to the owner or wait. Never silently open a second
   empty profile or discard pending sends. Test clear-site-data during a
   transaction, migration rollback, two tabs and forced worker termination.
4. Benchmark identical histories for open time, page reads, batched writes,
   search correctness, memory and storage overhead. Reconsider IDB-only
   history if the SQLite payload or VFS availability outweighs SQL reuse.

## Running modules beside Go

Use the browser engine for each module. Keep desktop wazero behind a
desktop implementation. Avoid importing guest binaries and the interpreter
into the browser bundle just to disable them at runtime. Serve versioned,
lazy-loaded modules with a manifest of ABI versions, digests and limits.
The Go host owns UI state and schedules work. A separate storage worker
owns SQLite. Short-lived or pooled compute workers handle untrusted
decoding, each with a restricted import set. Keep wallet capabilities and
session keys out of media workers.

| Existing asset | Chromium worker inspection | Proposed treatment |
|---|---|---|
| [tlottie](../pkg/lottie/renderer.go) | No imports. Instantiated and rendered two frames | First direct worker integration |
| [ratex](../pkg/ratex/ratex.go), [opusdec](../pkg/opus/decoder.go) | No imports. Instantiated only | Validate formula layout and fonts separately. Use Opus decoder only when native playback fails |
| [cmark](../pkg/cmark/cmark.go) | WASI clock and descriptor functions | Rebuild for a small web ABI or supply only audited imports. Verify markdown output |
| [drdec](../pkg/drdec/drdec.go) | WASI plus host.read | Prefer browser audio. For fallback supply bounded local reads. An asynchronous fetch cannot directly satisfy a synchronous import |
| [vpxdec](../pkg/vp9/decoder.go), [vpxenc](../pkg/vp9/encoder.go) | WASI environment, descriptor and exit calls. Encoder also imports path_open and reads | Probe native codec and alpha support first. Defer encoding without a safe in-memory interface |
| Downloaded AVC, AAC and wallet modules | Outside the seven embedded binaries checked | Prefer native playback. Review wallet separately against [WebK's engine host](https://github.com/morethanwords/tweb/blob/a332a1f60d7dcf166179f8b04fa07c216629d7db/src/lib/wallet/engineHost.ts) and [the wallet study](GRAM_WALLET.md) |

**Direct rendering test.** Decompress the seven `pkg/*/*.wasm.zst` assets
outside the tree and serve as application/wasm. In a Chromium dedicated
worker use WebAssembly.compileStreaming, inspect WebAssembly.Module.imports
and instantiate the import-free modules with an empty import object.
For tlottie, gunzip [sample.tgs](../assets/stickers/sample.tgs), copy the
JSON bytes into tlottie_alloc, call tlottie_new and render frames 0 and
10 at 128×128 with antialiasing. The animation reported 512×512, 180
frames and 60 fps. The returned RGBA buffers had distinct hashes and
2,150 and 2,228 pixels with nonzero alpha respectively. Call tlottie_drop.
This proves the existing binary can render directly. Visual parity with
Gio, sustained throughput and hostile-input limits remain untested.

**Worker contract.** Include a request ID, generation, operation, input
length, output bounds and deadline. Transfer owned ArrayBuffers, keep at
most one pending frame per animation and discard stale replies. Validate
dimensions and pointer ranges, refresh typed views after memory growth,
copy only the result and premultiply straight RGBA once for Gio.
A transferable buffer still requires a copy out of module memory.
Measure that cost against a separate canvas for high-rate video.

**Isolation.** Verify the digest of the bytes actually instantiated.
Constrain decompressed sizes and validate each module's declared memory
maximum before enabling it. An internally defined memory cannot be capped
by passing an unused JS memory object. Rebuild modules lacking acceptable
limits. Enforce timeouts from outside the worker since a synchronous
WASM call blocks its own timers. Terminate and replace a wedged worker,
invalidate its handles and show a static fallback. Bound total workers
and memory, test malformed assets and release idle instances. Do not
grant a general filesystem, network or unrestricted WASI environment.

## Media and desktop features

[chatmedia](../internal/messenger/chatmedia/media.go) and the UI's
[video viewer](../internal/messenger/ui/viewer_video.go) use multiple paths.
Even the [Chromium player](../pkg/player/chromium.go) controls an external
browser. [player.Serve](../pkg/player/stream.go) turns io.ReaderAt into a
loopback HTTP server. A browser page needs a different source of bytes.

| Feature | Browser path | Limits and fallback |
|---|---|---|
| Photos, true GIF, animated WebP | Decode small objects with the browser, use an image element for simple loops | An image element has poor seek and pause control. For inline canvas rendering budget the frame copies, use a thumbnail when offscreen or motion is disabled |
| Telegram “GIF” in MP4, video notes and video | Inspect container and codecs. Start with muted looping playsinline video or an ordinary video element for the viewer. Use a Blob URL for bounded objects | Position a DOM overlay from Gio's clipped rectangle, handle scroll, z-order, focus and pointer routing. Pause and revoke URLs when released. Unsupported formats get a poster and download |
| Large files and seeking | Prefer a service worker range route as in WebK. For MSE supply only supported initialization and media segments | Arbitrary MP4 ranges are not fragmented MP4. For MSE plan demux/remux, seek indexes, backpressure and buffer eviction. Never assemble a multi-GB file in Go and copy it again into JS |
| Music, voice playback and alerts | Prefer HTML audio for supported streams. The [Oto fork](../third_party/oto/driver_js.go) already targets AudioContext for PCM via pkg/audio | Unlock on a user gesture, handle rejected play, interruption, rate, progress and suspend. Media Session can expose controls where supported |
| Recording and editing | Replace [FFmpeg capture](../pkg/voice/voice.go) with getUserMedia, AudioWorklet, Opus AudioEncoder and Ogg muxing as in WebK. Use MediaRecorder where its output fits. Keep waveform logic and portable photo transforms | Request microphone only on action and stop tracks on cancel. Verify Ogg/Opus output, duration and playback in another client. WebM/Opus may require remuxing. Defer video export and transcoding |
| Video stickers, TGS, formulas and markup | Test VP9 alpha separately. Retain static previews for unsupported stickers. Measure Lottie, ratex and cmark separately | TGS is compressed vector animation. A video tag cannot render it. Preserve isolation, time and memory limits for hostile inputs |

**Observed capability reports** in the same Chromium build. These calls
probe API declarations only. No sample media was decoded or recorded.

| MIME type and codecs | canPlayType | MediaSource.isTypeSupported | MediaRecorder.isTypeSupported |
|---|---|---|---|
| video/mp4, avc1.42E01E + mp4a.40.2 | probably | yes | no |
| video/webm, vp9 + opus | probably | yes | yes |
| audio/ogg, opus | probably | no | no |
| audio/webm, opus | probably | yes | yes |

[Sandbox.NewRuntime](../pkg/sandbox/sandbox.go#L103) uses wazero's automatic
engine or its explicit interpreter. In v1.12.0 runtime.go and
internal/platform/platform.go exclude js from compiler support. Running
the outer Go binary in a WASM engine still leaves these guest modules
interpreted. The explicit Interpret path also scales timeouts by 20,
whereas automatic fallback does not take that branch. This makes the desktop path unsuitable for the web build.
Use the direct worker design above. Keep hash checks in [wasmmodule](../internal/messenger/wasmmodule/module.go)
and replace filesystem caching. Defer the wallet and key custody to a
separate security review.

### What changes outside the chat

- **Attachments and saves.** Replace paths in sendfiles, savefile and
  tgstore/downloads.go with selected File/Blob objects, bounded slices
  and explicit exports. Test drag/drop, clipboard permission denial,
  EXIF removal, cancellation, progress and reload during an upload.
  File System Access is optional. Arbitrary folder scanning is unavailable.
- **Network resources.** Browser fetch enforces CORS on font and emoji
  catalogs, favicons, lyrics and module downloads. Verify redirects,
  hashes, licenses and origin policy. Bundle essential resources locally
  where permitted. Do not silently introduce a proxy for private URLs.
- **Desktop integration.** Reuse unsupported tray paths. Hide autostart,
  installer, wallpaper capture, native blur, MPRIS, global hotkeys and
  external player settings. Notifications are done, while the page is open:
  [BUILD_WEB.md, "Notifications"](BUILD_WEB.md#notifications). Background push would require permission, a service worker and a push
  sender with a separate metadata and trust model.
- **Mini Apps.** Done, in a sandboxed iframe in a window of the page's:
  [BUILD_WEB.md, "Mini Apps"](BUILD_WEB.md#mini-apps). Logins and TON
  Connect are not. Never expose the Telegram session to the frame.

## Suggested order and release checks

1. **Build and render.** Separate the three platform boundaries above.
   Link a web entry point, load it with the matching Go runtime and
   serve WASM as application/wasm. Render a fixture chat, type, scroll,
   open settings and recover from a failed graphics context. Keep Linux,
   Windows and macOS builds working.
2. **Prove the two independent risks.** Run the full schema in memory,
   insert and search a message, reconnect and verify outgoing state.
   Separately test WSS from the intended origin, login and fetch dialogs
   with a permitted test account. If either fails, resolve that constraint
   before adding media.
3. **Join the paths.** Read history, send one authorized test message,
   receive its update once, suspend, reconnect, switch DC, log out and
   verify session disposal. Prove a second tab cannot reuse the same key.
4. **Add media in order of cost.** Start with thumbnails, one small
   MP4 loop and voice playback. Test unsupported codecs, clipped overlays,
   seeking and memory reclamation. Then evaluate recording and long video.
5. **Decide on offline support.** Validate the proposed SQLite worker using
   actual histories. Test quota exhaustion, cold restart, interrupted
   migrations, origin eviction and account removal. Cache versioned static
   assets together with their matching loader. An offline shell alone
   cannot restore messages.

Repeat on Chromium, Firefox and Safari, including Android and iOS. Record
compressed transfer, cold and warm time to first useful frame, Go heap,
WASM memory, browser process memory, input latency, long tasks and dropped
frames during scroll and media. Compare low-memory devices before setting
budgets. If the integrated UI stalls, measure the cost of a worker boundary
before considering a separate DOM UI backed by the Go model.

## Reproducing the checks

From the repository root with the pinned Go toolchain, run commands
individually. The first builds are expected to fail at this revision.
All generated files go in a temporary directory.

```sh
out=$(mktemp -d)
export GOOS=js GOARCH=wasm CGO_ENABLED=0 GOFLAGS=-mod=readonly
go build -o "$out/client.wasm" ./cmd/messenger
go build -o "$out/kitchen.wasm" ./cmd/kitchen
go build ./internal/... ./pkg/...
go list -f '{{.GoFiles}} {{.IgnoredGoFiles}}' ./internal/messenger/account
go list -deps -f '{{.ImportPath}} {{join .Imports " "}}' ./cmd/messenger > "$out/deps"
go build gioui.org/app github.com/gotd/td/telegram github.com/ebitengine/oto/v3 \
  ./internal/messenger/model ./internal/messenger/historycache ./pkg/dcpool ./pkg/sandbox
go test -c -o "$out/model.wasm" ./internal/messenger/model
go test -c -o "$out/pool.wasm" ./pkg/dcpool
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" "$out/"
```

Serve the temporary output on localhost with a minimal HTML page loading
wasm_exec.js. Run one binary per fresh page. The following is the loader
pattern for the ordinary model tests. For pool or the model corpus check,
change the filename as needed and omit the final argument. Record stdout
and the Go exit code. Node-based execution does not reproduce the browser's
filesystem or graphics environment.

```js
const go = new Go()
go.argv = ["probe", "-test.short", "-test.run=^Test"]
go.exit = code => console.log("exit", code)
const result = await WebAssembly.instantiateStreaming(fetch("model.wasm"), go.importObject)
await go.run(result.instance)
```

For the independent probes, build temporary Go mains from the module root
with the same flags and run each with only the program name in go.argv.

- Gio used a new app.Window, an event loop in a goroutine and app.Main.
  On FrameEvent reset op.Ops, paint.Fill with opaque RGB above and submit
  the frame. Size #giowindow to the viewport and inspect the centre pixel.
- gotd printed the concrete types of dcs.DefaultResolver() and
  telegram.NewClient(1, "dummy", telegram.Options{}). Do not invoke Run.
- SQL imported the driver and registered FTS5 before opening each database.
  Execute `CREATE VIRTUAL TABLE docs USING fts5(body)`, insert “hello”,
  then `SELECT count(*) FROM docs WHERE docs MATCH 'hello'` on the same
  connection. Compare `:memory:` with `/test.db` in the isolated page.

Further references: [Go WebAssembly](https://go.dev/wiki/WebAssembly),
[Telegram transports](https://core.telegram.org/mtproto/transports),
[Web Locks](https://developer.mozilla.org/en-US/docs/Web/API/Web_Locks_API),
[OPFS](https://developer.mozilla.org/en-US/docs/Web/API/File_System_API/Origin_private_file_system),
[storage limits](https://developer.mozilla.org/en-US/docs/Web/API/Storage_API/Storage_quotas_and_eviction_criteria)
and [Media Source Extensions](https://developer.mozilla.org/en-US/docs/Web/API/Media_Source_Extensions_API).
