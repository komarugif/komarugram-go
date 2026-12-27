# The messenger on Android

At its start: the APKs build, install and start, and in Waydroid
(Android 13) the client gets as far as the sign-in's QR code. What works
past it is still to be found out. The same `cmd/messenger`, as a library in an app that Gio
makes, laid out in one column where the window is narrow
([UI_COMPONENTS.md](UI_COMPONENTS.md), "One column").

## The build on GitHub

`.github/workflows/android.yml` builds two APKs with
[gogio](https://gioui.org/doc/install/android) at each push to
`main` that changes more than documents, and of any branch by the button "Run
workflow" of the Actions tab. GitHub's machine has the
Android SDK, the NDK and Java; nothing is installed here.

| Artifact | For |
|---|---|
| `KomaruGram-arm64` | phones and tablets |
| `KomaruGram-amd64` | Waydroid and emulators on a PC |

Take them from the repository's **Actions** tab: the newest run of
"Android", "Artifacts" at its end; GitHub asks to sign in. Or, with `gh`:

```sh
gh run download -R komarugif/komarugram-go -n KomaruGram-amd64 -D <directory> [run id]
```

They are kept for 14 days. A failed run shows the step that failed; the
compiler's messages are at its end (`gh run view --log-failed`).
The first build takes longest; later ones take what did not change from
GitHub's cache. The button "Run workflow" shows only once the
file is on the main branch.

Install one with `adb install <apk>`, or `waydroid app install <apk>`.

A newer APK installs over an older one and keeps its data.

### The key

Every APK is signed with one key: Android updates an app only from an APK
signed as the installed one was. The key is in the repository's secrets,
`ANDROID_SIGN_KEY` (a PKCS #12 file in base64) and
`ANDROID_SIGN_PASSWORD`, which GitHub shows to nobody afterwards, so the
maintainer keeps a copy. Lost, it cannot be made again: users would have to
remove the app, with its sign-ins and history, to install the next one.
Each run compares the APK's certificate with `SIGN_CERT` of the workflow.

The APKs of the first two runs, 1 and 2, had keys of their own: remove the
app before installing a newer one. A fork has no key, and its APKs are
signed with one made for each run.

## The build on one's own machine

It needs about 5 GB: Java 17, and an Android SDK with a platform,
build-tools and the NDK, named by `ANDROID_HOME`. Then run what the steps
"Fetch androidx.webkit" and "Build" of the workflow run.

On Windows the linker is given some 125 objects by their paths, and a command
line has at most 8191 characters: with `TEMP` where it usually is, the link ends
with "The command line is too long". Set `TEMP` and `TMP` to a folder with a
short path, on the drive of the sources.

### gogio's patch

gogio compiles the Java of `gioui.org/app` alone, and writes a manifest of
one activity with the permissions of Gio's own `app/permission/*`. The
workflow builds it from the release `GOGIO_VERSION` names with
`.github/android/gogio.patch`, after which a package the client imports adds
to the APK what lies beside its Go files:

| File | Where it goes |
|---|---|
| `*.java` | compiled into the APK |
| `*.jar` | what the Java is compiled against, and into the APK with it; gogio itself knows them |
| `android_application.xml` | inside the manifest's `<application>`: activities, services, providers, receivers |
| `android_manifest.xml` | inside its `<manifest>`: `<uses-permission>`, `<uses-feature>` |
| `android_res/*/*` | the APK's resources, over gogio's own of the same name |

When a package brings the launcher's intent filter (`internal/appicon`'s
aliases do), the activity of the template loses its own, for the launcher not
to show the client twice.

`${applicationId}` in the two is the app's id. `pkg/intent` has Java and
the first part of the manifest, `internal/notify` both parts. The one jar,
`pkg/miniapp/webkit.jar`, is not in the repository: the workflow takes it out
of the release of androidx.webkit named by `WEBKIT_VERSION`, whose SHA-256 it
checks. A new `GOGIO_VERSION` needs the patch made anew when it does not apply,
which stops the build.

So a permission is a line in the `android_manifest.xml` of the package that
needs it, as `internal/notify` has one for notifications: a build without the
package does not ask for it.

### The launcher's icon

The APK carries two icons, the default one and the New Year's, each an
`activity-alias` of the one activity (`internal/appicon/android_application.xml`).
One is enabled at a time, and the launcher shows that one; a build always
starts with the default. Settings → Appearance → App icon chooses: Automatic
shows the New Year's from December 1 to January 1. `LauncherIcon.java` keeps
the choice and switches the aliases, when the client starts, when the choice
changes, and in `DayReceiver`: at an inexact alarm for the next day that
changes the icon, after a restart, an update, and a change of the clock or the
time zone. So the client need not run on the day.

The icons are adaptive: a background, the cat, and, for Android 13 and later,
a one-color layer the launcher colors as its theme ("themed icons"). The
layers in `internal/appicon/android_res/drawable` are drawn by
`go run ./cmd/launcher-icons` from `assets/tray_monochrome.svg` and
`assets/logo_newyear.svg`: change those, not the layers. Android 7 shows
pictures: gogio's from `-icon`, and `mipmap-xxxhdpi/ic_launcher_newyear.png`.

To look at the state:

```sh
adb shell dumpsys package io.github.komarugif.komarugram | grep -A3 "Components:"
adb shell dumpsys alarm | grep -A3 komarugram.appicon
```

That is all for permissions Android gives at the installation. The ones the
user is asked for (notifications from Android 13 on, the microphone, the
camera) also need `intent.RequestPermission` while the client runs: its
`PermissionActivity`, which draws nothing, asks and has the answer, since
Gio's activity tells of none. After two refusals Android asks no more, and
says so only by refusing at once (`intent.NotAsked`): what is left is its
settings of the app.

## The demo

The client's `-demo` flags ([TESTING_LIVE.md](TESTING_LIVE.md)) come from a
system property, as Android starts an app without a command line. Only
`adb` can set it, not an app or the user, and the client says nothing of it:

```sh
adb shell setprop debug.komarugram.args "'-demo -demo-quiet -demo-open sticker'"
adb shell am force-stop io.github.komarugif.komarugram
adb shell am start -n io.github.komarugif.komarugram/org.gioui.GioActivity
```

It is read when the process starts, hence the `force-stop`. Back to the
accounts, which the demo does not touch: `adb shell setprop
debug.komarugram.args "''"` and the same two commands, or a restart of the
device. The value has at most 91 bytes, and any flag but the demo's is
refused, with a line in `logcat`. So is one the build does not know, or a
value it cannot use: the demo opens without it, and without the flags after
an unknown one. Builds up to 0.1.0.36 ended there instead, and Android
started them again without end: nothing but the icon showed.

Files of your own ([TESTING_LIVE.md](TESTING_LIVE.md), `-demo-dir`) go in
`/data/local/tmp`, which `adb` writes and Android lets an app read. In the
app's directory of the shared storage, `/sdcard/Android/data/…`, what `adb`
makes is closed to the app.

```sh
adb push my-files /data/local/tmp/demo
adb shell setprop debug.komarugram.args "'-demo -demo-quiet -demo-dir /data/local/tmp/demo -demo-open dir'"
```

With `-profile-capture cpu,trace` too, the client records its profiles
([PROFILING.md](PROFILING.md)) as it starts, 15 s of the first and then 5 s of the
second, for `adb` to fetch. They follow one another, and a kind may be named
again: `cpu,cpu,cpu,heap,snapshot` tells of the memory 45 s after the start.

```sh
adb pull /sdcard/Android/data/io.github.komarugif.komarugram/files/profiles
```

## The system's bars

The status bar and the navigation bar have the color at the edges of the
window (`App.edgeColor`, `appwindow.Window.SetFrameColor`), and Android draws their icons dark or
light by it. Android 15 and later ignore the color and show the window under
the bars: `paintUnderBars` fills it with the same.

## The system's theme and Back

The theme "Auto" follows Android's dark theme (`gio-mw/exp/appearance`, from
the Gio fork's `app.NightMode`). Android makes the activity again when it is
switched; the client goes on in the new one, where it was.

Back, the button or the gesture, comes as an Escape where something on the
screen takes one, and otherwise leaves the client. So it closes what Escape
closes, and then goes a step at a time to the list of all chats
(`App.updateBackKey`), in a wide window too (`systemBack`). A screen that
should close by Back takes `key.NameEscape`; one that has nowhere to go must
not ask for it, or Back does nothing there. The Escape of a keyboard is an
Escape alone, and never leaves the client: the Gio fork's view takes it, or
Android would make a Back of it too.

## The keyboard of the screen

The message field takes the focus of an opened chat, so that a keyboard of
keys types in it at once, but does not open the one of the screen: a tap on
the field does, a reply and an edit (`quietFocus`, the Gio fork's
`Editor.QuietFocus`). So does the caption of files to send. Other fields open it as they take the focus.
A field of a number is made with `newNumberField`, or has an `InputHint`: the
keyboard opens on its digits, in a browser too.

## The sign-in with a SIM card

On a device with a SIM card (`hasSIM`, `TelephonyManager.getSimState`, no
permission needed) the sign-in starts with the phone number, and the QR code
is a button under it; elsewhere it is the other way round. A SIM that is not
ready yet counts as none. The demo shows it with `-demo -demo-signin -demo-sim`.

## Temporary files

They are in `tmp` of the app's cache (`useTempDir`), which other apps are
let read files of ("Links and files"), emptied at each start:
Go's own directory on Android, `/data/local/tmp`, is closed to apps.

## The time zone

Go's local time is UTC on Android. The client takes the zone from the
property `persist.sys.timezone` as it starts (`useTimeZone`); one changed
while it runs shows after a restart, as on other systems.

## Code for Linux in the APK

To Go, Android is Linux too: a file named `*_linux.go` and the build tag
`linux` are for both, while `runtime.GOOS` is `"android"`. A file for a
Linux desktop alone says `//go:build !android`, as the installer's does
(`internal/messenger/install`), and its `_other.go` takes Android in.

## Decoders in the sandbox

wazero compiles the modules of the decoders to machine code on Android from
the commit `go.mod` names, which no release has yet (1.12.0 interprets
there). Where a system forbids an app executable memory, wazero interprets
as before. In Waydroid (x86-64) a frame of a Lottie sticker took 0.2 ms
compiled and 6 to 8 ms interpreted, a frame of a 512x512 VP9 sticker 2 ms and
27 ms.

### Android's codecs

`pkg/mediacodec` decodes with the codecs of the system, by the NDK
(`libmediandk`): H.264, HEVC, MPEG-4 Part 2 and VP9 for GIFs, animated avatars,
video messages and the viewer's videos, and AAC. They stand in FFmpeg's
place in Settings → External integrations
([EXTERNAL_INTEGRATIONS.md](EXTERNAL_INTEGRATIONS.md)), and are what plays unless
the WASM sandbox is chosen there.

Video stickers are the other way round: VP9 with its alpha plays in the
sandbox. That is "Auto" there, which takes the codecs where the system forbids
the app executable memory and the sandbox would interpret
(`sandbox.Compiles`); either can be chosen for good too. A sticker is small
and most often decoded once, then shown from memory; for the codecs it takes
two instances, of which a phone has few, and a set shown makes and ends dozens
in a second.

Android runs its codecs in a process of its own, so a file that breaks one does not
reach the client. The device picks the codec: a phone's is most often its
hardware's; Waydroid has only `OMX.google.*`, in software. The log names each
once:

```sh
adb logcat -d | grep mediacodec
```

A GIF is shown much smaller than it is, and many play at once, so its pictures
stay in the GPU's memory (`mediacodec.OpenGIF`, `surface_android.go`): the codec
draws into an `AImageReader`, OpenGL ES reads each picture as a texture, scales
it and makes it RGBA, and only what is shown comes back to the client. One small
context does it for every GIF, there while one plays. Android 7 has not the
calls for it, and a GPU may refuse; the processor scales the pictures then, as it
does those of every other video, and the log tells "GIFs are scaled by the
processor".

Waydroid over Mesa is never asked (`buffers_race`): its service of graphic
buffers (`ro.hardware.gralloc` is `minigbm_gbm_mesa`) answers in several
threads, by its crashes with one context of Mesa's between them, and two GIFs
starting at once, as the animated avatars on a channel's gifts, hung it. The
client waited for a buffer and did not answer, and some seconds later the
service died in `dri_flush` (`adb logcat -b crash -d`) and took all of Android
with it: Waydroid seemed to start again. A phone has an allocator of its maker's.

What a codec fails on, or has no instance left for, the sandbox plays, up to
HD; the log tells that too. Opus, MP3, FLAC and WAV, and the still pictures
of stickers, stay in the sandbox, whose decoders of them are built in.

Codecs are made one at a time (`opening`): Android 13's client of `OMX.*`
codecs dies when several threads make them at once, and the process with it, a
SIGSEGV in the thread `CodecLooper`. It took 7 or 8 quick openings of a set of
video stickers in Waydroid, and a program of 50 lines that does nothing else
dies of it too. The service behind them, `media.codec`, may hang after some
crashes, and answers nobody until Waydroid is started again; the client then
goes on in the sandbox.

HEVC, which phones record, has no sandbox: one the codec refuses opens in a
player. So does HEVC in HDR (PQ or HLG, told by the file's `colr` box): shown as
it is, its colors would be grey, and players map them. Pictures of 10 bits
without HDR are shown in 8, where the codec takes them: Waydroid's does not
(`omxError 0x80001019`), and such a video goes to the player.

## Recording

There is no FFmpeg to record with: the system does it all, with nothing added
to the build. The client asks for the microphone and the camera when the first
recording starts (`intent.Permit`); their permissions are in the
`android_manifest.xml` of `pkg/voice` and `pkg/roundvideo`.

- **Voice messages** (`pkg/voice/input_android.go`): OpenSL ES, which every
  Android has, gives 48 kHz mono, and MediaCodec encodes it to Opus, written as
  OGG by `pkg/opus`. Phones have an encoder of Opus from Android 10 on; before
  it, and in Waydroid, whose Android 13 has none, the message is AAC in M4A
  (`voice.Extension`), which Telegram takes too.
- **Video messages** (`pkg/roundvideo/record_android.go`): the NDK's Camera2
  gives pictures of 480 lines or the next more there are; Go cuts the square out
  of the middle, turns it upright and scales it to 400×400 (`picture.go`), and
  MediaCodec encodes H.264 as it records. The sound is that of the voice
  messages, encoded to AAC at the end, and `mp4.Mux` makes the file. The sound is
  the clock, and goes on while the camera is changed.
- A camera may take from 15 to 30 pictures a second, where it has such a range,
  to see more in the dark.
- The camera on the front records as it is seen, in a mirror, as the desktop's
  does; the one on the back does not. Of several on a side the first is taken.
  The NDK does not tell of cameras with a driver from before Camera2, which some
  phones of Android 7 have.
- Android takes the camera from an app out of sight, and gives it silence for
  sound: the recording then ends with an error, or is silent from there.

## Players

Another player is an app, not a program: there is nothing to start it with but
an intent (`pkg/intent`), and nothing to drive it by. `player.HandOver` gives it
the address of the same stream on 127.0.0.1 the desktop's players get, with a
title and where to start (the extras `title` and `position`), so a video plays
before it has downloaded. The settings offer mpv (`is.xyz.mpv`), VLC
(`org.videolan.vlc`) and any other app, which Android asks the user to pick, as
Telegram for Android does; that client gives a file downloaded in full, by a
`content://` address, and never names the app.

- mpv and VLC are looked for by name, and Android tells only of the apps the
  manifest asks after: `-queries` of gogio in the workflow.
- VLC's `VideoPlayerActivity` is named for videos. The activity its intents go
  to asks for access to all files first, a stream or not; for sound it still
  does.
- Nobody tells when the player is done. The stream lives until another file is
  handed over, or for an hour with nothing asked of it, and while the client's
  process does: Android may end that one in the background.
- A video that stands still at its start in every player, the client's own
  too, is Waydroid's sound that hangs: the players go by its clock. `adb shell
  dumpsys media.audio_flinger` then has "Blocked in write: yes" and a "Total
  writes" that does not grow.
- What VLC and mpv keep in their history of what they played stays there: an
  intent cannot tell them not to.

## Links and files

Android names no files to apps, and lets them read none of each other's:
they hand over open files and `content:` addresses. `pkg/intent` does it, in
Java where only an activity or a provider of the app can (`Files.java`).

- **Links** open in the app that takes them (`program.OpenURL`). Addresses of
  things on the device (`file:`, `content:`, `intent:`) are refused: a message
  could name them.
- **Choosing files** is Android's own dialog (`ACTION_GET_CONTENT`), which
  needs no permission: `ChooserActivity`, which draws nothing, shows it and
  gives Go the files open. They are copied into the temporary directory
  (`chosenCopies`), as a browser's are, since the client works with paths;
  the composer removes its copies once they are sent, and fonts are kept in the
  client's data. A big video takes its size twice until then. An answer with
  an address of the client's own is refused, or another app could have it send
  its own data.
- **Downloads and pictures** go to the directories all apps share,
  `Download/komarugram` and `Pictures` (`pkg/userdirs`), from Android 11 on,
  where files of one's own need no permission there. In `Pictures` Android
  lets only pictures and videos be made, under names that say so: no `.part`
  file. Before Android 11 they go to the app's directory of the shared
  storage, `Android/data/…/files`, and leave with the app.
- **Save as** asks first (`ACTION_CREATE_DOCUMENT`), and the file, written to
  a temporary one, goes there once whole (`finishExport`); if it fails, the
  empty one is removed.
- **A file opens** in the app of its kind by an address of `SharedFiles`, which
  that app alone may read, and only until it is closed. The provider reads
  the shared storage and the temporary files, never the client's data.
  "Show in Folder" opens the system's app of files at the directory, or its
  downloads.
- **A picture on the clipboard** is an address too: of the last one copied, in
  `cache/shared`. Pasting takes a picture of any app's.
  Waydroid shares its clipboard with the desktop as text alone: a picture
  copied there cannot be pasted, in any app, so pasting is checked on another
  device.

## Notifications

`internal/notify/notify_android.go` shows them with Android's
NotificationManager (`Notices.java`), by the client's own settings, as on the
desktop.

- **Permission.** Android 13 and later ask the user. The client offers it
  once, a little after sign-in; the button stays in Settings → Notifications
  and Sounds, which has no switches until it is given, and opens Android's own
  settings where Android asks no more.
- **One for a chat**, with up to seven of its last messages. The kinds of
  chats are Android's channels: their sound, or that they show at all, is
  also set in Android. A message sent without sound, or the client's own
  setting, makes one come quietly.
- **A touch** opens the chat, through `OpenActivity`, which shows nothing. It
  may be of a notification from before Android ended the client: it then
  starts with that account and chat (`accountWindows.openNotice`).
- **A chat that was read**, here or on another device, loses its notification
  (`notify.Shade`, `Withdraw`), as does an account logged out of.
- **The client keeps running** out of sight, and once swept from the recent
  apps, where Android would freeze it and soon end it: `KeepService`, a
  foreground service, is there while an account runs and notifications are
  allowed (`notify.Shade`, `Keep`). Android asks for a notification that stays
  for it, and the switch is in the same settings, on by default. Its kind is
  `specialUse`: `dataSync` ends after six hours from Android 15 on. Gio has
  such a service (`app.StartForeground`), but gogio does not know its
  permission, and its notification has the colored icon. Android starts none
  once the client is out of sight: one refused is asked for again later.
- **No push of a server** starts a client that was stopped, by the user or for
  want of memory. In a deep sleep of the device messages may be late: the
  client holds no lock on the processor.

To try them: `-demo -demo-notify 15s` among the flags of the demo, then
another app.

## Mini Apps

They open in the system's WebView, by [androidx.webkit](https://developer.android.com/jetpack/androidx/releases/webkit)
(`pkg/miniapp`: `Pages.java` and `Page.java`, driven by `webview_android.go`),
and so do logins and the sites the user trusts.

- **The page is a view over Gio's**, in the same window, and nothing Gio draws
  covers it. So the client draws around it (`miniAppWindow`,
  `internal/messenger/ui/webapp_window.go`): the title with the app's back
  button, its two buttons, and, under the page, the app's popups, questions
  about links, the phone number and the clipboard, and how a login ended. The
  colors the app asks for are the title's and the system bars'. Full screen
  fills the window and hides those bars; the title stays. `Placed` of the content tells the page its place, and hides it
  once anything else is over the window.
- **Back** closes the question asked, is the app's when it shows a back button, and puts the app away
  otherwise, as does a touch beside its card: it runs on, under a bar at the
  bottom of the client that brings it back. The cross closes it. What the app
  asks of the chats (a link to Telegram, a message to send) puts it away too.
- **The WebView has to be new enough**: messages that name the frame they are
  of (`WEB_MESSAGE_LISTENER`), a script that runs before the page's
  (`DOCUMENT_START_SCRIPT`) and profiles (`MULTI_PROFILE`). One without them
  opens nothing, and the client says to update it. Telegram for Android wants the
  first two, and keeps all bots in one profile.
- **What sites keep** is in profiles of the WebView, by the choice in Settings
  → Privacy, as on the desktop. Android keeps them; the client's directory of
  the profile holds only a mark, and a profile whose directory is gone is
  deleted (`Pages.keep`). One used since the client started is emptied, and
  deleted at the next page after a restart. The sizes the settings show do not count what
  Android keeps.
- **Files** for a page are chosen in Android's dialog (`UploadActivity`).
  The camera, the microphone and the place of the device are refused.
- **A change of theme** makes the activity anew; the page moves to the next one
  (`Pages.host`) and goes on.

- **Memory.** The WebView keeps up to two processes of its own after the last page
  closed, for the next one: Android may end them when it wants the memory
  (`WPRI` in `dumpsys activity services`). Five apps opened in turn left the
  client no bigger than one.

The demo's app is that of the weather bot. Its page lies on
`https://demo.miniapp.invalid`, which `Page.java` answers for itself: Android
lets no page use plain HTTP.

## One window

Android gives the application one window: Gio shows one view, and a second
`app.Window` would wait for it, then take the main window's place for good
the next time Android makes the activity anew (a change of theme does).
So `appwindow` opens none there:

- **What has a window of its own elsewhere shows over the main one**
  (`appwindow.Host.Overlay`, `internal/appwindow/layer.go`): the music, an
  article, a question of a site or a wallet, the report of a panic. It fills
  a phone and is a card on a wider screen, one at a time, the last opened on
  top; what is under it is drawn and gets no input. Back, the cross and a
  touch beside the card close it, but for a question
  (`Options.TopMost`), which only its own buttons and Back do. This is no
  window manager, as the page of a browser has (`docs/BUILD_WEB.md`).
- **The accounts take turns in it** (`accountWindows.takeTurns`,
  `appwindow.Host.Replace`), and so does a sign-in, with a way back to the
  account it was opened from. The account that leaves runs on, as one closed
  to the tray does on a desktop. The browser's client does the same.
- **The media viewer offers no window of its own** (`Services.OneWindow`).

The demo has a second account to try it with: Add account in the settings
goes through the sign-in of `-demo-signin`. `-demo-panic` shows the report
of a panic.

## In the background

The Gio fork tells of a stopped activity as of a minimized window
(`Config.Suspended`), and the client does what it does on a desktop then: it
gives back the GPU context, its pictures, loops and fonts, and five seconds
later the memory to the system (`appwindow.Host`). Android ends first the
processes that hold the most. What hangs on a window minimized works too: the
lock, a recording cancelled, the text of the field kept as a draft. Android
tells of the stop within half a second of leaving. The system's dialog for
files covers the client the same way and does not lock it
(`openSystemDialog`); left from there for the home screen, it stays open.

The memory is the system's at once because the workflow builds with
`-X=runtime.godebugDefault=madvdontneed=1`, as Go is on Linux. To Go, Android
is another system, and there it gives pages back with `MADV_FREE`: they count
as the process's until the system is short of memory. "Private Clean" of
"Unknown" in `dumpsys meminfo` was those, 148 MB of 202. No `//go:debug` line
sets it, and an app has no environment to set `GODEBUG` in. In Waydroid the
client took 230 MB (PSS) as the demo started and 370 after ten chats four times
over, and 153 to 156 in the background after each of the four rounds; before
all this it kept 350 to 380 there. About 65 MB of it are the program's own
files.

To look for a leak, repeat something, send the client to the background, wait
twenty seconds and read `adb shell dumpsys
meminfo` of its process id; the Go heap
is in "Unknown", with what the system has swapped out counted apart. What grows
with each round leaks; what stops after the first is a cache. The C heap is
"Heap Alloc" of "Native Heap". "Local Binders" grow by one with each return to
the client until Java collects its garbage: that is no leak. A process that
ends meanwhile was most often short of memory, not broken: `dumpsys activity
exit-info` says `LOW_MEMORY`, and Waydroid has only what its host leaves.

## What is known to be missing

From reading the code, not from running it:

- **Notifications** come only while the client runs (no pushes), and have no pictures, no
  answer in place and no "mark as read".
- **Sites beside the news feed, and embeds of articles** (YouTube) do not show
  in a WebView yet: they open in the browser.
- **Links to Telegram** (`tg:`, `t.me`) of other apps do not open the client,
  and nothing can be shared to it from them.
