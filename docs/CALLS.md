# Calls

Calls between two people, with sound and video. Written on 27 December 2026.

**Nobody has talked over it yet.** The tests make two accounts call each other
over a fake Telegram, straight and through a fake reflector, with made-up
sound and pictures. A call with an official client, a real microphone and
camera, Telegram's own reflectors and any call on a phone are to be tried
first ("To check").

| Where | What |
|---|---|
| `internal/messenger/model/call.go` | `Call` and its states, `Caller` |
| `internal/messenger/tgstore/calls.go` | The requests (`phone.*`), the updates, the states and their time limits |
| `internal/messenger/tgstore/call_media.go` | The connection, the sound and the pictures of a call, joined |
| `pkg/tgcall` | What tgcalls does between signaling and packets, over [Pion](https://github.com/pion) |
| `pkg/talk` | The sound: the microphone, the packets put in order, the echo, the ring |
| `pkg/talk/video.go`, `frames.go`, `codec*.go` | The pictures: the camera, the packets made frames, the codecs |
| `pkg/opus/call.go` | libopus both ways, in a sandbox |
| `pkg/vp8` | libvpx's VP8 both ways, in a sandbox |
| `pkg/camera` | The cameras, for calls and round videos |
| `pkg/phone`, `cmd/messenger/calls.go` | Android's service of a call, its notification and the earpiece |
| `internal/messenger/ui/call_card.go`, `call_sound.go` | The card over the window, the pictures, the volume and the devices; the button is in the chat's header |

## The connection

`pkg/tgcall` speaks version 2 of tgcalls' signaling, which its versions 8.0.0
and 9.0.0 have and every official client offers beside the newer. The wire
formats are those of `tgcalls/v2` (`EncryptedConnection`, `Signaling`,
`ContentNegotiation`, `ReflectorPort`).

gotd has a package for calls (`telegram/calls`), which is not used: it takes
the answer to its own offer for the other side's streams, passes over the
reflectors, and connects straight also where `p2p_allowed` is not set.

- **Reflectors.** Telegram's relays have a protocol of their own, and Pion
  knows TURN. Each reflector gets a TURN server inside the process, on the
  loopback, whose packets go through it (`reflector.go`). The places of the two
  sides at a reflector have names in signaling, and for Pion addresses of
  198.18.0.0/15, to which nothing is sent. Reflectors over TCP are not used.
- **Pion's lower layers.** `transport.go` joins its ICE, DTLS, SRTP and SCTP
  itself. The transports of `pion/webrtc` were used at first, and are not for
  use without its PeerConnection: a packet of a stream not agreed on yet
  stopped all of them for good, and nothing asked for lost packets, reported
  or measured the network. The numbers of the header extensions (2, 3 and 13)
  are those tgcalls has, by which an official client measures it as well.
- **Peer-to-Peer.** Where the privacy settings of either side forbid it,
  only the reflectors are used, and the other side is told no address. No
  STUN server but Telegram's is asked, and names among the other side's
  addresses are not looked up.
- **The key.** The caller commits to its part of the key before it sees the
  other's, and one that shows another is refused. The four emoji are on the card.

## The sound

- Frames of 20 ms, Opus at 32 kbit/s, each packet with a coarse copy of the
  one before it.
- The microphone (`voice.Listen`): WASAPI on Windows and OpenSL ES on Android,
  both opened for communications, so that the system cancels the echo where it
  can. Linux, macOS and Haiku read it with FFmpeg, as voice messages do, with
  more delay.
- The client cancels no echo itself. It turns the microphone down while that
  rises and falls as the speaker did up to half a second before
  (`talk/echo.go`): with loud speakers the two sides are not heard at once.

- Windows plays and records with its devices for calls, or with those chosen
  in the card (`voice.Devices`, `audio.SetDevice`), which are kept. Elsewhere
  the system chooses. The volume of the other side is up to twice what comes.
- "Weak connection" is shown while a good part of the sound is lost
  (`jitter.count`).

## The pictures

- VP8, 640x480 at up to 24 a second, 60 to 1500 kbit/s as the network takes
  (`cc/gcc`), at half the size where that is little. Frames the encoder has no
  time for are left out.
- libvpx in the sandbox takes some 19 ms a frame for both ways on a desktop
  processor. Android's own codecs are taken first there (`codec_android.go`);
  the sandbox is what is left where the system has none, or cannot be asked
  for a key frame, as Android 7.
- A packet that is missing is waited for 300 ms, over which it is asked for
  again. After that the frame is lost, and a key frame is asked for.
- The other side tells how its picture is held (the header
  extension 13), and it is turned here. One's own is sent upright, and shown to oneself
  as in a mirror if the camera is a front one.
- On Android the camera goes off while the window is out of sight, and the
  other side is told.
- While a phone shows the pictures its screen stays on, and the first time the
  sound becomes loud, but with a headset (`phone.Watch`).

## On Android

`pkg/phone` has a foreground service of a call, of the types `microphone` and
`camera`, with a notification with buttons, and over the lock screen for an
incoming call. The sound goes where calls do, by the ear or loud. The system
rings, and not where the phone is silent.

An incoming call comes only while the client runs: there is no push.

## Missing

- Calls in a browser: `callsSupported` is false there, and no button shows.
- Sharing the screen, rating a call, group calls. Of the other
  side's camera and shared screen the one that came first is shown.
- A choice of the devices but on Windows; of the camera, only "another one".

## To check

1. A call to and from Telegram for Android, iOS and Desktop.
2. The same with Peer-to-Peer off: through the reflectors.
3. A real microphone with loud speakers, and with headphones.
4. The other side on a mobile network: losses, and a change of network.
5. Video both ways, from each camera, with the phone held each way.
6. On a phone: a call that comes over the lock screen, one that goes on in the
   background, the earpiece and the loudspeaker, how warm a minute of video
   makes it.

`KOMARUGRAM_CALL_LOG=1` has Pion log what it does. The log has the addresses of
both sides.
