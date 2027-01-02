# Telegram layer 239

The port starts at KomaruGram-Go `6d87847a`, after group management merged.
The references for this pass are [Desktop 7.6.0](https://github.com/telegramdesktop/tdesktop/tree/2955f0e)
and [Android 13.5.0 (7494)](https://github.com/DrKLO/Telegram/tree/6121048).
Both declare layer 239. The older comparisons in the feature documents
refer to the versions used for the original research.

## Protocol and storage

- The [gotd fork](https://github.com/komarugif/td/commit/c9422f481ca563a8cc472a3ae01c454ce6d4b62e)
  includes [gotd/td#2078](https://github.com/gotd/td/pull/2078) at
  `881fc551`. The update classifier template handles the two possible
  sequences of `updateDeleteMessagesUpTo`. A channel peer uses channel
  pts and a user or basic group uses common pts, as in Android's
  `MessagesController.getUpdateType`. Changing the replace directive
  changes the schema while the required gotd tag remains v0.180.0.
- A deletion covers positive server IDs through max_id inclusive. With
  top_msg_id it covers only that topic, including General (1). The store
  remembers the highest bound per scope during the session so an older
  page cannot reintroduce a message. The cache processes existing rows
  in batches. The same retention choice as for individual server deletions
  applies, including the exception for bots. Clearing a chat locally
  continues to discard even retained copies.
- Attached speech text is kept separately from captions, including in
  ephemeral messages, welcome templates and inline media. Desktop's
  `IsSavedTranscription` excludes timed media. Voice timestamp offsets
  are stored as UTF-8 byte positions. Video messages ignore timestamps.
  Desktop 7.6 previews saved transcripts in two lines. KomaruGram uses
  Desktop's compact request button for the attached text, keeping the
  recording at its usual height when collapsed. The arrow and A sit
  beside the waveform or float beside a video message. The up arrow
  hides the text. A voice message shows its sent time beside the
  duration when both fit.
  Voice previews use the microphone icon. Offline search index version 2
  indexes the transcript. Search hits open with the transcript expanded.
  Displaying an attached transcript needs no RPC or model download.

## Channels gone on further than updates tell

`updateChannelTooLong` names a channel whose missed updates come with its
difference. gotd keeps the update to itself and asks for the differences
of two channels at a time, so after a long absence the chat list took its
order one chat after another. `Store.Watch`, before the updates manager,
and `Store.Middleware`, on the answers to `updates.getDifference`, see
the update first, without a change to the fork
(`internal/messenger/tgstore/top_hint.go`).

- `last_msg_id` and `last_msg_date` give the chat its place in the list at
  once, and `last_message` its preview. Desktop 7.6 uses only the first
  two, and asks for each message with `channels.getMessages`; where the
  message is missing, KomaruGram asks for all of them in one
  `messages.getPeerDialogs`.
- `read_inbox_max_id` and `read_outbox_max_id` move the read marks. The
  unread count becomes 0 where all the client knows of is read; the
  messages of the difference after the mark count themselves, and those
  before it neither count nor notify.
- The message is only shown. It is not kept in the history, which has no
  gaps, and not taken for the chat's newest, so the same message of the
  difference is new. The chat keeps what it showed under the hint, and
  goes back to it if the message is deleted first.
- After `updates.channelDifferenceTooLong` no messages come at all. The
  chat's last message, read marks and unread count are then read from its
  dialog; before, they stayed old until the list was loaded again.

## Accounts paused for their SIM card

Telegram may pause an account with an Indian number until its SIM card is
confirmed on a phone (`account.simBindState`, in the schema since layer
237). Requests are then refused with 401 `SIM_BIND_REQUIRED`, which gotd
takes for a lost authorization and stops. `Store.Middleware` turns it into
`model.ErrSimPaused` before gotd sees it, and `Store.RunUnpaused` ends what
runs on the connection but keeps the connection, for `updateSimBindState`
(`internal/messenger/tgstore/sim_bind.go`). The state is asked for on
connecting, after a refusal, every five minutes while paused and when the
user asks; the state decides, as in Android's `SimBindController`. Once the
card is confirmed the account connects anew.

The user is told in a dialog, with a bar over the chats and one in place
of the message field (`ui/frozen.go`); saved chats stay readable, where
Desktop covers the window. A limited account (403 `SIM_BIND_LIMITED`) has
the bar over the chats alone. Confirming the card needs a phone's SIM
reader and is not ported.

The tests answer for Telegram, since no such account is at hand. The
pause was also run once against gotd's own MTProto test server
(`tgtest`), which is not in the repository: it needs modules `go.mod`
does not have.

## Server transcription

For voice and video messages without attached text, clicking the arrow
and A requests `messages.transcribeAudio`. Only the peer and message ID
are sent. Local, secret, scheduled, deleted and timed recordings are
excluded. Premium users and sufficiently boosted supergroups have access.
Other requests follow Telegram's weekly trial, duration limit and cooldown.
The client saves the balance and reset time when Telegram reports them.

The store shares requests and results across windows of the same account
and between a topic and its parent chat. Each `updateTranscribedAudio`
replaces the partial text for the matching peer, message and transcription
ID. Closing the text leaves the request running. After two minutes without
an update the user can retry. There is no automatic retry.

During voice playback, the current word is highlighted if the attached
or server transcript has timestamps. Video messages ignore timestamps.
A finished server transcript can be rated with
`messages.rateTranscribedAudio`. The client remembers the rating only
after Telegram accepts it. The last 256 requests and results stay in
memory for the session, outside message history, previews and offline search.

The store tests use a simulated Telegram API. To render attached and
server transcripts, run `go run ./cmd/render-all -only '^transcripts-' DIR`.
Recognition of voice messages was checked live by the maintainer; of video
messages it was not. For a live check, use a test account with Premium or
an available trial. Expand a recording, collapse it before completion,
then reopen it and rate the result. A new request may consume a free transcription.

## Shaped video messages

Video messages keep shape changes from the first 1024 display events.
Events with equal PTS retain their wire order. The player reads the
video track's own clock from the MP4. A poster shows the initial shape.
An ordinary video message without shape changes keeps its full circle.

The chat, floating player and viewer use the same outline. The four
profiles are circle, heart, rounded hexagon and squircle. A change can
be instant or follow the spring used by Telegram Desktop. A new transition
starts from the visible mix, including after a seek. The progress line
and its drag handle follow that mix. The outline is 36 quadratic curves,
whose points are mixed as the shapes are. In the web build the canvas clips
the opening over the browser's video element. An external player receives
the original file without the Telegram mask.

Run `go run ./cmd/render-all -only 'round-shapes' DIR` to see the four
shapes, a transition, the floating player and the viewer strip.

## Undo

As in Desktop 7.6, a toast offers to undo an action for five seconds
(`ui/undo.go`). Some actions wait and are asked of Telegram only then:

- Deleting or leaving chats and clearing histories, one or several. The
  chats leave the lists of every window at once and what was typed in
  their fields is kept for the undo. A clearing asks for no message newer
  than those hidden (`max_id`), but in a live check of a private chat what
  came during the five seconds was deleted too, so Telegram does not seem
  to keep to the bound there. Desktop sends 0 for private chats and basic
  groups, and 7.6 deleted the new messages in the same check. This is left
  as it is. Basic groups and supergroups were not checked.
- Unpinning a message or all of a chat's. Refused, they show again.
- Removing a folder, with the chats left along with a shared one. It keeps
  its place, also when the others are put in another order meanwhile. Desktop
  undoes this for shared folders only.
- Deleting messages for the account alone. Desktop leaves Saved Messages
  out of this and KomaruGram does not. Deleting for everyone is not put
  off, so that nobody reads the messages meanwhile.

If Telegram refuses, they show again. Quitting before the time is up
deletes nothing. Closing a window while the account stays connected
does not cancel the deletion.

Others are done at once and reversed:

- Archiving and unpinning chats, one or several. They return to their
  places among the pinned chats. Desktop does not undo unpinning chats.
- Hiding the pinned messages of a chat.
- Removing a sticker set, in its dialog, which closes. Desktop puts this off
  for 2.75 seconds; here the set is added again and the sets put in the order
  they had, as Telegram makes a set added the first.
- Taking a file out of those to send, while their dialog is open. The last
  one closes it and is not offered.
- Bans and restrictions, from the dialog that deletes messages and from
  the member lists. Just before restoring, the client asks for the
  participant again and leaves alone what another admin changed. Someone
  banned can join again but is not brought back. There is no undo for an
  admin dismissed by the ban, for several people banned from the member
  list at once, or for a member removed from a basic group.

Ctrl+Z does what the button does. In the chat's message field it is the
field's own once something was typed there since.

For a live check, use a test group and a second account: ban, undo and
look at the member's permissions. Clear a supergroup's history, have the
other side write within five seconds and see whether the message stays.

## News

- Desktop's New posts button and the `refresh` flag of `feed.getForYou` were
  tried and taken out: they brought posts already seen
  ([NEWSFEED.md](NEWSFEED.md)).
- A channel opened from For You goes on translated, and the translation
  without Premium follows the server's two keys
  ([TRANSLATION.md](TRANSLATION.md)).

For a live check, turn on the translation of For You and open a channel
from a post translated.

## Remaining work from the 7.6 notes

| Area | Next check or change |
| --- | --- |
| Undo | Telegram Desktop also undoes deleting topics, contacts and chat links, which the client cannot delete yet. |
| Speech | On-device recognition is in, while recording too ([EXTERNAL_INTEGRATIONS.md](EXTERNAL_INTEGRATIONS.md#speech-recognition)). What is left is in `docs/TECH_DEBT.md`. |
| Video messages | Handle dual-camera track maps and picture-in-picture layouts. Check server availability before adding shape controls to recording. |
| Other protocol changes | Review agent bot settings. Collectible usernames are linked to a profile, a channel or a group (`ui/collectible_link.go`); the wallet and the bots, which take a payment, are not done (`docs/TECH_DEBT.md`). The Gift Market is in (`tgstore/gift_market.go`): browsing and buying; selling and offers are not (`docs/TECH_DEBT.md`). |
| History and dialogs | Selecting several chats in the list was in before (`ui/chatlist_selection.go`). Plain mode is in (`docs/UI_COMPONENTS.md`, "Plain messages"). |

For a live check, receive a voice and a video message with attached text,
then reopen offline and search for a word in the transcript. Use a test
forum to verify a remote deletion in one topic while another stays open.
