# HTML widgets

Status: research and plan, 2026-11-16; step 1 of the plan, `pkg/quickjs`,
is built ("Step 1 as built"); step 2, `pkg/widget`, the sandbox (2026-11-29,
"Step 2 as built"); step 3, `pkg/litehtml`, the renderer, which lays
out what step 2's validator passes and answers the script's layout
queries ("Step 3 as built", 2026-11-29); and step 4, the painter, which
draws the renderer's display list with Gio, its text measured by the
client's shaper ("Step 4 as built", 2026-11-29). Nothing of this is in the
history yet: a widget is drawn in a render test only.
It replaces the plan of October (`HTML_MESSAGES_AND_PLUGINS.md` in the
`komarugram-go-plugins` checkout), which was made from a macOS beta before
Telegram released the feature. Plugins are not part of this plan.

## What Telegram released

[Telegram Widgets](https://core.telegram.org/bots/widgets): a bot sends one
HTML document with inline CSS and JavaScript (32 KB, 4 KB after zlib), and
the client runs it inside the message bubble, without a network. In
production only in the private chat with the bot; groups, inline mode and
forwards work on the test server.

It is not what the beta showed. The beta's script returned a string of HTML
from `render()`; a released widget is a page with a DOM:

| | The beta (old plan) | Released (profile 1) |
|---|---|---|
| Script's interface | `render()`, `onAction(name, value)` | The DOM (`createElement`, `innerHTML`, `querySelector`, `MutationObserver`), layout reads, `TelegramWidget` |
| CSS | block, flex | also grid, transitions, `@keyframes`, Web Animations, 2D transforms, radial and conic gradients, `filter`, `backdrop-filter` |
| Graphics | `data:` images | also inline SVG and canvas 2D |
| Input | clicks by `data-action` | pointer events, gestures claimed by `touch-action`, text selection |
| State | none | `chat_data`, `public_data` written by the bot; requests to the bot; Web Storage per message; the wallet |
| Limits | 50 ms a call, 16 timers | 300 ms of JS a second, 500 ms a task, 8 MB, 64 timers, 2000 nodes, counted caps |

So neither old package does the job as it was: `pkg/quickjs` ran a script
and passed JSON, and `pkg/litehtml` laid out upstream litehtml v0.10, which
has no grid, animations, transforms, SVG or canvas.

## What Telegram published

Every official client is built on two repositories, and Telegram Desktop
takes both as submodules (`Telegram/cmake/lib_widget_sandbox.cmake`,
`lib_widget_renderer.cmake`, `lib_litehtml.cmake`, `lib_quickjs.cmake`; its
own part is `SourceFiles/tgw`, 17.7 thousand lines, GPL: read for behavior,
not copied).

**[widget-sandbox](https://github.com/TelegramMessenger/widget-sandbox)**
(v0.6.5; protocol 1, profile 1, SDK 1), "the framework every Telegram
client runs it with":

- Three JavaScript bundles, the same on every platform
  (`packages/desktop/WidgetJS`). `sandbox-bundle.js` (598 KB) is the DOM
  the widget sees, over linkedom and parse5, with `TelegramWidget`; it runs
  with the widget, untrusted. `validator-bundle.js` (273 KB) is the
  allowlists and the CSS sanitizer (css-tree), run in a second, trusted
  QuickJS. `renderer-bundle.js` is for WebView renderers, not for us.
- The engine: [TelegramMessenger/quickjs](https://github.com/TelegramMessenger/quickjs),
  a fork of QuickJS-ng 0.17 (MIT).
- The host's glue in four copies (TypeScript, Swift, Kotlin, C++
  `packages/desktop/sandbox`), each checked against shared JSON fixtures:
  the CPU budget, the SDK's policy (links, taps, requests, haptics,
  storage), the gesture policy.
- The contract in words: `docs/protocol.md` (the script's one way out is
  `__host(kind, arg)`, with kinds `ops query now timer clearTimer raf log
  diag listen pd anim bridge storage intl random stat`; ops are `el text
  attr ins rm style canvas…` on integer node ids), `docs/sdk-v1.md`,
  `docs/integration.md`, `docs/tgw-format.md` (the payload is a zlib
  stream, RFC 1950), `docs/profile-v1.md`.
- Tests to run a client against: `packages/conformance` (68 widgets that
  check themselves, 21 visual with reference pictures), `packages/stress`,
  `corpus/attacks` (133 files).

**[twidget](https://github.com/TelegramMessenger/twidget)** (BSD-3-Clause):
the renderer. A fork of litehtml extended to the profile, and
**TwidgetCore** over it, portable C++20 without threads: validated ops in,
layout answers and events out, CSS and Web Animations, the canvas command
interpreter, compositor layers, the heavy-box count. A platform gives it a
`Backend` (fonts with metrics, text widths, image sizes, canvas bitmaps)
and paints its display list: rectangles, borders, text, images, gradients,
clips, paths, groups, shadows, filters. `platforms/web` builds it to
WebAssembly already (Emscripten) and paints from the display list as JSON:
our case, with Gio in the place of a browser's canvas.

Both are cloned into `tdesktop/Telegram/ThirdParty` here, without history.

### The API

Layer 233: `messageMediaWidget` (`payload`, `width`, `height`,
`public_data` with its hash, `chat_data`, `widget_id`, flags `is_copy`,
`can_query`, `background_query`), `updateMessageWidgetData`,
`messages.getBotWidgetQueryAnswer` (the request, with `WidgetQueryType`
for the wallet), `messages.getWidgetPublicData` (the poll of a shared
widget, by hash, answering the period). The client has gotd v0.166.1,
layer 233 (step 0).

## Security

What has been found since the release, by widget-sandbox's own notes
(`docs/changes.md`): v0.6.1, a use-after-free in RegExp deletion, a
reported RCE; v0.6.2 and v0.6.3, writes before an array in the parser when
an allocation fails under the 8 MB heap; v0.6.4, five more reachable from a
widget's JavaScript (`FinalizationRegistry.unregister`, `Map.clear` with an
iterator, `WeakRef` in a `WeakMap`, two 16-bit wraps) and a
use-after-return reported against Telegram for Android. All in the engine.
In the official clients the engine, the validator, the renderer and the
account share a process, so each of these is the user's account.

Here each part that reads what a widget made is a WebAssembly instance of
its own, and what must hold is decided in Go:

| Part | Runs | Reads | If it is taken over |
|---|---|---|---|
| The widget's script and the DOM shim | QuickJS, instance A, one per widget | the widget's HTML | it sends any `__host` call: the same as a hostile script, which the design assumes |
| The validator | QuickJS, instance B | A's ops | bad ops reach the renderer |
| The renderer (litehtml fork, TwidgetCore) | instance C, one per widget | validated ops | a bad display list reaches the painter |
| The policy and the painter | Go | `__host` calls, the display list | — |

Rules that follow:

- **Nothing a module says is trusted in Go.** The display list, sizes,
  layout answers and every `__host` argument are bounded and checked as
  input from a stranger: counts, coordinates, image sizes, text lengths.
- **What leaves the bubble is decided in Go only**: a link, a copy, a
  request to the bot, the wallet. The tap that unlocks one is the tap Go
  itself delivered; a link is shown in full and confirmed, a copy shows
  its text. A module taken over gets what a widget may do anyway.
- **Time is the engine's own to keep, and is not relied on.** A broken
  engine does not call its interrupt handler, and a sound one calls it by
  a count of the script's loops and calls, not by the clock ("Step 1 as
  built"). A stop from outside was decided against (2026-11-16), as for
  every module of the client (`pkg/sandbox`): wazero's
  `WithCloseOnContextDone` makes this interpreter five times slower
  ("What builds to WebAssembly"). So instance A runs off the window's
  goroutine: a widget hung is a goroutine and a core lost, not a frame;
  its context is closed when the call ends, if it took over five
  seconds; and the glue charges a widget the time its task took in fact.
  Memory is capped by wazero's pages, as for every module.
- **Images go the way the client's do.** `data:` PNG, JPEG, GIF and WebP
  of at most 1024², decoded by what decodes a stranger's picture today.
- **A switch.** Widgets off in the settings shows the message as
  unsupported media with its caption, as an old client does.

### The engine: the fork in WebAssembly, or quickjs-rust

[quickjs-rust](https://github.com/Lewin671/quickjs-rust) is not a port of
QuickJS but an engine of its own in Rust (lexer, parser, bytecode VM),
written almost wholly by AI agents since 2026-05-27 (3,436 commits, a
ledger of tasks, `AGENTS.md` for a lead agent and its sub-agents), toward
"100% Test262 conformance and production-grade performance"; QuickJS-ng is
the oracle of its tests and gives it the name. MIT, 11 stars, preview tags.
Embedding and sandboxing are not among its goals.

Tried on 2026-11-16, at commit `9d1a4bb` (built, patched and run; the
patch and harnesses are kept outside the repository, beside it, in
`komarugram-widgets-research/quickjs-rust` on the development VM):

| Asked | Found |
|---|---|
| Runs Telegram's bundles | No: it does not parse `sandbox-bundle.js`. A regular expression literal that starts with `=`, or follows `)`, is read as a division (`"a==".replace(/=+$/,"")` fails; reproduced). Test262 does not catch it |
| With the parser patched | It boots the bundles, and 154 widgets of the corpora give ops byte for byte those of QuickJS-ng. That harness never ran the widgets' scripts (it lacks the `nextScript` loop, found later): what matched is the shim parsing their HTML, and its boot times are without scripts |
| An API to embed it | None: `eval` makes a new realm each call. No host functions, no call into a realm kept, no memory limit, no interrupt. A patch of 537 lines added the first two |
| `unsafe` | None in the engine's crates |
| What replaces memory errors | Aborts. Recursion through a builtin (`[1].map(f)`, a getter, `JSON.parse` or `eval` nested deep, a nested RegExp) overflows the native stack: a trap in WebAssembly, the instance lost. Out of memory is a trap too. Cycles are never freed (reference counting, no collector) |
| `wasm32` | Does not compile as it is (constants and layout assertions of 64 bits); patched, it builds for `wasm32-wasip1`: 1.2–1.8 MB gzipped against the fork's 0.27–0.38 |
| Speed and memory | The sandbox bundle evaluates in 240 ms against 35 natively; a widget's boot up to 657 ms against 36 (Telegram's slice is 500); 45 MB of memory after one widget against a heap capped at 8; `+=` on a string is quadratic |
| Missing | `Intl`, `Error.prototype.stack`, the stack trace API the shim uses, RegExp `v` sets. Test hooks (`__quickjsRustEvalScript`…) sit in every global object |

### Boa

[Boa](https://github.com/boa-dev/boa) is the older Rust engine: since
2018, MIT, 7.7 thousand stars, "an embeddable Javascript engine" by its
own word, one core maintainer and many contributors, a release every nine
or ten months, 96% of test262. Tried the same day, `boa_engine` 0.22.0
(the harness, a patch and the outputs are in
`komarugram-widgets-research/boa`), this time with the widgets' scripts
run, against the fork in WebAssembly:

| Asked | Found |
|---|---|
| Runs Telegram's bundles | Yes, as they are. Of 154 widgets booted and ticked, with every batch validated, 143 match the fork byte for byte; 6 differ by the wall clock and 2 by the last digit of a `Math` result (the C library's, not the engine's: as WebAssembly under the same clock they match), 2 by the text of an exception's message. The validator bundle needs `atob`, which QuickJS has and Boa does not: a polyfill of a few lines |
| The attack corpus | 133 of 133 without a crash, a hang or the memory cap, natively; not run as WebAssembly |
| An API to embed it | There: host functions, a context kept, a function captured and called later, the job queue run |
| An interrupt | None upstream (asked since 2023, #3442). A patch of 40 lines made one, polled at loops and calls: script cannot catch it, and the context answers after. It does not reach a RegExp that backtracks (30 s) or one long builtin (`fill` of 5e7: 7.7 s) |
| A memory limit | None, and none planned. The collector's heap is one for a thread, its threshold only grows. Out of memory aborts: a trap in WebAssembly. A soft limit by a counting allocator stopped one test at a peak of 72 MB and missed others |
| The stack | Recursion through script and builtins ends cleanly. Ten cases overflow the native stack, a trap here and the process gone natively: literals, parentheses, blocks or `new Function` nested 100 thousand deep, `String`, `join` and `JSON.stringify` of nested arrays, long chains of prototypes and of proxies. Reported upstream, open |
| Collector | Tracing: cycles are freed |
| `unsafe` | 277 lines in `boa_engine`, 175 in `boa_gc`, 92 in `boa_string` |
| Speed, as WebAssembly | The sandbox bundle in 626 ms against 23 from `.qbc`; a widget's boot 232 ms at the median and 1.3 s at worst, against 49 and 241 ms. No bytecode or snapshot to load (asked since 2021) |
| Memory | 8.7 MB for the sandbox's context and 7.5 for the validator's, against about 1.5: over the cap of 8 before a widget starts |
| Size | 1.2 MB gzipped against 0.27–0.38 |

So of the two Rust engines Boa is the one whose gaps are cheaper to
close: an estimate of 6–10 weeks (the interrupt with builtins and
`regress`, the guards of depth, the collector's settings), most of which
upstream has open issues for, against 12–20 for quickjs-rust with nobody
upstream to carry it. What stays out of reach in either is a memory cap a
runtime survives, and the speed and memory of the C engine. Boa can be a
second engine to try inside wazero, where its traps stop one widget; it
cannot be the default.

A snapshot of a module's memory made at build time, with the bundle
already evaluated (as Wizer makes), would take the bundle's evaluation
out of every widget's start for any engine, the fork included. Not tried.

### For KomaruGram for Desktop

The fork of Telegram Desktop
([SvatoshGPT/komarugram](https://github.com/SvatoshGPT/komarugram)) runs
the engine in its own process, where a memory error in it is the account:
there a safer engine is worth far more than here. What the trial says for
it:

- **Boa behind the glue's `QuickJSContext`** is possible: the surface is
  small (make, register a function, evaluate, capture, call, run jobs,
  deadlines, memory used), and a Rust static library with that C ABI was
  built and called from C. It costs a Rust toolchain in the build on three
  systems, 10–12 MB a platform, bundles evaluated from source (about
  370 ms a widget against 23), and it turns memory errors into ten known
  ways to abort the process and no memory cap. For an experiment behind a
  flag, not the default.
- **Telegram's own engine inside WebAssembly inside the client** keeps the
  engine bit for bit, with its bytecode, interrupt and memory cap:
  `wasm2c` turns the module into C with checked memory (the way Firefox
  sandboxes libraries), nothing new to link but C. Desk research, not
  built: the first thing to try there.

So quickjs-rust does not suit now, and nothing on its roadmap but the
recursion limit and a collector moves it toward us. The engine is
Telegram's fork of QuickJS-ng, at the commit widget-sandbox pins, in
WebAssembly:

- The sandbox bundle is tested on this engine and leans on it: V8's stack
  trace API as QuickJS has it, precompiled bytecode, the fork's behavior
  under the memory cap. The conformance set and the attack corpus mean
  something only on the engine they were written for.
- Memory safety of the engine is not what protects the account here: the
  WebAssembly instance is, and inside instance A nothing is trusted to
  begin with. Rust would keep a widget from corrupting an engine that has
  nothing to guard.
- Security releases come as a bump of one pin.

What a memory-safe engine would still be for is the one thing the
instance does not give: a runtime that survives a hostile script, where a
broken C engine is a widget stopped. That is a stopped widget either way.

### quickjs-rust, for later

The maintainer's decision (2026-11-16): the work in quickjs-rust is worth
keeping in sight, as a second engine, and is taken up only once widgets
work on the fork, in spare time or spare quota. Not before, and not in
the way of the plan below. What a fork of it would need, by the trial
above (estimates, not measured):

| Work | Estimate |
|---|---|
| The parser's regular expressions, `wasm32`, the test hooks out of the global object (a patch of 537 lines did the first two) | days |
| An API to embed it: a context kept, host functions (its builtins are a closed enum of about 592), a call later | 1–2 weeks |
| An interrupt that script cannot catch, in every tier of the VM, the RegExp engine and the long builtins | 1–2 weeks |
| A memory limit: a soft one at the interrupt's points, the hard one still a trap (nothing unwinds in WebAssembly here) | 1 week |
| A recursion limit on every native path, or the trap accepted as a widget stopped | 2–3 weeks, or none |
| A collector of cycles in place of `Rc` (its authors plan one) | 1–3 months, the riskiest |
| Speed and memory: a widget's boot of about 1.5 s under wazero against 30–50 ms, 45 MB against 8, no bytecode to load as `.qbc` is | 1–3 months, open |

The first four rows, 3–5 weeks, give an engine to compare with, not to
ship: slow to start, tens of megabytes a widget, leaking to its cap. The
rest is 4–8 months. Cheaper than either: send the parser's fix upstream,
and look again when upstream has a collector and an embedding API. The
check to rerun then: the ops of the corpora's widgets, byte for byte
against the fork's, with their scripts run (`run_boot.sh` of the Boa
trial; the first trial's harness ran none).

## What builds to WebAssembly

Tried on 2026-11-16 with wasi-sdk 34 and wazero v1.12.0, as reactor
modules (the build scripts, shims, patch and Go harnesses are kept
beside the repository, in `komarugram-widgets-research/wasm-build` on the
development VM: the start of `pkg/quickjs` and `pkg/litehtml`):

| Part | Builds | Runs under wazero | gzip -9 |
|---|---|---|---|
| The QuickJS fork (`b526a817`, v0.6.5's pin) with Telegram's `qjs_shim.c` | without a patch | bundles from source and from `.qbc`, widgets boot, the interrupt and the heap cap hold | 275–381 KB |
| `validator-bundle.js` in an instance of its own | | validates ops; 23 ms to start from `.qbc`, 1.5 MB | |
| twidget: the litehtml fork, TwidgetCore, `gesture_policy.cpp` | with `-fno-exceptions` and a patch of 65 lines to two files (`encodings.cpp`, and `renderer.cpp` to say UTF-8 as certain) | ops to a display list, touches to events; Telegram's `core_tests` pass, 392 of 392 | 0.77–1.08 MB |
| The C++ glue, `packages/desktop/sandbox`, whole | no | no: a thread for each runtime, and `std::thread` aborts under wasip1 | |
| Its pure parts (`cpu_budget`, `sdk_policy`, `gesture_policy`, `intl`, `json.h`) | yes | not run | |

Measured: an instance of the engine in 1 ms (the module compiles once in
0.4 s); the sandbox bundle in 16 ms from `.qbc`, 74–86 from source; a
widget of the compat corpus booted through the script, the validator and
the renderer in 11–51 ms, all 19 without an error; the trivial document
laid out in under 1 ms. The `.qbc` files do not depend on the pointer's
size: compiled inside the wasm32 engine, the validator's is the shipped
file byte for byte.

What it changes in the plan:

- **`WithCloseOnContextDone` costs five times** on this interpreter (a
  benchmark of 520–640 ms becomes 2.6–3.0 s): wazero checks at every loop
  header, and the interpreter's dispatch is a loop. It does stop an engine
  whose interrupt is off (200 ms asked, 200.6 got). Too dear for every
  widget. To try instead: a counter in a WebAssembly global, decremented
  at loop headers by a pass over the module (binaryen), calling the host
  at zero; a global is out of reach of corrupted memory. Not built, and
  decided against (2026-11-16): no stop from outside, here as in the
  client's other modules.
- **C++ exceptions are no way**: wazero runs them only after
  `wasm-opt --translate-to-exnref` with experimental features, 30–60
  times slower. The patch stays.
- **An i32 result of wazero's has garbage in its upper half**: decode
  with `uint32`.
- **The glue is written in Go**, as planned: nothing else can be had.
- **Tests without Node**: the JSON fixtures, the conformance set's 68
  widgets (each publishes its result in `data-conformance` on `<html>`,
  read from the validated ops, no renderer needed), `manifest.json`, 183
  reference pictures, the stress kit and every corpus are plain files;
  twidget's C++ tests run under wazero as WASI commands. Only the
  Playwright suites and the tools that make pictures need Node.

## The plan

Each step ends in something to run. Dependencies and licenses are
questions for the maintainer, listed after.

**0. Decisions and the layer.** The open questions below; gotd at layer
233 (a newer gotd, or its schema regenerated). **The layer is in**
(2026-11-29): gotd has had 233 since v0.164.1, and the client takes
v0.166.1, its newest release, as it took v0.162.0 for layer 229. No type
the client uses was renamed, so no code changed: `messageMediaWidget`
reaches `tgstore` as other media it does not show do (the text kept,
"Attachment" in the list of chats), `updateMessageWidgetData` is dropped
as other updates not handled are, and `messages.getBotWidgetQueryAnswer`
and `messages.getWidgetPublicData` are there to call. Of what else
230–233 changed, the client reads nothing: a username's `expired` and
`deletable` (Telegram Desktop reads neither), a reply's `quote_rich`,
`botVerification`'s description as text with entities, `sidebar` of
`channels.toggleForum`, which it does not call.

**1. `pkg/quickjs`: the engine.** From a clean sheet, with the old
package's shape (a reactor module built with wasi-sdk, a shim in C, one
instance per context): the fork at widget-sandbox's pin, a heap limit and
stack size, `__host` and `__hostBinary` as imports, and the bundles
loaded from bytecode (16 ms against 74–86 for the sandbox bundle). Tests: the old
ones, a script that loops, one that exhausts memory, and the stop from
outside. **Built** (2026-11-16), the stop from outside as an interrupt
the engine itself takes: "Step 1 as built".

**2. `pkg/widget` (the name is open): the sandbox without a renderer.**
The host's glue in Go, the fifth copy: `SandboxEngine` (tasks, timers,
frames, the CPU budget, visibility), the validator in its own instance,
the SDK's policy and the gesture policy. Canned layout answers, as
widget-sandbox's own harness has. Done when the shared fixtures pass
(`cpu-budget.json`, `sdk-policy.json`, `gesture-policy.json`,
`intl-cases.json`), the compat corpus loads, and the attack corpus leaks
no URL into validated ops. `Intl` from the host: the question of the old
plan stays, now with fixtures to pass. **Built** (2026-11-29), with
Telegram's `BasicIntl` for `Intl`: "Step 2 as built".

**3. `pkg/litehtml`: the renderer.** TwidgetCore and the fork built with
wasi-sdk behind the `twl_*` C ABI, in place of Emscripten's `wasm.cpp`:
the backend's calls (fonts, text widths, images) as imports, the display
list and canvas ops out as JSON. The patch against exceptions is 65 lines
("What builds to WebAssembly"). Done when a tool turns a message log into
a display list for the compat corpus, with the script's layout queries
answered by the renderer, and twidget's own tests pass under wazero.
**Built** (2026-11-29), and wired into step 2's `Host`: "Step 3 as built".

**4. The painter, in `internal/messenger/ui`.** The display list drawn
with Gio, text with the client's shaper and emoji, measured by the same
shaper the backend answers with. A render test (`WIDGET_PNG_DIR`) over
widgets of our own and the conformance set's visual widgets, looked at
beside their reference pictures. What Gio lacks is found here: radial and
conic gradients, blur (shadows, `filter`, `backdrop-filter`); drawn on the
CPU into a cached image first, in Gio's fork if it shows in frames.
**Built** (2026-11-29): "Step 4 as built".

**5. In the history, static.** `model` gets the widget media; `tgstore`
reads `messageMediaWidget` and inflates the payload; `historycache` keeps
it and the height a widget settled at; the bubble sizes by the anchors
(200–600 wide, 50–600 tall, a placeholder before the first render),
draws the time over the corner with the safe area, the "Widget stopped"
badge, the theme's 15 colors and tokens per bubble, light and dark.
`rendererRevision` changes. `mockstore` gets widgets as landmarks for
`-demo-open`. No script input yet: a widget draws its first state.
**Built** (2026-11-29): "Step 5 as built".

**6. Alive.** Input (taps, pointer events, hover, the gesture policy over
the history's scroll, swipe-to-reply and the menu), frames and timers
while seen, pause off screen, destroy and re-create by scroll with a
pool of warm instances, the resize anchor, text selection and copy,
links and `copyText` with their confirmations, Web Storage per message,
deleted with the message. **Built** (2026-11-29): "Step 6 as built".

**7. With the bot.** `chat_data` and `public_data` from the message and
`updateMessageWidgetData`; `request()` through
`messages.getBotWidgetQueryAnswer` with the gates of the policy;
background requests in the bot's chat; the poll of a shared widget while
one watches; forwards (`is_copy`), the viewer. This sends to Telegram: by
the rule about developers' accounts it is tried on the test server, with
a bot of the maintainer's.

**8. The rest.** Canvas 2D (a rasterizer for TwidgetCore's `CanvasOp`s),
compositor layers for animations of transform and opacity, the inline
results' preview. The wallet is last and may stay `null`: the client has
no wallet, and the SDK allows that. **Built** (2026-11-30), but for the
inline results' list, which needs requests: "Step 8 as built".

**Throughout.** The conformance set's run file and report
(`packages/conformance/CLIENTS.md`) from step 4 on; memory per widget
measured from step 2 (Android measures 6.3 MB for QuickJS and the
validator per bubble: the reason for a shared validator and for dropping
instances off screen); the stripped binary's size with each module; rows
in `docs/THIRD_PARTY_LICENSES.md`.

## Step 1 as built: `pkg/quickjs`

Built on 2026-11-16 with wasi-sdk 34; measured on the development VM
(i5-12500H, Linux, wazero v1.12.0 compiling the module).

- **The module**: the fork at `b526a817` without a patch, built as the
  fork builds itself (`QUICKJS_NG_BUILD`, unsigned `char`) behind
  `build/qjshim.c`, a shim of our own: nothing of widget-sandbox is
  compiled in. 1.1 MB, 320 KB as zstd, embedded; the same build gives the
  same bytes. It imports WASI (the clock, random numbers) and three
  functions of the host: `interrupt`, `call`, `take`.
- **The API** is what Telegram's glue has over the engine
  (`QuickJSContext`): `Register` (the host's functions by name, as
  `__host`, `__hostBinary` and the validator's `__diag` are: arguments as
  text, answers undefined, null, a string, a number or an ArrayBuffer),
  `Eval`, `EvalModule`, `EvalBytecode`, `Compile`, `Capture`, `Call`,
  `RunJob`, `JobPending`, `Memory`. The limits are the clients' own calls,
  `JS_SetMemoryLimit` and `JS_SetMaxStackSize`: 8 MB, and 1 MB as the web
  client has (the module's stack is 2 MB).
- **Bytecode**: the shipped `.qbc` files load as they are, and both
  bundles compiled in this module are the shipped files byte for byte.
  The container's hash is FNV-1a from a basis of Telegram's own
  (`1469598103934665603`, not the standard one).
- **Measured**: a context in 2.7 ms; the sandbox bundle in 16–27 ms from
  bytecode against 96 from source, and after it a heap of 1.9 MB in an
  instance of 5.9 MB (the validator's: 2.1 and 5.2 MB).
- **Deadlines are decided in Go**: the engine's interrupt handler asks
  the host, which keeps a deadline for a call or for a task of many
  (`SetDeadline`), moves it by what the script did not spend (`Extend`),
  and stops a script from another goroutine (`Interrupt`; `Close` does
  not wait for a running call either). A loop, a recursion, a promise's
  executor, a getter, `toJSON`, a sort's comparison and a RegExp that
  backtracks are stopped at the deadline, cannot catch it, and the
  context answers after. So is the heap's limit; an instance out of
  memory below it is the same error, not a trap.
- **What the interrupt does not bound**: the engine polls every 10,000
  loops and calls of the script (`JS_INTERRUPT_COUNTER_INIT`, a constant
  of `quickjs.c`), not by the clock. A loop whose every step is a long
  builtin (`join` of an array of 300,000, 9 ms a step) ran its 300 steps,
  2.6 s, under a deadline of 100 ms; by the count its first poll would
  come after tens of seconds (not run that long). `JSON.stringify` of
  arrays nested 100,000 deep ran 10 s without a poll. The same engine
  does the same in Telegram's clients. What holds here: a call that took
  over `Limits.Slow` (5 s) ends its context, after the fact. Lowering the
  constant is a patch of one line to the engine, and its cost in a tight
  loop is not measured: a question for the maintainer.
- **The stack**: 1 MB is about 3,000 nested calls of the script's
  functions (2,300 through a builtin); past them the script gets its own
  error and the context lives. In wazero's interpreter (`sandbox.Interpret`,
  on while the client profiles on Windows) the interpreter's own ceiling
  of 2,000 calls comes first: a trap, and the widget's context is closed.
- **A panic in a host function** is reported (`crash.Guard`) and ends the
  context, as a trap or an answer that makes no sense does
  (`ErrCrashed`); the program goes on.
- **Tests**: `go test ./pkg/quickjs`, 3.5 s; the one of Telegram's
  bundles reads them from `KOMARUGRAM_WIDGET_JS` or from the clone of
  `tdesktop` in the root, and is skipped without them. Since step 2 the
  bundles are in the repository too (`pkg/widget/bundles`).

## Step 2 as built: `pkg/widget`

Built on 2026-11-29 on Windows 11 (AMD Ryzen 7 7735HS, 8 cores, 16
threads; wazero v1.12.0 compiling the module), against widget-sandbox v0.6.5.

- **The glue in Go, the fifth copy.** `Engine` is `SandboxEngine`: the
  widget's script and Telegram's DOM in an instance of `pkg/quickjs` of its
  own, booted from `sandbox-bundle.qbc` (the stamp on the bundle's first
  line checked, as the C++ glue does), the host's functions and the shim's
  dispatcher deleted from the global object before the widget's code runs;
  then every task (event, timer, frame, viewport, resize, theme,
  visibility, bridge) through `__twDispatch`, with its jobs, `endTick` and
  the widget's scripts after it. Timers are the engine's own, in the order
  of their times and, at one time, of their making; off screen at 1 Hz, and
  no frames. The CPU budget is two of `cpuBudget` (the script's 300 ms a
  second, the host's 100 ms for layout queries and ops); a task waits past
  them and is never dropped; 128 queries or 1 s of them in a task stop the
  widget. `Validator` is `validator-bundle.qbc` in a second instance, one
  per widget: the bundle keeps one widget's model of nodes in a context
  (Android shares the validator's thread, not its context). `Host` puts
  them together with a `Layout` for the queries, `CannedLayout` being the
  harness's answers (a box of 100×20, text 6 px a character), and records
  what a renderer would be given.
- **The policies** are ported from the C++ copy
  (`packages/desktop/sandbox`), in the same order of checks, to pass the
  shared fixtures: `cpuBudget`, the SDK's checks (links, haptics and their
  gate, the bridge's calls, storage, the bot's data, the viewer, the chat
  type, answers, the request gate, the wallet's TON Connect payloads,
  previews), the gesture policy (`ClaimOf`, `GestureArbiter`, exported for
  the bubble's recognizers in step 6), and `BasicIntl`.
- **What the script hands over** is read with a JSON reader of the
  package's own (`json.go`): members kept in order, nesting at most 128
  deep, and a lone surrogate kept as its three bytes of WTF-8, as the
  engine gives a script's string with one. `encoding/json` would make it
  U+FFFD, and a link, a request's data or a text to copy with one would pass
  the checks that must refuse it (`TestSDKStringsRefuseSurrogates` shows
  both). Log and diagnostic texts are cut to 4000 bytes, kinds to 64, a
  storage commit refused before it is parsed when it cannot be within the
  quota, at most 64 timers, random bytes at most 65536.
- **Threads.** An engine has a goroutine of its own; every call into the
  script and every `Delegate` call runs on it, so a hung engine holds that
  goroutine and a core, never a window's. The validator is called on it too,
  from inside the widget's `__host("ops")`: another instance, whose time is
  taken off the widget's slice (`quickjs.Context.Extend`) and charged to its
  quota, as Telegram's glue charges its validator's thread.
- **Where this glue differs from the C++ one**, on purpose:
  - The script's time is the wall clock less what the host took (the
    validator, layout queries); Telegram's clients measure the thread's CPU
    time, with the wall clock as a backstop. A machine busy with other work
    takes from a widget's 500 ms.
  - The validator failing (out of its 2 s a call, of its heap of 32 MB, or
    its engine failing) stops the widget, "The validator failed (…)": its
    model of the nodes is not trusted after. The C++ glue reports
    `validator-error` and goes on with empty batches; a thrown exception of
    the validator is that here too.
  - A widget that dies has its instance closed then, and its memory given
    back; the C++ glue keeps it until the host is destroyed.
  - The engine's clock is a `Clock`, so that tests run on one of their own
    (AGENTS.md, "Tests"); the client passes none and gets the system's.
  - The deprecated `onBridge` is not there, nor `canvasWords`, `binaryOps`
    and `morphUpdates`, which the C++ glue lacks too.
- **The bundles** are in `pkg/widget/bundles` as Telegram ships them,
  zstd-compressed by `bundles/update.go`: 695 KB embedded for 1.9 MB, unpacked
  once for a `Runtime`'s life. A clone of widget-sandbox made on Windows with
  git's `core.autocrlf` (as this machine's is) has its bundles rewritten
  with CRLF: the stamp is not found ("has no version stamp") and the
  bytecode's hash no longer matches its source. Clone with
  `git -c core.autocrlf=false clone …` for `KOMARUGRAM_WIDGET_JS`;
  `pkg/quickjs`'s test of the bundles fails on such a clone too.
- **Measured** (one widget at a time unless said):

  | What | Took |
  |---|---|
  | `NewRuntime`: both engines compiled, the bundles unpacked | 0.77–0.94 s |
  | The sandbox bundle from bytecode | 36 ms idle, 57–67 ms on a busy machine |
  | A validator started (bundle from bytecode, `create`) | 61 ms (benchmark) |
  | A widget booted with its validator: `calculator.html` (benchmark) | 205 ms: the bundle 60, the widget's HTML and script 95–109, the validator on its first batch 45–52 |
  | The compat corpus's 19 widgets so | 210–280 ms at the median; at most 325 ms, or 1.2 s with the machine busy |
  | A widget's memory with its validator, as the sandbox's budget counts it | 14.3 MB, the same for all 19: 7.1 MB the engine's instance, 7.2 the validator's; their heaps 1.9–2.1 and 2.1 MB |

  The budget counts the capacity of the instances' memories, which grow by
  half and never shrink; in it are the module's stack of 2 MB, the 1.3 MB of
  bundle source and bytecode the engine is handed to load it (the hash of
  the source is checked inside the module), and the heap. Android measures
  6.3 MB a bubble. Held in the client's one budget of 256 MB, 17 widgets
  fit: the 18th of the compat corpus alive at once failed with "Memory limit
  exceeded". Cheaper: the source's hash computed in Go, so that the source
  is not copied into each instance (a change to `qjshim.c`); instances
  dropped off screen and kept warm in a pool (step 6).
- **Tests**: `go test ./pkg/widget`, 39 s, about 5 s with `-short`. The four
  shared fixtures pass whole: `cpu-budget.json`, `sdk-policy.json` (431
  cases), `gesture-policy.json`, and of `intl-cases.json` the 139 cases
  marked basic, which Telegram's own `BasicIntl` answers; the other 27 are
  its ICU provider's. The compat corpus: 19 of 19 load, live 1.5 s, throw
  nothing (3 s). The attack corpus: 133 files with a click each, 1.5 s each,
  in parallel (16 s); no URL in the validated ops (the harness's scan,
  `leaks`); 8 stopped by the limits: `deep-nesting` (the validator's 1024
  levels), `fallback-at-boot` (the CPU limit, as Telegram's suite expects),
  `layout-query-loop` (the queries' limit), `mem-cap-probe`,
  `mem-steady-growth`, `mem-uncaught-growth` (the heap), `mem-huge-bitmaps`
  (the validator's canvas cap) and `timer-flood`: 100,000 `setTimeout`s
  refused take this engine 1.3 s of script, past the slice of 500 ms, where
  Telegram's suite expects the widget alive on V8. The corpora run on the
  system's clock: on the tests' own, `cpu-greedy-timer` and `cpu-kill-after`,
  which wait in a loop for `performance.now()` to move, were stopped instead
  of throttled. The engine's own tests (timers, a widget unseen, the limits,
  links and requests only on a tap, storage, `Close` during a script) run
  on the tests' clock. The fixtures and corpora are read from the checkout
  `KOMARUGRAM_WIDGET_JS` points into, and the tests are skipped without it.
- **Go's CPU profiler** crashes the process on Windows when it samples a
  thread in wazero's compiled code (`runtime.sigprof`, an unexpected
  signal): profile engines on Linux.

## Step 3 as built: `pkg/litehtml`

Built on 2026-11-29 with wasi-sdk 34 (Windows build, in Git's sh);
measured on an AMD Ryzen 7 7735HS, Windows 11, wazero v1.12.0 compiling
the module. The logs below, and the harness of the research that made
the first of them before step 2 was there, are kept beside the
repository, in `komarugram-widgets-research` on that machine.

- **The source**: twidget at `c42367b5` (2026-11-12). widget-sandbox
  pins no twidget; Telegram Desktop pinned this one in the commit that
  moved it to v0.6.5 (`6df46a4`, widget-sandbox at its merge of v0.6.5,
  `60a4d284`). Of widget-sandbox v0.6.5 the build takes the gesture
  policy (`gesture_policy.cpp`), the JSON helper and the profile's UA
  style sheet, as twidget's CMakeLists.txt does.
- **The module**: TwidgetCore, the litehtml fork with gumbo, and the
  gesture policy behind `build/twlshim.cpp`, a shim of our own with the
  `twl_*` names of twidget's `platforms/web/wasm.cpp`: one renderer per
  instance, the Backend's seven calls (fonts with metrics, text widths,
  images, canvas runs, reads and releases) as imports, and every answer
  as JSON in one buffer. Built `-O2 -fno-exceptions`, 2 MB of stack below
  the data; it imports WASI's clocks, environment and standard streams
  (no files are given it). 3.2 MB, 1.08 MB as gzip -9, 834 KB as zstd,
  embedded; built twice, the same bytes (2 min 49 s a build, 16 threads),
  and the sources are copied with their lines' ends made plain first, so
  that the patch applies to a checkout in CR LF. `TESTS=1` builds twidget's
  tests instead and runs them under wazero (`build/runwasi.go`).
- **The patch** (`build/twidget.patch`, 61 lines in, 45 out, applied to
  the copy): litehtml's prescan of a document's bytes for a `<meta>`
  charset aborts by a return instead of an exception, and the renderer's
  fallback parse says UTF-8 as certain. No other part throws; with
  `-fno-exceptions` anything that would aborts, a trap that ends the
  instance. litehtml's caches take a `std::mutex`, which wasi-libc keeps
  without threads.
- **twidget's tests** pass under wazero, every suite of its CMakeLists.txt
  that is not a platform's: `core_tests`, 453 of 453 at this commit (the
  392 of the trial were of an earlier one), in 15–16 s, 6.4 of them its
  own sleeps, the module compiling in 3.5–3.9 s, being unstripped; the
  paint policy's, 220 checks against widget-sandbox's shared fixture
  (`paint-policy.json`); `local_paint_key_tests` (26), `alpha_bounds_tests`
  (181,290 checks), `paint_exclusion_cache_tests` (108) and
  `paint_exclusion_rules_tests` (20,930), each under a second. None fails.
- **The API** (`Runtime`, `Renderer`, one per widget, under
  `pkg/sandbox`): `Receive` takes any host → renderer message of the
  protocol (ops, a query, the theme, the safe area, listen, policy…) and
  answers the renderer's messages; `Paint`, `Damage`, `Composition`,
  `LayerContent`; the input (`Pointer`, `Hover`, `Wheel`, `Key`, the
  editor's calls, the selection); `Tick`, `WantsTick`, `NextTickIn`;
  `Size`, `Stats`, `HTML`. A `Backend` answers fonts, widths, images and
  canvases.
- **Nothing it answers is trusted**: messages are JSON objects of a type;
  what the host acts on (size, gesture, bubble, limit, violation) is read
  and bounded, and what goes on to the script stays raw. Display lists,
  canvas batches, compositions, damage, the editor and the selectable
  text are decoded into Go types and checked: numbers finite and within
  2²⁴, sizes not negative, a path's points as many as its steps take,
  every push popped in order within 1024 levels, counts and texts
  bounded (200,000 commands, 64 KB a text, 4096² a canvas). A command
  that names a font, an image or a canvas the Backend did not make would
  draw nothing, and is left out. What the module asks of the Backend is
  bounded before the Backend sees it (a font's families and size, a
  text's length, an image's URL, a canvas's size), and what the Backend
  answers is held to the same bounds on its way back. An answer that
  fails, a trap, or a Backend that panicked (`crash.Guard`) ends the
  renderer (`ErrCrashed`); the program and the other renderers go on.
- **No stop from outside**, as for every module of the client: a call
  past `Limits.Slow` (2 s) closes the renderer after the fact, the
  Backend's time apart. twidget's own render throttle charges a widget
  for its builds.
- **Measured**: the module compiles in 2.1–2.3 s here (once a process,
  then from `pkg/sandbox`'s cache), a renderer starts in 6–12 ms (19 ms
  the first) and holds 3.3 MB. The trivial document
  (`testdata/trivial.json`) is laid out in 1.5 ms, its fonts made
  included, and painted in under a millisecond. The 19 widgets of the
  compat corpus, replayed from their ops logs into fresh renderers:
  2–14 ms each, painted in under 3 ms, 3.3–3.5 MB. Go's clock ticks
  coarsely on Windows: times under a millisecond are not told apart.
- **The hookup to step 2**: a `Layout` of `pkg/widget` that is also a
  `widget.Renderer` (`Send`, the protocol's messages in and out as JSON
  text) lays the widget out. `litehtml.Layout` is one, and the two
  packages import neither the other. The `Host` sends it what
  widget-sandbox's `WidgetHost` sends its renderer: the theme, the content
  safe area and the policy before the widget boots; then, in the order
  the script made them, every batch of ops, list of listened events,
  `preventDefault` and animation the validator passed, the queries
  themselves (the result's `binaryBase64` decoded for `getImageData`), the
  theme anew, and `frozen` when the widget stops. What the renderer
  answers is acted on as `WidgetHost` does: the widget's events go to its
  engine (trusted ones counted as the user's presses), its viewport and
  its observed elements resized too, a primary press begun and ended
  opens and closes the haptics' window, a paint limit passed stops it
  under strict, a violation is a diagnostic, and the height it settles at
  is recorded (`Record.Height`, within 50–600). A renderer that fails
  stops its widget ("The renderer failed (…)"), as a validator that
  fails does. `CannedLayout` stays for the tests of the sandbox alone.
- **The compat corpus, script → validator → renderer → display list**
  (`TestCompatCorpusRendered`, without `-short`, with the checkout of
  widget-sandbox): 19 of 19 boot and live 1.5 s with no error in their
  consoles, nor a violation or a failure of the renderer; their 34
  layout queries are answered by twidget from the document their ops
  built (`canvas-bar-chart` 11, `canvas-line-chart` 10, `svg-chart` 6,
  `dark-mode` 4, …); each is painted, 11–98 commands, 105–362 px high. A
  widget's boot, from `Start` to its load, the engines, the validator and
  the renderer together: 68–212 ms.
- **`cmd/widget-render`** takes a widget's `.html` and runs it so,
  painting it after `-settle` (1.5 s) of its life; it writes the display
  list, the renderer's messages and the timings, and what the renderer
  was sent as an ops log (`.ops.json`, a JSON array of host → renderer
  messages). It replays such a log, or one widget-sandbox's harness
  writes (`sandbox-node.ts --ops-file`), into a renderer of its own: each
  of the 19 replays in at most 16 ms to the display list and the height
  it had booted, the same to the command (`KOMARUGRAM_WIDGET_OPS` runs a
  directory of logs in `go test`).
- **A pitfall**: a widget-sandbox cloned with Git for Windows' default
  (`core.autocrlf=true`) has its bundles in CR LF, and their `.qbc` then
  refuses them ("compiled from another source"; step 2 meets it as a
  bundle without its stamp). The tests here ran on a clone checked out
  again with `core.autocrlf=false`.
- **Since the pin**: twidget had 79 commits more by the end of
  2026-11-13, a hardening sweep ("the renderer bounds what ops hold
  without the validator", caps on selectors, fonts, image sources, the
  parser's open elements); a bump of the pin and a rebuild, the patch to
  be checked. Telegram Desktop moved on 2026-11-22 to "safe Rust ports" of
  twidget and widget-sandbox, and ran widgets "on the Nova engine instead
  of QuickJS" (its commits `fbdd619`, `5916b24`; read as commit messages
  only); widget-sandbox's other clients were not looked at.

## Step 4 as built: the painter

Built on 2026-11-29 on Windows 11 (AMD Ryzen 7 7735HS), Gio's fork at
`11c4ff426899`, drawn by its Direct3D 11 renderer, headless.

- **What it is.** `widgetPainter` (`internal/messenger/ui/widget_paint.go`)
  draws a display list of `pkg/litehtml` into Gio's ops, at a scale of
  device pixels to the CSS px, clipped to the widget; `widgetBackend`
  (`widget_backend.go`) is the renderer's `litehtml.Backend`. The bubble of
  step 5 keeps what a paint recorded (an `op.CallOp`) while the display
  list is the same: a frame then costs the GPU's drawing only.
- **Text in the client's fonts.** A font is the CSS family list as a Gio
  typeface: the generic families and the names of the platforms' system
  fonts (`-apple-system`, `system-ui`, `sans-serif`, Roboto, Inter,
  Helvetica, Segoe UI, Arial) are the client's text typeface, `monospace`
  and its kind the client's code typeface, `serif` the system's, and the
  client's text comes last, as Telegram Desktop's backend resolves them
  (`qt_backend.cpp`); a family named otherwise is tried first, though
  profile 1's validator drops named families anyway (`13-out-of-profile`).
  Emoji come from the client's emoji (its pack's pictures, or the emoji
  font). Font features (`tnum`…) are not Gio's, and are left out.
  `defaults.NewShaper` and `defaults.Typefaces` (new in `gio-mw`, what a
  theme makes its shaper and typefaces of) make one shaper for all
  widgets' backends, under a lock, anew when the fonts change; text is
  measured with it at the size it is drawn at (the size times the dpr),
  one line, spaces kept at their widths (`DisableSpaceTrim`: twidget
  measures words and the spaces between them apart). The window's shaper,
  made the same way, draws it: the same glyphs at the same advances (a ZWJ
  sequence the system's emoji font lacks measures and draws alike, three
  glyphs at 18.78 px). A font's metrics are its glyphs': ascent and
  descent of "0", its advance the `ch`, the top of "x"; Gio tells no line
  gap, so a line is ascent and descent. Text is shaped between 8 and 512
  pixels and scaled past them: Gio keeps a glyph's size in 10 bits, and
  panics past it, and rounds it to 1/64 of a pixel.
- **Images** as the client decodes a stranger's picture (chatmedia): a
  `data:` URL, base64 or percent-encoded, of a PNG, JPEG, GIF (its first
  frame) or WebP by Go's decoders, at most 1024 pixels a side and 4 Mpx a
  widget together; a decoder's panic is reported and the picture not
  shown. SVG, BMP and ICO are not pictures here (the renderer shows its
  placeholder, as the reference does).
- **What is drawn how:**

  | Command | Drawn with |
  |---|---|
  | `FillRect`, `StrokeRect`, ellipses | Gio paths: rounded rectangles of elliptic corners (their radii fitted as CSS fits them), a stroke as the ring between two |
  | `Text` | the shaper's outlines (`Shape`) and its colour glyphs and emoji pictures (`Bitmaps`), on the baseline given |
  | `Image` | the decoded picture, scaled into its box, in the clip and radii of its background |
  | `Linear` | a strip of its colours on the CPU, a texel a device pixel along the gradient's line, stretched across it |
  | `Radial`, `Conic` | on the CPU, a pixel a device pixel |
  | `ClipPush` | a Gio clip: a rounded rectangle, or a clip path |
  | `Path` (SVG) | a fill by the non-zero rule as Gio's path; by the even-odd rule, its subpaths turned so that the non-zero rule fills the same (rings, holes), or on the CPU when a subpath crosses itself (a star); a stroke as polygons of its lines, joins (miter, round, bevel), caps and dashes, which Gio's strokes have none of; gradients, focal radial ones too, on the CPU |
  | `GroupPush` | its transform; its opacity as a Gio opacity layer, or in its colours when it holds one shape alone |
  | `Shadow` | on the CPU: the rounded rectangle's coverage, a Gaussian of half the blur radius as three box blurs, the box cut out of an outer shadow, an inset one inside its box |
  | `FilterPush` | colour functions in the colours drawn and the pictures' pixels; a blur, and a drop shadow's, off the frame (below) |
  | `Backdrop` | what was drawn under it, on the bubble's colour, drawn again through the filter: off the frame when it blurs |

  Rasters made on the CPU are kept with the painter while the last two
  paints drew them (at most 6 Mpx), so that a paint again makes none.
- **Blur off the frame.** What a filter, a drop shadow or a backdrop
  filter blurs is anything the widget draws, text included. That part of
  the display list is recorded on its own, drawn by the GPU off the frame
  (`renderSnapshot` on a goroutine, as the client draws its avatars and
  the messages that leave), blurred on the CPU as a browser blurs
  (premultiplied sRGB, the outside transparent), and kept; the painter's
  `invalidate` is called for the widget to be painted again. Until then a
  filter's contents are drawn without the blur, and a blurred shadow or a
  backdrop not at all. The fork's blur layer (`paint.PushBlur`, the
  composer's) was tried first and dropped: it halves its picture by whole
  powers of two, so at the radii of CSS (3 px, 5 px) a square came out in
  blocks of four pixels, and under the painter's scale it was drawn beside
  its place, the sharp square showing through. Making it fit would be a
  change of the fork.
- **Gio's colours, two findings.** Gio decodes an image's texels from sRGB
  channel by channel, premultiplied as they are, so a texel that is not
  opaque comes out darker than it is: the white fade of `02`, white at
  60%, was grey. The painter writes every raster, and rewrites the
  widget's pictures, as the sRGB of linear light times alpha, which Gio
  decodes right (and `photoedit.Straighten` reads back). The client's other
  pictures (the translucent edges of stickers, emoji, avatars) have the
  same fault; not changed here. And Gio blends in linear light where a
  browser blends sRGB: black at 35% over white is `#d4d4d4` in Gio and
  `#a6a6a6` in a browser, so shadows, scrims and the theme's translucent
  buttons came out pale, and light ones over dark too bright. `blendFix`
  (`widget_raster.go`) gives Gio, for each translucent colour and raster
  texel, a colour and an alpha that it blends into what a browser blends
  over the bubble's colour: there it is exact (the 50% blue square of `01`
  is (153, 178, 229) as in the reference, the dark theme's buttons of
  `14` to a unit), and for a dark colour over anything (a shadow over a
  card). Over other colours it is closer than Gio's own, not the same; an
  opacity layer of two shapes or more, the pictures and the edges Gio
  smooths blend as Gio does.
- **A display list is a stranger's.** Beyond what `pkg/litehtml` checks:
  4·n + 1024 commands drawn a paint, replays included; 64 opacity layers,
  past them a group's opacity goes into its colours; 16 pictures asked off
  the frame and 8 parts drawn again (drop shadows, backdrops), none inside
  another; a transform past 2²⁰ device pixels to the CSS px, or one that
  flattens, draws nothing; a raster is of the device pixels it covers
  within the widget, at most 1 Mpx and 4096 a side, and coarser for a
  blur past 16 pixels, 8 Mpx of them made a paint; a path's lines at most
  2¹⁸ points and a paint's 2²⁰; a dash pattern of more than 2¹⁴ dashes is
  drawn without its gaps; an even-odd path of more than 2048 points is
  taken not to cross itself. `TestWidgetPainterHostileLists` paints lists
  at those bounds (1024 groups that scale, filters with shadows nested
  1024 deep, 1000 backdrops, shadows and gradients 2²⁴ px wide, 4096 stops,
  a dashed stroke of 2²⁴ px, 64 KB of text in a font of 2¹⁴ px): no
  panic, at most 0.13 s for a paint of the worst (1024 clips of paths of
  2000 points).
- **Found in step 3**: `pkg/litehtml` refused a gradient whose stops lie
  outside 0–1, which twidget sends for a stop placed past the gradient's
  end and for every repeating gradient it unrolls, and ended the renderer:
  `02-colours-gradients` and `05-transforms-effects-b` failed. Stops are
  now any offset within `MaxCoord`, in order, at most 4096 (twidget's
  `max_repeated_color_points`; was 1024).
- **The render test**, `WIDGET_PNG_DIR` (in `cmd/render-all` as `widgets`):
  each of the conformance set's 17 visual widgets, booted through
  `pkg/widget` and `pkg/litehtml` as step 5 will (the theme's default
  palette, its header's safe area, 0.4 s after its load), at the
  reference width of 390 CSS px at 2 device pixels to one, light and dark,
  beside its reference picture (Chromium's, `refs/visual`, light, and dark
  where there is one); and four widgets of ours for what the set leaves
  out (`testdata/widgets`: scripts and emoji, shadows, filters, opacity
  over a group, transforms of text, a backdrop with brightness, gradients
  CSS and SVG, joins, caps, dashes, even-odd fills, PNG with alpha, JPEG,
  GIF, a picture past 1024 px). Without `KOMARUGRAM_WIDGET_JS`, ours
  only. It writes the timings beside the PNGs.
- **What still differs from the references**, by widget:
  - The fonts are the client's, not macOS's: on this machine without Noto
    Sans the Go fonts for text and Courier New for code, wider than SF Pro,
    so lines break elsewhere (`01`, `03`, `04`, everywhere). The structure
    (weights, alignment, letter spacing, decorations, direction, Arabic
    joined, the line clamp) is the reference's. Windows' emoji font has no
    flags (letters, as in the client) and draws a family it lacks as
    people overlapping (`03b`, ours); with the client's emoji pack both
    are pictures. Korean and Hindi show as boxes here: no font of the
    client's shaper has them on this machine.
  - Translucency over other than the bubble's colour: the blue square of
    `01` over red is (121, 105, 184) against (128, 76, 127); the disabled
    button of `14` (an opacity layer) is a little lighter; pictures'
    translucent edges and smoothed edges are Gio's.
  - `02`: the tiled image under the fade is a broken PNG (its zlib
    checksum wrong, 1219 bytes of the 1220 its rows take, row filters of
    51), which Chromium draws and Go's decoder refuses: nothing is drawn.
  - twidget's, not the painter's (its display list says so, and its own
    web painter draws the same): a wavy underline is a straight one
    (`03a`); a gradient of `background-size` is one gradient over the box,
    not tiles (our checkerboard); in text of 15 px, `sup` sits 17.5 px up
    and `sub` 8.5 px down, where CSS puts them 5.6 px and 2.8 px (ours,
    the same with the Go fonts of `cmd/widget-render`).
  - Canvases are empty (`08a`, `08b`): step 8 draws them ("Step 8 as
    built").
  - Animations are drawn where they start (`06`, `07`): the renderer's
    frames are step 6.
  - The time over the corner (`17`) is the client's, step 5; the widget's
    band and corner are the reference's.
  - Pictures scaled up are smoothed a little more than Chromium's (the seam
    of `10`'s object-fit).
- **Timings for a frame** (the 23 widgets, light and dark; Go's clock
  ticks coarsely on Windows, so a time of one record is to 0.5 ms):

  | What | Took |
  |---|---|
  | The display list, twidget's paint | 0.5–2 ms (10 ms the animations of `06`) |
  | Recorded into Gio's ops, the first time: text shaped, rasters made | 0.5–30 ms; 150 ms when the fonts of a script are first loaded (`03b`'s Hebrew, Arabic and emoji) |
  | Recorded again, the rasters and the shaper's caches kept (mean of ten) | 0.05–0.5 ms |
  | The GPU's frame of it, the first (textures and glyphs uploaded) | 11–42 ms |
  | The GPU's frame after (headless, its pixels read back) | 1.6–4.9 ms |
  | A picture off the frame: a blur, a drop shadow, a backdrop | 0.2–0.25 s, of which about 0.12 s the headless GPU context and 1–60 ms the blur; one at a time (`snapshots`), the four of our effects widget 1.8–2.2 s |

  A filter that blurs moving content (step 6) would be drawn off the frame
  at every change: 0.2 s a picture is too slow for it. The way for that is
  the fork's blur layer made exact and placed (above), or a headless
  context kept between pictures.
- **Not done here**: canvases (step 8), compositor layers and damage (the
  whole list is drawn), frames and input (step 6), the time over the
  corner and the bubble (step 5).

## Step 5 as built: in the history, static

Built on 2026-11-29 on Windows 11 (AMD Ryzen 7 7735HS), tested with `-demo`
and the history's harness, headless (Direct3D 11).

- **The message.** `model.Widget` (`model/widget.go`) is
  `messageMediaWidget`: the page, the size anchors, `public_data` and its
  hash, `chat_data`, `widget_id`, `is_copy`, `can_query`,
  `background_query`, and `Settled`, the height it settled at; a message of
  one is `MessageWidget` (appended to the kinds, so that those kept keep
  their numbers), its text the caption. `tgstore` inflates the payload as a
  zlib stream (RFC 1950: gzip and raw deflate are refused), bounded at 256 KB,
  eight times the server's 32 KB, and as UTF-8 without NUL; a payload that
  fails any of it keeps no HTML and shows as unsupported media, as
  widget-sandbox's `docs/tgw-format.md` asks of a broken one. The chat
  list, search and replies name it "Widget" (`preview.widget`) where there
  is no caption. widget-sandbox asks clients to keep no bound of their own;
  this one is against a stream that inflates without end, past anything the
  server sends.
- **The cache.** The widget is in the message's JSON as any media; the
  height it settled at is too (`Widget.Settled`), written by
  `Cache.SetWidgetHeight` (`json_set` on the payload, within 50–600) when
  the bubble first draws the widget's state, and kept by `SaveMessages`
  over the message Telegram sends anew, which has none (the HTML never
  changes). The window keeps the heights of its own too
  (`chatPage.widgetHeights`), for a row made again before the cache is read
  again. `tgstore`, through `model.WidgetStore`, writes on a goroutine; the
  demo keeps none.
- **The bubble.** The widget is a part that fills its bubble to its edges
  (`bubblePart.full`: no `mediaInset`, the row's profiles and their
  prediction likewise, `partFull`), clipped by the bubble's corners where it
  is at its top or bottom. Its width is its anchor, or the bubble's widest,
  within 200–600 dp (CSS px are dp); its height its anchor, or else the
  height its state settled at, the one kept, or 160 dp, within 50–600.
  Until the first state comes, a placeholder of the tiles' colour. Where
  the widget ends the bubble (no caption under it, no reactions), the time
  goes on its plate over the bottom right corner, as on a photo, and the
  widget is told it as its content safe area (the band's height and the
  corner's width with their margins, in CSS px); with a caption the time
  is on the caption's line and the safe area 0.
- **The theme.** The 15 keys of the palette are the bubble's, incoming or
  outgoing (`widgetPalette`): `bg_color` the bubble, `text_color` its text,
  `hint_color` its time, links, buttons and accents the primary colour, the
  separators the outline's, `destructive_text_color` the error's. The tokens
  are the bubble's too: the message text's size and line height in CSS
  px, its padding (`8px 12px`, the bubble's), and a button of the primary
  colour at 12% over the bubble, its text the primary colour, 8 px round.
  `pkg/widget` sends them to the renderer (`Config.Tokens`, `Tokens`, their
  keys and lengths bounded, the renderer checking their grammar); before,
  it sent them empty. Light or dark is the window's.
- **The boot** (`history_widget.go`). A row's `widgetView` asks for the
  state of a `widgetSpec`: the page, the width, the viewport's height (the
  anchor, or 600), the dpr, the theme, the palette, the tokens, the
  language, the safe area and the badge's text, a comparable value. A
  state of another spec is booted anew, one boot at a time for a row, at
  most two at once (`maxWidgetBoots`: each holds its engine, validator and
  renderer, some 17 MB, and a core), on a goroutine of its own
  (`crash.Recover`, a panic being a state with an error), never while the
  history lays rows out off screen to measure them (`measuring`: a row with
  no height kept is not sure then). The widget boots through `pkg/widget`
  and `pkg/litehtml` as in step 4; after its load it runs until the
  renderer is sent nothing for 60 ms, at most 400 ms, or 5 s without a load;
  then its display list and size are taken, its host closed (its engine,
  then its validator), its engine waited for at most 2 s, and its renderer
  closed. What is kept is the display list and the backend that holds the
  fonts and pictures it names, a few hundred KB; the painter records it
  once and replays it while the state, the scale and the bubble's colour
  are the same and no picture drawn off the frame came. A row laid out at
  another width, theme, text size or language boots its widget again, the
  last state shown until then. The runtimes (both engines and the renderer
  compiled) are made on the first boot, 1.2–1.9 s, and kept for the
  process.
- **Stopped.** A widget the sandbox stops (a limit, the validator, the
  renderer) shows its last frame as its renderer froze it, with twidget's
  badge in its corner, its text the client's ("Widget stopped",
  `history.widget_stopped`; `Config.StoppedLabel`, which `pkg/widget` sent
  in English before); the time goes over the badge. A state with nothing to
  draw (a runtime or renderer that failed) is the placeholder with the
  client's badge.
- **The switch.** `Widgets` in the settings (Settings, Chats: "Show HTML
  widgets"), on by default (open question 6). Off, a widget's message is a
  line "This message is not supported by this version of the app"
  (`history.unsupported`) and its caption, as a payload that did not
  inflate is; nothing boots. The switch is in the history's
  `LookRevision`, so that the heights kept of either are not taken for the
  other's. `rendererRevision` is 29 and 30, from 27 and 28.
- **Found in the painter (step 4)**: an even-odd ring whose hole shares
  edges with it, which twidget makes of a border on one side of a rounded
  box (the tabs' underline of the compat corpus), was filled whole: the
  hole was taken to be outside by its first point, on the edge. `within`
  tests a point of the hole not on the ring's outline.
- **The demo** (`mockstore/widgets.go`): `tabs.html` of the compat corpus
  (`-demo-open widget`), a card of ours in the theme's colours, outgoing,
  320 wide, with a caption; one the paint limit stops (17 translucent
  boxes, `widget-stopped`); one whose payload did not inflate
  (`widget-broken`).
- **Measured** (the render test, the runtimes made): a widget's first state
  in 95–210 ms from the boot's start to its display list, the corpus's tabs
  194–209, ours 165–193, the stopped one 95–115; the first of a process
  1.9 s with the runtimes compiled. After the state, the sandbox's budget
  is back to 0 bytes (`TestWidgetBubble`).
- **Tests**: `TestWidgetBubble` (the state booted off the window, the
  instances let go, the height told the store, a page made anew opening the
  bubble at it), `TestWidgetsOff`, `historycache`'s `TestWidgetHeightKept`,
  `tgstore`'s `TestWidgetPayload`; `WIDGET_BUBBLE_PNG_DIR`
  (`TestRenderWidgetBubbles`, in `cmd/render-all` as `widget-bubbles`) draws
  the demo's four in the history, light and dark, and the first with
  widgets off.
- **Not done here**: input, frames and timers after the first state, a
  pool, pause off screen (step 6); the bot's data and requests, the
  message's context (`is_copy`, `can_query`… are kept, not passed) and Web
  Storage (step 7); the resize anchor (a static widget does not resize); a
  chat theme's bubbles (the palette is the scheme's, not a theme's
  gradient); right-to-left interfaces (the corner is always the right one);
  `messageMediaUnsupported`, which still shows its caption alone, without
  the line widgets off show.

## Step 6 as built: alive

Built on 2026-11-29 on Windows 11 (AMD Ryzen 7 7735HS), tested with the
history's harness, headless (Direct3D 11), against widget-sandbox v0.6.5.

- **A widget seen is alive** (`ui/history_widget_live.go`, `widgetLive`):
  its host (engine and validator), its renderer and its backend stay up
  after its first state. Every call into them runs on a goroutine of the
  widget's own, the driver's: the window hands it the pointer's events and
  its display frames, and takes the display lists it painted (`state`),
  never waiting on a module. The renderer is called from the driver (input,
  `Tick`, `Paint`) and from the engine's goroutine (`Send`) under its own
  lock. `pkg/widget` gained what a client's live widget needs (`live.go`):
  `Hooks` (the renderer sent something, a frame asked for, an action, a
  copy, a storage commit, the height, the anchor or a death changed),
  `State`, `Deliver` (the renderer's answers to input and ticks acted on as
  the answers to the host's own messages, on the engine's goroutine),
  `AnswerFrame`, `SetVisible`, `Now`; a host with hooks records at most 32
  of each list, and none of the batches, queries and listens, which a widget
  alive sends for as long as it is seen.
- **Input.** The widget's area in its bubble takes the pointer (press,
  drag, release, cancel, and the mouse's hover and leave, its CSS cursor
  shown) in CSS px and hands it to the driver, which gives it to the
  renderer (`Pointer`, `Hover`) and what the renderer answers to the host.
  The wheel is the history's: widgets get none, nor any key (sdk-v1.md
  §5.5). The double click that reacts to a message stays off the widget:
  its area is over the bubble's.
- **The gesture policy.** On a primary press the driver reads the claim of
  the renderer's `gesture` message and feeds `widget.GestureArbiter`
  (Down, Move, Up, Cancel, and its hold's timer on the widget's clock). A
  press the bubble takes is cancelled for the widget (`pointercancel`, no
  click). The message menu, which takes right clicks over the whole history,
  waits for the arbiter's word on a press over a widget, 150 ms at most
  (`widgetMenuWait`): over `touch-action: none` the right click is the
  widget's own `contextmenu` and no menu opens; elsewhere the menu opens
  where it was pressed. A finger held over what claims nothing opens the
  menu too (the client has no other long-press menu). A vertical drag of a
  finger is the history's: Gio's list takes it, and the widget gets
  `pointercancel`. A horizontal swipe the widget does not claim is the
  bubble's, but this client has no swipe-to-reply: the widget's press is
  only cancelled.
- **Frames and timers.** `requestAnimationFrame` asks the window for a
  frame (`Hooks.Frame`, then `invalidate`); at each display frame while the
  widget is seen the window tells the driver, which answers the frame at the
  widget's time (`AnswerFrame`), runs the renderer's `Tick` while it wants
  them (CSS animations, transitions, Web Animations, coalesced moves) and at
  `NextTickIn`, and paints when the document is dirty. Timers are the
  engine's own. A widget not laid out in a frame is off screen
  (`SetVisible(false)`): no frames, timers at 1 Hz, links refused; seen
  again, the frame it asked for runs. Animations step 3 left where they
  start play: the compat corpus's `css-animation` and `raf-animation`.
- **Blur and filters** move with their content: the headless context the
  pictures are drawn in is kept between pictures (`widgetGPU`, grown to the
  largest asked for within 2 Mpx, let go 10 s after the last), and each
  place a paint blurs (a slot: the how-manyth picture of the paint, of a
  radius) draws the picture made last for it while its next is made, one
  at a time a slot. A box under `filter: blur(4px)` moved every frame
  (`TestWidgetBlurAnimates`): 105–111 states painted a second, 69–109
  pictures made a second at 3.7–13 ms each (0.2–0.25 s in step 4, half of
  it a new context), every frame drawn blurred, the blur a picture behind
  the box. In the render test the four pictures of our effects widget took
  57 ms with the context kept (1.8–2.2 s in step 4); the first ones of a
  process still make the context, and make it again each time a larger
  picture is asked for (1.05 s for those four). What is left: a picture is still a GPU frame, its pixels read
  back and blurred on the CPU, so a large one (the bound is 1 Mpx) is tens
  of ms and lags further; the blur in the frame is the fork's blur layer
  made exact and placed (open question 11).
- **The pool.** At most `maxLiveWidgets`, 8, are alive in the process,
  every window's together (the sandbox's budget is one): 8 × 14.3 MB of the
  256 MB budget for the engines and validators of the compat corpus, and
  3.3 MB each for the renderers, outside it. A widget off screen is kept
  warm (alive, hidden) for 30 s (`widgetWarmFor`), then let go; a widget
  that needs a place takes that of the one longest off screen. With all 8
  on screen, another shows its first state as step 5 drew it (booted and
  let go), and tries again 2 s later. A widget let go and seen again boots
  anew (95–210 ms), its last picture shown until its first state is drawn;
  only its Web Storage is kept, as the SDK says. A row is made anew when it
  comes back on screen; its widget is the page's, by message
  (`pageWidgets.views`), and is kept with it. A boot that ends after its
  page closed lets its widget go at once. A widget that stopped twice in
  the process (a limit, its renderer) is not brought alive again (D22): its
  first state, with the badge.
- **Resize.** The bubble follows the height the renderer reports, within
  50–600; the height kept in the cache (`SetWidgetHeight`) is told at most
  every 2 s, as a widget alive may change it every frame. With
  `setResizeAnchor('bottom')` the history keeps the bubble's bottom where it
  is on screen: before the history is laid out, a widget on screen whose
  height changed moves what is above it by the change (`beginWidgets`). At
  the end of the history the history stays at its end (the newest messages
  in view) whatever the anchor; a bubble off screen keeps what is on screen
  in place, as any row does.
- **Text.** A mouse drag over text a widget marks `user-select: text`
  selects it in the renderer, which draws the selection; the history's copy
  command copies it (`history.copy`), the message text's selection first.
  A press on another widget drops the selection of the last. No touch
  selection, nor a Copy in the menu for it.
- **What leaves the bubble is decided in Go.** A link (`openLink`, a
  tapped `<a href>`) is shown whole in the client's dialog of an external
  link ("Open in external browser?") and opened only on Open; a Telegram link
  (`openTelegramLink`) goes the way a tapped `t.me` link of a message goes;
  one dialog at a time, what comes while one is shown is dropped. A copy
  (`copyText`) is copied, and a toast shows its text ("Copied: …",
  `history.widget_copied`). Beyond the engine's own gate (a trusted press
  of the renderer's), each needs a press Go itself delivered and the
  arbiter gave the widget: a mouse's from its pointerdown, a finger's from
  its pointerup, one call a press, within 5 s, and taken back when the next
  press begins. A renderer taken over that makes up trusted clicks gets
  nothing out (`TestWidgetAliveInput`).
- **Web Storage.** Per message, in its account's store: `localStorage` is
  the message's (`model.Widget.LocalStorage`, in its payload in the cache,
  written by `Cache.SetWidgetStorage` 1 s after a commit and at once when
  the widget is hidden or let go), kept over the message Telegram sends
  anew as the settled height is (`keepWidgetHeight`), and gone with the
  message, whose payload a deletion drops (`TestWidgetStorageGoesWithMessage`),
  with the chat's history and the cache cleared; `sessionStorage` in the
  process's memory only. The quota is the SDK's (4 KB an area); the cache
  takes at most 32 KB of JSON and UTF-8 only (a lone surrogate's WTF-8 is
  refused). A widget booted anew reads both (`TestWidgetStorageKept`). A
  forward is another message, with its own, empty storage.
- **Measured** (the harness, headless; the window's frames laid out and
  recorded, not drawn):

  | What | Took |
  |---|---|
  | The renderer's paint of a state alive (`Paint`, `Size`), the compat corpus | 0.2–0.9 ms |
  | `css-animation`, `raf-animation`: states drawn in 1.5 s | 228–245, at the harness's pace (a frame each 4 ms or so) |
  | The window's frame with an animated widget, laid out and recorded (no GPU) | 0.3–1.4 ms |
  | A blurred picture off the frame, the context kept | 3.7–13 ms (0.2–0.25 s in step 4) |
  | Memory of a widget alive in the sandbox's budget | 11.3–11.7 MB for a small widget (`TestWidgetPoolBound`), 14.3 MB for the compat corpus (step 2); its renderer 3.3 MB more |
  | Widgets alive at once | 8 at most: 90–94 MB of the budget with 8 small ones |
- **Tests**: `TestWidgetAliveInput` (clicks reach the widget's handlers, a
  link shown whole, a copy told, a selection for the copy command, a link
  refused without a press Go delivered), `TestWidgetGestures` (a right click
  over `touch-action: none` is the widget's menu, elsewhere the message
  menu with the widget's press cancelled; a finger's vertical drag is the
  history's scroll, a hold the menu), `TestWidgetPausesOffScreen`,
  `TestWidgetPoolBound`, `TestWidgetStorageKept`, `TestWidgetBlurAnimates`;
  `historycache`'s `TestWidgetStorageGoesWithMessage`; and
  `TestCompatWidgetsAlive` (with `KOMARUGRAM_WIDGET_JS`): the compat
  corpus's `calculator`, `tabs`, `stepper`, `quiz-buttons`, `notes-storage`
  tapped over a grid of points, `drag` dragged, `clock`, `css-animation`,
  `raf-animation` drawn for 1.5 s: each draws something new, with no error
  in its console. The widgets' clock in the harness is the test's
  (`harnessClock`), a frame's time a frame; the renderer's animations run
  on the system's. They pass with `GOMAXPROCS=1` too.
- **Found in step 5, in a window**: the bubble recorded its paint into the
  frame's own ops and replayed that call in later frames. A window resets
  its ops each frame, so the call read ops overwritten since, and the demo
  opened at its widget (`-demo-open widget`) died in its first seconds in
  Gio's GPU frame (an op with no data, `drawOps.collectOps`), outside the
  frame's guard. The harness makes new ops for each frame, which is why
  no test met it. The paint is recorded into ops of the widget's own
  (`widgetView.ops`); the demo then ran 5 minutes with its widget open.
- **Not done here**: the bot's data and requests, polling, forwards (step
  7); canvases and compositor layers (step 8); keys and focus (none, by the
  SDK); a touch selection; swipe-to-reply (the client has none); the app in
  the background: a window that draws no frames leaves its widgets seen, so
  their frames stop but their timers run as on screen; the anchor kept with
  the cached height (a widget booted anew reports its own); spare engines
  booted ahead of a widget (the pool's warm widgets are hidden ones).

## Step 8 as built: canvases, layers, previews

Built on 2026-11-30 on Windows 11 (AMD Ryzen 7 7735HS), against
widget-sandbox v0.6.5, headless (Direct3D 11), with `-demo` data only: no
account was used and nothing was sent to Telegram.

- **Canvas 2D** (`ui/widget_canvas.go`). Each `<canvas>` is a bitmap of the
  widget's backend, premultiplied sRGB as a browser's, drawn on the CPU on
  the renderer's goroutine by the steps twidget's canvas interpreter
  resolved (`litehtml.CanvasOp`), the way Telegram Desktop's backend draws
  them with QPainter (twidget's `qt_backend.cpp`): a step's path is covered
  on its own (four lines of samples to a row of pixels, each covered
  exactly along it, by the non-zero or the even-odd rule), then painted
  with its colour or gradient, its `globalAlpha`, its shadow and its
  composite mode, within its clip. Strokes are made in user space, where
  the width and the dashes are, and mapped back (the painter's stroker:
  caps, joins, the miter limit, dashes); linear, two-circle radial and
  conic gradients are sampled in user space; `drawImage` takes a picture
  of the widget's or a canvas (itself through a copy), smoothed or not;
  clips are intersected as coverages, kept while the next step has the
  same; `clearRect`, `putImageData` and `getImageData` (`CanvasRead`,
  straight RGBA) are the bitmap's. Every composite mode is there (the
  Porter–Duff ones, the separable and the non-separable blends), though
  profile 1 has no `globalCompositeOperation`, shadows or conic gradients
  (the validator drops them; a renderer taken over may still send them).
- **Canvas text** (`ui/widget_canvas_text.go`) needs its glyphs' outlines,
  which Gio's shaper keeps to itself. It is shaped as Gio shapes, with the
  same library (go-text, the client's already through Gio: no module
  added) and the same fonts in the same order: the Go fonts and the
  client's own first (`defaults.Collection`, new in `gio-mw`), then the
  system's, for the families of the font the backend made
  (`widgetTypeface`), so that it is drawn where twidget measured it.
  `08a`'s outlined serif text is Times New Roman, the system's. Colour
  glyphs and the emoji pack's pictures are not outlines and are left out
  of canvas text; it is shaped left to right, without bidi. The first
  canvas text of a process loads the system fonts' index (the one Gio's
  shaper keeps in the user's cache directory).
- **The painter** draws a canvas's last batch as a picture
  (`canvasPicture`): its pixels as Gio's texels, blended over the bubble as
  a browser blends them (`blendFix`), kept while drawn; a filter over it
  goes through its pixels as for any picture. A batch drawn since the last
  paint makes the driver paint, whether or not twidget marks the document
  dirty (`canvasSerial`).
- **Bounds** (a batch is a stranger's): a widget's canvases hold at most
  2048² pixels together, profile 1's `limit.canvas-pixels` (past it a
  canvas is dropped, as Telegram Desktop drops one past its own bound); a
  batch draws at most 32 M pixels of work (each step's box, its clips, its
  copies, and 16 for each crossing of an edge with a line of samples), the
  rest of it not drawn; a shadow is blurred over at most 1 Mpx; a canvas
  text is at most 4096 glyphs; a path at most the painter's 2¹⁸ points; a
  matrix that flattens draws nothing; coordinates are clamped to the
  bitmap; a panic drops the batch (`crash.Guard`), not the renderer.
  `TestWidgetCanvasHostile` draws steps at pkg/litehtml's bounds (paths
  and strokes 2²⁴ px wide, a stroke that wide with a miter limit of as
  much, dashes of 10⁻⁶ px, 64 KB of text in a font of 2¹⁴ px, a canvas
  drawn into itself 2²⁴ px wide, 256 nested clips, a shadow blurred by
  2²⁴, every composite mode, a matrix of nothing, a canvas past the
  pixels): no panic, 0.54 s for the batch, about the worst a batch can
  take (9.7 s before the work counted the crossings: a text whose glyphs
  lay far off the canvas).
- **The render test** (`WIDGET_PNG_DIR`) now has the compat corpus's
  `canvas-line-chart` and `canvas-bar-chart` beside the conformance set
  (they have no reference pictures: what they draw is in their scripts).
  `08-canvas-a` and `08-canvas-b` draw as their references: rectangles
  with a cut-out, a pie slice, a bezier, an ellipse, a rounded rectangle,
  dashes and round caps; the gradients and the half-transparent overlap;
  bold, outlined serif and centred mono text (in the client's fonts: Go
  for sans and Courier New for mono, wider than the reference's); the fan
  of rotated squares, stripes clipped to a circle, the out-of-profile row
  plain, the small bar and line chart. The two charts draw their axes,
  labels, grid lines, smoothed lines over a translucent area, points, bars
  and legends, light and dark. Timings, light and dark:

  | What | Took |
  |---|---|
  | The canvases' batches of `08a` (3 canvases of 300×180), drawn | 6 batches in 5.6 ms (20 ms the first of the process: its fonts loaded); `08b`, 8 in 2.3–3.6 ms |
  | The same of the two charts (a canvas each, at 2 device pixels to the CSS px) | 4 batches in 16–22 ms |
  | The list recorded the first time (the canvases' pictures made) | 0.5–19 ms |
  | Recorded again | 0–0.11 ms |
  | A fill over a canvas of 1 Mpx, source-over | 16 ms |

- **Compositor layers** (`ui/history_widget_layers.go`). A live widget's
  renderer composites (`SetCompositing`): an element whose animations move
  it by transform and opacity alone (CSS animations, transitions, Web
  Animations) is lifted out of the document's paint into a layer, with its
  keyframes baked into linear keys (twidget's `compositor.h`). With each
  paint the driver takes the composition, and a layer's content only when
  its version changed; the view records each layer's content once, as it
  records the document, and draws it at each frame at its key of the
  moment (on the renderer's clock, read with the paint), under its
  parent's matrix, clips and opacity, asking the window for the next frame
  while one moves. The renderer neither ticks nor paints for those
  animations, and the window records nothing anew. Script animations
  (`requestAnimationFrame`) are the document's, as before. A widget of more
  than 64 layers is drawn by the renderer's frames, compositing off. Live
  widgets only: a first state (step 5's) has no frames to move a layer in.
  Measured with `TestCompatWidgetsAlive` (the history's harness, the
  window's frames laid out and recorded, not drawn by the GPU, for 1.5 s):

  | Widget | The window's frame | The renderer's paints in 1.5 s |
  |---|---|---|
  | `css-animation`, before | 0.97 ms | 263, 0.69 ms each |
  | `css-animation`, with layers | 0.29–0.33 ms | 2 (its first state and one transition) |
  | `raf-animation` (a script's: no layer), before and after | 1.57 and 0.86 ms | 244 and 275 |

  Drawn at four moments 130 ms apart (the test writes them with
  `WIDGET_PNG_DIR`), the spinner turns in place and the dot pulses. A
  layer's track is linear between its keys, which twidget bakes within
  0.05 px and an opacity of 0.002 of the curve.
- **The inline results' preview.** A bot's inline result that is a widget
  (`botInlineMessageWidget`) is read by `tgstore.convertInlineWidget` into
  a `model.Widget` with `Preview` set (its payload inflated, its state, its
  anchors, no flags), and a widget with `Preview` is booted as one
  (`context.preview`: `widget.Message.Preview`, its `chat_data` and
  `public_data` as `Data`): it runs, animates and draws its first state, is
  told `isPreview`, gets no input (the view routes none to it: a tap is its
  list's), has its requests and actions refused, knows nothing of the user
  and keeps no storage (`pkg/widget`'s gate; `TestWidgetPreviewAndWallet`).
  Not built, because it asks Telegram: the composer's inline mode for any
  bot (`@bot query`: `contacts.resolveUsername`,
  `messages.getInlineBotResults` with the query and the next offset, the
  user's location when the bot asks for it), the list of results over the
  composer with the widget results among them (the GIF picker's grid is the
  nearest the client has, and it lists the `gif` bot's results only), and
  the send (`messages.sendInlineBotResult`, which the GIF picker already
  calls). The list would hold its previews by result, as the history holds
  its widgets by message (`pageWidgets`), within the pool of 8 alive (the
  rest drawn as first states), and let them go when the query changes; the
  message sent is a new widget, booted anew.
- **The wallet** stays `null`: the client has none, which the SDK allows
  (sdk-v1.md §2.18). `widget.DefaultConfig` leaves `Message.Wallet` off,
  the client sets it off where it makes a widget's config, and
  `Host.OnWallet` is nil. A widget sees `TelegramWidget.wallet === null`; one
  that asks `request(data, { wallet: true })` on a tap is refused
  (`NOT_ALLOWED`) and goes on (`TestWidgetPreviewAndWallet`).
- **What is left**: the inline results' list (above, with step 7's
  requests); canvas text with colour glyphs and emoji, right to left and
  with bidi; damage (a canvas or a layer still has the whole list drawn
  again when the document changes); a canvas drawn at every frame makes a
  new picture every frame (its pixels converted on the window's goroutine
  and uploaded; not measured in a window); layers for a first state of a
  widget not alive; profile 1's own canvas caps are the validator's, the
  rasterizer's bounds only keep a renderer taken over from taking more.

## Open questions for the maintainer

1. **Decided (2026-11-16): the bundles are taken as they are.**
   widget-sandbox has no license file (twidget is BSD-3-Clause, the
   engine MIT, the bundles' libraries ISC and MIT), and Telegram's
   bundles are used all the same, for compatibility, as its Mini App SDK
   already is (`pkg/miniapp/assets/telegram-web-app.js`). They get rows
   beside it in `docs/THIRD_PARTY_LICENSES.md`: "© Telegram, no license
   stated", with the libraries inside them (linkedom, parse5, css-tree).
2. **Decided (2026-11-16): embedded.** The new modules are built into
   this repository and into the client, not fetched: a security fix of
   the engine is a release of the client. (Fetched from a repository of
   ours at a pinned hash, as `avcdec.wasm` is, would have been a fix
   without one, and a widget that does not draw offline until fetched
   once.)
3. **The engine**: the fork; quickjs-rust was tried and does not suit
   ("The engine"). Step 1 is built on it.
4. **gotd at layer 233**: how the client moves layers is the maintainer's.
   A release has it, so step 0 moved as the client did before, by the
   release (v0.166.1), without a fork or a schema of its own.
5. **Decided (2026-11-16): no stop from outside**, neither wazero's
   interrupts (five times slower) nor a pass over the module that counts
   loops: a hung engine holds a core until its call ends, as a hung
   decoder does. The same decision as for the client's other modules,
   with the one against C++ exceptions. Open after step 1: whether to
   lower the engine's poll interval ("Step 1 as built").
6. **On by default?** In production widgets come only from a bot the user
   talks to. Step 5 has them on (`preferences.defaults`, `Widgets: true`;
   off is that line taken out): every part that reads a widget's page is
   an instance of WebAssembly of its own, which a page taken over gets no
   more than a widget may do, and what the client cannot draw yet (input,
   frames) leaves a widget still, not broken. Off would hide every widget
   until the user finds the switch (Settings, Chats).
7. **`Intl` beyond English** (after step 2): `BasicIntl` passes the cases
   Telegram's own provider without locale data passes; the other 27 of the
   fixture (dates of other languages, currencies placed by the locale, ICU's
   collation) need CLDR's data: the system's ICU, as widget-sandbox's desktop
   glue takes it on Windows (`icu_intl.cpp`), a Go library of CLDR (a
   dependency to choose), or none.
8. **Memory per widget** (after step 2): 14.3 MB with the validator, against
   Android's 6.3; 17 widgets fill the client's shared budget of 256 MB.
   Step 6 keeps at most 8 alive (`maxLiveWidgets`), warm off screen for 30 s.
   Whether to have the source's hash checked in Go (a change to the shim and
   a rebuild of the module), a budget of the widgets' own, and how many to
   keep alive at once (step 6).
9. **The CPU's clock** (after step 2): the slice is the wall clock less the
   host's time. The thread's CPU time, as Telegram's clients measure it,
   needs the engine's goroutine locked to its thread and a call of each
   system's (`GetThreadTimes`, `CLOCK_THREAD_CPUTIME_ID`).
10. **Gio's colours** (after step 4): Gio decodes an image's translucent
    texels wrong (premultiplied sRGB decoded channel by channel), which the
    painter works around for its own pictures and the client's other
    pictures still show; and it blends in linear light where browsers, and
    so Telegram's other clients, blend sRGB, which `blendFix` makes up for
    over the bubble only. Both are the fork's to change for good (texels
    written as linear light times alpha when an image is uploaded; a layer
    that blends in sRGB for a widget), and the second would change how the
    whole client looks. Not changed: the fork is a repository of its own.
11. **Blur that moves** (for step 6): a filter or a backdrop over content
    that changes is drawn off the frame at each change, 0.2 s a picture.
    Step 6 keeps the headless context (4–13 ms a picture) and draws a slot's
    last picture while the next is made: no frame waits, the blur lags a
    picture behind.
    The fork's blur layer, made to blur by any radius and to keep its place
    under a scale, would draw it in the frame.

## Not verified

- The subagents' numbers were not measured again; their artifacts, the
  display list of the trivial document and quickjs-rust's parse failure
  were checked.
- A widget alive under its renderer: the compat corpus is booted and
  lives 1.5 s, but no input is given (taps, pointer events, the gesture
  policy over the bubble: step 6), and the renderer's frames are not run
  (`Tick` on a display's clock, a script's `requestAnimationFrame`
  answered by a frame: step 6), so animations are laid out where they
  start.
- `pkg/litehtml` on Linux, macOS and arm64: Go and wazero only,
  cross-built for them, run on Windows amd64 only; nor in wazero's
  interpreter (`sandbox.Interpret`). Its display lists were checked and
  read, not painted in step 3: the painter is step 4, which measures text
  with the client's shaper (`cmd/widget-render` still measures with the Go
  fonts).
- Step 6 in a window, with a real mouse or a touch screen: driven in the
  history's harness (Gio's router, the test's clock), headless, on Windows
  only; not on Linux or macOS. The client was run in a window once
  (`-demo -demo-quiet -demo-open widget`, Windows) and left running, not
  driven: control of its window was not granted to the agent. Touch was given as events, not from a touch
  screen. The 150 ms a right click waits for a widget's claim, and the menu
  a finger's hold opens, were not tried by hand.
- Step 5 in a window: drawn headless by the history's harness and the
  render test, not in the client's window with `-demo` by hand; on Windows
  only; a live account's widget messages (no account was used), nor the
  cache's height over a real history.
- The painter (step 4) on Linux, macOS and arm64, and by Gio's other GPU
  renderers (OpenGL, Vulkan, Metal): drawn headless by Direct3D 11 on
  Windows only, never in a window; nor with an emoji pack of pictures
  (the system's emoji font drew them), nor with a font file of the user's.
  The pictures drawn off the frame rely on `renderSnapshot`, which on EGL
  contexts runs one at a time.
- Step 8 in a window: canvases, layers and previews were drawn headless
  (the render test, the history's harness) on Windows only, not in the
  client's window by hand; a preview was never shown in a list of inline
  results, which the client has not (no request was made); canvas text
  with the system fonts of Linux and macOS.
- The counter in a global as a stop from outside (decided against).
- `pkg/quickjs` on macOS and arm64: it is Go and wazero only, cross-built
  for them; run on Linux amd64, and on Windows amd64 with step 2. The
  deadline is the wall clock's; Telegram's clients measure the thread's
  CPU time, with the wall clock as a backstop.
- `pkg/widget` on Linux and macOS (built and run on Windows only), and
  under the race detector (no C compiler on the machine it was built on).
  Frames from a renderer, events in their real order and the renderer's
  side of the protocol (`theme`, `safeArea`, `policy`, `frozen`, paint
  limits) come with steps 3 and 4. Of Telegram's 194 KB of C++ tests of the
  glue only the fixtures and the corpora were run; the engine's own tests
  cover a part of the rest.
- Boa: the attack corpus as WebAssembly, `main` (read, not built), a
  build with `Intl`; `wasm2c` for the desktop fork; a snapshot of a
  module's memory.
- quickjs-rust with the widgets' scripts run.
- Layer 233 against Telegram: the client at v0.166.1 was built, vetted
  and tested on Windows only (`-short`; no cgo there, so for Linux only
  the packages that use gotd were vetted, and nothing for macOS), and not
  run with an account.
- The reports of RCE in Telegram Desktop beyond what widget-sandbox's
  release notes record.
