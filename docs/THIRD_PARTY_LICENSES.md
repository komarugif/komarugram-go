# Third-party licenses

What `messenger`, `cli` and `kitchen` contain or load that others wrote, and under which licenses. The project's own license, and the two components it loads at run time under stronger terms, are in the README's "License" section.

A new dependency, an embedded file or a module downloaded at run time gets its row here when it is added (the dependency itself is the maintainer's choice; see AGENTS.md).

## Go modules

The Go modules linked into `messenger`, `cli` and `kitchen`, as `go version -m` lists them for Linux and Windows builds:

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
| [ebitengine/oto](https://github.com/ebitengine/oto) (`third_party/oto` and `web/oto-worklet.js`, see `third_party/oto/LOCAL_CHANGES.md`), [ebitengine/purego](https://github.com/ebitengine/purego) | Apache-2.0 |
| [jfreymuth/pulse](https://github.com/jfreymuth/pulse) (`third_party/pulse`, changed: its `LOCAL_CHANGES.md`) | MIT |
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
| [rivo/tview](https://github.com/rivo/tview), [rivo/uniseg](https://github.com/rivo/uniseg) (`cli` alone) | MIT |
| [gdamore/tcell](https://github.com/gdamore/tcell), [gdamore/encoding](https://github.com/gdamore/encoding) (`cli` alone) | Apache-2.0 |
| [lucasb-eyer/go-colorful](https://github.com/lucasb-eyer/go-colorful) (`cli` alone) | MIT |
| `golang.org/x/term` (`cli` alone) | BSD-3-Clause |
| `golang.org/x/crypto`, `exp`, `exp/shiny`, `image`, `net`, `sync`, `sys`, `text` | BSD-3-Clause |
| [rsc.io/qr](https://github.com/rsc/qr) | BSD-3-Clause |
| [Material Symbols](https://fonts.google.com/icons)' `qr_code`, drawn by `iconQRCode` (`internal/messenger/ui/icons.go`) | Apache-2.0 |
| [Go fonts](https://go.dev/blog/go-fonts) (`gioui.org/font/gofont`) | BSD-3-Clause |

## Embedded and downloaded files

| Component | License |
|---|---|
| `pkg/vp9/vpxdec.wasm.zst`, `pkg/vp9/vpxenc.wasm.zst` (v1.17.0): [libvpx](https://github.com/webmproject/libvpx) with [SIMDe](https://github.com/simd-everywhere/simde) | BSD-3-Clause (libvpx), MIT (SIMDe) |
| `pkg/webp/convert.go`: the conversion of WebP's colours, after [libwebp](https://chromium.googlesource.com/webm/libwebp)'s `src/dsp/yuv.h` and `upsampling.c` | BSD-3-Clause |
| `pkg/opus/opusdec.wasm.zst`: [libopus](https://github.com/xiph/opus) (notice in `pkg/opus/COPYING.libopus`) | BSD-3-Clause |
| `pkg/drdec/drdec.wasm.zst`: [dr_libs](https://github.com/mackron/dr_libs) (dr_mp3, dr_flac, dr_wav; `pkg/drdec/LICENSE.dr_libs`) | Unlicense OR MIT-0 |
| `pkg/lottie/tlottie.wasm.zst`: [tlottie](https://github.com/dkaraush/tlottie) and the Rust standard library | MIT; MIT OR Apache-2.0 |
| WASI libc and compiler-rt inside the modules above ([wasi-sdk](https://github.com/WebAssembly/wasi-sdk)) | MIT, Apache-2.0 WITH LLVM-exception |
| `pkg/ratex/ratex.wasm.zst`: [RaTeX](https://github.com/erweixin/RaTeX), its Rust crates and the Rust standard library (built by `pkg/ratex/build`) | MIT; MIT OR Apache-2.0; Unlicense OR MIT; Zlib OR Apache-2.0 OR MIT |
| The Money (Gram Wallet) engine module, downloaded from [gram-wallet-wasm](https://github.com/komarugif/gram-wallet-wasm/tree/0889703020c8cd210bbc4dfe11968e47786f5583): [wallet-engine](https://github.com/i582/wallet-engine) and the Rust standard library (built to `wasm32-wasip1`) | MIT OR Apache-2.0 (shim, wallet-engine and Rust) |
| `pkg/ratex/fonts`: [KaTeX](https://github.com/KaTeX/KaTeX)'s fonts (`pkg/ratex/fonts/OFL.txt`, `NOTICE`) | SIL OFL 1.1 |
| `internal/messenger/ui/hints/*.png`: the handwritten hints, drawn by `cmd/hint-images`; their text in [Caveat](https://github.com/googlefonts/caveat) (the font itself is not in the repository nor the program), their arrow from `cmd/hint-images/arrow.png`, cut out of a screenshot of an image search and made thicker here | Caveat: SIL OFL 1.1; the arrow: no license stated (very like arrows elsewhere under CC0) |
| `pkg/cmark/cmark.wasm.zst`: [cmark-gfm](https://github.com/desktop-app/cmark-gfm) (desktop-app's fork, built by `pkg/cmark/build`; `pkg/cmark/LICENSE.cmark-gfm`) | BSD-2-Clause, parts MIT |
| `pkg/prism/grammars.dat.zst`: [Prism.js](https://prismjs.com) 1.30.0's grammars, with `pkg/prism`, a port of [libprisma](https://github.com/desktop-app/libprisma)'s tokenizer (`pkg/prism/LICENSE.prism`) | MIT |
| `internal/messenger/passwordstrength/top1000.go`: the 1000 most common passwords, from [SecLists](https://github.com/danielmiessler/SecLists)'s `Pwdb_top-1000.txt`, made from many published leaks | MIT |
| `internal/messenger/model/registrations.go`: a curve smoothed by `cmd/registration-table` through user ids and the days their accounts were registered, from [Jobians/telegram-id-age](https://github.com/Jobians/telegram-id-age)'s `dataset.json` (2025-11-22) and [materialgram](https://github.com/kukuruzka165/materialgram)'s `findRegistrationTime`; the files of points are not in the repository | Jobians: no license stated; materialgram: GPL-3.0. Where the points are few, the curve passes through them as they are |
| `pkg/miniapp/assets/telegram-web-app.js`: Telegram's Mini App SDK | © Telegram, no license stated |
| `avcdec.wasm`, downloaded at run time: FFmpeg's H.264 and MPEG-4 Part 2 decoders ([libavcodec-wasm](https://github.com/komarugif/libavcodec-wasm)) | LGPL-2.1-or-later |
| `aacdec.wasm`, downloaded at run time: the Fraunhofer FDK AAC decoder ([fdk-aac-wasm](https://github.com/komarugif/fdk-aac-wasm)) | Fraunhofer FDK AAC license, no patent grant |
| `langid.wasm`, downloaded at run time: [fastText](https://github.com/facebookresearch/fastText)'s prediction with its language identification model `lid.176.ftz` by Facebook (now Meta), trained on data from Wikipedia, Tatoeba and SETimes ([fasttext-wasm](https://github.com/komarugif/fasttext-wasm); its `NOTICE`), with WASI libc, LLVM's libc++ and libc++abi | MIT (fastText); CC BY-SA 3.0 (the model); MIT, Apache-2.0 WITH LLVM-exception (libc, libc++) |
| `tinyasr.wasm`, downloaded at run time: [tinyasr](https://github.com/dkaraush/tinyasr), speech recognition, and its models, which the user downloads from [Hugging Face](https://huggingface.co/TelegramMessenger/TinyASR), trained on [YODAS v3](https://huggingface.co/datasets/espnet/yodas3) (CC BY 3.0); with them [Silero VAD](https://github.com/snakers4/silero-vad) | Apache-2.0 (the module and the models); MIT (Silero VAD) |
| `tinytranslate.wasm`, downloaded at run time: [tinytranslate](https://github.com/dkaraush/tinytranslate), machine translation, and its models, which the user downloads from the same repository; trained with Tencent Hy-MT3 and Qwen3.8 on FineWeb, FineWeb2, HPLT, Wikipedia, Aya and OpenAssistant, as its README tells | Apache-2.0 (the module and the models) |
| FFmpeg and ffprobe for the tests, downloaded by `cmd/test-full` when the system has none, into the cache directory's `komarugram-go-test`, never shipped nor run by the client: the static GPL builds of [BtbN/FFmpeg-Builds](https://github.com/BtbN/FFmpeg-Builds) (release `latest`, the n9.1 line), with x264, libvpx, Opus and the other libraries they link | GPL-3.0-or-later (the build as a whole); the libraries' own licenses |
| The Ukrainian country names in `internal/messenger/localization/languages/uk.strings` and emoji search data in `internal/messenger/ui/emoji_keywords.go` from [Unicode CLDR 46](https://github.com/unicode-org/cldr/tree/release-46/common) | © 2004–2024 Unicode, Inc. [Unicode License v3](#unicode-license-v3) |
| The shared Telegram texts in `internal/messenger/localization/languages/uk.strings` from the [Ukrainian Telegram Desktop translation](https://translations.telegram.org/uk/tdesktop) | Telegram translation contributors, no separate license stated on the translation page |
| `internal/messenger/langnames/names.zst`, embedded: names of languages from the [Unicode CLDR](https://cldr.unicode.org/) 32, as `golang.org/x/text/language/display` keeps them, taken out by `cmd/language-names` | Unicode License (CLDR); BSD-3-Clause (x/text) |
| Claude's mascot, scenes downloaded when the settings' About section opens, from [clawd-animations](https://github.com/komarugif/clawd-animations): extracted from [Wale-Durojaye Ayotomiwa](https://ayotomcs.me/claude-mascot)'s reconstruction of its animations; played by `pkg/rectanim`, not in this repository nor the program | © Anthropic, the character and the brand; the reconstruction its author's. No license stated; removed with that repository on request |
| The lists of the badges beside names (`internal/messenger/peerbadges`), downloaded every hour, each unless the settings hide its badges (the arrows and the faces apart), and kept in the settings' directory (in a browser, through the relay of the page's server, `cmd/web-build`): of the developers and supporters of exteraGram and AyuGram (`update.ayugram.one/rc/current/desktop2`, then `api.exteragram.app/api/v1/profiles/compact`) and of KomaruGram (`badges.txt`, `donates.txt`, `statuses.txt` of a [gist](https://gist.github.com/svatoshgpt/300f51e5b67854aa23ab5b592bca0aa8) of svatoshgpt). Only ids, colors, the emoji statuses' custom emoji or emoji sets, and their texts are read. The marks are not in the repository nor drawn by the client: the Premium star, the Komaru faces and the arrow are custom emoji of Telegram's sets [TgAndroidIcons](https://t.me/addemoji/TgAndroidIcons), [KomaruGramAdaptive](https://t.me/addemoji/KomaruGramAdaptive) and [ExteraArrowAdaptive](https://t.me/addemoji/ExteraArrowAdaptive), loaded through the account; nothing is drawn until they are; only the sparkles around a face are drawn by the client | Data of those projects, no license stated |
| Fonts of scripts, each downloaded by the browser's client when a text first needs it (through the relay of the page's server, `cmd/web-build`), not in the repository nor the program: [Noto](https://github.com/notofonts/notofonts.github.io/tree/fbe71b8489db71939ab646f91dd3fb6e8d9cdc82)'s regular fonts, "Noto Sans" where no other family is named: Noto Sans 431 KB, Arabic 142 KB, Hebrew 17 KB, Syriac 54 KB, Thaana 27 KB, NKo 25 KB, Armenian 19 KB, Georgian 35 KB, Ethiopic 289 KB, Devanagari 184 KB, Bengali 104 KB, Gurmukhi 36 KB, Gujarati 143 KB, Oriya 131 KB, Tamil 47 KB, Telugu 165 KB, Kannada 135 KB, Malayalam 77 KB, Sinhala 90 KB, Thai 21 KB, Lao 22 KB, Khmer 68 KB, Myanmar 149 KB, Noto Serif Tibetan 610 KB, Mongolian 343 KB, Cherokee 65 KB, Canadian Aboriginal 95 KB, Tifinagh 59 KB, Adlam 60 KB, Vai 55 KB, Bamum 149 KB, Ol Chiki 9 KB, Meetei Mayek 17 KB, Lepcha 26 KB, Limbu 13 KB, Syloti Nagri 17 KB, Saurashtra 20 KB, Chakma 57 KB, Hanifi Rohingya 19 KB, Lisu 6 KB, Yi 183 KB, Javanese 120 KB, Balinese 92 KB, Sundanese 11 KB, Buginese 7 KB, Batak 22 KB, Rejang 8 KB, Tagalog 7 KB, Cham 32 KB, Tai Le 12 KB, New Tai Lue 20 KB, Tai Tham 117 KB, Tai Viet 18 KB, Kayah Li 9 KB, Coptic 31 KB, Gothic 6 KB, Runic 10 KB, Ogham 4 KB, Old Italic 7 KB, Glagolitic 24 KB, Phoenician 6 KB, Cuneiform 820 KB, Egyptian Hieroglyphs 586 KB, Symbols 146 KB, Symbols 2 672 KB, Math 657 KB, Noto Music 81 KB | SIL OFL 1.1 |
| The same, of Chinese, Japanese and Korean: [Noto CJK](https://github.com/notofonts/noto-cjk/tree/f8d157532fbfaeda587e826d4cd5b21a49186f7c)'s subset fonts (Source Han Sans, © Adobe): Noto Sans SC 8.3 MB, Noto Sans TC 5.7 MB, Noto Sans JP 4.5 MB, Noto Sans KR 4.6 MB | SIL OFL 1.1 |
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

## Android packaging

Fetched by `.github/workflows/android.yml`, and part of the APK.

| Component | License |
|---|---|
| [androidx.webkit](https://developer.android.com/jetpack/androidx/releases/webkit) 1.14.0, from Google's Maven repository (`pkg/miniapp/webkit.jar`) | Apache-2.0 |

## Browser packaging

| Component | License |
|---|---|
| `wasm_exec.js`, copied by `cmd/web-build` from the Go toolchain (`$(go env GOROOT)/lib/wasm`) into the page it builds; it runs the client's WebAssembly | BSD-3-Clause (Go) |

## Unicode License v3

```text
UNICODE LICENSE V3

COPYRIGHT AND PERMISSION NOTICE

Copyright © 2004-2024 Unicode, Inc.

NOTICE TO USER: Carefully read the following legal agreement. BY
DOWNLOADING, INSTALLING, COPYING OR OTHERWISE USING DATA FILES, AND/OR
SOFTWARE, YOU UNEQUIVOCALLY ACCEPT, AND AGREE TO BE BOUND BY, ALL OF THE
TERMS AND CONDITIONS OF THIS AGREEMENT. IF YOU DO NOT AGREE, DO NOT
DOWNLOAD, INSTALL, COPY, DISTRIBUTE OR USE THE DATA FILES OR SOFTWARE.

Permission is hereby granted, free of charge, to any person obtaining a
copy of data files and any associated documentation (the "Data Files") or
software and any associated documentation (the "Software") to deal in the
Data Files or Software without restriction, including without limitation
the rights to use, copy, modify, merge, publish, distribute, and/or sell
copies of the Data Files or Software, and to permit persons to whom the
Data Files or Software are furnished to do so, provided that either (a)
this copyright and permission notice appear with all copies of the Data
Files or Software, or (b) this copyright and permission notice appear in
associated Documentation.

THE DATA FILES AND SOFTWARE ARE PROVIDED "AS IS", WITHOUT WARRANTY OF ANY
KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT OF
THIRD PARTY RIGHTS.

IN NO EVENT SHALL THE COPYRIGHT HOLDER OR HOLDERS INCLUDED IN THIS NOTICE
BE LIABLE FOR ANY CLAIM, OR ANY SPECIAL INDIRECT OR CONSEQUENTIAL DAMAGES,
OR ANY DAMAGES WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS,
WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION,
ARISING OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THE DATA
FILES OR SOFTWARE.

Except as contained in this notice, the name of a copyright holder shall
not be used in advertising or otherwise to promote the sale, use or other
dealings in these Data Files or Software without prior written
authorization of the copyright holder.

SPDX-License-Identifier: Unicode-3.0
```
