# Video chats and live streams

Video chats of groups and live streams of channels. What is here, how its parts
hang together, and what is still to come. Calls between two people and encrypted
conferences are not planned.

## Where things are

| Part | Where |
|---|---|
| Data and interfaces the UI reads | `model/group_call.go`: `GroupCalls` (a call, its members, what may be done with them), `CallSession` (the account's own presence), `CallPresence` |
| Telegram | `tgstore/group_calls.go` (reading, updates and their versions, pages of members), `group_call_actions.go` (what changes a call) |
| Demo | `mockstore/group_calls.go`: a video chat the account manages, a big one, a live stream, a scheduled one. `ShowCall` and `ShowPresence` set any state for tests and renders |
| Interface | `ui/call_bar.go` (the bar over a chat, the strip, the mark in the list), `call_room.go`, `call_dialogs.go`, `call_window.go`, `call_owner.go` |
| Connection | Not here yet: it needs a version of the gotd fork that is not out |

## The model

A `GroupCall` is a snapshot: it is not changed once given out. `CallMark` is what
the flags of a chat tell without a request, for the list of chats.
`LoadGroupCall` reads a call and the first page of its members,
`MoreCallMembers` the next one. `WatchGroupCall` tells of changes to one chat's
call, for the room, which may outlive the main window.

Updates of members carry a version. One that follows the version known is applied;
one before it is dropped, but for what does not count versions; after a gap the
call is read anew. The rules are Telegram Desktop's (`Data::GroupCall`).

`CallSession()` is nil where the client cannot enter a call: **today that is
every real account**. The room then shows who is there, and tells beside its
disabled button why.

## One room

`Calls` (`call_owner.go`) belongs to the client, not to a window or an account: the
account is in one call at most, and a second asks to leave the first. A
`callPlace` is the call it is at: with its room shown, or gone into. It is let go
of when neither is so.

- The room is a window where the client can open one, and a page over the main
  window elsewhere (`Services.OneWindow`, a phone). Both draw a `callRoom`.
- While the account is in a call, the strip over the pages of every main window
  tells of it, with the microphone and the way out.
- **Closing the room's window does not leave the call.** A system asks nothing
  before it closes a window, so the main window comes to the front and asks. With
  no main window left the call is left.
- A client that locks closes the room and turns the microphone off; what is heard
  goes on. An account that stops leaves its call.
- Work goes off the frame by `callJobs.run`, and its result comes in a frame.

The space bar speaks while it is held in the room, and 250 ms after. The room asks
for the key before its buttons, or the one with the focus would be pressed. A window
that loses the keyboard turns the microphone off: it hears of no release.

## Privacy

Reading a call and its members does not show the account in it. Entering does, in
Ghost Mode too, and the dialog before the first entering says so. The `-read-only`
client refuses all that enters or changes a call.

## To come

1. Broadcasts watched in parts: streams from programs, big chats.
2. Listening: the desktop's transport, one mixer for all who speak; music pauses.
3. Speaking: the Opus encoder; echo and noise are yet to be decided.
4. Watching video: tiles, pinning; the codecs are yet to be decided.
5. The camera.
6. Management: starting and scheduling, the key of a stream, invitations and the hash
   of a link to speak, the title, muting those who come.
7. The browser.
