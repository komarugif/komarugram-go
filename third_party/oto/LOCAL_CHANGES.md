# Local oto changes

Base: [oto](https://github.com/ebitengine/oto) v3.5.1, the version the root
go.mod still requires; the root go.mod selects this copy with a `replace`.
The copy is the module as the module cache has it, with the changes below.

To compare again: `go mod download github.com/ebitengine/oto/v3@v3.5.1`, and
`diff -r` its directory (`go env GOMODCACHE`) with this one, without this
file.

Haiku's build (`cmd/haiku-build`, `docs/BUILD_HAIKU.md`) does not use this
copy: it patches oto v3.5.1 from the module cache with
`docs/haiku/oto-v3.5.1.patch` and names that in a `go.work`, whose
`replace` wins over go.mod's. Haiku's driver is the patch's own, and has
no PulseAudio or WASAPI in it.

## Suspend lets go of the system's stream

Upstream, `Context.Suspend` on PulseAudio and on WASAPI only stops feeding
the stream: the PulseAudio stream stays started and uncorked, playing
nothing, and the WASAPI client stays started. A desktop tells whether an
application plays sound by its streams, and so took an idle client for one
playing: Plasma's task manager kept its loudspeaker over KomaruGram's
window (it shows it while a stream of the process is not corked:
plasma-desktop `applets/taskmanager/qml/Task.qml`, `playingAudio`). Here
Suspend lets go of the stream, as the AudioQueue driver of macOS already
did (`AudioQueuePause`), and `pkg/audio` suspends the output half a second
after the last sound, as Telegram Desktop closes its device.

- `driver_pulseaudio_unix.go`: Suspend deletes the playback stream, and
  Resume makes a new one and starts it (`Start` waits for the server to
  play it, about the stream's latency), as Telegram Desktop closes its
  device; `pactl list sink-inputs` shows no stream of the process while
  suspended. Calls are serialized by `ctl`. Each stream's reader carries
  its generation (`gen`): a deleted stream's reader, which may still be
  filling a request of before, ends (`pulse.EndOfData`) instead of taking
  what the players have from the new one.

  `jfreymuth/pulse`'s `PlaybackStream` cannot be corked and uncorked, and
  the first version of this change, which tried, broke playback:
  - Its reader drops what the server asks for while the stream is paused
    or stopped, and the server does not ask for it again: a stream paused
    (`Pause`) and resumed (`Resume`) starves.
  - An uncork, by `Resume` or asked of the server directly, gets a
    `Started` from the server that only `Start` receives: the client's
    dispatch blocks on it for good, and with it every reply.
  - `Stop` then `Start` does resume, but `Start` asks for a buffer of its
    own besides the one the server asks for after its flush, and after a
    few rounds the client sent the server many times what it played: the
    sound skipped through, as if played several times fast (up to 24
    times, measured on the frames read). `pkg/audio`'s
    `TestOutputKeepsItsRateOverIdles` plays through rounds of it.
  A new stream starts the count of requests afresh.
- `driver_wasapi_windows.go`: Suspend stops the client and drops what it
  holds (`IAudioClient::Stop`, `Reset`), so that the session is inactive for
  the system; Resume starts it (`AUDCLNT_E_NOT_STOPPED`, from a client made
  again since, is no error) and signals the render loop's event, so that a
  client that failed to start fails the loop's next write and is made
  again. A client made again while suspended, after a switch of the
  device, is not started until Resume. The stop takes the render loop's
  lock, to keep off a write between `GetBuffer` and `ReleaseBuffer`.
- `api_wasapi_windows.go`: `IAudioClient2.Reset`, and
  `_AUDCLNT_E_NOT_STOPPED`.

Not changed: ALSA (`driver_alsa_unix.go`, used on Linux when no PulseAudio
or PipeWire server answers) only stops feeding the device still, as upstream
explains (`snd_pcm_pause` is not supported by all devices, `snd_pcm_drop`
can hang); WinMM, the fallback of Windows without WASAPI; macOS and iOS,
which pause their AudioQueue already; Android, the web and the consoles.
