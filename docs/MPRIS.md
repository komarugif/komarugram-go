# The desktop's media controls (MPRIS)

What the client plays shows in the desktop's media controls, and they
control it: KDE Plasma's media applet and lock screen, GNOME's shell, the
media keys, `playerctl` and anything else that speaks
[MPRIS 2.2](https://specifications.freedesktop.org/mpris-spec/latest/). It
covers the account's player (voice messages, video messages, music; the
music window and the bar over the chats) and a video that plays in the
media viewer.

Linux and FreeBSD only, where the session bus is (the build tags of
`internal/tray`'s StatusNotifierItem; FreeBSD is built, not tried). Windows
has the System Media Transport Controls and macOS `MPNowPlayingInfoCenter`
for the same: neither is implemented, and there `mpris.Start` returns
`ErrUnsupported` and the client shows nothing.

## What the spec asks

A player owns the bus name `org.mpris.MediaPlayer2.<name>` (a second
instance appends `.instance<pid>`) and serves the object
`/org/mpris/MediaPlayer2` with two interfaces:

- `org.mpris.MediaPlayer2`: who it is. `Identity`, `DesktopEntry` (the
  `.desktop` file, without its extension), `CanRaise`, `CanQuit`, `Raise`,
  `Quit`, and a track list and URIs it may not have.
- `org.mpris.MediaPlayer2.Player`: what plays. `PlaybackStatus`
  (`Playing`, `Paused`, `Stopped`); `Metadata`, an `a{sv}` with
  `mpris:trackid` (an object path that changes with the track),
  `mpris:length` (µs), `xesam:title`, `xesam:artist` (a list),
  `xesam:album`, `mpris:artUrl`; `Position` (µs), which is read when wanted
  and never signalled: clients extrapolate it by `Rate` while it plays, and
  the player emits `Seeked(position)` when it jumps; `Rate` with
  `MinimumRate`/`MaximumRate` (writing 0 pauses); `Volume` (0 to 1);
  `CanGoNext`, `CanGoPrevious`, `CanPlay`, `CanPause`, `CanSeek`,
  `CanControl`; the methods `Next`, `Previous`, `Play`, `Pause`,
  `PlayPause`, `Stop`, `Seek(offset)` (relative; past the end is `Next`),
  `SetPosition(trackid, position)` (ignored for another track or a
  position outside it) and `OpenUri`. `LoopStatus` and `Shuffle` are
  optional.

Changes are told with `org.freedesktop.DBus.Properties.PropertiesChanged`.

## How Telegram Desktop does it

`base/platform/linux/base_system_media_controls_linux.cpp` (lib_base) is a
GDBus skeleton generated from `mpris.xml`, and
`Telegram/SourceFiles/media/system_media_controls_manager.cpp` feeds it:

- **The name** is `org.mpris.MediaPlayer2.<application name>`, with the
  instance's hash when there is one. It is owned only while something
  plays: `setEnabled(false)` gives the name up, and the desktop's
  controls forget the player when the player stops.
- **Which source.** The audio player (voice and music) is shown; while a
  video with sound plays in the viewer, the viewer becomes a "video
  delegate" and takes the controls over, and when it finishes the audio
  player's state comes back (`videoStart`, `videoFinish`,
  `syncPlayerStateToControls`).
- **The viewer's video**: its title is the channel's name or the file's,
  its artist the file's name or the sender's; `Next`/`Previous` move the
  viewer (`moveToNext(±1)`), `Stop` closes it.
- **Cover art** is a `data:image/jpeg;base64,…` URL: the song's
  thumbnail, the sender's userpic for a voice message, the video's
  thumbnail or current frame. No file is written.
- **Position** is set on a track change and on a seek, which emits
  `Seeked`; a read of `Position` asks the player again.
- **Rate** spans the speed menu's range where the speed can change, and is
  1 to 1 elsewhere; `Raise` is offered except on Wayland; `CanQuit` is set,
  and `Quit` stops the player.
- **Repeat and order** are the settings' `playerRepeatMode` and
  `playerOrderMode`, shown as `LoopStatus` and `Shuffle`; a write sets
  them, and one not applied is told back with the value that stands
  ("revert what a client wrote if it wasn't applied"). The bar over the
  chats has the same toggles, for songs only.
- **Behind the passcode** nothing is shown.

## The design here

`internal/mpris` is the bus side and knows nothing of Telegram:
`mpris.Start(opts, player)` exports the object and asks a `Player` for its
`State`; `MediaControls` (`internal/messenger/ui/media_controls.go`) is
that `Player`, one for the process; its sources are each account's `Music`
and the media viewer of each main window, box viewer and viewer window
(`media_controls_sources.go`). `cmd/messenger/media_controls.go` starts it
for the client and for `-demo`.

**No `reflect.Type.Method`.** The object is exported as tables of
functions (`conn.ExportMethodTable`), and `Properties` and `Introspectable`
are written by hand, as the tray's are: godbus's `Export` looks methods up
by reflection, which once kept every exported method of gotd's `tg` in the
binary and doubled it. The stripped Linux binary grew by 104 KiB with this
change (61 959 152 → 62 065 680 bytes), the Windows one, which has the
`ui` side alone, by 35 KiB.

**The name** is `org.mpris.MediaPlayer2.komarugram`, `DesktopEntry` is
`komarugram-go`, as the installer and the AppImage name the `.desktop`
file. As in Telegram Desktop, the name is owned only while something is
shown: when nothing plays, the player leaves the bus and the applet
forgets it. A second process (another `-profile`, or the demo beside the
client) takes `….instance<pid>`.

**Which source is shown.** Of the sources that play, the one that began to
play last; with none playing, the one paused last; with nothing loaded,
none. A video that starts in the viewer pauses its window's player
(`pauseAudio`), so it is shown; when the viewer closes, or moves to
another item, the video stops and the paused voice message or song is
shown again, as Telegram Desktop's video delegate gives way. Several
accounts are several `Music`s and viewers in the one `MediaControls`, and
the rule is the same across them.

**What each tells.**

| | Music player | Viewer's video |
|---|---|---|
| Title, artist | as the bar: a song's title and performer; a voice or video message's sender and when it was sent (`audioTitle`) | the file's name, or else the caption's first line, or "Video"; the sender, or the one it was forwarded from |
| Cover | the song's thumbnail (or the picture it is being sent with) | the video's thumbnail |
| Next, Previous | the bar's: the queue of the music, the voice messages of the chat | the video after or before it in the gallery, photos skipped, which then plays |
| Stop | stops the player, which leaves the bus | closes the viewer |
| Rate | 0.5 to 2, the speed menu's; saved as the bar's choice is (music's or voice's speed) | 0.5 to 2, the viewer's speed |
| Volume | the player's, saved | the viewer's, saved |
| LoopStatus, Shuffle | the order music plays in, for songs: what repeats (`None`, `Playlist`, `Track`) and whether it is shuffled | `None`, not shuffled; writes are told back |

**Repeat and shuffle** belong to the player, not to one queue
(`music_order.go`): as Telegram Desktop keeps its repeat and order modes
in its settings, the choice is saved (`music_repeat`, `music_shuffle`),
every queue takes it, and the music window, the bar over the chats
(its shuffle and repeat buttons, left of the volume, for songs only, as
Telegram Desktop's bar has its order and repeat toggles) and the desktop
change the same one. While a voice message or the viewer's video is shown
there is no order to change: `LoopStatus` is `None`, `Shuffle` false, and
a write is ignored. A property a client wrote is told again whatever came
of it, as Telegram Desktop reverts a write it did not apply: a client
shows what it wrote until told otherwise.

`CanRaise`
and `CanQuit` are false: a Wayland compositor does not let a window raise
itself unasked, and quitting from the applet is not something the client
offers elsewhere.

**Cover art** is a `data:image/jpeg;base64,…` URL, as Telegram Desktop's:
the thumbnail is read from the store (`ConversationStore.Media`, which
caches it), scaled to at most 320 px and encoded as JPEG on a goroutine of
its own; the track is shown without it until it is there. A data URL
needs no file in the cache to write, keep and remove, and Plasma's applet
draws it (checked below). Eight are kept; a voice message has none (the
sender's userpic, as Telegram Desktop shows, is not done).

**Threads.** `internal/mpris` runs one goroutine (`crash.Recover`): it asks
the `State` when poked, and every 500 ms while something is shown (a track
ends, a window's button pauses: neither tells it), and the desktop's
commands are queued to the same goroutine, each worked out from a fresh
`State` (a relative `Seek` needs the position). Method calls on the bus
never wait on the client; a read of `Position` is extrapolated from the
last `State`. A jump of more than a second from where the track should be,
or a new track, emits `Seeked`.

`MediaControls` reads the players under their own locks, never its own
across a source's (the players call `poke` holding theirs, so `poke` reads
an atomic). What the desktop asks of the account's player calls its
locked methods (`setPlaying`, `skip`, `seekTime`, `setTempo`,
`setVolume`), as its own goroutine, which goes on to the next track, and
the music window already do; then the windows are redrawn. The viewer's
video is the same for play, pause, seek, rate and volume, which take
`viewerVideo`'s lock; `Next`, `Previous` and `Stop` change the viewer
itself, and are queued for its window's next frame (`mediaMoves`, at the
top of its layout), which the frame publishes back (`publishMedia`). So
the controls work while no window is drawn, as behind the lock screen,
but for those three moves, which wait for the viewer's next frame.

**Locked accounts** show nothing, as behind Telegram Desktop's passcode:
`Music` and the viewer report nothing while the window's lock is set, and
the main window pokes the controls when the lock changes.

**When windows close.** A main window that made its own player closes it
with itself and removes it; the account's `Music`, which outlives its
windows (`Services.Music`), stays a source until the account stops
(`Music.Close`). A viewer is removed when its window destroys it. The
process closes the connection as it exits, and the bus drops the name.

## Checked live

On KDE Plasma 6.8 under Wayland, in a VM, the demo run through XWayland
(`env -u WAYLAND_DISPLAY messenger -demo -demo-quiet -demo-open music`),
2026-12-13:

- Playing a song put `org.mpris.MediaPlayer2.komarugram` on the bus;
  `busctl --user get-property` read its status, metadata (title, artist,
  length, track ID, the data URL), position, rate range 0.5–2 and volume.
- The Plasma media applet showed the song's title, performer and cover,
  its position and length; its Play button played it, and the bar's
  button followed. When the five-second song ended, the name left the bus.
- On a voice message: `Pause`, `Seek` (+2 s), `SetPosition`, writing
  `Rate` 1.5 and `Volume` 0.4, `Next` (to the video message after it),
  `Previous`, `Stop` (the name went away); `dbus-monitor` showed
  `PropertiesChanged` for each change and `Seeked` on each move and new
  track.
- A video in the viewer (with the client's own player chosen in the
  settings: in a VM the default is the external player) took the controls
  over from a voice message, which it paused; the applet showed its
  caption, sender and thumbnail; its Pause and a click on its seek bar
  (`SetPosition` to 20 s) worked; `Stop` closed the viewer, and the paused
  voice message was shown again.
- Shuffle and repeat (2026-12-13): the applet's buttons, greyed before,
  turned shuffle on and repeat to the queue, then to the track; the bar
  over the chats lit its buttons; the bar's shuffle button turned it off
  and the applet followed (`PropertiesChanged`); writing `LoopStatus`
  `None` with `busctl` turned repeat off. Writing `Shuffle` true while a
  voice message was shown changed nothing and was told back as false.
- Plasma's Play/Pause media shortcut (`qdbus6 org.kde.kglobalaccel
  /component/mediacontrol …invokeShortcut playpausemedia`, what the key
  does) played the paused voice message. A key press sent with
  `ydotool` 0.1.8 did not arrive: its key names were not recognised.

Not checked: GNOME and other desktops, `playerctl` (not installed), a
physical media key, `Next`/`Previous` of the viewer live (the demo's
gallery has one video; `TestMediaControlsViewerMoves` covers it), several
accounts at once, FreeBSD.
