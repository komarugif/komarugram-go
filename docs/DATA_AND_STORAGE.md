# Data and Storage: plan

Status: plan, revised 2026-12-20 against the code and the references. Phase
0 (inventory and measurements) is done; the media store
([MEDIA_STORE.md](MEDIA_STORE.md)) has since built part of what phases 1
and 3 asked for: large media in sealed files, last use counted on reads,
the database compacted in place. Storage Usage now offers local cleanup
by category, by chat and by individual media object, and removes media not
used for long on its own. Network Usage is also available.
Follow the porting rules in [TECH_DEBT.md](TECH_DEBT.md) and the component
rules in [UI_COMPONENTS.md](UI_COMPONENTS.md).

What changed in this revision:

- **Decided with the maintainer (2026-12-20): the section follows
  Telegram for Android**, with all its detail and statistics: Android's
  categories, chats by size with a chat's breakdown, retention by chat
  type with exceptions, the maximum cache size. Telegram Desktop's own
  Local storage section (since June 2026) is simpler (six categories, no
  chats); it is read for what a desktop does differently (hover, tooltips)
  and for texts whose `lng_…` keys match.
- The inventory, the budget, the access times and the compaction are
  updated to the media store; `STORAGE_PNG_DIR` is taken, so the renders
  get another name.

## Outcome and scope

Add **Settings → Data and Storage → Storage Usage**, as Android's. Its
first release answers:

1. How much space does KomaruGram's local data take on the volumes it is
   kept on, against their capacity and free space?
2. Which categories of media take it?
3. Which chats take it, and what does a chat hold?

Then: clearing by category and by chat; individual files (Media, Files,
Music); retention by chat type with exceptions and the maximum cache
size; network usage and automatic downloads, the rest of Android's Data
and Storage.

Storage statistics work offline. Opening the section fetches no history,
enumerates no server media, downloads no thumbnails and makes no
connection to Telegram.

Show only rows backed by working features: no dead rows for calls,
roaming, gallery saving or cloud drafts.

## References

Android first (the design to port), Telegram Desktop second (desktop
behavior, texts).

### Telegram Desktop

`Telegram/SourceFiles/settings/sections/settings_local_storage.cpp`,
checked on `dev` at
[`807b2f7258`](https://github.com/telegramdesktop/tdesktop/commit/807b2f7258)
(2026-12-16, "Apply a changed media cache limit without a restart"). The
local `tdesktop/` clone is older than this: fetch the file anew, or pull
a new clone, before porting. Opened from Settings → Advanced → "Manage
local storage" (`lng_settings_manage_local_storage`), from the log-out box
and from a deep link (`core/deep_links/deep_links_settings.cpp`).

- A segmented **ring** of six parts by cache tag: images, stickers, voice
  messages, video messages, GIFs, and other media (the big-file cache).
  Segments under 2 % are widened to stay visible; hovering one shows a
  tooltip with its count, size and percentage; selecting one highlights
  it. A burst of particles when clearing ends.
- A **device bar**: Telegram's cache, other data, free, total
  (`lng_local_storage_device_*`, "Telegram uses {percent} of your device
  storage").
- **Category rows** with a checkbox each and one button, "Clear all" or
  "Clear selected"; while clearing, "Please keep this window open…", at
  least 1.2 s; a toast "{size} freed on your device!".
- **Limits** ("Manage limits"), three sliders: total size limit (200–900
  MB by 100, then 1–10 GB), media cache limit (100–900 MB, then 1–9 GB)
  and "Clear files older than" (1–3 weeks, 1–12 months, never), with the
  note "If your cache size exceeds this limit, the oldest unused media
  will be removed from the device." Changed limits apply without a
  restart since 807b2f7258.
- No chats, no per-chat breakdown, no retention by chat type, no file
  browser.

What to take from it: the device bar's four values and its sentence, the
hover tooltip of a segment (count, size, percentage), the toast of what
was freed, and its `lng_local_storage_*` keys where a text means the same
as Android's (none is mapped in `localization/telegram_keys.strings` yet).

### Telegram for Android

Checked against
[`4a0740dc2a`](https://github.com/DrKLO/Telegram/commit/4a0740dc2a41e53bbb563eee9dafdcf3999bb8d7)
(2026-12-08). Since the revision the first plan read (`f2908b1`,
2026-09-30), the storage screens changed only in their look (a glass
action bar, tabs pinned under it, colors bound to the theme); Data
Settings lost its quick-replies row; `FilePathDatabase` caches directory
listings. `CacheByChatsController` and `AutoDeleteMediaTask` did not
change. Paths are under `TMessagesProj/src/main/java/org/telegram/`.
Android was read from source, not run.

| Android source | Behavior to carry over | KomaruGram adaptation |
|---|---|---|
| `ui/DataSettingsActivity.java` | Storage, network usage, automatic downloads; streaming, calls, proxy, cloud-draft settings | Storage first; network usage and downloads later; the rest have their own prerequisites |
| `ui/CacheControlActivity.java` | Category totals, selected-byte cleanup, chat sizes, retention, maximum cache size | The tdesktop page plus Android's chat list and retention |
| `ui/CachedMediaLayout.java`, `ui/Storage/CacheModel.java` | Chats by size; Media, Files and Music tabs (Stories and Voice still commented out); selection | Chats first, then files; virtualized local lists |
| `ui/DialogCacheBottomSheet.java` | A chat's breakdown and cleanup | A detail page or `modal`, keeping selection and scroll |
| `ui/KeepMediaPopupView.java`, `ui/CacheChatsExceptionsFragment.java` | Retention by chat type, per-chat exceptions | Local policy editor, per account |
| `messenger/CacheByChatsController.java` | Attributing files to chats; resolving retention | A reference table, not paths |
| `messenger/AutoDeleteMediaTask.java` | Age cleanup and size enforcement | The same engine as manual cleanup |
| `ui/DataUsage2Activity.java`, `messenger/StatsController.java`, `ui/DataAutoDownloadActivity.java`, `messenger/DownloadController.java` | Traffic counters, download presets | Phases 6–7 |

The Storage Usage page of Android, top to bottom (`updateRows`):

1. A bar of the device (`StorageUsageView`): Telegram's share of the
   device's storage.
2. The chart (`CacheChart`): a ring of the categories with the total in
   its middle, the selected amount when some are selected.
3. The categories, each with color, name, size and checkbox, sorted by
   size: Photos, Videos, Files, Music, Voice messages and audio, Stories,
   Stickers, Profile photos, Miscellaneous, Logs; empty ones are hidden.
   Past five, the four largest stay and the rest fold into an expandable
   "Other" with their sum.
4. "Clear cache" with the selected size, and a note that media stay in
   the cloud.
5. "Auto-delete cached media": private chats, groups, channels, stories,
   each a choice of a day, two days (stories), a week, a month or never,
   with its exceptions (`KeepMediaPopupView`,
   `CacheChatsExceptionsFragment`). Android's defaults: never for private
   chats, a month for groups, a week for channels, two days for stories.
6. "Maximum cache size": 2, 5, 16 or 32 GB (of 1000 MiB) or no limit,
   offered by the device's capacity; the default is no limit. It bounds
   the media directories only (`ImageLoader.createMediaPaths`: images,
   audio, video, documents and the cache of thumbnails and stickers), not
   the database of messages. `AutoDeleteMediaTask` sums them and deletes
   files by last use until under the limit, skipping files of a chat whose
   exception is "never" and files never used. The rule of a type does not
   spare them: `lookupFiles` sets `keepMedia` from the exceptions alone.
7. Tabs Chats, Media, Files, Music (Stories and Voice exist but are
   commented out), each shown only when not empty; Chats lists dialogs by
   cached size, and one opens its breakdown (`DialogCacheBottomSheet`)
   with the same categories and its own clear button.

The overflow menu also clears or resets the local database
(`LocalDatabaseClearText`); here messages are cleared apart from the cache's
media (see "Clearing messages").

These describe Android; its defaults do not change KomaruGram's without
the maintainer.

## What exists

| Area | Today | What the plan needs |
|---|---|---|
| Settings | `ui/settings.go`: sections Appearance, Privacy, Power, Premium, Integrations, Devices, Chats, Notifications, Proxy, About, Menus, Shortcuts, Visibility (incl. what the cache keeps: deleted messages and edits), Folders, Graphics. No storage section, no cache clearing anywhere | A Storage section, with its own view and controller |
| Small media | Table `media(key, data, used)` in `history.db.*`: thumbnails, previews, avatars, stickers up to 64 KiB (`smallMedia`); budget 64 MiB (`mediaBudget`), size kept in memory | A kind per row |
| Large media | Sealed files in `<cache>/komarugram-go/media/<account>/`, named by HMAC of the media id, 8 MiB segments of 128 KiB chunks; index `media_files(name, id, size, chunks, used)` with a bitmap of the chunks present; budget what the small media leave of the maximum; bytes present summed in memory | A kind per row; the payload is already known exactly from the bitmaps |
| Budget | The maximum the user chose, 512 MiB an account at first: 64 MiB of it for small media in the database (`mediaBudget`), the rest for files. Past either, the media used longest ago are deleted (not moved) down to 7/8 of it; files open (`refs`) are never evicted. Messages, edits and the search index have no limit: they are the archive | Two limits: see "Limits" |
| Last use | Updated on reads: small media at most once an hour (`mediaTouch`), files once a minute, the index saved when changed | Enough for LRU and for retention by age; listing statistics must not touch it |
| Streaming | Into the medium's file (`tgstore/stream.go`); the old `range` rows were removed by the migration | — |
| Attribution | None. Neither table says which chat, message or kind a medium belongs to; a media id is reached from several messages | Kinds (phase 1), then a reference table (phase 3) |
| Downloads | Plain files in `<Downloads>/komarugram/`, records in `downloads` (chat, message, topic, kind, thumbnail, tags of chunks); the Downloads section (`ui/downloads_page.go`); a downloaded file stands in for a medium the cache dropped | Never touched by cache cleanup; may be shown beside it |
| Compaction | Done: past 32 MiB free (`compactFree`), one `VACUUM` to `auto_vacuum=INCREMENTAL`, then `incremental_vacuum`; the window shows a screen meanwhile and a toast after (`historycache/compact.go`, `ui/compaction.go`) | Called after a cleanup that freed rows |
| Pending sends | `outbox`, `outbox_files`, `local_media` in the database | Never cleared |
| Runtime caches | Decoded frames, images, audio and GPU resources | Invalidated after cleanup; never shown as disk |
| Diagnostics | RPC statistics (`docs/PROFILING.md`) count TL payload only | Not a measure of network usage |

## Screen

### Data and Storage

Data and Storage opens a page with Storage Usage, Network Usage and, in a
card of its own, Automatic media download (see "Automatic downloads").
Back from either returns to this page. The storage total comes from the
last scan. Opening the parent or Network Usage starts no scan.

### Network Usage

The first tab shows the current account. All accounts adds the other
registered accounts, even those offline, and a single shared period for
sign-in and application resources. The shared amount is included in the
total. When the periods differ, the page shows the earliest start and
explains the difference. Reset requires confirmation and affects only
the selected scope. Resetting all accounts includes shared traffic.

Each account directory holds its own `network.json`. The shared file
lives beside settings.json. These private files contain only the start
time and byte counters. One writer checkpoints changes every 15 seconds,
on reset and at shutdown. The client in a terminal counts for the same
files: each adds what it counted since the last time, under a lock, and
takes what the other did, a reset too (`traffic.Meter.Share`). Removing an account drops its counters.
A reset never reads or clears media.

The unit is application payload. gotd v0.180.0 passes its WireTracer
to main, media, other DC and CDN connections. No dcpool, RPC or cache
counter is added. Incoming message bodies count after decryption,
outgoing attempts before encryption, including retries. Container
headers and protocol messages count as service. Recognizable file and
CDN constructors, including results inside rpc_result, count separately.
Opaque compressed bodies remain in the general Telegram category.
The tracer retains no message data.

Direct HTTP downloads count response bytes read by the application
(after automatic decompression), including partial reads. Picker media
and lyrics belong to the requesting account. External players, browsers,
network framing and transport overhead are outside this measure.
No connection-cost split is inferred.

### Automatic downloads

An automatic download is one nobody asked for: of the media the history, the
feed or the shared media show, as they come to the screen. Which start is said
by type of chats (private, groups with supergroups, channels), as in Telegram
Desktop's "Automatic media download", for every account:

| Kind | By default | Where it is refused |
|---|---|---|
| Photos | On | The tile keeps the blurred preview, with a mark to load it and its size |
| GIFs read whole (64 MiB at most) | On | The same, over the still |
| Videos, and larger GIFs, up to the size chosen (10 MB) | Off | As before: the video streams when played |
| Files up to the same size | Off | As before: the file downloads when opened |

The defaults are what the client did before there was a choice. Android's (15
MB of videos and 3 MB of files over Wi-Fi) would go through a cache of 512 MB
quickly. Thumbnails, stickers and emoji are not under the settings; music and
voice messages come as they are played. Autoplay is apart: it says what plays
of what is there.

The gate is in the store, between the cache and the network. `chatmedia` marks
the request (`model.AutomaticDownload`) of media its view shows unasked
(`Manager.SetAutomatic`); `tgstore.MediaProgress` answers from the cache or the
user's downloads, and else, against the policy, with `model.ErrNotAutomatic`,
asking Telegram nothing. The tile then waits as a cancelled one does, and a
click (`Manager.Retry`) asks without the mark, for every size of that photo.
Changing the settings asks again (`AutoRevision`).

Videos and files are fetched by the store itself (`tgstore/autodownload.go`),
through `MediaStream`, so that the parts played already are not asked for
again: two at once, shared by the account's windows. One waiting for its turn
is dropped two seconds after it was last on the screen; one started goes on.
Not fetched: what the cache or the user's downloads have, what was sent from
here, what is larger than half the maximum of the cache, anything on a full
disk. Its progress shows as a download's does (`downloadMark`, the file's row),
and is cancelled the same way, for as long as the client runs. What the user
or the limit removed from the cache does not come back by itself either, until
the client starts again.

Exceptions for single chats, which Telegram Desktop has, are not made.

### Storage Usage

Android's page, in its order, drawn with KomaruGram's components (`card`,
`settingsItem`, `surface`, `tabRow`, `modal`, `loadingIndicator`,
`toast`):

1. **Scope:** the current account by default; All Accounts as a choice.
   The device bar always counts all of KomaruGram's data; the chart, the
   categories and the chats count the chosen scope. Shared data (emoji
   packs, WASM modules) counts once, apart.
2. **Device bar:** KomaruGram's data, other data, free, total (tdesktop's
   four values; Android shows only the share). The configuration and the
   cache directories may lie on different volumes (on Windows, roaming
   `%AppData%` and local `%LocalAppData%`; the media files are in the
   cache): one bar a volume, never bytes of two volumes over one volume's
   capacity.
3. **Chart:** a ring of the categories, the total in its middle, the
   selected amount when some are selected; hovering a segment shows its
   count, size and percentage.
4. **Categories:** sorted by size, empty ones hidden, the four largest
   shown and the rest under an expandable row, as Android's Other; each with
   color, name, size, percentage and checkbox, usable by keyboard and
   without telling colors apart. A category keeps its color when the
   order changes.
5. **Clear cache** with the selected size; confirmation names the account
   and the categories and says the media download again when opened.
   Progress, then a toast with what was freed, payload and file shrink
   apart; statistics refreshed from the results, not from the estimate.
6. **Auto-delete cached media:** private chats, groups, channels, stories,
   each with its age and exceptions, and **Maximum cache size**, as
   Android (see "Limits" and "Retention"). Each is a row that opens a dialog;
   a chat's page has its own. No age removal and 512 MiB, until the user
   changes them.
7. **Tabs** Chats, Media, Files, Music, each shown when not empty. Chats:
   avatar, name, cached size, multi-selection, a local title filter, a
   stable order for equal sizes; a forum's topics count in their chat; an
   account's label in All Accounts. Opening a chat shows its categories,
   its files and its own clear button. Media, Files and Music list the
   cached files themselves (phase 4).

Wide windows can put a chat's breakdown beside the list; narrow ones
navigate.

States: first scan, refresh with the values before, empty cache, nothing
selected, kinds unknown for old rows, locked account, unknown capacity,
partial failure, clearing, cancellation, downloads running meanwhile.
Unknown or locked values are never shown as zero. Browsing never downloads
a missing preview. Respect reduced motion (tdesktop's particles),
privacy mode, both themes, focus order and Escape.

## Accounting

Three quantities, kept apart:

- **Cached payload:** bytes of media stored: `sum(length(data))` of
  `media` (cheap: `length()` of a BLOB does not read it) plus the bytes
  present in the files' bitmaps, which the cache already keeps in memory.
  A video streamed in part counts the chunks it has.
- **Physical footprint:** `history.db.*` with its journal, the media
  directory and the other owned roots, by volume. Allocated size where
  the system gives it, file length marked as an estimate otherwise: a
  segment file is sparse on ext4 and similar, but made whole on file
  systems without sparse files (BFS; NTFS unless marked sparse), and each
  128 KiB chunk carries 16 bytes of tag.
- **Reclaimed:** after a cleanup, payload removed and file shrink apart.
  Deleting files gives space back at once; deleting small media leaves
  free pages, which `incremental_vacuum` returns.

Media in the database are part of the database's size: never add the two.
Database pages, FTS and free pages are not attributed to chats; show
"history and search" and "reusable space" as technical detail.

A medium can be referenced from several messages and chats. A chat's
total counts each medium once within it; chat totals may overlap, and the
UI says so. Global totals and multi-chat cleanup use the union. Clearing
one chat keeps media still referenced by chats not selected, and shows
that amount; clearing by kind removes a medium for all its chats.

What an object is comes from the messages of the history that have it, then
from what was drawn of it for a message the history lacks (search, another
chat's hit), then from what its renditions were saved as (`storedObject.tell`).
A document's own picture, the poster of a video, is asked for as a photo and
tells nothing of the document (`model.KindOf`): until 2026-12-21 it made the
whole video a photo. A photo of Telegram's nothing else tells of, a link
preview's too, is a photo.

Rows of before the kinds that no message explains count under Miscellaneous,
not under a category of their own, until the medium is drawn again; nothing is
fetched to complete the totals.

**Categories** are Android's, with two changes decided with the
maintainer (2026-12-20): GIFs are a category of their own, as in
tdesktop, and video messages go with voice messages, not with videos:
both are short recordings of bounded size, while videos are large files
of their own. Each medium stores a finer kind, which the UI groups:

| Category | Kinds | Where it is today |
|---|---|---|
| Photos | photo, a photo's sizes and previews | `media`, `media_files` |
| Videos | video | `media_files` (streamed), previews in `media` |
| GIFs | animation (GIF, MP4 without sound) | `media_files`, `media` when small |
| Files | document | `media_files`, `media` when small |
| Music | audio with a title or performer | as files |
| Voice and video messages | voice, round video | as files |
| Stories | a story's photo or video | as photos and videos today: needs the origin recorded |
| Stickers | sticker, custom emoji, a set's thumbnail | `media` mostly |
| Profile photos | avatars of users, chats and channels | `media` |
| Miscellaneous | wallpapers' previews, gifts' patterns, anything of unknown kind | `media` |
| Logs | crash reports and exported diagnostics, if the maintainer wants them here | `<cache>/komarugram-go/crashes` |

A preview counts with its medium's category. Emoji packs installed in
the settings are shared assets, not stickers of every chat using them.
Android itself files GIFs and video messages under Files: its
`FileLoader` puts a document in the video directory only when
`MessageObject.isVideoDocument`, which is false for round messages and
for animations up to 1280 px. tdesktop has GIFs, Video messages and
Voice messages apart. The combined category has no key in either: its
English and Russian texts are ours, "Voice and video messages" /
«Голосовые и видеосообщения»; Android's `LocalAudioCache` and tdesktop's
`lng_local_storage_voice_title` name voice alone. With eleven categories,
Android's folding (the four largest shown, the rest under Other) matters
more.

### Limits

Two limits, as decided with the maintainer (2026-12-20):

- **The maximum cache size**, the user's (Android's control): all of an
  account's media, the small ones in the database and the files
  together. Android's choices (2, 5, 16, 32 GB, no limit) plus today's
  512 MiB, the default after migration; the choices offered depend on the
  volume's capacity, as Android's. Media used longest ago go first.
- **The database's own limit on small media**, as today (64 MiB,
  `mediaBudget`), not shown to the user: it keeps the database small
  whatever the user chooses, and it counts within the maximum, not on top
  of it. Protected media (below) are outside both: neither evicts them. The files have no limit of
  their own: they have what the maximum leaves.

Messages, edits, spans and the search index are not under either limit:
they are the offline archive, never evicted to make room for media (as
Android leaves its message database out of `cache_limit`). The device bar
and the technical detail show their size apart, so that a user who sets
512 MiB is not surprised by a larger total.

Settled in phase 5, as Android's code does it: a chat whose **exception** is
"never" is spared by the size limit too, and the cache may stay over it by its
media; "never" as the rule of a type means only that no age removes them. (The
first reading of Android here, that the rule spared private chats, was wrong,
and would have left the default, "never" for every type, without a limit.)

## Backend

Names are proposed, not existing.

- `model/storage.go`: an immutable `StorageSnapshot`, summaries by kind
  and (later) by chat, a `CleanupPlan`, progress and result. A narrow
  interface for the UI; no SQL or system calls in it.
- `historycache`: a `kind` column in `media` and `media_files`, and a
  table `media_refs(media, chat, message)`, written by every writer
  (`tgstore`: `media.go`, `stream.go`, `history.go` inline previews,
  `collections.go`, `inline.go`, `webm_first.go`, `outgoing_messages.go`),
  with a versioned migration and the backfill. References are recorded for
  search results too, without putting found messages into the history,
  and a cache hit from another chat adds that chat.
- A process-level storage service under `internal/messenger`, wired
  through `cmd/messenger/account_host.go`: all accounts' caches, shared
  roots, volume queries, one mutation job an account. Inactive accounts
  are read without starting Telegram; locked ones give only file sizes.
- `preferences`: retention by chat type and the maximum size (done);
  exceptions per account. Chat ids
  and names stay in the account's protected database, not in a plaintext
  index across accounts.
- Volume statistics: `statfs` on Unix, `GetDiskFreeSpaceEx` on Windows
  (`golang.org/x/sys`, already a dependency); elsewhere capacity is
  unknown and local totals remain. Haiku and macOS keep building.

Scans run in the background, bounded and cancellable; snapshots carry a
generation, and windows drop stale ones. The cache mutex is never held
across a directory walk or the whole backfill. No BLOB is read to count.

### Event journal

Visibility controls recording and the sidebar entry separately. Both
start off. An account with its own Visibility section has its own choices.
The per-account cache stores facts in JSON. The interface words them in
the active language. No Telegram wire objects are needed to reopen them.

* `journal` holds online sessions, mentions and dialog changes. Mentions
  are unique by chat and message. A session ends at the reported last
  online time, or at expiry when no update follows. Deleting a chat
  does not erase the journal. Paging uses time and row id.
* `edits.replaced` dates a transition. A zero from an older writer means
  to use the next version, or the current message. Journal retention
  never deletes these versions.
* `admin_log` holds only actions actually loaded with recording enabled.
  The event id is scoped to the chat. The messages in an action never
  enter the history. Media references with source 3 use the event id
  in the message column. They survive forgetting a chat and expire with
  the event. Replaced and deleted media are protected while recording
  and keeping deleted messages are both on. A reference can be renewed
  from Telegram only while the action is still available.

The retention period is 1 to 365 days, initially 30. Expiry runs in
batches at startup, on changes and daily, including while recording is
off. Sessions age from their end. Saved Telegram actions get at least
48 hours. Disabling recording hides cached admin actions and leaves
the local journal readable until expiry.

## Cleanup and retention

Clearing the cache is local. It never deletes messages, drafts, chats,
sessions or credentials, and keeps messages, edits, deletion marks, FTS
and spans intact. Clearing messages is a separate action, asked for by
the user (see "Clearing messages"), never part of the cache's.

### Protected media

Decided with the maintainer (2026-12-20). Media of messages Telegram
deleted that the cache keeps (Visibility: keep deleted, `deletedKept` in
`historycache/keep.go`) and media of the earlier versions of edited
messages (keep edits, table `edits`) cannot be downloaded again. They are
**protected**, those of the versions only of edits that came while deleted
messages were kept too (decided 2026-12-26): without that option a version
keeps what its message said, and its media are evicted as any others.

- Nothing removes them without the user's confirmation: not the size
  limit, not retention by age, not the database's own limit on small
  media, not a full disk.
- For them every limit is soft, as Android's size limit skips media kept
  forever: the cache may stay over the limit by their size, and the UI
  says how much is protected and why the limit is exceeded.
- Clearing by category or by chat leaves them out by default; including
  them is a separate choice with its own warning, naming how many and how
  large, and saying they cannot be restored.
- A medium referenced both by a protected message and by an ordinary one
  is protected.
- Media whose origin is not known yet (old rows before the backfill)
  are treated as protected by automatic removal until known.

**Eviction respects this** since 2026-12-20 (`historycache/refs.go`):
the budgets of the table and of the files skip protected media and stay
over the limit by their size; nothing is evicted until the references of
an old cache are backfilled.

**Switching database protection** keeps the files of protected objects
(`historycache/protection.go`). Until reference backfill finishes, the
switch keeps every indexed file. Ordinary files can be downloaded again
and are discarded after the switch. Small media travel with SQLite.

Both active and inactive accounts use the same migration. A live cache
drains file operations and checkpoints the chunk maps first. The switch
copies the database to a staging file, rewrites the names in its index
and copies only present chunks into a sibling directory, using the new
protection mode. This requires temporary space for the new database and
the retained files.

A chunk that is lost already does not stop the switch: its file is gone
(the files are in the cache directory, which users and cleaners empty), was
cut short by a crash, is another key's, or the disk fails to read it. It is
marked missing, the rest is copied, and the log tells how many were left
behind. Stopping there locked the user out: enabling writes the protection
down first, and every unlock runs the switch again. Any other error, a
file that does not open or a copy that is not written (no permission, a
full disk even without the ordinary media), aborts the switch with the old
set whole, and the next unlock tries again.

The destination database's rename commits the switch. Until then the
original directory can be restored, even between the two directory
renames. After publication only cleanup remains. On restart the account
manager retries the switch on unlock before releasing the old key.
`TestKeptFilesRestart` exercises both directions at four interruption
points. `TestKeptFilesFollowProtection` covers kept deletions, edits,
sparse segments and handles held across a switch, `TestKeptFilesLost` what
is lost, both ways, and `TestKeptFilesCopyError` what can be tried again.

- A plan first, revalidated when run: media, account, eligibility,
  references, leases. Files open (`refs`), playback, the viewer, pending
  sends (`outbox*`, `local_media`) and recordings keep their data. A
  download finishing late must not silently restore a medium just
  cleared (an epoch or tombstone); clearing triggers no re-download of what
  the user can load with a click.
  Decoded caches are invalidated in every window of the account.
- Downloads in the user's directory are the user's files and stay. The
  open question of [MEDIA_STORE.md](MEDIA_STORE.md) — whether a
  downloaded medium should also leave the cache at once — is decided
  there, not here.
- Protected media follow "Protected media" above.
- Only registered owned files are deleted: no recursion into user paths,
  no symlinks out of the root, no deleting by a name prefix in the system
  temp directory. Emoji packs, Mini App profiles, crash reports and
  working temporaries have their own owners.
- After deleting small media, run the existing compaction; report the
  shrink as measured.

### Retention

Done (phase 5): `historycache/retention.go`, `storage/rules.go`,
`ui/settings_media_rules.go`.

- **What is kept where.** The ages by type of chat and the maximum size are
  settings of the application (`preferences.MediaRules`), the same for every
  account; the exceptions name chats, and are in the account's own database
  (`media_exceptions`), encrypted with it and gone with it. Out of the box no
  age removes anything, and the maximum is 512 MiB, as it was.
- **Ages** count from the last use, not from the message's date: a day, a
  week, a month or never, for stories a day, two days, a week or never. A
  chat's exception goes over the rule of its type; a medium of several chats
  is kept as the one that keeps it longest says. A story follows the rule of
  stories in whatever chat, but where that chat's exception is never. A
  supergroup is a group (Android counts it as a channel). Of a chat neither
  the dialogs nor the peers know, the longer of the two rules is taken.
- **No age** for what no chat has (profile photos, packs' stickers), for a
  medium without a time of use, for the protected and for one in use. All
  renditions of an object go together, by the latest use of any.
- **The maximum** is of the table and of the files together: the small media
  keep their own 64 MiB, and the files have what they leave. An eviction frees
  an eighth of it, 128 MiB at most. Protected media, and those of chats whose
  exception is never, go neither for it nor for a full disk; the page says how
  much they take when they alone are over it.
- **When.** `storage.Sweeper` goes over every account, running or not, each
  six hours, and at once when a rule is saved in the settings. A locked
  account, and one still backfilling its references, wait. An account not
  running is opened by its database alone (`OfflineCleanup`), without a
  session.
- What was removed downloads again when it is shown, as after any eviction:
  unlike a cleanup, which the user asked for, a sweep leaves the frames in
  memory alone.

`TestSweepAges`, `TestSweepLimit` and `TestStorageExceptions` in historycache,
`TestSweeper` in storage, `TestMediaRules` and `TestMediaExceptions` in ui; the
`rule…` variants of `USAGE_PNG_DIR`.

### When the disk is full

Done (phase 8): `historycache/full.go`, `tgstore/full.go`.

- **One error.** A write the disk had no room for is `historycache.ErrFull`,
  whatever it was: `SQLITE_FULL`, `ENOSPC`, the user's quota,
  `ERROR_DISK_FULL`. go-sqlite3 v0.35.5 looks for `ENOSPC` where `os.File`
  wraps it, and tells of a disk that really is full as of any I/O error: a
  failed write on a volume with next to no room is taken for a full one.
- **Any other failure of the cache is taken as a full disk** (`Store.unkept`,
  `Store.spare`): a table a build of before or after changed ("table media
  has 5 columns but 3 values were supplied"), or one that fails otherwise.
  What Telegram sent is shown and not vouched for, media come from Telegram
  each time, and each kind of failure is logged once a minute.
  `TestHistoryWithoutTheCache` and `TestMediaWithoutTheCache` break the
  tables. Every `INSERT` names its columns (`TestInsertsNameTheirColumns`),
  so that a table grown by a column does not break the builds of before.
- **Ordinary media make room.** The writes that matter (messages, spans,
  deletions, the state, what the user queued) go through `Cache.roomy`: it
  frees 32 MB of ordinary files used longest ago, small media where there
  are none, and tries once more. Protected media never go. When that did not
  help another program fills the disk, and media are left alone for 30
  seconds. The last 64 MB of the volume (a twentieth of a small one) are for
  messages: media are not kept past them.
- **What came is shown.** Messages, pages, media and profiles Telegram sent
  reach the window from memory: the cache is a copy of them, not a gate
  (`ifRoom`). What the user made here alone (the outbox, local pins and
  GIFs, the wallet's journal) fails with an error, as before.
- **The cache does not vouch for what it lacks.** A message not kept ends
  its chat's live span, or the next one would join over the hole; a page not
  kept adds no span, and stands apart from what the cache showed of the
  chat; the chains end. The state of the updates kept stays before the first
  one missed (`lazyChannels`), so that they come again after a reconnection
  or a restart. Once there is room the dialogs and the histories open are
  read again.
- **Deletions.** A message to be kept marked deleted, that there was no room
  to mark, leaves the history shown and stays in the cache as it was; it is
  marked when Telegram tells of the deletion again.
- **The user is told** by a bar over the chat list for as long as it lasts,
  a click on which opens Storage Usage, or by one toast where the list is
  too narrow for it. Clearing the cache works then: the files go before the
  index, which has no room even to shrink.
- **No compaction** without the room it takes, for the database written
  again and its journal; it is tried at the next occasion.
- **Protection.** Enabling and disabling check the room for a copy of the
  largest database before anything begins (`security.SetRoomCheck`), and say
  how much is missing. Should the disk fill meanwhile, the ordinary media,
  which go with the switch anyway, go before it.

Not kept while the disk is full, and not told apart from other failures of
theirs: row heights, viewports, the caches of pickers and catalogues, which
are all made again.

`TestFullDatabaseMakesRoom`, `TestFullDisk…` in tgstore and
`TestSwitchChecksRoom` run anywhere. The tests on a volume that really fills
are skipped unless `KOMARUGRAM_SMALL_DISK` names a directory on one of some
48 to 256 MB; on Linux, without root:

```sh
go test -c -o /tmp/hc.test ./internal/messenger/historycache
unshare -rm sh -c 'mkdir -p /tmp/full && mount -t tmpfs -o size=48m tmpfs /tmp/full &&
  KOMARUGRAM_SMALL_DISK=/tmp/full TMPDIR=/tmp/full /tmp/hc.test -test.run SmallDisk -test.v'
```

### Clearing messages

Ordinary messages are cleared on the user's request alone, to free space:
"Clear messages" under the history database of Storage Usage, for the
account shown or for all, and on a chat's page, for that chat. The dialog
asks how much to keep (the last month, three months, a year, or nothing),
then tells how many messages would go, their size, and what stays, and
clears once that is confirmed. They come back from Telegram as their chats
are read again.

What only the cache has stays, and no choice takes it:

- messages Telegram deleted that the cache keeps, and the earlier versions
  of edited ones, with their media;
- the messages of chats Telegram gives the account no more
  (`Cache.reachable`): groups it was put out of, private channels it left,
  chats the cache knows nothing of.

Media are not cleared with their messages: a reference to one that is
cached stays as a lookup's does (`media_refs`, source 2), so that it is
still counted, and removed, with its chat. Where media are downloaded from
(`ref/…` in `kv`) stays too: the pickers share it.

The cache keeps a chat's history as spans (`historycache/spans.go`): runs
of message ids of which it has every message Telegram had. What lies
outside every span is not shown as history, only found by search. So
(`historycache/messages_clear.go`):

- A batch of 500, the oldest first, goes in one transaction with what
  vouches for it: it is cut out of the spans and of the verified ranges.
  Wherever clearing stops, by Cancel, an error or a crash, the history left
  begins after a gap to load, and the next clearing goes on from there. The
  history has the cache between batches.
- A chat left with no span keeps one of message 0, which no chat has.
  Without any it would be read as one run, as those cached before spans
  were kept, and the kept messages shown one next to another.
- What saves messages and then vouches for them takes a `Mark` of the chat
  first (`AddSpanSince`, `AddVerifiedSince`): messages cleared in between
  refuse it with `ErrCut`. A live span, which updates extend, minds only
  that the newest span went. A history open whose end was cleared is read
  again (`tgstore.MessagesCleared`).
- Messages kept deleted that lie outside the spans take their places when a
  page read from Telegram covers them (`Store.withDeleted`). Offline they
  wait for it. Of a chat gone from Telegram since it was cleared, they are
  shown as all its history (`keptOfGone`).
- The heights and profiles of the rows cleared go, and the place the chat
  was left at, when it is among them. The index of the text is merged after,
  some pages at a time, and the database compacted.

60 000 messages of 1.3 KB, 88 MB on the disk, took 3.6 s, the cache held for
0.16 s at most (Linux, 2026-12-21).

Not made: a list of the kept messages of a chat apart from its history, and
clearing the messages of one topic of a forum. A chat without cached media
has no page in Storage Usage, and is cleared with its account.

Check `TestClear…` in historycache, `TestCleared…` in tgstore,
`TestClearMessagesOfAccounts` in storage and `TestClearMessagesDialog` in ui.

## Phase 0: inventory and measurements (done)

Done on Linux; Windows was not measured. Updated 2026-12-20.

### Storage owners

`<config>` and `<cache>` are `os.UserConfigDir()` and `os.UserCacheDir()`.

| Root | Owner | What | Cache cleanup |
|---|---|---|---|
| `<config>/komarugram-go/accounts/<id>/history.db.plain` or `.secure` (+ `-journal`) | `historycache` | Messages, edits, deletion marks, spans, FTS, row heights and profiles, kv (viewports, update state, lyrics, download key), small media, index of media files, downloads, outbox | Small media rows only |
| `<cache>/komarugram-go/media/<account>/` | `historycache` (`media_files.go`) | Sealed media files | Yes; removed with the account |
| `<config>/komarugram-go/accounts/<id>/session.json` | `account` | Auth key | Never |
| `<config>/komarugram-go/accounts.db.*`, `security.json`, `settings.json`, `proxies.json`, `wasm-cache.key` | `account`, `security`, `preferences`, `proxy`, `cmd/messenger` | Registry, protection, settings, proxies | Never |
| `<config>/komarugram-go/wallpapers/`, `emoji/` | `preferences`, `emojipacks` | Wallpapers, installed emoji packs | Shared, own policy |
| `<config>/komarugram-go/language/`, `favicons/`, `peer_badges/` | `langpack`, `favicons`, `peerbadges` | Language packs, site icons, badges | Re-fetchable, own policy |
| `<config>/komarugram-go/miniapp/` | `ui/webapp.go`, `pkg/miniapp` | Mini App browser profiles (or a snap's own path) | Own policy |
| `<cache>/komarugram-go/*.wasm.zst`, `wasm-cache/` | `wasmmodule`, `pkg/sandbox` | Fetched decoders, their compiled code | Re-fetchable, shared |
| `<cache>/komarugram-go/locks/`, `crashes/`, `komarugram-go.sock`, `notify-icon.png` (Haiku) | `account`, `crash`, instance, `notify` | | Never / own policy |
| `<cache>/font_index_v6.cache` | go-text's `fontscan` | Index of the system's fonts | Not ours |
| `<Downloads>/komarugram/` | `tgstore/downloads.go` | What the user downloaded | Never |
| temp `komarugram-go-attachments-*`, `-convert-*`, `-edit-*`, `-gif-*`, `komarugram-edited-*`, `komarugram-paste-*`, `komarugram-outbox-*`, `komarugram-voice-*.ogg`, player sockets | `ui`, `tgstore`, `pkg/player` | Working files of a send, an edit or playback | In use; never by prefix |
| temp `sqlite-*.db` | `pkg/tdata` | Decrypted tdesktop database during import, removed after | Never |
| Pictures, exports, diagnostics | `ui`, `diagnostics` | What the user saved | Never |

### Measurements

`STORAGE_PROBE=1 go test ./internal/messenger/historycache -run
TestStorageProbe -v` builds a synthetic cache in each mode: 100,000
messages in 1,000 chats with their FTS index, then 400 media of 512 KiB.
The media numbers below are from before the media store, when every
medium was a row; the store's own are in [MEDIA_STORE.md](MEDIA_STORE.md)
(400 media of 512 KiB: 6.0 s plain and 2.9 s as files against 15.9 s and
41.0 s in the table).

| | Plain | Adiantum |
|---|---|---|
| Messages + FTS, file | 58.4 MiB | 58.4 MiB |
| Writing 100,000 messages (batches of 500) | 27.1 s | 27.8 s |
| Writing 400 media into the table (before) | 15.9 s, slowest 92 ms | 41.0 s, slowest 253 ms |
| `count, sum(length(data))` of media | 0.4 ms | 0.5 ms |
| `sum(length(payload))` of messages | 50 ms | 82 ms |
| Messages per chat, `GROUP BY chat` | 16 ms | 17 ms |

`page_size` 4096, `journal_mode` delete. Encryption adds nothing to the
file size. The Go heap stays under 5 MiB: SQLite's memory is the wasm
module's.

Compaction measured then, the same in both modes:

| Step | File | Free pages | Time |
|---|---|---|---|
| Half the media deleted | 257.7 MiB | 100 MiB | |
| `PRAGMA incremental_vacuum` | 257.7 MiB | 100 MiB | no-op with `auto_vacuum` NONE |
| `PRAGMA auto_vacuum=INCREMENTAL; VACUUM` | 157.6 MiB | 0 | 2.5 s / 2.6 s |
| Another quarter deleted | 157.6 MiB | 50 MiB | |
| `incremental_vacuum(4096)` | 141.6 MiB | 34 MiB | 184 / 272 ms |
| `incremental_vacuum` | 107.5 MiB | 0 | 338 / 567 ms |

What came of it, and is built: the one-time `VACUUM` runs with
`temp_store=FILE` (with `memory` it took the database's size in RSS and,
past the module's 256 MiB, panicked), Adiantum gives the temporary file a
random key, and after it `incremental_vacuum` gives pages back in place
(`historycache/compact.go`). `VACUUM` needs free disk of about the
database's size. Totals of media are fast enough to compute on demand;
totals by chat need the reference table, not a scan of message JSON.

Not measured: 100,000 media and 10,000 chats, latency under concurrent
writes, Windows, allocated size against file length of the segments.

## Phases

Each phase is reviewable alone. 0–5 are storage; 6–7 complete Data and
Storage; 8–9 are the full disk and clearing messages.

| Phase | Work | Done when |
|---|---|---|
| 0. Inventory and measurements | Done; the media store built the files, last use on reads and compaction | — |
| 1. Metadata and service | `kind` and `media_refs` on every media write, migration and backfill from local messages; protected media marked and kept out of today's eviction first; `StorageSnapshot`; volume statistics; the storage service over all accounts (see "Phase 1: where it stands") | Offline totals by category and chat reconcile with synthetic fixtures; shared media stay visible; upgrade survives a restart halfway |
| 2. Read-only Storage Usage | Data and Storage section, device bars, chart, categories, Chats tab, a chat's breakdown; demo store and renders | Questions 1–3 answered; no clearing shown before phase 3 |
| 3. Clearing | One engine: plans, leases, late writes, invalidation, compaction; clearing by category, by chats and in a chat | Selected media cleared locally; shared media kept when only one chat is cleared; history stays readable; the reported space matches the disk |
| 4. Media explorer | Media/Files/Music tabs, local previews, paging, multi-selection, single-file cleanup | Large caches stay responsive; browsing downloads nothing; selections do not double-count |
| 5. Retention and size | Done: "Retention" | Fake-clock tests show expiry, refresh on use, exception precedence and protected media across restarts |
| 6. Network usage | Sent/received counters by category, reset date, confirmed reset | Cache hits add nothing; bytes counted once, at a declared layer; resetting keeps the cache |
| 7. Automatic downloads | Done: "Automatic downloads" | A denied automatic request never starts; an explicit one still fetches |
| 8. Full disk | Done: "When the disk is full" | On a file system filled on purpose, new messages and history pages still show, nothing protected is lost, and after space is freed the cache catches up without holes |
| 9. Clearing messages | Done: "Clearing messages" | The scenario's tests pass offline and online, in both protection modes |

### Phase 1: where it stands

Done (2026-12-20, `9447a80`):

- `model.MediaKind` and `model.StorageCategory`, with the categories
  agreed; `model.MediaObject`, the object a key belongs to (`photo/5`,
  `document/7`, `avatar/1/2`, `emoji/9`); `Message.EachMedia`, every
  medium of a message, link previews, gifts and instant views included.
- `media_refs` in the history database: which message references which
  object, its kind, and whether it is protected; kept by `SaveMessages`,
  `Delete`, `MarkDeleted`, `Reconcile` and the edits kept. Columns
  `object` and `kind` on `media` and `media_files`.
- Protected media out of both evictions, the budgets soft for them.
- The backfill of old caches, in batches, before which nothing is
  evicted.

### Storage snapshots and the read-only section (phases 1–2)

The writers now keep the kind beside the medium, including a story
opened from a profile. For media of messages outside contiguous history,
source 2 in `media_refs` records a lookup or cache hit. Saving the
message replaces it. Deleting the last stored rendition drops the lookup
without touching references from history or kept edits.

`historycache.Storage` groups renditions by object. The row sizes come
from SQLite lengths and the file payload from present chunks, including
the shorter last chunk. A chat counts an object once. The file list retains membership for each
object. The chat selection uses only the overlaps for its union. Messages and FTS blocks are logical sizes inside the
database, not additional files. The scan releases the connection between
batches, so it can observe concurrent writes. Refresh for a new snapshot.

The account host hands the service active caches and paths. Inactive
accounts use read-only SQLite connections and the saved chunk maps.
A locked account contributes only its footprint. The configuration and
cache trees count once, grouped by volume, with estimated sizes where
allocation is unavailable. Neither user downloads nor temporary files
outside the owned trees are counted.

Settings → Data and Storage opens Storage Usage, which shows the current
account or all accounts. The bars always include the whole application. Category
selection and chat selection are independent measurements. Opening a chat
shows its own breakdown. The list uses initials and locally saved titles,
never a thumbnail request. Leaving the section cancels its scan.

What the application keeps beside the accounts (`StorageSnapshot.Shares`)
is told by owner under "App data", below the legend of media: the Mini
App browser profiles, under a head of their own that opens to one row a
bot (by the name the account's cache knows, else its id), site, username
or account's shared profile, and one a profile of earlier versions
(`miniapp/apps/<app>`, every account's); the sites shown beside the news
feed, one profile an engine (`miniapp/sites/<engine>`, every account's,
moved from `gio-kitchen` in the cache directory by `miniapp.MoveSites`);
the profiles of an account that is not here any more, all in one row, told
from an earlier version's by what is in the directory; the decoders, whose row opens
the players of the integrations and whose back comes back; emoji packs, wallpapers,
languages, crash reports, settings and accounts, and other files. The
service tells them by their path in the application's roots
(`storage.share`); a profile's account is known by its directory, the
demo's empty id being `default` as `pkg/miniapp` names it. A browser run
by snap keeps its profiles among the snap's own files
(`~/snap/<name>/common/komarugram-go/miniapp`), and Chromium the caches of
a profile in the configuration directory at the same path in the cache
directory: `miniapp.Roots` names those directories, and a bot's profile
counts them all as one. Clearing a browser
profile has its own confirmation because it signs the user out of the
web apps sharing that profile. Media cleanup leaves app data alone.

Run `go test ./internal/messenger/historycache -run TestStorage -bench
BenchmarkStorage -benchmem` for fixtures and the 100,000-row, 10,000-chat
measurement. On the Linux machine of 2026-12-20 (i5-12500H), a scan of a
live cache took 0.23 s and allocated 37 MB with each object in one chat
(`BenchmarkStorage`), and 1.0 s and 65 MB with each in four chats and one
in all 10,000 (`BenchmarkStorageShared`, 400,000 references): the time
follows the number of references, and one object shared by every chat
costs no more than its references. A scan runs off the frame and is
cancelled with the page; nothing in it was measured on Windows. For the visual suite use `go run ./cmd/render-all -only
'settings-(data|storage)|storage-usage'`. Its variable is `USAGE_PNG_DIR`.

### Manual cleanup (phase 3)

Storage Usage passes a category mask and a chat selection for each
account to `storage.PlanCleanup`. With no boxes checked, the category
button explicitly offers the entire cache. The button above selected
chats works independently of the category boxes. In a chat the category
selection applies only to that chat. A shared object stays until all
referencing chats are selected. The confirmation shows busy, shared and
protected amounts separately. Including protected media requires a second
confirmation. See "Protected media" above for the protection switch.

The plan holds the database identity and the objects seen at planning
time. Execution checks the sessions, the index and the leases again.
An account still backfilling its references is skipped. Inactive accounts
use their existing SQLite files without starting a session. Cancellation
leaves committed batches of up to 128 objects cleared. The index commits
before segment removal, so a crash can leave an orphan for normal file
startup to collect. With the media directory gone, or an entry of another
key's, the index alone is cleared. An account is planned, cleared, opened
and removed under a lock of its own (`internal/keylock`), so the others
open and connect again while one is cleared. The result separates
payload from the change in
allocated space, including database compaction. A small deletion can
return no space to the filesystem.

Each account shares a media revision across windows. Downloads remember
their starting revision so a late result for a cleared object cannot
repopulate the cache. Managers discard affected frames on their next
frame. What the history's tiles draw a button for (`Manager.OfferLoad`:
photos, GIFs) waits for a click; the rest, avatars, stickers, emoji and
small pictures, has no button and loads again when it is drawn. The photos
of the chats listed in Storage Usage come from the cache alone
(`tgstore.CachedMedia`), so that listing them fills nothing. Streams and
the current viewer and
audio items hold leases. Browser profiles use their own launch leases
and are cleared separately under the Mini App owner. Legacy directories
need recognizable browser files, and stay without them. A profile goes from
every place it is in (`miniapp.Roots`), whichever browser is used now, or
stays in all of them while a browser runs on one: this process's by its
lease, one an earlier run left by its debugging port. The browsers' lock
files tell nothing: Firefox leaves `.parentlock` and `lock` when it quits,
Chromium `SingletonLock` when it is killed.
Directories the browser left read-only are opened for it first. Why a
profile that no browser runs on did not go is told, with the file that
stays. The log names each profile cleared, the directories it was in, whose
browser's they are and how it ended (`miniapp.Places`).

Logging out of an account removes its browser profiles
(`storage.LeaveAccount`), whose Mini Apps and sites would stay signed in.
What a browser still closing keeps past 15 seconds stays, and is listed as
an account's that is gone.

Check `TestCleanup` in historycache, storage and chatmedia,
`TestUsageCleanup` in ui, and `TestClearProfile`, `TestClearSnapProfile`
and `TestStorageModes` (each browser engine of the system) in miniapp. The
`storage-usage` render group includes confirmations and progress.

### Media explorer (phase 4)

The tabs below the overview list chats, media, files and music. A chat
has the same file tabs scoped to its own references. Empty tabs stay
hidden. Media includes photos, videos, GIFs, stories and profile photos.
Music has its own tab. Files covers everything else, including voice and
video messages, stickers and objects of unknown origin.

Each snapshot keeps one item per account and Telegram object. Sorting and
filtering run off the UI thread, largest first with account and object
as tie breakers. The view requests names and local stills for twelve
items at a time. It reads messages, edits, small media and complete sealed
renditions up to 512 KiB without touching last use or starting a download.
The page before stays until the next one is read, and every page is as high as a full one: the list is at the end of
the page, which would otherwise scroll away. Counting the storage again keeps
the chat, tab, page, search and categories open (`TestUsageStays`). Neither
shows an indicator, which only the first count of all has. Missing previews fall back to a type icon. Changing tabs or leaving the
page cancels the previous request.

Selection spans pages and file tabs within the current scope. Cleanup
matches the exact account and object keys through the phase 3 engine.
All renditions count once together. A chat keeps objects referenced by
another chat. The account-wide list can clear them across chats.

Check `TestBrowseAndClearObject`, `TestOfflineSealedPreview` and
`TestUsageBrowser`. The `storage-usage` renders cover media, files,
music across accounts and the file confirmation.

### Later phases

Phase 6 is implemented above under Network Usage. Check the counters
with `TestAccountPeriods`, `TestWireUsage` and `TestDownloadBytesRead`,
navigation and reset with `TestNetworkUsage`, and the screens with
`go run ./cmd/render-all -only '^settings-(data|network.*)$' /tmp/network`.

Phase 7 is implemented under "Automatic downloads". Check it with
`TestAutomaticMediaRefused`, `TestAutoDownload`, `TestAutoDownloadStops`,
`TestRefusedMediaWait` and `TestAutoDownloadSettings`, and the screens with
`go run ./cmd/render-all -only '^(download-mark|settings-data.*)$' /tmp/auto`.

## Verification

Destructive tests use disposable caches, never the maintainer's data.

- **Accounting:** empty cache; every kind; preview with its medium; files
  in part; one medium in several messages and chats; two accounts; shared
  assets; rows without a kind; volumes without statistics. Compare with the
  fixture's known bytes.
- **Migration:** plaintext and encrypted databases; backfill interrupted;
  restart; idempotence; messages, edits, deletion marks, FTS kept; search
  results never becoming history.
- **Cleanup:** kinds selected and not; shared media; protected media;
  stale plans; open streams; late downloads; several windows; account
  removed meanwhile; disk full; cancellation; restart halfway. A fake
  network fails the test on any request.
- **Full disk:** a file system that really fills (a small tmpfs or loop
  device on Linux, a small VHD on Windows), and a VFS that returns
  `SQLITE_FULL` on chosen writes for tests that must run anywhere. Live
  updates, history pages, media writes and compaction while full; space
  freed; restart. Protected media survive all of it.
- **Disk:** file size, allocated size, free pages and volume free space
  before and after, on Linux and Windows, both protection modes.
- **Retention:** fake clock, use refreshing, unknown ages, exceptions,
  shared references, a lowered limit, protected data over the limit;
  listing statistics changes no last-use time.
- **Performance:** 100,000 media rows, 10,000 chats, streamed writes during
  a scan: first-page latency, scan time, frame stalls, Go heap and RSS
  ([PROFILING.md](PROFILING.md)); memory released after closing the
  section.
- **Visual:** `SETTINGS_SECTION=data` and `storage` and their variants, and a suite of
  its own under a new variable (`STORAGE_PNG_DIR` already renders the
  Local Premium storage channel offer, `ui/storage_offer_test.go`), in
  `cmd/render-all`: both themes, English and Russian, narrow and wide,
  hover on the ring and the rows, selection, loading, empty, unknown,
  large values, failure. Live-test the demo; say which systems were not
  checked.

The usual build, vet, tests and cross-builds of `AGENTS.md` apply. No new
dependency is planned. Texts map to `lng_local_storage_*` and the other
verified keys through `localization/telegram_keys.strings`; English and
Russian texts of our own for what only Android has.

Storage is complete when the user can see accurate totals offline by kind
and by chat, clear what they choose, see the real space it freed, and set
limits and retention without losing their local message archive.
