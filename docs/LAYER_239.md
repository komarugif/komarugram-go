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
For a live check, use a test account with Premium or an available trial.
Expand a recording, collapse it before completion, then reopen it and rate
the result. A new request may consume a free transcription.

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

## Remaining work from the 7.6 notes

| Area | Next check or change |
| --- | --- |
| Undo | Start with hiding pins and archiving. Preserve pin order. Defer destructive calls until timeout and cover cancellation, replacement and shutdown. |
| Speech | Choose a runtime and models for on-device recognition while recording. |
| Video messages | Handle dual-camera track maps and picture-in-picture layouts. Check server availability before adding shape controls to recording. |
| News | The current path uses feed.translatePosts. Check the client paths that use messages.translateText before adding a news ref. Review non-Premium translation gates. |
| Account | Exercise the restricted SIM state with a fake server, including reconnect and notification suppression. |
| Other protocol changes | Review staked wallet balances, channel top-message hints, collectible usernames, agent bot settings and gift resale. |
| History and dialogs | Plan plain mode and multi-selection separately from the protocol upgrade. |

For a live check, receive a voice and a video message with attached text,
then reopen offline and search for a word in the transcript. Use a test
forum to verify a remote deletion in one topic while another stays open.
