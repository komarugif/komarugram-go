# Music player window

Implementation plan, 2026-12-10. Open the full player from the mini-player with `icons.ActionOpenInNew`, immediately before Close. Both windows control the track already playing. Opening, raising or dismissing the full window must preserve the queue, playback position and pause state.

## What the recording shows

The reference is the maintainer's `exteragram_player.mp4` on the Desktop, 378 × 854, 115.77 seconds. Times below are positions in the recording. The clock under the cover belongs to the song and jumps when the user seeks. The recording starts inside the expanded player. The desktop entry point above comes from the requested interaction.

| Recording time | What to reproduce or investigate |
|---|---|
| 00:00–00:20 | “Your Playlist” and “Track 1 of 29” sit between a collapse chevron and an overflow button. A large rounded square cover takes most of the upper area. Title and artist sit below, with a heart on the right. The played part of the seek bar undulates, the remaining part is straight, and elapsed and total times sit at opposite ends. Shuffle and repeat flank previous, a larger central play/pause button, and next. Speed sits at bottom left, lyrics and queue at bottom right. |
| 00:21–00:25 | The speed menu shows a fine adjustment and presets 0.5, 1, 1.2, 1.5, 1.7 and 2×, plus a checked “Change Pitch”. The speed badge reflects the selection. |
| 00:27–00:34 | Queue replaces the large cover. Its header has search, add and ordering controls. Rows show a cover with a playback glyph, two text lines and a drag handle. A small cover joins the current track's title below the list. Selecting a distant row changes the current track and returns to a large cover. The header now shows track 21 of 29. |
| 00:39–00:50 | Scrubbing previews a time above the thumb and moves the elapsed time. The cover and accent follow the new song. |
| 00:51–01:05 | Player Settings opens over the player. Cover Colors (with a variants selector), Animated Covers, Rhythm Background and Particles are separate switches. The description names Apple Music for animated covers. Online Lyrics is a switch. Line Progress offers Off, Left to Right and Top to Bottom. Changing appearance can leave the artwork visible on a neutral background. |
| 01:06–01:11 | Queue is used again. The next selection, “BRIGHT”, has monochrome artwork. Changing the song updates artwork, metadata, counters and progress together. |
| 01:12–01:29 | Lyrics take the cover's place. The active line is bright, surrounding lines are muted and the list follows the song. The compact track row, seek bar and transport stay available. Settings can be opened from this view. |
| 01:30–01:45 | The user switches between cover and lyrics. The cover changes size and position during the transition. The selected footer button has a filled background. |
| 01:46–01:55 | Overflow includes Forward, Share, Save to Music, Chromecast, Remove from Profile, Details and Player Settings. Details shows format, bitrate, sample rate, file size, duration, name and path. In the final paused state the central button shows Play and the progress line is straight. |

## exteraGram source reference

Use the public exteraGram implementation at commit `b4d852f48f2734a0bee1a74a0939be621612262a` for behavior and the recording above for visual comparison. The exact build in the recording is unknown. With the new player style enabled, `PlayerLauncher` opens `MusicPlayerSheet` for music. Its six speed presets match the recording. [Launcher](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/PlayerLauncher.java#L32-L38) · [Speed presets](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/MusicPlayerSheet.java#L198)

| Control | Behavior in the pinned source |
|---|---|
| Queue handles, plus and arrows | Dragging reorders the account's own saved music and updates playback order. The plus button adds to that playlist. Dragging is disabled during search. The arrows reverse playback order. [Queue gestures](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/ui/PlayerQueueView.java#L284-L341) · [Header actions](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/MusicPlayerSheet.java#L458-L475) |
| Heart | The filled state means the current song is saved to the account's Telegram profile. Clicking toggles that membership. [Profile action](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/MusicPlayerSheet.java#L1447-L1471) |
| Synced lyrics | Clicking a timed line seeks to it. Word timings drive the fill when available. With line timestamps alone, the fill duration is capped using the next timestamp and the line's character count. The view supports horizontal and vertical fill. exteraGram's providers include LRCLIB. KomaruGram's planned provider is LRC.RED. [Tap to seek](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/ui/LyricsView.java#L404-L420) · [Line timing](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/ui/LyricsView.java#L463-L476) · [Fill modes](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/ui/LyricsView.java#L78-L80) · [Provider endpoints](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/lyrics/LyricsRepository.java#L65-L67) |
| Cover Colors | The counter shows how many of two independent switches are enabled. At 2/2, both the full player and the mini-player use colors from the cover. [Appearance settings](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/ui/PlayerSettingsSheet.java#L280-L291) |

**Where a drag is saved in KomaruGram.** When playback starts from your own profile's saved music, dragging a profile song past another profile song in the player saves their order to Telegram through the same `MoveMusic` path as the profile page. This also works after the profile closes. Chat and other users' playlists use a session-local order. In an own-profile queue, the plus button saves the selected chat song to the top of your Telegram profile playlist. In other queues it adds the song only to the current session. [Local queue](../internal/messenger/ui/music_queue.go) · [Profile drag](../internal/messenger/ui/shared_music.go) · [Telegram request](../internal/messenger/tgstore/saved_music.go)

## Desktop layout and interaction

The player opens at 420 × 760 dp. Its centered column grows to 960 pixels wide. The square cover fits the available width and height. On short windows the artwork shrinks first, then the content scrolls. Overflow and Details follow the top-right button and the speed menu stays above the speed button, even during a resize. When either window dimension exceeds the opening size, **Compact view** in the overflow menu restores that size in the same window. Closing the window returns to the mini-player.

Compact view was verified on Windows and KDE Plasma Wayland after a manual resize and maximization. On Wayland, Gio [refreshes the drawing surface](https://github.com/komarugif/gio/commit/f0fd55ffd88da37e5ef1d075b9219380146af97d) when the submitted frame size changes and [tracks the mode confirmed by the compositor](https://github.com/komarugif/gio/commit/5dea803324e39a14eaf5d24d3156c9f54967854c). When retesting with the KDE title bar, check that the compact window has its normal borders and shadow and that the player fills the entire client area.

```text
                  Playlist name                     ⋮
                  Track i of n

         [ square artwork / queue / lyrics ]

 [small cover*]  Track title                  [heart]
                 Performer
 elapsed   ~~~~~~~~~~~~~|─────────────────      total
 shuffle       prev    play/pause    next      repeat
 speed        volume / mute             lyrics  queue
 * in queue and lyrics views
```

Click the active view button again to return to artwork. Keep keyboard focus visible, give icon buttons localized accessible names, support Space for play/pause outside text inputs, arrow keys on the timeline, and Escape to dismiss the top menu first. Provide a themed placeholder when artwork is missing. Keep text readable over accent colors in both themes. During loading show the known metadata and disable seek until duration and source are ready.

The proposed scope is internally played music, including profile playlists. Keep voice and round-message playback and external-player handoff on their existing paths. Keep the mini-player title's jump-to-message or open-playlist action. Its Close button still stops playback. Closing the full window only detaches its view, while a main window of the account is open. The player belongs to the account's session (`Music`, `music_owner.go`), not to its main window: closing that window to the tray leaves playback, the queue and the music window going on. Without a main window, the window's collapse button and its Forward and Save As open the main window, which forwards or saves on its first frame; closing the music window from its frame stops playback, as Telegram Desktop's `Instance::stopAndClose` does when its player is closed. A lock closes the music window and leaves playback. Without the tray, closing the main window stops the account, and its playback with it. If the track stops or changes to voice, close the music window. When advancing directly to another song, update the open window in place.

## Existing code and boundaries to change

| Area | Reuse | Work needed |
|---|---|---|
| Entry and windows | `internal/messenger/ui/audio_bar.go` handles bar input and layout. `icons.go` already defines `iconOpenInNew`. `viewer_window.go`, `Services.OpenWindow` and `appwindow.Spec` show how a child gets its frame, theme, lifecycle and account store. Demo and account hosts both supply a window opener. | Add a dedicated clickable before Close wherever the bar is drawn. Reserve a single opening/open window per account (`Music`), including while Build is pending. Raise an existing window asynchronously. Close it when the account stops or locks, not when its main window closes, and release its subscriptions and GPU resources. |
| Audio and queue | `audio_player.go` owns decoding, sample position, seeking, pause, volume and fallback. `audio_bar.go` has previous/next, automatic advance and volume preferences. History uses a chat/thread list. Profile/shared music can supply a growing list with a retained queue after its dialog closes. | Expose a consistent playback snapshot and queue revision. Route commands back to the owner and notify both views. Today `around()` may call a page-owned list and `toggleIn` takes a `chatPage`. Never read the owner's widgets or call its handlers from the child goroutine. Copy or publish immutable queue data. Reject stale seek/selection commands after a track change. |
| Artwork and controls | `songCover` in `audio_player.go` tries local preview, thumbnail and embedded preview. `audioTitle`, `playTime`, `drawBar` and the volume slider supply existing behavior. `pkg/audiotag` can read cover/title/performer from a local file. | Extract reusable cover selection and seek behavior. Keep image operations, clickables, list position and animations local to each window. Decode artwork at bounded display size and reuse it across frames. Draw the animated played segment separately from seek hit testing. |
| Queue and menus | `shared_music.go` knows profile actions. `reorder.go` has drag handling. Telegram Desktop, AyuGram and materialgram have repeat-all traversal in `Telegram/SourceFiles/media/player/media_player_instance.cpp`. | Add search and reordering of the **playback queue**. Preserve source order until edited. Keep the current track stable while filtering or moving it. Add a shuffle history for Previous and repeat off/all/one for natural ends. Manual Next should still advance in repeat-one. Persist reorders of the account's own saved songs when their profile playlist is the queue source. |
| Speed and appearance | `pkg/audio/stretch.go` changes tempo while preserving pitch. The mini-player currently changes speed for voice/round and music of at least 20 minutes. Existing UI surfaces, menus, theme tokens and settings switches are available. | Give songs a separate speed setting, including short songs. Implement the pitch-changing path and verify duration/seek math before exposing that switch. Add cover-derived colors, settings, timed lyrics and the three-view layout. |

The desktop's media controls show this player and control it on Linux: see [MPRIS](MPRIS.md).

## Transitions between tracks

The player's settings sheet has four sliders under its switches, from off
to 10 seconds in half seconds: a fade and an overlap for the queue going
on by itself, and a fade and an overlap for a track skipped or picked while
another plays. They are kept in `MusicAppearance` (`FadeMs`, `OverlapMs`,
`ManualFadeMs`, `ManualOverlapMs`) and given to the player by the main
window and by the music window itself, which may be open without one
(`audioPlayer.setTransitions`).

- **The queue goes on.** A track fades out over the fade before its end; the
  next starts the overlap before that end (`overlapDue`, on the watch's
  tick), or at the end with no overlap, and fades in over the fade. The one
  before plays on to its end as a fading track, freed once it ended. No
  overlap for a track repeated, the last of its queue, or one shorter than
  twice the overlap. A track played anew does not fade in.
- **The user moves on.** The same, with the moment of the skip for a start:
  the track left ends as if its end came max(fade, overlap) from it, fading
  out over the fade before that end, and the next starts the overlap before
  that end, after silence of max(0, fade - overlap), fading in over the
  fade. A fade alone fades one out and then the other in; both equal are a
  crossfade; a longer overlap leaves the one before playing under the next
  until it fades; none is a cut. Pausing or moving the next track drops the
  silence left.
- **Voice and video messages** are speech and never fade. Music still fading
  out stops when one starts, and when what plays is paused or stopped.

The gains are worked out on the samples as the output reads them, by where
they are in the track (`audio_fade.go`, `audioFade.shape`), on a curve of
equal power: they keep to the track through a seek, a change of speed and
the output's buffering.

The overlap is what an early commit of this branch removed as a bug: a new
track opened while the old one still played in Oto's mixer. The two now
overlap only when the settings ask, each with its fade.

## Lyrics provider

LRC.RED publishes an interactive [API reference](https://lrc.red/api). A read-only probe on 2026-12-10 used a public song title and artist. The [search response](https://lrc.red/search.json?q=Daft%20Punk%20Around%20the%20World) contained multiple recordings, including live and mixed versions. Each hit included an ISRC, title, artist and duration in seconds. The API supports cursor pagination using the returned `next` as `after`.

For ISRC `GBDUW0700005`, the [metadata](https://lrc.red/s/GBDUW0700005.json), [LRC](https://lrc.red/s/GBDUW0700005.lrc) and [TTML](https://lrc.red/s/GBDUW0700005.ttml) endpoints all returned HTTP 200. Metadata reported line sync and supplied format URLs. LRC is available for timed tracks. TTML can carry finer timing when the source has it. The API asks clients to identify the app, project URL and contact email in User-Agent, and link back wherever its data is displayed. It rate-limits requests. The client sends `komarugram-go/0.1 (https://github.com/komarugif/komarugram-go; komarugif@gmail.com)` on its LRC.RED requests. The public instructions establish attribution and identification requirements. Bulk redistribution rights and a numeric request quota were not verified.

1. Make Online Lyrics an explicit opt-in. Prefer local timed lyrics when available. Embedded lyrics use the tag readers in `pkg/audiotag`. Request remote text when the lyrics view needs it. Send only artist/title for search. Match candidates locally using normalized artist/title, recording qualifiers and duration. For close alternatives let the user choose a version.
2. Resolve a recording from search, then fetch the advertised lyrics format. Use Go's standard HTTP client and a bounded parser. For LRC, handle multiple timestamps on a line, fractional seconds, offset, blank lines and malformed entries. Use the actual source position to select the line after seeks, speed changes and pauses. Use line-level highlighting first. Word/syllable fill requires corresponding timing from TTML.
3. Keep successful lookups and chosen versions in the account's existing protected cache, keyed by recording and format, with a bounded lifetime and size. Check the cache before any network call. Show a source link with cached and fresh lyrics. Offer distinct loading, no match, ambiguous match, offline and temporarily unavailable states. Cache misses briefly, respect Retry-After on 429, and cancel outdated lookups. A late reply for the previous song must never replace the current text.

exteraGram uses a common HTTP helper with an app/version User-Agent and the project URL. It adds a Referer for NetEase and QQ and a bearer token on Deezer's authenticated request. When LRCLIB is enabled it is tried first. Other enabled sources can be queried concurrently to find better timing. TTML requests override the JSON Accept header. [Provider selection](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/lyrics/LyricsRepository.java#L266-L303) LRC.RED is the online provider in this client. [Common request builder](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/lyrics/LyricsRepository.java#L660-L666) · [Provider requests](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/lyrics/LyricsSources.java#L188-L210)

## Delivery order and acceptance

Step 1 is implemented. The child window shows the playing track's artwork, title, performer and progress. Play/pause commands carry the displayed message key and use the owning player's lock, so they also work while the main window is minimized. The child owns its artwork resources and opens no audio output. Step 2 adds a draggable timeline with a time preview, previous/next, mute and volume, and six tempo presets. Space toggles playback, Left/Right seek five seconds, Up/Down change volume and M toggles mute. Escape dismisses the tempo choices first. Seeking preserves the pause state. Short songs keep their own tempo preference, while voice and long recordings retain their existing shared preference.

Step 3 gives the playback session its own queue. Open it beside the speed button, filter by title or performer, select a song to play it, or drag its handle to reorder. The plus button opens a chat picker and the selected chat's shared music, with pagination. Adding a song leaves the current song playing. Queue edits survive closing the player window. Own-profile reorders follow the persistence rule above. Both windows and automatic track changes follow this order. Shuffle draws from the remaining songs in a cycle and Previous retraces playback. Repeat cycles through off, queue and track. Manual Next advances in repeat-track mode. The lifted row follows the pointer while its neighbors slide, then settles into the drop position. The music-queue render saves the list in both themes and a four-frame drag sequence.

Step 4 adds the lyrics button beside Queue. The demo song carries original timed lyrics. The window reads ID3 lyrics, Vorbis comments and iTunes lyrics tags, then checks the account cache before an optional online lookup. A unique artist/title match within three seconds of the decoded duration is selected automatically. Other matches are offered with artist, album and duration. Timed lines follow the source clock and can be clicked to seek. Cached selections include the recording link and remain available offline for 30 days, subject to eviction (128 slots, 128 KiB per text). Empty searches are kept for 30 minutes. Use the `music-lyrics` render for this view.

Step 5 brings the expanded player closer to the recording. The desktop volume control stays in the footer. The chevron detaches the window. The header counts tracks in playback order, and the queue's reverse button reverses traversal without rewriting the profile. Drag the cover horizontally to skip. The heart and profile menu item use the account's saved music. Forward opens the owner's recipient picker and Save As uses the existing desktop file dialog. Details omits unavailable metadata and labels the bitrate derived from size and duration as an average.

The player settings keep cover colors, background motion, particles and timed line fill independent. Opening the queue or lyrics fades the particles with the cover. The player pauses automatic following for three seconds after a manual scroll. The active line is anchored by its measured height. A new line arriving during a transition starts at its current screen position, including the partly scrolled row above it.

### Rhythm and particles

The decoder pump works ahead of the sound device. While the expanded player needs motion, its audio source measures the power in both channels after tempo adjustment in 10 ms windows. The bands cover bass below roughly 150 Hz, the body up to 2 kHz and treble above 5 kHz. A rise above the recent level triggers a bass impulse or a short treble sparkle. The window consumes these events once, by playback position. The ring holds 256 timestamped measurements and no PCM. Seeking clears it. Pausing, suspending or closing the window detaches the meter.

Four soft lights orbit behind the artwork. Eighty particles start along the rounded cover edge, drift outwards and fade. A bass attack changes their velocities. High frequencies briefly enlarge and brighten individual sparks. The desktop uses a filter bank with adaptive thresholds. It does not infer BPM, bar boundaries or musical phrases. See exteraGram's [audio analysis](https://github.com/exteraSquad/exteraGram/tree/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/rhythm) and [background](https://github.com/exteraSquad/exteraGram/blob/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player/ui/RhythmBackground.java).

### Motion checks

Compare the five-frame strips from `go run ./cmd/render-all -only music` with the recording at 00:27, 01:12, 01:31 and 01:53. The clock advances by 0, 55, 55, 70 and 350 ms. The strips cover the queue, timed lyrics, pausing and a skip. The two `music-motion-rhythm` strips advance the silent output using the demo song's decoded samples. Each frame in a strip is 100 ms apart. The other strips keep the playback clock still between seeks. Use `-only audio` for the mini-player entry, missing art and loading.

The visual references below are from [exteraGram at b4d852f](https://github.com/exteraSquad/exteraGram/tree/b4d852f48f2734a0bee1a74a0939be621612262a/TMessagesProj/src/main/java/com/exteragram/messenger/player). The Gio implementation uses the app's motion preferences, its own geometry and vector paths.

| Reference | Desktop behavior |
|---|---|
| `MusicPlayerSheet`, `Material3Tokens`, `PlayerCoverView` | Spring motion between the stage and the 50 dp thumbnail, separate panel fades, 94% paused artwork, adjacent slide or distant crossfade, 450 ms tint transition. A drag of 30% or a flick over 600 dp/s skips. |
| `PlayerControlsView`, `ExpressiveStateDrawable` | The central button changes from 96 × 72 dp to a circle. Pressing a transport button borrows width from its neighbors. The playback glyph turns and changes shape. Active modes get a dot or a filled segment. |
| `WavySeekBar` | A 40 dp wave travels at 24 dp/s at normal tempo. A pause flattens it. The handle narrows during a scrub, the time badge fades and larger position jumps settle smoothly. |
| `LyricsView`, `PlayerQueueCell`, `PlayerQueueView` | The highlighted line grows from 95% over 350 ms. Rows slide during reorder and reversal. The current row's cover changes shape. |
| `RhythmBackground`, `PlayerSettingsSheet` | Bass drives the pulse and particle motion, midrange drives the drift of the lights and treble triggers flashes. Android's live canvas, system overlays and Lottie assets are not reproduced. |

Animated cover retrieval, Chromecast and pitch-changing playback remain separate decisions. The speed slider changes tempo with pitch preserved. The file path is absent for streams and protected cache entries.

1. **Shared playback and window entry.** Introduce the owner-side command path, snapshot and window lifecycle. Wire the icon and a minimal now-playing view. From chat and profile music, open twice, pause in one window and resume in the other, close and reopen. Check that the decoder opens once, the clock stays continuous and logout closes the child. Exercise the mini-bar outside the source chat too.
2. **Now playing.** Build artwork, title/artist, timeline with a drag preview, volume, transport, speed presets and keyboard input. Verify loading, missing artwork or duration, paused seek and a track change during drag. Check short music and existing long-form/voice speed behavior independently.
3. **Queue.** Use the exact source of the playing track, add search, selection, local reorder, repeat and shuffle. Use the source-specific Add behavior described above. Check a single song, deleted/unavailable rows, filtered selection, both ends of a queue, newly loaded rows and closing a source playlist while it plays. Verify shuffle visits each eligible track once per cycle and Previous retraces actual playback.
4. **Lyrics.** Start with a synthetic timed track in the demo, local parsing and line-following. Then connect opt-in LRC.RED lookup, matching, attribution and cache. Check offline replay, two recordings with the same title, instrumental/no result, a rate-limited response and switching tracks mid-request. Use deterministic HTTP fixtures for routine tests.
5. **Appearance, details and reference extras.** Add cover colors and transitions, then switchable rhythm background, particles and line-progress directions. Drive rhythm from bounded playback measurements and stop scheduling animation frames when paused or hidden. Populate Details only with known file/decoder metadata. Connect existing save/forward/profile actions where applicable. Animated covers need a separately evaluated provider. Chromecast needs a separate integration decision. Do not ship inert menu items.
6. **Visual and platform checks.** Extend the audio render harness and `cmd/render-all` to cover the entry icon and full window in artwork, queue, lyrics, empty/error and compact sizes, light and dark. Inspect the PNGs against the timecodes above. Run focused playback, queue, parser and lifecycle tests, the Windows build, vet and short tests per repository policy. Live-test in demo on Windows, including repeated open/close during playback. Verify Linux/macOS focus and window teardown on those systems. Compare paused/playing CPU, retained artwork memory and hidden-window redraws before and after effects.

The first reviewable milestone ends at step 2. It delivers the requested two-window interaction with working transport, independently of lyrics service availability. Steps 3–5 complete the queue, text and presentation seen in the reference.
