# Calls

Calls between two people, with sound. Written on 27 December 2026.

**Nobody has talked over it yet.** The tests make two accounts call each other
over a fake Telegram, straight and through a fake reflector, with made-up
sound. A call with an official client, a real microphone and Telegram's own
reflectors are to be tried first ("To check").

| Where | What |
|---|---|
| `internal/messenger/model/call.go` | `Call` and its states, `Caller` |
| `internal/messenger/tgstore/calls.go` | The requests (`phone.*`), the updates, the states and their time limits |
| `internal/messenger/tgstore/call_media.go` | The connection and the sound of a call, joined |
| `pkg/tgcall` | What tgcalls does between signaling and packets, over [Pion](https://github.com/pion) |
| `pkg/talk` | The sound: the microphone, the packets put in order, the echo, the ring |
| `pkg/opus/call.go` | libopus both ways, in a sandbox |
| `internal/messenger/ui/call_card.go` | The card over the window; the button is in the chat's header |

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

## Missing

- **Video**, both ways. `tgcall` offers and takes VP8, tested with made-up
  packets; there is no encoder and decoder of VP8, no live camera and no
  place for the picture. A call asked for with video is taken with sound.
- Calls in a browser: `callsSupported` is false there, and no button shows.
- Android: a call ends with the client's process. There is no service of a
  call, no full-screen notification and no choice of the earpiece, and the
  sound comes from the loudspeaker.
- A choice of devices, the volume, signal bars, rating a call, group calls.

## To check

1. A call to and from Telegram for Android, iOS and Desktop.
2. The same with Peer-to-Peer off: through the reflectors.
3. A real microphone with loud speakers, and with headphones.
4. The other side on a mobile network: losses, and a change of network.

`KOMARUGRAM_CALL_LOG=1` has Pion log what it does. The log has the addresses of
both sides.
