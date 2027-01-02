# External integrations

Settings → External integrations says what plays stickers, GIFs, sound and
videos, which other programs the client may start, and what opens Mini Apps.
The section grew up on the desktop, where all of this was about programs of the
user's: FFmpeg, mpv, VLC, a browser. Android has none of them and a browser
starts no programs, so the same section means different things there. This
document says what it does on each system; what a decoder does inside is in the
documents linked. The client in a terminal (`cmd/cli`) has the same section, for
the viewer it opens in a window and for the GIFs it plays itself, where the
terminal knows kitty's protocol. Its videos open in the external player when that
is chosen, when the viewer cannot play them, and always when the client is built
without the viewer (`-tags nogio`), with the GIFs it does not play and the video
messages. The choices of both are in
`internal/messenger/settingrules/programs.go`.

Three things play media, and most of the section chooses between them:

- **The WASM sandbox**, decoders compiled to WebAssembly that the client runs in
  itself. It is there on every system. Its VP9, Opus, MP3, FLAC and WAV decoders
  are in the binary; the one of H.264 and MPEG-4 Part 2, and the one of AAC, are
  downloaded from GitHub when first needed.
- **The system's own**: FFmpeg on a desktop, if the user has it, and Android's
  codecs (`pkg/mediacodec`) on Android. Never both: where there are system
  codecs, no FFmpeg is looked for or offered.
- **The external player**: mpv, VLC, or what stands in for them.

## What the section shows

The section is three rows, each opening a page of its own:

- **Players and FFmpeg** ("Players" on Android, which has no FFmpeg): what plays
  media, and the programs VLC, mpv and FFmpeg. The decoders' row of Storage Usage
  opens it too, and back returns there.
- **Browser for Mini Apps**: the browser found and the choice of one.
- **Speech recognition and translation**: the models and languages on the device,
  and what recognizes voice messages and translates.

The pages were checked live by the maintainer.

The cards of the pages, on each system:

| Card | Linux, FreeBSD, macOS, Haiku | Windows | Android | Browser |
|---|---|---|---|---|
| External player | mpv, VLC, the browser of Mini Apps, ask | the same; no mpv on Windows 7 and 8 | the apps mpv and VLC, another app, ask | – |
| Internal WebM sticker player | FFmpeg, WASM sandbox | the same | **Auto**, WASM sandbox, Android codecs | – |
| Internal MP4 animation player | FFmpeg, WASM sandbox | the same | Android codecs, WASM sandbox | – |
| Player of voice messages and music | external player, WASM sandbox | the same | external player, WASM sandbox only, Android codecs and the sandbox | – |
| Video player | external player, WASM sandbox or FFmpeg | the same | external player, built-in player | – |
| Speech recognition: the models | yes | yes | yes, where the system lets the sandbox compile | – |
| Voice message recognition | Telegram, this device (with a model) | the same | the same | – |
| Translation languages | yes | yes | yes, where the system lets the sandbox compile | – |
| Message translation | Telegram, this device (with a language) | the same | the same | – |
| VLC, mpv: the program to run | yes | yes; no mpv on Windows 7 and 8 | – | – |
| FFmpeg: the program to run | yes | yes | – | – |
| Browser for Mini Apps | yes | yes | the WebView, nothing to choose | – |
| The browser of Mini Apps: which one | yes | yes | – | – |

**In a browser the section is not shown.** The page plays media itself
("[In a browser](#in-a-browser)"), and a choice kept from before is not used.

"Ask" can be chosen only while more than one player is installed.

## With nothing chosen

Until the user chooses, the setting is empty, and the card shows as chosen what
the client takes by itself:

| Setting (`settings.json`) | Desktop | Android |
|---|---|---|
| `sticker_player` | FFmpeg if there is one, else the sandbox | Auto |
| `animation_player` | FFmpeg if there is one, else the sandbox | Android codecs |
| `audio_player` | the sandbox | Android codecs and the sandbox |
| `video_player` | the viewer; the external player where a software rasterizer draws the windows | the same |
| `speech` | `model`: none; `language`: told by ear; `voice`: Telegram | the same |
| `translation` | `device`: unset, Telegram translates | the same |
| `player` | the only player installed; with both, asks at the first video and keeps the answer; with none, the browser of Mini Apps | the only one of the two apps installed; with both, asks; with none, Android offers its apps |
| `browser_path` | found by itself | the WebView |

The values are `ffmpeg`, `wasm`, `system` (Android's codecs), `external` and
`internal`. One that a system does not offer counts as empty there, so that
settings carried from one system to another do no harm: `ffmpeg` on Android is
Auto or the codecs, `system` on a desktop is FFmpeg or the sandbox.

Only the stickers on Android have a card with "Auto" in it, which empties the
setting. Elsewhere a choice once made stays: there is no option that goes back
to choosing by itself.

## What plays what

### Video stickers (WebM, VP9 with alpha)

- **Desktop, FFmpeg:** decodes the whole loop once, with libvpx, as FFmpeg's own
  VP9 decoder loses the alpha. Loops that do not fit the limits (512 px, 180
  frames, 4 s, 16 MB decoded) and those it fails on play in the sandbox.
- **Android, Auto:** the sandbox, if it compiles its decoder to machine code
  (`sandbox.Compiles`), else Android's codecs. The codecs are second here, unlike
  for everything else, for the reasons in
  [BUILD_ANDROID.md](BUILD_ANDROID.md), "Android's codecs".
- **Android codecs, chosen:** a codec for the colors and one for the alpha. What
  they fail on plays in the sandbox.

The still a sticker shows before it plays is always the sandbox's. Lottie
stickers (`.tgs`) have a renderer of their own, which nothing here changes.

### GIFs and animated avatars (MP4)

- **Desktop, FFmpeg:** many at once.
- **Sandbox:** several times as costly, so on a desktop a GIF plays only under
  the pointer. One in a codec it does not decode asks whether to play with FFmpeg or in the external player,
  whichever there are (`gif_fallback.go`).
- **Android codecs:** many at once, scaled by the GPU, or by the processor where
  it cannot, and always in Waydroid ([BUILD_ANDROID.md](BUILD_ANDROID.md)). What
  they fail on plays in the sandbox.
- The lists of GIFs (the panel's saved ones, a profile's) may be decoded by the
  graphics card on a desktop. That is chosen in Settings → Hardware acceleration
  ([HW_VIDEO.md](HW_VIDEO.md)), not here.

### Video messages

There is no card for them. On a desktop the sandbox plays them, with FFmpeg or
without. On Android they follow the MP4 animation player: the codecs, unless the
sandbox is chosen there; so does their sound. With the external player chosen for
voice messages and music they open in it too, on every system but a browser.

### Videos

With "external player" chosen every video goes there. Otherwise the viewer plays
it, with what the **MP4 animation player** is set to, not a setting of its own:

1. Android, unless the sandbox is chosen for animations: Android's codecs, for
   MP4, MOV, 3GP, WebM and MKV of any size.
2. Desktop with FFmpeg (and the `ffprobe` beside it), unless the sandbox is
   chosen for animations: FFmpeg, for any video.
3. The sandbox: up to HD (1280×720, either way up), H.264, MPEG-4 Part 2 and VP9.
4. What the sandbox does not take goes to FFmpeg, if there is one, even with the
   sandbox chosen for animations.
5. What is left goes to the external player.

So a system with neither FFmpeg nor a player still shows HD videos. HEVC has no
sandbox: it needs Android's codecs, FFmpeg or a player. HDR on Android goes to the
player, as the client maps no tones.

### Voice messages and music

- **Sandbox:** Opus, MP3, FLAC, WAV and M4A, on every system.
- **Android codecs and the sandbox:** the codecs take M4A only, so that its
  decoder need not be downloaded; the rest is the sandbox's either way.
- **External player:** all of them, and video messages, one file at a time, with
  none of what the client's player does: the bar, the queue, the speed.
- Another format (Vorbis, say) opens in the external player whatever is chosen.

## Speech recognition

Telegram's own recognizer, [tinyasr](https://github.com/dkaraush/tinyasr)
(Apache-2.0), turns speech into text on the device: in the WASM sandbox, in one
thread (`pkg/asr`). Nothing of it is carried: its module (0.9 MB) is fetched from
GitHub like the decoders' (`wasmmodule.TinyASR`), and the models, of 30 to 40 MB,
from Hugging Face, each when the user asks for it.

- **The models** (`internal/messenger/speech`). The catalog built in,
  `models.json`, pins each to a commit with its size and hash;
  `go run ./cmd/speech-models` writes it anew. A model knows a few languages, and
  three small files serve them all: what finds the speech, parts the text and tells
  the language. They are kept unpacked in `speech` beside the settings. The card
  shows the models of the interface's language, those downloaded, and the rest when
  asked. The first one downloaded is chosen.
- **The language** is told by ear among the model's, unless one is chosen.
  A recording is judged by its first 30 seconds. Speech as it is recorded begins in
  the language heard last, and is listened to again from its start when another is
  heard (`speech.Dictation`).
- **Voice message recognition** is unlocked by a model. Telegram does it until the
  user chooses the device. On the device it needs no Premium, has no weekly limit,
  works in secret chats, whose texts go with the page, and says under the text that
  it was recognized here. Texts are kept in memory alone. What Telegram told
  already stays Telegram's.
- **While a voice message records** its text shows over the message field, with no
  setting of its own: a model is enough. A click puts the text into the field in
  place of the recording. The recording is never held up: the recognizer reads it
  from a place of its own, and catches up when it falls behind.

The model takes some 130 MB of memory, once for all windows and accounts, and is let
go two minutes after its last use. On a virtual machine of an i5-12500H a minute of
speech is read in 9 seconds, and speech being recorded is up to 3.5 seconds behind.
A step of the recognizer takes up to a few seconds in compiled code, where Go cannot
stop it, and Go stops the whole program to collect garbage: the windows stood still
for as long. So the module's outer loops are made to come back to Go as it is loaded
(`sandbox.Yielding`), which costs no speed; the live test below fails if the program
is not stopped at once.
Where the sandbox only interprets (`sandbox.Compiles`), it would not keep up, and the
card says so. A browser has none of this yet.

`KOMARUGRAM_SPEECH_DIR=DIR go test -v -run LiveModel ./internal/messenger/speech`
downloads a model into `DIR` and writes what it hears in the WAV files there.

## Translation on the device

[tinytranslate](https://github.com/dkaraush/tinytranslate) (Apache-2.0), by the
author of tinyasr, translates between 82 languages on the device: in the WASM
sandbox, in one thread (`pkg/mt`). Nothing of it is carried: its module (0.6 MB) is
fetched from GitHub (`wasmmodule.TinyTranslate`), and so are the languages, each
when the user asks for it. The project is young, and says so itself.

- **The languages** (`internal/messenger/translation`). A part of the model serves
  all of them, 25 MB, and comes with the first; each language is 17 MB more, and any
  two that are there translate into each other, not through English. The catalog
  built in, `languages.json`, pins each file to a commit with its size and hash;
  `go run ./cmd/translation-models` writes it anew, for which it reads all of them,
  1.5 GB. They are kept unpacked in `translation` beside the settings, by the same
  store as the models of speech (`internal/messenger/modelstore`).
- **Message translation** is unlocked by a language. Telegram does it until the user
  chooses the device. Then a message from its menu, a chat as a whole and the posts
  of the feed are translated here ([TRANSLATION.md](TRANSLATION.md#on-the-device)):
  without Premium, and in secret chats, where a message's menu has Translate only
  then. A language that is not there is offered for download where it is needed.
- **The text** goes to the model a line at a time, a long line a few sentences at a
  time. Formatting and links go with it as the model's own tags; names, hashtags and
  code are not shown to it, and come back as they were (`markup.go`).

The model takes some 110 MB of memory with two pairs of languages, which are as many
as stay loaded, once for all windows and accounts, and is let go two minutes after
its last use. On a virtual machine of an i5-12500H a message of a sentence or two
takes about a second, and a post of 650 characters 6 seconds, its first words after
one. Translations are kept in memory, those of secret chats not at all.
The module's loops come back to Go as the recognizer's do. Where the sandbox only
interprets, the card says that there is no translation here, and a browser has none
of this yet.

`KOMARUGRAM_TRANSLATION_DIR=DIR go test -v -run LiveModel ./internal/messenger/translation`
downloads four languages into `DIR`, translates a few texts, and fails if formatting
is lost or the program is held.

## The external player

On a desktop the client starts the player, gives it a loopback address that
serves the file as it downloads, and drives it over its IPC (`player.Open`). A
video moved to a timestamp moves in the player too. The browser of Mini Apps can
play as well, in a window of its own: a fallback, taken only when neither mpv nor
VLC is there, or when chosen.

On Android a player is an app, and there is nothing to drive: it is handed the
address, a title and a place to start from (`player.HandOver`), and plays by
itself. "Another app" has Android ask among all that open such a file; it is the
fallback in place of the browser.

mpv for Windows needs Windows 8.1, so the client offers none before it.

## Programs the user points at

A card of a program shows the one found, or one picked by the user, which is kept
only after it answered as the program it was picked as (`programSetting`).
Programs are looked for:

| | Where |
|---|---|
| Any system | `PATH` |
| Windows | the App Paths of the registry too; VLC in the Program Files; the browsers Windows has registered |
| Linux | flatpaks of the players and browsers; players installed as snaps are not taken |
| macOS | FFmpeg in Homebrew's directories, as a program started from Finder has another `PATH` |
| Android | the two apps by their package names, which the manifest lists; nothing to point at |

`-no-integrations` turns the search off, leaving the paths of the settings
([TESTING_LIVE.md](TESTING_LIVE.md)). `KOMARUGRAM_MINIAPP_BROWSER` names a browser
over the settings, and `KOMARUGRAM_AVCDEC` and `KOMARUGRAM_AACDEC` decoders for
the sandbox ([ENVIRONMENT_VARIABLES.md](ENVIRONMENT_VARIABLES.md)).

## The browser of Mini Apps

| System | Taken first | Others |
|---|---|---|
| Windows | WebView2, inside the client | Chromium-based browsers, then Firefox and its kin |
| macOS | WebKit, inside the client | the same |
| Linux, FreeBSD | the newest Chromium-based browser | Firefox and its kin |
| Haiku | Firefox | – |
| Android | the system's WebView, over the client's window | none, and no choice is shown |
| Browser | frames of the page itself | none |

Firefox is taken from version 140 on.

## What uses FFmpeg besides these choices

The program of the FFmpeg card also does work no card tells of:

| Work | Desktop | Android | Browser |
|---|---|---|---|
| Recording voice messages | FFmpeg; without it, an audio file is asked for instead. Not on FreeBSD | the microphone and the encoder of the system | the page |
| Recording video messages | FFmpeg and `ffprobe`. Not on Haiku and FreeBSD | the camera and the encoders of the system | the page |
| Previews of videos sent as files | FFmpeg; without it, the sandbox | the codecs, and the sandbox for VP9 | the sandbox |
| Converting a video to MP4 before it is sent, editing a video, a GIF made of one | FFmpeg | not there | not there |

Choosing the sandbox in every card does not keep the client from starting FFmpeg
for these: `-no-integrations` does, unless a path is set.

## In a browser

A page starts no programs, so it plays with the browser's own means ([BUILD_WEB.md](BUILD_WEB.md)): videos, GIFs, avatars and video messages in
`<video>` elements under the canvas, video stickers through WebCodecs in a worker.
Where the browser does not take a file, the same WASM decoders play it in
workers. There is no external player to fall back to.

## In the code

| What | Where |
|---|---|
| The section | `settingsPage.layoutIntegrations` and its pages `layoutPlayers`, `layoutBrowser`, `layoutRecognition` (`ui/settings_integrations.go`), shown unless `inBrowser` (`ui/settings.go`) |
| The players' cards, their defaults | `ui/sticker_player.go` |
| What Android's codecs take | `ui/system_decoders.go`, `stickersWASM` for Auto |
| What plays a video | `App.videoEngine`, `videoEngineOf` (`ui/viewer_video.go`) |
| GIFs and stickers | `chatmedia.Manager.ConfigureDecoders`, `SandboxGIFs` |
| The external player | `pkg/player`: `Kinds`, `HandsOver`; `settingrules.PlayerFor`; `extplayer.Driver`, which serves it the file; `cli/outside.go` |
| Programs | `ui/programs.go`, `pkg/program`, `video.ResolveFFmpeg` |
| Browsers | `ui/settings_browsers.go`, `pkg/miniapp/browser.go` |
| What the settings keep | `preferences.Global`: `StickerPlayer`, `AnimationPlayer`, `AudioPlayer`, `VideoPlayer`, `Player`, `MPVPath`, `VLCPath`, `FFmpegPath`, `BrowserPath` |

`ui` is `internal/messenger/ui`. What a system lacks is told by four switches:
`mediacodec.Supported` (codecs in FFmpeg's place), `player.HandsOver` (players are
apps), `pagevideo.Supported` (the page plays), `miniapp.OnlyBrowser` (no choice of a
browser). A card or a default added for one system belongs in the tables above.
