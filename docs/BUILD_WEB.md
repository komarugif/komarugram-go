# The messenger in a browser

Experimental. The same `cmd/messenger`, built for `GOOS=js GOARCH=wasm`,
runs in a browser's page: Gio draws it into a WebGL canvas, gotd connects
to Telegram over WebSocket, and SQLite keeps the history as it does on the
desktop. What the client keeps, the sign-ins, the settings, the history
and the media, is on the browser's disk ("Storage" below), and is there
after the tab or the browser was closed. Why
it is built this way, and what is still to do, is in
[PORT_BROWSER.md](PORT_BROWSER.md).

The demo ran in Chrome 159 on Linux (headless, SwiftShader). On Windows,
Chrome 159 stayed responsive after sign-in with the home-DC fix below.
In the [post-merge retest](PORT_BROWSER.md#after-sign-in), chats loaded
normally. Firefox felt as responsive as Chrome on physical hardware.
The maintainer saw rendering artifacts only in the virtual machine.
Safari and mobile browsers remain untested.

## Build and run

```sh
go run ./cmd/web-build -serve 127.0.0.1:8080
```

builds the client into `komarugram-web` in the system's temporary
directory (`-o` for another), with Go's `wasm_exec.js` and the page of
package `web` beside it, and serves it at http://127.0.0.1:8080/.
`-no-build` serves what was built before. The build takes about a minute;
the client is about 105 MB, 25 MB compressed, and the server sends the
compressed copy it keeps beside it (`messenger.wasm.gz`).

- http://127.0.0.1:8080/ is the client: the QR code to sign in comes
  first.
- http://127.0.0.1:8080/?demo&demo-quiet is the demo, with no account.
  The page passes the demo's flags of the address on (`demo`,
  `demo-quiet`, `demo-open`, `demo-chats`, `demo-signin`, `demo-panic`,
  `demo-notify`), and no other: a link someone sends must not choose a
  proxy, say.
- http://127.0.0.1:8080/?no-worker takes away the service worker and the files
  it kept, and starts the client from the network
  ("[Without a network](#without-a-network)"). The accounts and the history
  stay.

`127.0.0.1` and `localhost` are secure contexts; any other address must
be HTTPS, or the browser withholds Web Locks and the client does not
connect (below).

**After sign-in.** The browser shares the main connection for downloads
from the account's own DC. This avoids a retry loop when gotd's WebSocket
resolver rejects media-only connections. See the [Windows retest and
Chrome stacks](PORT_BROWSER.md#after-sign-in).

`-names` keeps the names of the functions in the WebAssembly, for profiles
and stacks in the browser's developer tools. In a virtual machine Chrome
may have no WebGL: start it with `--use-angle=swiftshader
--enable-unsafe-swiftshader`, which draws on the CPU.

## Windows in the tab

The first Gio window fills the tab. Each later window has its own canvas,
text input and title bar above it. Drag the title to move it, drag a side
or corner to resize it, or double-click the title to maximize and restore.
The minus button folds the window into a movable title bar. The plus
button restores it, including its maximized state. The close button sends
Gio a close request. Try `/?demo&demo-quiet&demo-panic` to open a child
window without signing in.

Title bars follow the messenger's color theme, including changes while a
window is open or folded. Automatic mode follows the browser's
`prefers-color-scheme`. Child windows grow in and shrink out, fading, when both
the current power policy and the dialog animation setting allow it.
A window that asks for transparency shows the page and the windows behind it
where its canvas is clear, blurred with `backdrop-filter` if it asks for that
too: the media viewer's does, as the setting of its blur says. The title bar
stays opaque. The main window stays fixed. Closing releases the Gio view
immediately. Only a non-interactive copy of its last frame, and of the videos
under it, remains during the fade.

The page installs `gioCreateWindow` on `#giowindow` before Go starts.
`web/windows.js` manages stacking, focus and geometry in CSS pixels.
The Gio fork's `app/windowhost_js.go` converts these dimensions to device
pixels and routes window actions and events. Keep `windows.css` and
`windows.js` beside the loader when deploying. Maximizing or requesting
fullscreen stays inside the tab.

## Touch screens

Fingers do what [UI_COMPONENTS.md](UI_COMPONENTS.md#fingers) tells, the same on
Wayland and Windows. Of the browser's own:

- A page gets one move of a finger for each frame, however long the client took
  to draw it: the fling is estimated from moves up to 100 ms apart, and a
  finger that rested that long before it was lifted leaves none.
- iOS shows its keyboard only for a focus given inside an event of a touch: the
  Gio fork gives it at the end of the tap that asked for it.
- The windows in the tab are moved by the bar, and resized by edges that reach
  16 px out of them where there is a touch screen.
- A page narrower than 580 px shows the list of chats or the open chat over its
  whole width, as a narrow window does
  ([UI_COMPONENTS.md](UI_COMPONENTS.md#one-column)).
- The browser's Back does what Escape does: closes what is open in the chat,
  then leaves the chat for the list. With nothing to close it leaves the page.
  The Gio fork keeps an entry of its own in the tab's history for this.

Checked with touches Chrome was sent through its debugging protocol, not on a
phone or a tablet.

## Screen readers

A canvas is one empty picture to a screen reader, so the client's controls
and texts are shown to it as elements of the page: for each a transparent
element over its picture, with its role, name, description, state and place.
Nobody else sees them, except as the outline of the focus.

- **It is turned on by a button**, "Turn on screen reader support", the
  first thing in the page, which shows only while it has the focus. A reader
  finds it from the top of the page. The first Tab outside a text field, once
  in a browser, goes to it too, as Gio takes Tab for itself. The choice is
  kept in the browser (`localStorage`, `komarugram-reader`), and the button
  turns the support off as well. A page is not told whether a reader runs. The
  elements change what has the focus, put the text of chats into the page,
  where extensions read it, and cost time with every change, so they are for
  those who asked.
- **What there is.** `app/internal/mirror` in the Gio fork makes a flat list
  of the semantic tree of a frame ("Semantics" in `docs/UI_COMPONENTS.md`), in
  the order drawn. The texts in a control become its name or description: a
  chat's row is one button with its last message, time and count. A message's
  text is a text that takes clicks. What an opaque area covers, as a dialog
  does the page under it, is left out, and what is over a dialog's scrim is in
  an element of the role `dialog`. A folded window has nothing. A list that
  goes on past what is drawn has a button before or after its items that
  scrolls it.
- **What it does.** A click, Enter or Space on an element clicks it in Gio, the
  menu key or a right click opens its menu, and other keys go to Gio. The focus
  a reader sets goes to Gio, and Gio's focus, as Tab moves it, to the element.
- **Editors.** An editor without the focus is an element of the role `textbox`
  with its text. With the focus it is the `textarea` that Gio types through,
  which gets its name, and its text as the description. The `textarea` holds
  only what is being typed, so where the caret comes to by the arrows, and what
  is selected, is said through a live region. A masked field's text is told to
  nobody.
- **New messages** of others at the end of the open chat are said through the
  same region, the last three of those that come at once.
- **Secrets.** A spoiler is "[•••]" until it is revealed, as when it is copied.
  A locked client draws no chats, so there is nothing of them to tell.
- **The pointer** goes through the elements to the canvas once a mouse, a pen
  or a finger has been seen in the page. Until then they take it, for readers
  that explore by touch and ask the page what is under the finger.
- **Cost.** A frame is not told at once: 40 ms after the last time when the
  user did something, otherwise 150 ms, and later if telling takes more than a
  twentieth of the time. Only what changed goes to the page, as one JSON text.
  With the support off a frame costs one comparison.

`web/semantics.js` has the page's part, and `app/semantics_js.go` in the fork
the driver's, with the protocol between them. The words are the keys `page.…`,
which the client gives the page (`page_windows_js.go`).

Not covered: links in a message are no elements of their own, the name, text
and time of a message are separate ones, and pictures and stickers in the
history have no words.

### HTML in canvas

Looked at on 2026-12-23, after
<https://developer.chrome.com/blog/html-in-canvas>
([proposal](https://github.com/WICG/html-in-canvas)). A canvas with
`content="drawable"` lays out its children, draws those marked `drawable`
with `drawElementImage` or `texElementSubImage2D`, and tells the browser where
they are with `updateElementGeometry`, for clicks and accessibility. Chrome
ships it from version 157. WebKit supports the idea and has not shipped it, and
Firefox has no position that could be found.

It is not used. Its gain is that a picture on the canvas and its element are
one thing, for what is drawn from HTML; Gio draws by itself, and would still
need an element made for each control and its place told. That is what the layer
over the canvas does, with real places, in every browser. The children of a
canvas without the new attribute have no layout, and so no place, elsewhere.

## Crash reports

If Go exits with a nonzero code or the client traps in WebAssembly, use
**Скачать crash.log** before reloading. The report stays in the tab until
you save it. Check it for personal data before sharing it. A browser that
kills the tab outright leaves no opportunity to save a report.

The file records the UTC time, exit code or exception stack, the size of
the client's WebAssembly linear memory in bytes and Go's stderr. Linear
memory includes space outside the Go heap. It excludes GPU resources and
the decoder workers. The last 2 MiB of stderr are kept in memory. When a
Go panic or fatal error starts, the buffer preserves the beginning of the
dump and some preceding context. Markers identify omitted output.

After an exit, the loader clears pending Go timers and ignores later
callbacks. This uses `_scheduledTimeouts` and `_resume` in Go's
`wasm_exec.js`. Check both when upgrading Go. Run the buffer and exit
tests with `node --test web/crash.test.js`. The demo's `demo-panic`
exercises a recovered panic, so the client keeps running.

## Accounts

The accounts take turns in the page's main window, and a sign-in to another
one does too, with a button back (`accountWindows.takeTurns`,
`appwindow.Host.Replace`; Android does the same). The one that leaves stays
connected, tells of its messages and counts in the title, until the page is
closed; the page then opens with the one used last.

## Signing in with a real account

Every sign-in is a new authorization of the account, listed in Telegram's
Devices, and closing the tab does not end it: log out in the client's
settings first, or end it from another device. The sign-in stays in the
browser, and the next page opens the account. Where the browser gives no
storage it is gone with the page, which then asks before it is left or
reloaded.

**Without a code.** The button in the sign-in's corner beside the proxy
adds the accounts of a Telegram Desktop tdata zip, as `-tdata` does on the
desktop: the page's file chooser copies the archive into its memory, and
the first account opens at once, and all of them are kept. The key is the
one of the client the archive came from, and the two must not be connected
at once: Telegram ends a key used from two places
(`AUTH_KEY_DUPLICATED`). Take the archive of a client that is closed, or
one made for the browser.

**One tab per account.** Two connections on one auth key make Telegram end
the key with `AUTH_KEY_DUPLICATED`. On the desktop a lock file keeps a
second process off the key (`account.lockFile`); in a browser it is a
[Web Lock](https://developer.mozilla.org/en-US/docs/Web/API/Web_Locks_API)
named `komarugram-go/<key>.lock`, which every tab and worker of the origin
shares and the browser lets go with the tab, however it ends
(`internal/messenger/account/lock_js.go`). A second tab on the key is
refused at once with `ErrInUse`, and shows that the account is connected
elsewhere. Where Web Locks are missing the client does not connect at all.
A second tab does not come that far: the store is one tab's too
("Storage").

## Storage

What is under the client's home (`/home/web`) is in the origin private
file system of the site
([OPFS](https://developer.mozilla.org/en-US/docs/Web/API/File_System_API/Origin_private_file_system)):
one place for all of it, sign-ins included. A second copy of the
sign-ins in `localStorage` would be no safer: Firefox and Safari evict it
together with the rest, and Safari deletes both after seven days without a
visit. `/tmp` stays in the page's memory: recordings, exports and the
files chosen for sending.

- **What it takes.** HTTPS or localhost, and a browser that lets a site
  have files. Otherwise (a private window of some browsers, plain HTTP) the
  page says so, and goes on in memory if the user presses the button. The
  demo is always in memory.
- **How it works.** `memfs.js` keeps the tree of names and the sizes, so
  `stat` and `readdir` answer at once; the bytes are in the worker
  `web/store-worker.js`, the only place where OPFS has synchronous
  handles. `web/store.js` is between the two. A write is handed over and
  not waited for; a read and an `fsync` wait. A write that failed is told
  by the file's next write, `fsync` or `close`.
- **On the disk** a file is a numbered one in `komarugram/data`, and the
  names are in a log (`log0` and `log1` in turn: the whole tree, then its
  changes, each with a checksum). Opening hundreds of files by name cost
  Firefox seconds, and OPFS has no atomic rename over a file everywhere.
  A number is given to another file only after the log that freed it is on
  the disk, and emptied: a journal of SQLite's from before must not come
  back under a new name.
- **A cut-off** (the tab killed, the power gone) leaves what an `fsync`
  had put on the disk, as on a desktop, so SQLite's journal works as it
  does there. What was written without one goes to the disk within a
  fifth of a second. `web/store.test.js` cuts a disk made up at random
  moments, losing any of the writes not flushed.
- **Locks of files are not kept.** SQLite's (`*.lock`) are in memory: one
  left on the disk by a killed tab would lock the database for good. The
  whole store is held by a Web Lock, `komarugram-go/store`, instead: a
  second tab says that the client is open in another one.
- **Room.** The browser gives a site a share of the disk: 60 % of it in
  Chrome, 10 % and at most 10 GB in Firefox. `internal/diskspace` takes
  it for the volume, so the client stops keeping media before it is full,
  as on a disk. Once an account is signed in the page asks the browser
  not to delete its data when room is short (`navigator.storage.persist`);
  Firefox asks the user, Chrome and Safari decide themselves.
- **Protection.** The files are not encrypted by the browser. The master
  password works as on a computer without a TPM.
- **A store that cannot be read** is told by the page, with a button that
  erases it; one of a newer version is left alone. The client never starts
  empty over accounts it cannot read.
- **Clearing the site's data** in the browser deletes everything, and ends
  no session: log out first.

## Without a network

The page opens with no network, and can be installed as an application
(`manifest.json`, `web/offline.js`, `web/stream.js`). The client then shows
what its own cache has, as on the desktop. This takes HTTPS or localhost, a
service worker, Cache Storage and `DecompressionStream`; without them all goes
on from the network.

- **What is kept.** The files in the output directory, which `cmd/web-build`
  lists at the end of a build in `files.js`, with a digest of each and an id
  of the whole: a file added to the page is kept with no further step. Not
  kept: the relay's answers, `test.html`, binaries of tests, the demo's Mini
  App, requests for a part of a file. The client is kept once and compressed,
  `messenger.wasm.gz`, 25 MB; the page decompresses it as it compiles.
- **When.** The first visit compiles the client while it comes and puts it
  into the cache at the same time. The service worker is registered once the
  client draws, and keeps the rest. Cut off, it goes on from there at the next
  visit; what is not whole is not used, and the page comes from the network.
- **One build at a time.** Each build has a cache of its own, and only a file
  with the digest listed goes into it. A worker serves its own build alone. If
  the server gets a new build while the client downloads, the page is loaded
  again, once.
- **A new build** is looked for at every load, before the client starts, for
  3 s at most. If there is one, the page shows its download, then loads again
  with it. The user can go on with the old one meanwhile, and the page does by
  itself when nothing comes for 20 s: the download goes on in the background,
  and a later load takes it. A page in use is never reloaded nor given another
  worker, so with a second tab of the client open the new build waits for a
  load without it.
- **No room**, or a server that gives other files than those listed: the new
  build is used from the network and not kept, and the old one is deleted.
- **To get rid of it**, open `?no-worker`; if a broken page does not come that
  far, reload with Shift first. To withdraw the worker from everyone, serve
  this as `stream.js`:

  ```js
  self.oninstall = () => self.skipWaiting();
  self.onactivate = event => event.waitUntil((async () => {
    for (const name of await caches.keys()) if (name.startsWith("komarugram ")) await caches.delete(name);
    await self.registration.unregister();
  })());
  ```

- **A file changed by hand** in the output directory is not seen by a page
  that is kept: build again, or open `?no-worker`.

`node --test web/offline.test.js` runs the worker over a made-up server: a
cut-off update, a mix of two builds, a full disk.

## Notifications

`internal/notify/notify_js.go` shows them with the browser's
[Notifications API](https://developer.mozilla.org/en-US/docs/Web/API/Notifications_API),
by the client's own settings, as on the desktop. The page shows them itself.
Chrome on Android and pages on an iPhone's home screen leave that to the
service worker, which passes the click on.

- **Permission.** A browser asks only after a click. The client offers it
  once, a little after sign-in, and not again after a refusal; the button
  stays in Settings → Notifications and Sounds. Until the browser allows it
  that section says so, and has no switches.
- **A tab in the background** draws no frames, and nothing of a notification
  waits for one: it is shown from the store's goroutine. That the window lost
  the focus, and that it is due to lock, is known without a frame too. Go's
  timers could run as seldom as once a minute there, and the connection would
  be lost for want of a ping: a small worker, `ticker.js`, wakes Go every
  second while the page is hidden.
- **A tab left** locks the client if Settings → Privacy and Security →
  Window lock asks for it ("Lock when you leave the tab", where the desktop
  has "when minimized"): another tab in front, the window minimized, on some
  systems covered whole by another. The page tells of it (`onTabLeft`), and
  covers what was drawn last until the lock is, for a hidden page draws
  nothing. Videos, music and a recording go on, unlike in a window minimized.
  A phone's dialog for files, which hides the page, does not lock it.
  There is no lock at closing to the tray, here and on Android: neither has
  one.
- **The count** of unmuted chats with unread messages is in the page's title,
  and on the icon of an installed page where the browser has badges.
- **Only while the page is open.** With the tab closed, or frozen by a phone,
  none come. That takes Web Push: a server that is told of the messages and
  pushes them. The client has none.

To try them: `/?demo&demo-notify=10s`, then another tab.

## How it runs

- **Files.** Go's `os` calls `globalThis.fs` in a browser, as Node's `fs`
  module; `wasm_exec.js` puts there a stub that fails every call.
  `web/memfs.js`, loaded before it, is a file system in its place, in
  memory but for `HOME`, `/home/web`, which is on the browser's disk
  ("Storage"), so the client's settings, accounts, `session.json` and
  SQLite databases are where they are on the desktop.
- **Links and downloads.** External HTTP(S) links open in a separate tab,
  including the GitHub panic form. Mail links use the browser's mail
  handler. Explicit saves and file opens use a Blob and an anchor with
  `download`. The browser chooses the destination and can prompt or block
  downloads. Each album downloads as a single ZIP with numbered files in
  message order. Saving one item still downloads it directly. The client cannot
  tell whether the browser finished saving. HTML messages download as ZIP
  archives with their media. Downloads lists the client's own copies, in
  its storage. Clicking one downloads it again. Removing a copy
  leaves files saved by the browser alone. There is no folder button.
  Run `node --test web/*.test.js` to check the file handoff and crash log.
- **Data and Storage.** Cache cleanup operates on the client's files in
  the browser's storage. Downloads through the relay count as resources.
- **Recording.** Voice and video messages are recorded and encoded by the
  browser: see "Recording" below.
- **SQLite** is built with the tag `sqlite3_dotlk`: a browser has no file
  locks of a system, and SQLite locks a database with a directory beside
  it instead.
- **Telegram.** With no proxy gotd connects to `wss://*.web.telegram.org`
  (its `dcs.DefaultResolver` on js). SOCKS5 and MTProto proxies dial TCP,
  which a page cannot.
- **One thread.** Goroutines share the page's thread, and Go does not
  preempt one that computes without blocking: while it computes the page
  draws nothing. A call from JavaScript into Go returns only once every
  goroutine waits, so `memfs.js` answers Go's calls in a microtask, as
  Node does, never from inside the call.
  Messages are saved in transactions of ten with a timer between them
  (`webBatch` in `historycache`), so that a page of history does not hold
  the thread; other systems save all in one.

## Clipboard, dropped files and hot keys

This is in the Gio fork: `app/clipboard_js.go`, `drop_js.go`, `keys_js.go` and
`pagefiles_js.go`.

- **Pasting.** What is pasted comes with the page's "paste" event, which every
  browser gives without asking, over plain HTTP too. A read without such an
  event (a paste shortcut of the user's own) asks `navigator.clipboard`:
  Chrome asks for a permission, and Firefox shows a button of its own.
- **Files**, pasted or dropped, have no path in a page. They are copied to
  `/tmp`, in the page's memory, 4 MB at a time, and removed once sent or given
  up. A folder is not taken.
- **Copying.** Text, HTML beside it and PNG pictures. A browser lets a page
  write only shortly after a click or a key; one refused is told in the
  console. Safari wants it inside the event itself: only Ctrl+C and Ctrl+X are
  drawn so, and a "Copy" of a menu may fail there.
- **Dropping.** The browser gives the files only with the drop. Before it
  Chrome tells their types, and the areas are those of the desktop; Firefox
  and Safari tell none, and the area for media is offered as well. What is
  dropped beside a window is refused, or it would open in place of the client
  (`web/windows.js`). A Mini App's frame is another site's page: what is
  dropped there is between it and the browser.
- **Hot keys** go by the place of the key in a layout without Latin letters,
  as on the desktop. The browser is kept from its own at a combination only
  while something on the screen takes it, the user's own combinations
  included: Ctrl+K makes a link in the message field, and is the browser's
  elsewhere. F11 is the browser's in the main window.
- **What a browser keeps.** Ctrl+T, Ctrl+N, Ctrl+W, with Shift too, and
  Ctrl+Tab never reach a page in Chrome, so Ctrl+Shift+N, which clears the
  formatting, opens an incognito window there. Firefox keeps Ctrl+T, Ctrl+N,
  Ctrl+W and Ctrl+Shift+P, so the spoiler's shortcut opens a private window.
  Both are in the message field's formatting menu. Such combinations cannot be
  recorded in the settings either.

`TestPageInput` of `./web` checks these in `test.html` ("Tests in a browser").
Events made by a script are not the user's: try pasting and dropping by hand
as well.

## Decoder workers

Ship `sandbox.js`, `decoder.js`, `wallet-worker.js` and `oto-worklet.js`
from the same build beside the loader.
Allow workers from the page's origin. The server's existing script policy
allows this. The decoder bridge needs neither shared memory nor isolation
headers. Try `/?demo&demo-quiet&demo-open=sticker` and
`/?demo&demo-quiet&demo-open=video-sticker`. The two small sample stickers
are bundled for the web demo because its filesystem starts empty.

- The Go sandbox unpacks the embedded modules and caps their declared
  memory before asynchronous browser compilation. The page passes compiled
  modules to two dedicated workers. Each decoder has a separate instance.
  Go waits on the reply while the page can handle events. Lottie rendering
  and VP9 decoding each return a complete frame in one worker round trip.
  The H.264 video loop offers a sample and polls for a picture together.
  A delayed picture can come back without consuming the offered sample.
  The worker checks dimensions, packs the planes and transfers one buffer.
  Opus and AAC decode a packet and return PCM in one request. MP3, FLAC
  and WAV return a block of PCM per request plus any file reads.
  The desktop keeps its wazero implementation and compilation cache.
- A per-instance memory maximum applies during execution. Shared budgets
  charge initial pages before opening and reconcile growth after each
  operation. Concurrent growth may transiently exceed the shared budget.
  Excess closes the instance. The page terminates a worker on timeout,
  failing every instance on that worker. Opening a new instance replaces
  the worker. Browser timer throttling can delay a timeout.
- The worker supplies only the libc imports needed by the packaged codecs.
  For MP3, FLAC and WAV, WebAssembly JavaScript Promise Integration (JSPI)
  suspends the instance during range reads from Go. Without JSPI these
  formats require a complete input of at most 8 MiB. An outstanding host
  read relies on its source for cancellation. The pinned AVC and AAC
  binaries are available through the [relay](#the-relay).
- The wallet's engine does not run in these workers, and they get none of
  what it is given: secrets, the journal, requests to Telegram. It has a
  worker of its own ([The wallet](#the-wallet)). The memory filesystem and
  SQLite path are unchanged.

### Photos

Photos, stickers that are pictures, avatars and thumbnails are decoded and
scaled by the browser in a worker, `stills.js`, for
`internal/messenger/stills`. On Go's thread one photo of 2560×1707 held the
page for 150 to 300 ms, and the media viewer opens several at once; now it
is held for the copy of the pixels, 4 to 26 ms (Chrome, software
rendering). The worker ends after 30 s with nothing to decode. Pictures of
up to 64×64 pixels, what the worker cannot decode, and browsers without
`OffscreenCanvas` are left to Go. To compare the two decoders, build
`./internal/messenger/stills` as a test and open it in `test.html`.

### Videos in the viewer

The page's own `<video>` plays the videos of the media viewer: decoded on
Go's thread, they fell behind the sound. The element lies under the window's
canvas, which the viewer clears where the picture is
(`paint.PushWindowMask` of the Gio fork), so the controls, the caption and
the menus are drawn over it as over any picture. Gio cannot blur what is
under its canvas: below each plate lies an element with a `backdrop-filter`.
While the viewer closes, and in the editor, the canvas draws a still of the
video instead. This is `internal/messenger/ui/viewer_page.go` and
`viewer_page_js.go`.

The file is not downloaded first. `stream.js`, the page's service worker,
answers the element's requests for `stream/<token>/…` with what Go reads
(`pkg/player/stream_js.go`), up to 1 MiB at a time, and stores nothing of it.
It also keeps the page's own files ("[Without a network](#without-a-network)").
The page registers it once the client draws, or when the first video opens.
Service workers need HTTPS or `localhost`. The server must give `stream.js`
at the root of the client, as JavaScript, and the Content-Security-Policy
must allow `'self'` for scripts and media, as that of `cmd/web-build` does.

Without a service worker, or for a codec the browser does not decode, the
video plays in the decoder workers as before; the console says why. A page
starts no programs and picks no graphics card, so the settings have no
"External integrations" ([EXTERNAL_INTEGRATIONS.md](EXTERNAL_INTEGRATIONS.md))
and no "Hardware acceleration" here, and an external player chosen earlier is
not used.

`TestServeAnswersRanges` of `./pkg/player` checks the worker in `test.html`.

### GIFs, video messages and avatars

The page's `<video>` also plays the MP4 GIFs (in chats, the panel, the results
of inline bots and the viewer), the videos of avatars and profile photos, and
video messages, sound and all. `internal/pagevideo` puts them under the canvas.
Their files are in memory already, so each plays from a `blob:` address, with
no service worker; the Content-Security-Policy must allow `blob:` for media.

Laying a frame out does not tell where in the window a picture lands: the hole
is asked as the frame is drawn (`paint.PushWindowHole` of the Gio fork), and
the element is moved there. The frame always draws a still under the hole. The
still is what shows:

- while the place moves, as in a list that scrolls, and for 200 ms after. The
  page and the canvas do not move together. The video is paused meanwhile; a
  video message is heard on;
- inside a layer that fades or is blurred, where the canvas cannot be cleared;
- paused, and under the viewer, the info of a chat or an item held: the page
  shades what is under the canvas darker than Gio shades the rest.

One GIF in several places has an element for each. An element out of sight is
paused, and removed after 3 s. A video the browser does not decode plays in the
decoder workers. A video message just recorded is reviewed the same way, and
the camera is shown while it records (`pagevideo.OpenStream`).

### Recording

There is no FFmpeg in a page: `recorder.js` asks for the microphone and the
camera, and `recorder-worker.js` encodes with WebCodecs. The sound comes through
an AudioWorklet, `recorder-worklet.js`, never through the page's thread, so that
a busy frame drops none of it. Go makes the files: OGG for a voice message
(`opus.WriteOGG`), MP4 for a video message (`mp4.Mux`), which MediaRecorder
would give each browser's own way. Ship the three files beside the loader.

A camera, a microphone and WebCodecs need HTTPS or `localhost`. Without them a
voice message is chosen from a file, and a video message says that it cannot be
recorded. `Permissions-Policy`, if the server sends it, must allow `camera` and
`microphone`.

Encoders are tried with a few pictures and a bit of sound, as a browser says
that it has some that then fail. The first that works is taken:

- pictures: H.264 High, H.264 Baseline, VP9; of H.264 the browser's own
  encoder before the graphics card's, and the pictures are cropped in memory.
  What the GPU process does while it records can end it, and then every WebGL
  context of the page is lost ("CONTEXT_LOST_WEBGL: loseContext: context lost"
  in the console). The recording goes on over such a loss. Firefox reorders the pictures of
  High, which the file does not tell, so it records Baseline. Firefox on Linux
  encodes no H.264 in a locale whose decimals have a comma, and records VP9,
  which `pkg/vp9` plays outside a browser.
- sound: AAC, or Opus where the browser has no AAC encoder, as Chrome and
  Firefox on Linux have not. The client plays both.

To try it without a camera, start Chrome with
`--use-fake-device-for-media-stream --use-fake-ui-for-media-stream`, or
Firefox with `media.navigator.streams.fake` and
`media.navigator.permission.disabled` set.

### WebM stickers

A sticker is transparent and lies over the wallpaper, which the canvas draws:
a hole would show the page instead. The browser decodes it all the same, with
WebCodecs in a worker, `stickers.js`, and the canvas draws the pictures. The
colours and the alpha of a sticker are two streams of plain VP9, decoded
apart, so the browser needs no support of alpha in WebM. The worker scales the
frames and puts them together as `pkg/resample` does, up to three ahead of the
one shown; Go's thread is left with a copy of the pixels. Opening the stickers
panel full of video stickers held that thread for 3.1 s of 6 before, and 0.3 s
now (Chrome, software rendering).

Chrome gives frames as YUV. Firefox gives them converted to RGB, the alpha's
gray too, which the worker converts back. WebCodecs needs HTTPS or
`localhost`. Without it, or for a sticker the browser fails on, `pkg/vp9`
decodes in the decoder workers and scales on Go's thread as before; the
console says why a sticker failed. The worker ends after 30 s with no sticker
open.

To compare the two decoders, build `./pkg/vp9` as a test and open it in
`test.html` with `arg=-test.run=TestPage`.

### Emoji packs

Installing an emoji pack cuts its sprites into cells. `cells.js`, shipped
beside the loader, does it in a worker of its own: the browser decodes
each sprite and compresses its cells, and Go checks and writes the file.
The worker ends with the installation, or when it is cancelled or silent
for 30 s. A browser that cannot do this (no `OffscreenCanvas` or
`CompressionStream`) leaves it to Go, which holds the page for seconds.

### Fonts

A page sees no font of the system. The client carries the Go fonts: Latin,
Greek and Cyrillic, less some letters, as Vietnamese's.

**Fonts of other scripts** are downloaded when a text first needs one
(`internal/messenger/scriptfonts`): 71 Noto fonts, 31 MB together, most of them
under 200 KB, the four of Chinese, Japanese and Korean 4.5 to 8.3 MB.

- **What is asked for.** The shaper shows every text to the pictures of emoji
  before it looks for fonts (`text.EmojiImages`), and there the loader sees its
  characters. One that neither the client's fonts, nor the user's, nor those
  here have asks for the first font of the catalog with it. `index.json` tells
  what each has, so a character of no font asks for nothing, nor does an emoji.
- **Chinese, Japanese and Korean** write many characters alike in Unicode and
  differently on paper. The first of these languages in
  `navigator.languages` chooses the font; the client's own language is only
  Russian or English. Without one, kana in the text choose the Japanese font
  and hangul the Korean, otherwise it is the Simplified Chinese. A font that is
  here and has the character is used before another is downloaded, unless the
  user's languages prefer that one.
- **Where they are kept.** `~/.cache/komarugram-go/fonts`, checked against
  their size and SHA-256 before they are written. `used.json` beside them names
  the fonts of the last days: those needed within seven are read before the
  first frame, so that the history opens with the heights it had. The others
  wait for a text.
- **New fonts and the layout.** The themes are made anew with them, and all
  text on the screen is laid out once more, so they come in sets: at most one in
  two seconds. The set is a part of `fonts.Revision`, which the heights of
  messages are kept under.
- **No network.** A failed download is tried again after 15 s, then twice as
  long each time, up to half an hour, and once the browser is online. A
  file that is not the one of the catalog, or a server without the
  [relay](#the-relay), is not asked again before the next start.
- **Not there:** bold and italic, drawn regular; the shapes of Hong Kong, for
  which the Traditional Chinese font stands in.

`go run ./cmd/script-fonts` makes the catalog, from the commits of Noto's
repositories it names.

**Fonts of the user's own**, chosen in the settings, are copied to
`~/.config/komarugram-go/fonts/<hash>/<name>`: the page's file chooser gives a
copy in memory only. The copy goes when another font is chosen or the choice is
reset. No other setting keeps the path of a chosen file here: wallpapers and
themes are read at once, and programs are not offered.

### Playback after enabling the relay

In the maintainer's browser retest, emoji appeared and video displayed
frames, but the picture stayed still most of the time. The native client
using wazero played video visibly more smoothly. Music tracks remained
silent. These are observations from the session. No frame rate, codec
trace or audio error was captured. A separate in-process relay check
verified all four module downloads and nine distinct emoji files against
their SHA-256 digests.

Follow-up checks:

- The old H.264 loop needed 13 sequential worker exchanges to receive
  a single 4:2:0 frame, in addition to sending a sample. The current
  loop and timing results are described in [WEB_FOOTPRINT.md](WEB_FOOTPRINT.md#playback-and-frame-scheduling).
- The browser console confirmed that the script policy blocked Oto's
  blob URL. Ship `oto-worklet.js` beside the page from the same build.
  Oto now loads it from the page's origin without changing the CSP.
  A headless Chrome check with the server's CSP and an in-memory page
  measured the expected test signal after one click through `pkg/audio`
  and the worklet. A missing script reported an error to Go.
  The maintainer confirmed that a Telegram track was then audible,
  with frequent interruptions. See the [timing experiment](WEB_FOOTPRINT.md#playback-and-frame-scheduling)
  for the effect of UI redraws on audio and video.

### Audio playback

Each active playback gets a dedicated `komarugram-stereo` processor on
Oto's AudioContext. This includes music, voice and video messages, and
the viewer's MP4/AAC and WebM/Opus soundtracks. The browser mixes the
processors, so tracks can overlap. Browsers without AudioWorklet and
native builds keep the regular mixer.

For an Ogg Opus voice message at 1×, Go groups about 120 ms of compressed
packets per sandbox request. A MessageChannel carries mono 48 kHz PCM
from the decoder worker to the processor, which duplicates it to stereo.
The page handles controls and sends more input when the queue falls below
250 ms. Only frames actually consumed advance the position. Seeking
replaces the channel and discards decoder pre-roll and old queued samples.
The first speed change away from 1× closes that channel. The feeder
finishes any pending decoder request, seeks to the last reported
position and sends time-stretched stereo to the same processor for
the rest of that playback.

MP3, FLAC, WAV, AAC in MP4 or M4A, and Opus outside the direct voice
path use the stereo queue. Go reads the stream, resamples to 48 kHz and
applies tempo, fades and rhythm analysis. It transfers blocks of up to
2,048 stereo frames and refills when less than 250 ms of output remains.
The processor tracks output frames for refills and source positions for
the progress bar and video clock. Pause and volume changes apply to
queued sound. A seek discards the queue, including late replies from
before the seek. Playback ends when the processor drains the final block.

The [live account retest](WEB_FOOTPRINT.md#live-account-retest) confirmed
real-time Opus playback at 1× and responsive seeking. Video ran below
real time. In the [live MP3 retest](WEB_FOOTPRINT.md#live-mp3-retest)
with the stereo processor, music played smoothly while the client was
idle. Opening a dialog or switching chats could still interrupt playback.

In `/?demo&demo-quiet&demo-open=voice`, play the first voice row, pause
and resume it, seek along the waveform and change the speed. Let it
advance to the next message. Try the MP3 music row with its progress bar
visible, then scroll it out of view. Check rapid seeks, pause, volume,
speed changes and the transition to the next track. Try the M4A voice
message and a video, including a seek while paused. Run the processor
tests with `node --test web/oto-worklet.test.js`.

For a complete encoded track in memory, a browser player can use a
[Blob URL](https://developer.mozilla.org/en-US/docs/Web/API/URL/createObjectURL_static)
as the audio source and revoke it when the track is released. This
requires browser support for the container and codec. Starting before
the whole file arrives is a separate problem. Media Source Extensions
accept [buffers](https://developer.mozilla.org/en-US/docs/Web/API/SourceBuffer/appendBuffer)
in supported byte stream formats. Telegram download boundaries alone
do not establish a playable stream.

## Mini Apps

A bot's app opens in an `<iframe>` in a window of the page's
(`web/miniapp.js`), and talks to the client as in Telegram's web clients:
its SDK posts JSON to the parent. `internal/messenger/miniapps`
(`page_js.go`) serves it with the runner of the desktop client.

- **What the page does.** The main and the secondary button are under the
  app, Back is in the window's title bar with the header's color, for
  nothing can be drawn in another site's page. The app is told the frame's
  size, and full screen is the window filling the page. A popup of the app's
  is drawn over its page, inside its window.
- **What the client does.** The rest: inline queries, sharing a message,
  `sendData`, Telegram links. The client asks in its own window, so the
  app's folds to its title bar before it. The phone number, messages from
  the bot and the clipboard are asked about in a window over the app's; the
  browser may ask for the clipboard once more. A link to a site opens in a tab
  at once when the app was clicked.
- **What keeps it apart.** The frame is sandboxed: the app cannot replace
  the client's page, and one of the client's own origin is given none. A
  message counts only from the frame's own window, and is answered at the
  origin it came from. Camera, microphone, location and the clipboard are
  asked for by the browser.
- **Sites that refuse.** A site may forbid frames (`X-Frame-Options`,
  `frame-ancestors`), or allow only `web.telegram.org`: fragment.com and
  @BotFather's app do. The browser tells the page nothing of it, so an app
  silent for 6 s after loading gets a bar with a button that opens it in a
  tab. There it has its launch data, but no client to talk to.
- **What it keeps.** The browser keeps an app's data, apart from what the
  same site keeps in a tab. The accounts of the client share it, and the
  settings of Mini App storage do not reach it.
- **Not in a browser:** logging in to sites with Telegram, TON Connect, and
  trusted sites in a window of the client's.

The demo's app is `miniapp-demo/` beside the client, which `cmd/web-build`
writes from `pkg/miniapp`'s assets. It has the client's origin, so its frame
has none, and its `localStorage` is unavailable.

## The wallet

Money works as on the desktop: the balance and the history, the recovery
phrase, transfers from Money and from a chat. The engine is the same pinned
module, taken through the [relay](#the-relay); without a relay what needs
the engine fails, and the balance and the history still show.

- **A worker for each engine** (`web/wallet-worker.js`, started by
  `internal/messenger/wallet/engine_js.go`). It runs nothing else and ends
  with the engine, which wipes its memory first. The client compiles the
  very bytes whose SHA-256 it checked and hands the worker the compiled
  module, which is kept for a minute for the next engine. The limits are the
  desktop's: 128 MiB of memory, 2 minutes of computing. An engine that hangs
  or fails is ended with its worker, and the operation fails.
- **Waiting for the client.** The engine's imports are synchronous, and
  their answers (Telegram, the journal, the secret) are not. The worker
  leaves the call by an exception, asks, and runs the call again from its
  start in a new instance, with the memory of before it and with all answers
  given so far, the clock and randomness among them. So the client does each
  thing once, a submission too, and an engine that does not ask the same
  again is stopped. This needs neither JSPI, which Firefox lacks, nor shared
  memory, whose headers would break the frames of Mini Apps. It holds while
  the module has one changing global, its stack pointer:
  `TestEngineModuleCanRunAgain` guards a new build.
- **Requests** go through Telegram alone (`toncenter.performApiRequest`, on
  the DC of web files, as WebK does; `wallet.sendTransfer`). The desktop's
  direct request to toncenter.com, where Telegram's way fails, is left out:
  the page may not connect there, and it would tell that site who asks. The
  testnet is reached directly, so it is not here either.
- **A tab closed during a transfer.** The journal has the signed transfer
  before it is sent, and the client waits until the browser's disk has the
  journal (`historycache.Settle`). The next start finds the transfer open
  and asks for its outcome before it allows another. Where the client goes on
  in memory ([Storage](#storage)), transfers are refused. A private window
  that does give files, and data cleared or evicted by the browser, lose the
  journal with everything else.
- **What protects the secret.** The client keeps no recovery phrase: Telegram
  hands over the parts of the backup for each transfer, after the cloud
  password where the account has one, and the phrase is wiped after it. WebK
  keeps it on the device, sealed with a passcode or with a key of the
  browser's. What is kept here is the Telegram session, encrypted only with a
  master password set. For an account without a cloud password, whoever has
  the browser's profile has the session, and with it may get the phrase.
  Scripts of the page's origin can read all the client has in memory, as
  anywhere on the web.
- **Not in a browser:** TON Connect, for sites, Mini Apps and connected apps
  alike. Their requests are left for other clients to answer.

## Serving it elsewhere

Any static server will do, given:

- `messenger.wasm` as `application/wasm`; compressed if the server can
  (`Content-Encoding: gzip`, or Brotli). The loader's progress bar reads
  `X-Uncompressed-Length` when the length of the body is not the file's.
- `messenger.wasm.gz` as the file it is, with no `Content-Encoding`: the page
  downloads it first, and keeps it. Without it the page takes
  `messenger.wasm`, and does not open without a network.
- All files of one build and unchanged, by an optimizer of a CDN too, for they
  are checked; `files.js` and `stream.js` put there last; and
  `Cache-Control: no-cache`, so that a new build is seen.
- HTTPS.
- The headers `cmd/web-build` sends (`contentSecurity` in its source):
  scripts of the origin and `'wasm-unsafe-eval'`, connections to the
  origin and `wss://*.web.telegram.org`, frames of the origin and of any
  HTTPS site for the [Mini Apps](#mini-apps), and no other site with the
  client in a frame of its own. The page has no
  inline script. External fonts and favicons remain blocked. Public files
  needed by the client are available through the relay below.

## The relay

With `-serve`, the browser client requests public files from
`relay/HOST/PATH` beside the page. The server fetches `https://HOST/PATH`.
There is no discovery request at startup or global fetch override.
The server accepts GET and HEAD for exact files only, without query
strings. It checks redirects against the same list and forwards no cookies.

- Badge lists come from `peerbadges.Sources()`, including three named
  files in the KomaruGram gist. The relay caps each response at 8 MiB.
- The H.264 and AAC decoders, fastText and Gram Wallet come from the
  pinned URLs in `wasmmodule` (up to 64 MiB per download).
- The emoji list and WebP sheets come from the URLs in the built-in
  emoji catalog, each limited to its listed size. Packs with a Telegram
  archive still fetch that archive through the signed-in account.
- The [fonts](#fonts) of scripts come from the pinned URLs in the catalog
  of `scriptfonts`, each limited to its size.

The client checks the SHA-256 of modules, emoji files and fonts.
The sites see the server's IP address. Static hosting without a relay
and `-no-relay` leave these downloads unavailable. Deploy the server and
page together when updating the pinned files.

## Tests in a browser

`test.html` runs a package's tests the way the page runs the client:

```sh
out=$(go env GOTMPDIR); out=${out:-/tmp}/komarugram-web
GOOS=js GOARCH=wasm CGO_ENABLED=0 go test -c -tags sqlite3_dotlk -o "$out/account.test.wasm" ./internal/messenger/account
go run ./cmd/web-build -no-build -o "$out" -serve 127.0.0.1:8080
```

then open
`http://127.0.0.1:8080/test.html?bin=account.test.wasm&arg=-test.short&arg=-test.v`.
The output is in the console, and `window.goExit` is the exit code. Tests
that read `testdata` find nothing: the page's file system starts empty.
The Opus channel test embeds its own tone. Build `./pkg/opus` instead
of `./internal/messenger/account` and use `arg=-test.run=TestVoiceChannel`
to compare worker PCM with the regular reader after seeks.
Checked so: `account` (the Web Locks tests, `lock_js_test.go`, run only
here), `preferences`, `historycache`.

The wallet's engine: build `./internal/messenger/wallet` the same way as
`wallet.test.wasm` and open `/test.html?bin=wallet.test.wasm&arg=-test.v`,
without `-test.short`. The module comes through the relay; the keys are made
in the tests, and the provider is a fake. The worker alone, without a
browser: `node --test web/wallet-worker.test.js`.

For the window manager, build `./web` as `web.test.wasm` with the same
command and open `/test.html?bin=web.test.wasm&arg=-test.v`. The test
opens three Gio windows and checks raising, changing titles, minimizing,
restoring and closing from both the page and the application.
`TestPageSemantics` turns the support of screen readers on and presses a
switch through its element.

To exercise worker recovery and both bundled sticker formats under the
same CSP, build a second test binary in the directory served above.

```sh
GOOS=js GOARCH=wasm CGO_ENABLED=0 go test -c -tags sqlite3_dotlk -o "$out/sandbox.test.wasm" ./pkg/sandbox
```

Open `/test.html?bin=sandbox.test.wasm&arg=-test.v`. The timeout test
intentionally runs a loop in a worker for one second. A successful run
ends with `window.goExit === 0`. Verify the dependency graph separately
with `GOOS=js GOARCH=wasm go list -tags sqlite3_dotlk -deps ./cmd/messenger`.
It should contain no wazero packages. The similarly named
go-sqlite3-wasm/v6 supplies Go code generated ahead of time by wasm2go.
