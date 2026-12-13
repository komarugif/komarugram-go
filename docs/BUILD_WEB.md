# The messenger in a browser

Experimental. The same `cmd/messenger`, built for `GOOS=js GOARCH=wasm`,
runs in a browser's page: Gio draws it into a WebGL canvas, gotd connects
to Telegram over WebSocket, and SQLite keeps the history as it does on the
desktop. Everything the client keeps lives in the page's memory: closing
or reloading the tab loses the session, the history and the drafts. Why
it is built this way, and what is still to do, is in
[PORT_BROWSER.md](PORT_BROWSER.md).

Checked in Chrome 159 on Linux (headless, SwiftShader). Firefox, Safari
and mobile browsers are not checked.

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

`127.0.0.1` and `localhost` are secure contexts; any other address must
be HTTPS, or the browser withholds Web Locks and the client does not
connect (below).

**Known issue: the tab hangs after signing in.** The decoders of animated
stickers, emoji and audio run interpreted inside the client's WebAssembly,
a hundred times slower than on the desktop, on the page's only thread:
see [PORT_BROWSER.md](PORT_BROWSER.md#open-the-tab-hangs-after-signing-in).
The demo stays usable.

`-names` keeps the names of the functions in the WebAssembly, for profiles
and stacks in the browser's developer tools. In a virtual machine Chrome
may have no WebGL: start it with `--use-angle=swiftshader
--enable-unsafe-swiftshader`, which draws on the CPU.

## Signing in with a real account

Every sign-in is a new authorization of the account, listed in Telegram's
Devices, and closing the tab does not end it: log out in the client's
settings first, or end it from another device. The page asks before it is
left or reloaded.

**Without a code.** The button in the sign-in's corner beside the proxy
adds the accounts of a Telegram Desktop tdata zip, as `-tdata` does on the
desktop: the page's file chooser copies the archive into its memory, and
the first account opens at once. As everything else, it is gone with the
page: the next one takes the archive again, not a code. The key is the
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
While everything is in memory two tabs never share a key, but the lock is
there for when sessions are kept.

## How it runs

- **Files.** Go's `os` calls `globalThis.fs` in a browser, as Node's `fs`
  module; `wasm_exec.js` puts there a stub that fails every call.
  `web/memfs.js`, loaded before it, is a file system in memory in its
  place, so the client's settings, accounts, `session.json` and SQLite
  databases are where they are on the desktop (`HOME` is `/home/web`).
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

## Serving it elsewhere

Any static server will do, given:

- `messenger.wasm` as `application/wasm`; compressed if the server can
  (`Content-Encoding: gzip`, or Brotli). The loader's progress bar reads
  `X-Uncompressed-Length` when the length of the body is not the file's.
- HTTPS.
- The headers `cmd/web-build` sends (`contentSecurity` in its source):
  scripts of the origin and `'wasm-unsafe-eval'`, connections to the
  origin and `wss://*.web.telegram.org`, no frames. The page has no
  inline script. What the client fetches from elsewhere on the desktop
  (emoji packs, fonts, favicons) is refused under it, and the client goes
  on without it; the badges' lists come through the relay below.

## The relay

A browser refuses a page what other sites do not allow it (CORS), and the
page's CSP refuses the rest. The lists of the badges beside names
(`internal/messenger/peerbadges`) are read from AyuGram's, exteraGram's
and KomaruGram's servers, as the desktop client reads them, so with
`-serve` the server fetches them for the page:

- `GET /relay/` lists the addresses it fetches: `peerbadges.Sources()`,
  AyuGram's and exteraGram's lists, and the files of KomaruGram's gist.
- `GET /relay/https/HOST/PATH` is `https://HOST/PATH`, when it is one of
  them. Anything else is refused before the site is asked: another file
  of the site, a step out of the gist (`..`, escaped dots or slashes),
  another method than GET and HEAD, a redirect elsewhere. It passes on
  the body (at most 8 MiB), its type and its validators, no cookies.

The loader asks `relay/` before it starts the client, and sends the
client's fetches of those addresses there (`window.fetch`, which Go's
`net/http` calls for each request). A server without a relay, or
`-no-relay`, answers no list, and the client goes without the badges.
The relay is not a proxy for anything else; what it fetches is public,
and the sites see the server's address instead of the browser's.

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
Checked so: `account` (the Web Locks tests, `lock_js_test.go`, run only
here), `preferences`, `historycache`.
