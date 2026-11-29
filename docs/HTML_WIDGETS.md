# HTML widgets

Status: research and plan, 2026-11-16; step 1 of the plan, `pkg/quickjs`,
is built ("Step 1 as built"). Nothing of this is in the client yet: the
messenger imports none of it.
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
plan stays, now with fixtures to pass.

**3. `pkg/litehtml`: the renderer.** TwidgetCore and the fork built with
wasi-sdk behind the `twl_*` C ABI, in place of Emscripten's `wasm.cpp`:
the backend's calls (fonts, text widths, images) as imports, the display
list and canvas ops out as JSON. The patch against exceptions is 65 lines
("What builds to WebAssembly"). Done when a tool turns a message log into
a display list for the compat corpus, with the script's layout queries
answered by the renderer, and twidget's own tests pass under wazero.

**4. The painter, in `internal/messenger/ui`.** The display list drawn
with Gio, text with the client's shaper and emoji, measured by the same
shaper the backend answers with. A render test (`WIDGET_PNG_DIR`) over
widgets of our own and the conformance set's visual widgets, looked at
beside their reference pictures. What Gio lacks is found here: radial and
conic gradients, blur (shadows, `filter`, `backdrop-filter`); drawn on the
CPU into a cached image first, in Gio's fork if it shows in frames.

**5. In the history, static.** `model` gets the widget media; `tgstore`
reads `messageMediaWidget` and inflates the payload; `historycache` keeps
it and the height a widget settled at; the bubble sizes by the anchors
(200–600 wide, 50–600 tall, a placeholder before the first render),
draws the time over the corner with the safe area, the "Widget stopped"
badge, the theme's 15 colors and tokens per bubble, light and dark.
`rendererRevision` changes. `mockstore` gets widgets as landmarks for
`-demo-open`. No script input yet: a widget draws its first state.

**6. Alive.** Input (taps, pointer events, hover, the gesture policy over
the history's scroll, swipe-to-reply and the menu), frames and timers
while seen, pause off screen, destroy and re-create by scroll with a
pool of warm instances, the resize anchor, text selection and copy,
links and `copyText` with their confirmations, Web Storage per message,
deleted with the message.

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
no wallet, and the SDK allows that.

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
  `tdesktop` in the root, and is skipped without them: the bundles come
  into the repository with step 2.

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
   talks to.

## Not verified

- The subagents' numbers were not measured again; their artifacts, the
  display list of the trivial document and quickjs-rust's parse failure
  were checked.
- Layout answers from twidget to the script: the full run used canned
  answers; timers, events and bridge calls were not driven.
- The counter in a global as a stop from outside (decided against).
- `pkg/quickjs` on Windows, macOS and arm64: it is Go and wazero only,
  cross-built for them, run on Linux amd64 only. A widget booted through
  it: the bundles load, the glue that drives them is step 2. The
  deadline is the wall clock's; Telegram's clients measure the thread's
  CPU time, with the wall clock as a backstop.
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
