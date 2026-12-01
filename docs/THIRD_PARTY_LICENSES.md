# Third-party licenses

What `messenger` and `kitchen` contain or load that others wrote, and under which licenses. The project's own license, and the two components it loads at run time under stronger terms, are in the README's "License" section.

A new dependency, an embedded file or a module downloaded at run time gets its row here when it is added (the dependency itself is the maintainer's choice; see AGENTS.md).

## Go modules

The Go modules linked into `messenger` and `kitchen`, as `go version -m` lists them for Linux and Windows builds:

| Component | License |
|---|---|
| Go (standard library and runtime) | BSD-3-Clause |
| [Gio](https://gioui.org) ([fork](https://github.com/komarugif/gio), `gioui.org/shader`) | Unlicense OR MIT |
| [gio-mw](https://git.sr.ht/~schnwalter/gio-mw) (`third_party/gio-mw`) | Unlicense OR MIT |
| [gotd/td](https://github.com/gotd/td) | MIT |
| [gotd/ige](https://github.com/gotd/ige) | MIT |
| [gotd/log](https://github.com/gotd/log) | Apache-2.0 |
| [gotd/neo](https://github.com/gotd/neo) | BSD-3-Clause |
| [go-faster/errors](https://github.com/go-faster/errors), [go-faster/xor](https://github.com/go-faster/xor) | BSD-3-Clause |
| [go-faster/jx](https://github.com/go-faster/jx) | MIT |
| [wazero](https://github.com/tetratelabs/wazero) | Apache-2.0 |
| [ebitengine/oto](https://github.com/ebitengine/oto), [ebitengine/purego](https://github.com/ebitengine/purego) | Apache-2.0 |
| [jfreymuth/pulse](https://github.com/jfreymuth/pulse) | MIT |
| [ncruces/go-sqlite3](https://github.com/ncruces/go-sqlite3), [ncruces/julianday](https://github.com/ncruces/julianday) | MIT |
| [ncruces/go-sqlite3-wasm](https://github.com/ncruces/go-sqlite3-wasm) | MIT-0; SQLite inside it is public domain |
| [lukechampine.com/adiantum](https://github.com/lukechampine/adiantum) | MIT |
| [go-text/typesetting](https://github.com/go-text/typesetting) | Unlicense OR BSD-3-Clause |
| [dlclark/regexp2](https://github.com/dlclark/regexp2) | MIT |
| [godbus/dbus](https://github.com/godbus/dbus) | BSD-2-Clause |
| [google/go-tpm](https://github.com/google/go-tpm) | Apache-2.0 |
| [coder/websocket](https://github.com/coder/websocket) | ISC |
| [refraction-networking/utls](https://github.com/refraction-networking/utls) | BSD-3-Clause |
| [klauspost/compress](https://github.com/klauspost/compress) | BSD-3-Clause |
| [andybalholm/brotli](https://github.com/andybalholm/brotli) | MIT |
| [cespare/xxhash](https://github.com/cespare/xxhash) | MIT |
| [segmentio/asm](https://github.com/segmentio/asm) | MIT-0 |
| [cenkalti/backoff](https://github.com/cenkalti/backoff) | MIT |
| [srwiley/oksvg](https://github.com/srwiley/oksvg), [srwiley/rasterx](https://github.com/srwiley/rasterx) | BSD-3-Clause |
| [uber-go/zap](https://github.com/uber-go/zap), [multierr](https://github.com/uber-go/multierr), [atomic](https://github.com/uber-go/atomic) | MIT |
| [OpenTelemetry Go](https://github.com/open-telemetry/opentelemetry-go) (`otel`, `otel/trace`) | Apache-2.0 |
| `golang.org/x/crypto`, `exp`, `exp/shiny`, `image`, `net`, `sync`, `sys`, `text` | BSD-3-Clause |
| [rsc.io/qr](https://github.com/rsc/qr) | BSD-3-Clause |
| [Material Symbols](https://fonts.google.com/icons)' `qr_code`, drawn by `iconQRCode` (`internal/messenger/ui/icons.go`) | Apache-2.0 |
| [Go fonts](https://go.dev/blog/go-fonts) (`gioui.org/font/gofont`) | BSD-3-Clause |

## Embedded and downloaded files

| Component | License |
|---|---|
| `pkg/vp9/vpxdec.wasm.zst`, `pkg/vp9/vpxenc.wasm.zst` (v1.17.0): [libvpx](https://github.com/webmproject/libvpx) with [SIMDe](https://github.com/simd-everywhere/simde) | BSD-3-Clause (libvpx), MIT (SIMDe) |
| `pkg/opus/opusdec.wasm.zst`: [libopus](https://github.com/xiph/opus) (notice in `pkg/opus/COPYING.libopus`) | BSD-3-Clause |
| `pkg/drdec/drdec.wasm.zst`: [dr_libs](https://github.com/mackron/dr_libs) (dr_mp3, dr_flac, dr_wav; `pkg/drdec/LICENSE.dr_libs`) | Unlicense OR MIT-0 |
| `pkg/lottie/tlottie.wasm.zst`: [tlottie](https://github.com/dkaraush/tlottie) and the Rust standard library | MIT; MIT OR Apache-2.0 |
| WASI libc and compiler-rt inside the modules of this table, and libc++ and libc++abi inside `pkg/litehtml/litehtml.wasm.zst` ([wasi-sdk](https://github.com/WebAssembly/wasi-sdk)) | MIT, Apache-2.0 WITH LLVM-exception |
| `pkg/ratex/ratex.wasm.zst`: [RaTeX](https://github.com/erweixin/RaTeX), its Rust crates and the Rust standard library (built by `pkg/ratex/build`) | MIT; MIT OR Apache-2.0; Unlicense OR MIT; Zlib OR Apache-2.0 OR MIT |
| The Money (Gram Wallet) engine module, fetched at run time when the wallet is opened ([gram-wallet-wasm](https://github.com/komarugif/gram-wallet-wasm) v0.0.1): [wallet-engine](https://github.com/i582/wallet-engine) and the Rust standard library (built to `wasm32-wasip1`; sources beside the releases) | MIT OR Apache-2.0 (wallet-engine); MIT OR Apache-2.0 (Rust) |
| `pkg/ratex/fonts`: [KaTeX](https://github.com/KaTeX/KaTeX)'s fonts (`pkg/ratex/fonts/OFL.txt`, `NOTICE`) | SIL OFL 1.1 |
| `internal/messenger/ui/hints/*.png`: the handwritten hints, drawn by `cmd/hint-images`; their text in [Caveat](https://github.com/googlefonts/caveat) (the font itself is not in the repository nor the program), their arrow from `cmd/hint-images/arrow.png`, cut out of a screenshot of an image search and made thicker here | Caveat: SIL OFL 1.1; the arrow: no license stated (very like arrows elsewhere under CC0) |
| `pkg/cmark/cmark.wasm.zst`: [cmark-gfm](https://github.com/desktop-app/cmark-gfm) (desktop-app's fork, built by `pkg/cmark/build`; `pkg/cmark/LICENSE.cmark-gfm`) | BSD-2-Clause, parts MIT |
| `pkg/quickjs/quickjs.wasm.zst`: Telegram's fork of [QuickJS-ng](https://github.com/TelegramMessenger/quickjs) (`b526a817`, the commit widget-sandbox v0.6.5 pins; built by `pkg/quickjs/build`; `pkg/quickjs/LICENSE.quickjs`) | MIT |
| `internal/messenger/mockstore/widgets/tabs.html`: a widget of widget-sandbox's compat corpus (`corpus/compat`, v0.6.5), as it is, for the demo's history | © Telegram, no license stated |
| `pkg/widget/bundles/*.zst`: Telegram's `sandbox-bundle.js` and `validator-bundle.js` with their bytecode (`.qbc`), of [widget-sandbox](https://github.com/TelegramMessenger/widget-sandbox) v0.6.5, as Telegram ships them, zstd-compressed | © Telegram, no license stated |
| Inside those bundles: [linkedom](https://github.com/WebReflection/linkedom) 0.18.13 (the sandbox's), [parse5](https://github.com/inikulin/parse5) 8.0.1 (both), [css-tree](https://github.com/csstree/csstree) 3.2.1 (the validator's) | ISC; MIT; MIT |
| `pkg/widget`: the glue's policies (the CPU budget, the SDK's checks, the gesture policy, `BasicIntl`) ported from widget-sandbox's C++ glue (`packages/desktop/sandbox`) to pass its shared fixtures, which the tests read from a checkout of it and are not in the repository | © Telegram, no license stated |
| `pkg/litehtml/litehtml.wasm.zst`: Telegram's [twidget](https://github.com/TelegramMessenger/twidget) (`c42367b5`, the commit Telegram Desktop pinned with widget-sandbox v0.6.5: TwidgetCore; built by `pkg/litehtml/build`, patched by its `twidget.patch`; `pkg/litehtml/LICENSE.twidget`) | BSD-3-Clause |
| Inside it: twidget's fork of [litehtml](https://github.com/litehtml/litehtml) (`pkg/litehtml/LICENSE.litehtml`), with litehtml's [gumbo-parser](https://github.com/google/gumbo-parser) (`pkg/litehtml/LICENSE.gumbo`) | BSD-3-Clause (litehtml), Apache-2.0 (gumbo) |
| Inside it: of [widget-sandbox](https://github.com/TelegramMessenger/widget-sandbox) v0.6.5, the gesture policy (`packages/desktop/sandbox/src/gesture_policy.cpp`), the JSON helper (`include/twidget/json.h`) and the profile's UA style sheet (`packages/core/profile.json`) | © Telegram, no license stated |
| `pkg/prism/grammars.dat.zst`: [Prism.js](https://prismjs.com) 1.29.0's grammars, with `pkg/prism`, a port of [libprisma](https://github.com/desktop-app/libprisma)'s tokenizer (`pkg/prism/LICENSE.prism`) | MIT |
| `internal/messenger/passwordstrength/top1000.go`: the 1000 most common passwords, from [SecLists](https://github.com/danielmiessler/SecLists)'s `Pwdb_top-1000.txt`, made from many published leaks | MIT |
| `internal/messenger/model/registrations.go`: a curve smoothed by `cmd/registration-table` through user ids and the days their accounts were registered, from [Jobians/telegram-id-age](https://github.com/Jobians/telegram-id-age)'s `dataset.json` (2025-11-22) and [materialgram](https://github.com/kukuruzka165/materialgram)'s `findRegistrationTime`; the files of points are not in the repository | Jobians: no license stated; materialgram: GPL-3.0. Where the points are few, the curve passes through them as they are |
| `pkg/miniapp/assets/telegram-web-app.js`: Telegram's Mini App SDK | © Telegram, no license stated |
| `avcdec.wasm`, downloaded at run time: FFmpeg's H.264 and MPEG-4 Part 2 decoders ([libavcodec-wasm](https://github.com/komarugif/libavcodec-wasm)) | LGPL-2.1-or-later |
| `aacdec.wasm`, downloaded at run time: the Fraunhofer FDK AAC decoder ([fdk-aac-wasm](https://github.com/komarugif/fdk-aac-wasm)) | Fraunhofer FDK AAC license, no patent grant |
| Claude's mascot, scenes downloaded when the settings' About section opens, from [clawd-animations](https://github.com/komarugif/clawd-animations): extracted from [Wale-Durojaye Ayotomiwa](https://ayotomcs.me/claude-mascot)'s reconstruction of its animations; played by `pkg/rectanim`, not in this repository nor the program | © Anthropic, the character and the brand; the reconstruction its author's. No license stated; removed with that repository on request |
| The lists of the badges beside names (`internal/messenger/peerbadges`), downloaded every hour, each unless the settings hide its badges (the arrows and the faces apart), and kept in the settings' directory: of the developers and supporters of exteraGram and AyuGram (`update.ayugram.one/rc/current/desktop2`, then `api.exteragram.app/api/v1/profiles/compact`) and of KomaruGram (`badges.txt`, `donates.txt`, `statuses.txt` of a [gist](https://gist.github.com/svatoshgpt/300f51e5b67854aa23ab5b592bca0aa8) of svatoshgpt). Only ids, colors, the emoji statuses' custom emoji or emoji sets, and their texts are read. The marks are not in the repository nor drawn by the client: the Premium star, the Komaru faces and the arrow are custom emoji of Telegram's sets [TgAndroidIcons](https://t.me/addemoji/TgAndroidIcons), [KomaruGramAdaptive](https://t.me/addemoji/KomaruGramAdaptive) and [ExteraArrowAdaptive](https://t.me/addemoji/ExteraArrowAdaptive), loaded through the account; nothing is drawn until they are; only the sparkles around a face are drawn by the client | Data of those projects, no license stated |
| GitHub's mark (`github.githubassets.com/favicons/favicon.svg`) and its users' avatars, fetched when the settings' About section opens and kept in memory only: not in the repository nor the program | © GitHub and the users; the mark under [GitHub's logo guidelines](https://github.com/logos) |

The full texts are in each module's `LICENSE` file (`go env GOMODCACHE`) and in the repositories linked above.

## AppImage packaging

These components are used by `cmd/appimage-build`, not linked into the Go
messenger executable. The runtime is included in the resulting AppImage;
its upstream notice is bundled as `APPIMAGE_RUNTIME_LICENSE` too.

| Component | License |
|---|---|
| [appimagetool](https://github.com/AppImage/appimagetool), an external build tool supplied by the user or downloaded from its official release and cached by `cmd/appimage-build` | MIT; its dependencies have their own licenses |
| [AppImage type2-runtime](https://github.com/AppImage/type2-runtime), supplied locally or downloaded by appimagetool | MIT; statically bundled musl, libfuse, squashfuse, zstd and zlib have their own terms, linked in `cmd/appimage-build/APPIMAGE_RUNTIME_LICENSE` |

## Windows packaging

| Component | License |
|---|---|
| [gioui.org/cmd/gogio](https://git.sr.ht/~eliasnaur/gio-cmd), supplied by the user or installed into the build cache by `cmd/windows-build` | Unlicense OR MIT; its Go dependencies have their own licenses, including MIT for [akavel/rsrc](https://github.com/akavel/rsrc) |
| `cmd/msix-build/resources.pri`, the index of the MSIX package's icons, generated once by `makepri` of Microsoft's [Windows SDK Build Tools](https://www.nuget.org/packages/Microsoft.Windows.SDK.BuildTools) from the names of KomaruGram's own icon files; it holds no code or text of Microsoft (the tool was downloaded for that, and is not used by the build) | the generated file is the project's own: Unlicense OR MIT |
