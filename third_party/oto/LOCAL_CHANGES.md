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

## Browser audio worklet

The page's script policy blocks the blob URL upstream creates in
`driver_js.go`. The processor now lives in the client's
`web/oto-worklet.js`, served beside the page by `cmd/web-build`.
The driver passes the channel count and buffer size in frames through
`processorOptions`. Keep the script and driver together when updating Oto.

The driver tries to resume immediately in case the initiating input
event has already passed. It retries on input while suspended. The ready
channel closes when the context is running and the node is connected,
or when module loading fails. In the latter case Context.Err reports
the failure.

The js driver also exposes `Context.NewWorklet` to connect a second
processor on the same AudioContext. At normal speed Ogg Opus voice
messages receive PCM directly from the decoder worker. The browser
mixes their output with ordinary Oto players. The client keeps the
same suspend and resume accounting for both paths.

## A stream of a call

`Context.SetVoice` has Android's driver open its stream anew as one of a call
(`Usage::VoiceCommunication`): it then sounds where calls do, by the ear, in a
headset or loud, and at their volume, and the system's echo canceller knows of
it. WASAPI's goes to the default device for communications meanwhile. Other
drivers do nothing. Changed: `context.go`, `driver_android.go`,
`internal/oboe/binding_android.{go,h,cpp}`, `driver_windows.go`,
`driver_wasapi_windows.go`, `api_wasapi_windows.go`.

## A device chosen

`Context.SetDevice` has WASAPI play on a device of the client's choice, and on
the system's default again while that one is away. Other drivers do nothing.
Changed: the same files but for Android's.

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

The changes are those of a patch reviewed on Windows against oto v3.5.1
(the PR to ebitengine/oto is not sent: deleting the stream suits a client
that suspends only after half a second of silence, less a library whose
users suspend in the middle of a sound). Only the headers' notes differ.

- `driver_pulseaudio_unix.go`: Suspend deletes the playback stream, and
  Resume makes a new one and starts it (`Start` waits for the server to
  play it, about the stream's latency), as Telegram Desktop closes its
  device; `pactl list sink-inputs` shows no stream of the process while
  suspended. Audio the server still held is dropped. `ctl` serializes
  Suspend and Resume; `mu` guards the stream, and the reader checks under
  it that its stream is still the context's before it reads the mixer, so
  that a deleted stream's reader, late with a request of before, ends
  (`pulse.EndOfData`) instead of taking the new stream's sound. `mu` is
  let go of before `Start` and `Close`, which wait on the reader. `Err`
  asks the attached stream's `Closed`, which is synchronized, and not its
  `Error`, which `Start` writes unsynchronized.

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
- `driver_wasapi_windows.go`: Suspend stops the client, so that the session
  is inactive for the system (its volume mixer), and Resume starts it.
  `Stop` keeps the frames queued, so that Start goes on from them: after
  half a second of silence, up to about 80 ms of silence before the next
  sound. The flag and the client's Stop or Start are one task on the COM
  thread, under the lock the render loop writes under (`m`, which the
  flag's condition shares), so that a Suspend and a Resume that cross
  cannot leave the flag and the client apart, and a stop does not land
  between `GetBuffer` and `ReleaseBuffer`. The render loop checks the flag
  under that lock before it writes, so that an event got before Suspend
  does not fill the stopped client, and so does the restart's loop before
  it reads the mixer. A Stop or Start that fails is kept (`controlErr`)
  for the render loop's next write, which a failed Start wakes with the
  client's event: the loop's own handling of errors makes the client
  again, even when the device would signal no more. The event is closed
  on the COM thread too. A client made again while suspended, after a
  switch of the device, is not started until Resume.

Checked on Windows 10 (amd64): the session goes inactive about 500 ms
after the last sound and active again within 10 ms of the next, through
200 crossed Suspend and Resume calls per run, ten runs; the mixer is read
at 1.000 times real time after eight rounds; a Start that fails with
`AUDCLNT_E_DEVICE_INVALIDATED` makes the client again. Not checked there:
a device unplugged, the audio service stopped.

Checked on Linux (PipeWire 1.6, its PulseAudio server): the review's
rate check, eight rounds of a doubled Suspend and Resume with the mixer
checked to take nothing while suspended, reads the mixer at 0.99 times
real time, under the race detector; `pactl` sees the sink input go at
every Suspend and come back at every Resume.

The server going away while a stream is deleted or made broke
`jfreymuth/pulse` v0.1.3's streams (a panic in `Close`, a `Start` that
never returned: 14 times in 40 runs that killed a server of the test's at
a random moment); the copy of it in `third_party/pulse` mends them
(`third_party/pulse/LOCAL_CHANGES.md`), and the same runs end clean.
Upstream's driver does not reconnect either: the sound is gone until the
client starts again. `Err` asks the client too (`Client.Closed`, added
there), so that it tells of the lost connection while no stream is
attached, between a Suspend and a Resume.

Not changed: ALSA (`driver_alsa_unix.go`, used on Linux when no PulseAudio
or PipeWire server answers) only stops feeding the device still, as upstream
explains (`snd_pcm_pause` is not supported by all devices, `snd_pcm_drop`
can hang); WinMM, the fallback of Windows without WASAPI; macOS and iOS,
which pause their AudioQueue already; Android, the web and the consoles.
