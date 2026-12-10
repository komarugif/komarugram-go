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

Search, queue add/order, the heart and casting are visible affordances. The recording does not establish their full behavior. In particular, a filled heart appears alongside “Remove from Profile”. Verify its meaning before binding it to an account action.

## Desktop layout and interaction

Start with a resizable, single-column window. Keep the system/window frame and use its close action to return to the mini-player. Center and cap the square cover on wide windows. On short windows shrink the artwork first, then scroll the content pane. Reserve space for track info, timeline and transport in all three views.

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

The proposed scope is internally played music, including profile playlists. Keep voice and round-message playback and external-player handoff on their existing paths. Keep the mini-player title's jump-to-message or open-playlist action. Its Close button still stops playback. Closing the full window only detaches its view. If the track stops or changes to voice, close the music window. When advancing directly to another song, update the open window in place.

## Existing code and boundaries to change

| Area | Reuse | Work needed |
|---|---|---|
| Entry and windows | `internal/messenger/ui/audio_bar.go` handles bar input and layout. `icons.go` already defines `iconOpenInNew`. `viewer_window.go`, `Services.OpenWindow` and `appwindow.Spec` show how a child gets its frame, theme, lifecycle and account store. Demo and account hosts both supply a window opener. | Add a dedicated clickable before Close wherever the bar is drawn. Reserve a single opening/open window per owning account window, including while Build is pending. Raise an existing window asynchronously. Close it on owner teardown/logout, and release its subscriptions and GPU resources. |
| Audio and queue | `audio_player.go` owns decoding, sample position, seeking, pause, volume and fallback. `audio_bar.go` has previous/next, automatic advance and volume preferences. History uses a chat/thread list. Profile/shared music can supply a growing list with a retained queue after its dialog closes. | Expose a consistent playback snapshot and queue revision. Route commands back to the owner and notify both views. Today `around()` may call a page-owned list and `toggleIn` takes a `chatPage`. Never read the owner's widgets or call its handlers from the child goroutine. Copy or publish immutable queue data. Reject stale seek/selection commands after a track change. |
| Artwork and controls | `songCover` in `audio_player.go` tries local preview, thumbnail and embedded preview. `audioTitle`, `playTime`, `drawBar` and the volume slider supply existing behavior. `pkg/audiotag` can read cover/title/performer from a local file. | Extract reusable cover selection and seek behavior. Keep image operations, clickables, list position and animations local to each window. Decode artwork at bounded display size and reuse it across frames. Draw the animated played segment separately from seek hit testing. |
| Queue and menus | `shared_music.go` knows profile actions. `reorder.go` has drag handling. Telegram Desktop, AyuGram and materialgram have repeat-all traversal in `Telegram/SourceFiles/media/player/media_player_instance.cpp`. | Add search and reordering of the **playback queue**. Preserve source order until edited. Keep the current track stable while filtering or moving it. Add a shuffle history for Previous and repeat off/all/one for natural ends. Manual Next should still advance in repeat-one. Keep local queue edits independent of profile writes. |
| Speed and appearance | `pkg/audio/stretch.go` changes tempo while preserving pitch. The mini-player currently changes speed for voice/round and music of at least 20 minutes. Existing UI surfaces, menus, theme tokens and settings switches are available. | Give songs a separate speed setting, including short songs. Implement the pitch-changing path and verify duration/seek math before exposing that switch. Add cover-derived colors, settings, timed lyrics and the three-view layout. |

## Lyrics provider

LRC.RED publishes an interactive [API reference](https://lrc.red/api). A read-only probe on 2026-12-10 used a public song title and artist. The [search response](https://lrc.red/search.json?q=Daft%20Punk%20Around%20the%20World) contained multiple recordings, including live and mixed versions. Each hit included an ISRC, title, artist and duration in seconds. The API supports cursor pagination using the returned `next` as `after`.

For ISRC `GBDUW0700005`, the [metadata](https://lrc.red/s/GBDUW0700005.json), [LRC](https://lrc.red/s/GBDUW0700005.lrc) and [TTML](https://lrc.red/s/GBDUW0700005.ttml) endpoints all returned HTTP 200. Metadata reported line sync and supplied format URLs. LRC is available for timed tracks. TTML can carry finer timing when the source has it. The API asks clients to identify the app, project URL and contact email in User-Agent, and link back wherever its data is displayed. It rate-limits requests. Confirm the maintainer's contact before shipping. The public instructions establish attribution and identification requirements. Bulk redistribution rights and a numeric request quota were not verified.

1. Make Online Lyrics an explicit opt-in. Prefer local timed lyrics when available. `pkg/audiotag.Info` currently exposes duration, title, performer and cover. Embedded lyrics require tag-reader work. Request remote text when the lyrics view needs it. Send only artist/title for search. Match candidates locally using normalized artist/title, recording qualifiers and duration. For close alternatives let the user choose a version.
2. Resolve a recording from search, then fetch the advertised lyrics format. Use Go's standard HTTP client and a bounded parser. For LRC, handle multiple timestamps on a line, fractional seconds, offset, blank lines and malformed entries. Use the actual source position to select the line after seeks, speed changes and pauses. Use line-level highlighting first. Word/syllable fill requires corresponding timing from TTML.
3. Keep successful lookups and chosen versions in the account's existing protected cache, keyed by recording and format, with a bounded lifetime and size. Check the cache before any network call. Show a source link with cached and fresh lyrics. Offer distinct loading, no match, ambiguous match, offline and temporarily unavailable states. Cache misses briefly, respect Retry-After on 429, and cancel outdated lookups. A late reply for the previous song must never replace the current text.

## Delivery order and acceptance

Step 1 is implemented. The child window shows the playing track's artwork, title, performer and progress. Play/pause commands carry the displayed message key and use the owning player's lock, so they also work while the main window is minimized. The child owns its artwork resources and opens no audio output. Step 2 adds a draggable timeline with a time preview, previous/next, mute and volume, and six tempo presets. Space toggles playback, Left/Right seek five seconds, Up/Down change volume and M toggles mute. Escape dismisses the tempo choices first. Seeking preserves the pause state. Short songs keep their own tempo preference, while voice and long recordings retain their existing shared preference.

1. **Shared playback and window entry.** Introduce the owner-side command path, snapshot and window lifecycle. Wire the icon and a minimal now-playing view. From chat and profile music, open twice, pause in one window and resume in the other, close and reopen. Check that the decoder opens once, the clock stays continuous and logout closes the child. Exercise the mini-bar outside the source chat too.
2. **Now playing.** Build artwork, title/artist, timeline with a drag preview, volume, transport, speed presets and keyboard input. Verify loading, missing artwork or duration, paused seek and a track change during drag. Check short music and existing long-form/voice speed behavior independently.
3. **Queue.** Use the exact source of the playing track, add search, selection, local reorder, repeat and shuffle. Define Add as picking a playable item into this session's queue, with no profile mutation. Check a single song, deleted/unavailable rows, filtered selection, both ends of a queue, newly loaded rows and closing a source playlist while it plays. Verify shuffle visits each eligible track once per cycle and Previous retraces actual playback.
4. **Lyrics.** Start with a synthetic timed track in the demo, local parsing and line-following. Then connect opt-in LRC.RED lookup, matching, attribution and cache. Check offline replay, two recordings with the same title, instrumental/no result, a rate-limited response and switching tracks mid-request. Use deterministic HTTP fixtures for routine tests.
5. **Appearance, details and reference extras.** Add cover colors and transitions, then switchable rhythm background, particles and line-progress directions. Drive rhythm from bounded playback measurements and stop scheduling animation frames when paused or hidden. Populate Details only with known file/decoder metadata. Connect existing save/forward/profile actions where applicable. Animated covers need a separately evaluated provider. Chromecast needs a separate integration decision. Do not ship inert menu items.
6. **Visual and platform checks.** Extend the audio render harness and `cmd/render-all` to cover the entry icon and full window in artwork, queue, lyrics, empty/error and compact sizes, light and dark. Inspect the PNGs against the timecodes above. Run focused playback, queue, parser and lifecycle tests, the Windows build, vet and short tests per repository policy. Live-test in demo on Windows, including repeated open/close during playback. Verify Linux/macOS focus and window teardown on those systems. Compare paused/playing CPU, retained artwork memory and hidden-window redraws before and after effects.

The first reviewable milestone ends at step 2. It delivers the requested two-window interaction with working transport, independently of lyrics service availability. Steps 3–5 complete the queue, text and presentation seen in the reference.
