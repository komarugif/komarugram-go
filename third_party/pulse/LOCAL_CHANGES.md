# Local pulse changes

Base: [jfreymuth/pulse](https://github.com/jfreymuth/pulse) v0.1.3, the
version the root go.mod still requires (oto's PulseAudio driver uses it);
the root go.mod selects this copy with a `replace`. The copy is the module
as the module cache has it, with the changes below.

To compare again: `go mod download github.com/jfreymuth/pulse@v0.1.3`, and
`diff -r` its directory (`go env GOMODCACHE`) with this one, without this
file.

## A stream's end is safe when the server goes away

oto's driver (`third_party/oto/LOCAL_CHANGES.md`) deletes its playback
stream half a second after the last sound and makes a new one for the next,
so it closes and starts streams often, where upstream oto starts one stream
once. When the server went away (killed, or restarted) while a stream was
being closed or started, upstream's streams broke. Tried 40 times against a
PulseAudio server of PipeWire's own on a socket of the test's, killed at a
random moment of a loop of oto's Suspend and Resume:

- `PlaybackStream.Close` closed the stream's request channel after checking
  `Closed()`, and the client's handler of the closed connection closed it
  too: a panic, `close of closed channel` (4 times in 40).
- `PlaybackStream.Start` waited for the server's `Started` with no end, and
  a server gone sends none: Start hung, and with it oto's Resume and every
  call after it (10 times in 40).

With the changes, the same 40 runs (the test built with the race detector)
end with no panic, no hang and no race; oto's `Err` tells of the lost
connection after it.

- `playback.go`: the request channel is closed once, by `shut`, which both
  `Close` and the handler of the closed connection call, and is sent on by
  `ask` only, which sends nothing once it is closed: `requestMu` guards
  both. `shut` also closes `done`, and `Start` waits for `Started` or for
  `done`. `Start` moves the stream from idle to running only if it is
  still idle (`stateMachine.swap`), so that a stream lost meanwhile stays
  lost and sends no request. A stream the server made just before the
  connection closed, which the handler could not see among the client's
  streams, is lost at once (`NewPlayback`, by `Client.closed`).
- `client.go`: the handler of the closed connection sets `closed` and shuts
  the streams with `shut`; a request of the server is passed on with `ask`.
  `Client.Closed` reports the lost connection, for oto's `Err` to tell of
  it while no stream is attached. It is set by the client's dispatch, a
  moment after a request in flight failed with `EOF`.
- `stream.go`: `stateMachine.swap`.

Not changed: recording (`record.go`), which KomaruGram does not use (voice
messages are recorded by FFmpeg), and the stream's volume events.
`go vet` reports struct tags in `proto/op.go`, and `gofmt` a file under
`.github`, as on upstream's copy.
