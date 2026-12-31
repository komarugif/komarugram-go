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
  No transcription request or model download is
  needed to display one.

## Remaining work from the 7.6 notes

| Area | Next check or change |
| --- | --- |
| Undo | Start with hiding pins and archiving. Preserve pin order. Defer destructive calls until timeout and cover cancellation, replacement and shutdown. |
| Speech | Highlight timed words during playback. For server transcription, handle pending updates, trial limits and rating. On-device recognition needs a separate choice of runtime and models. |
| Video messages | Read bounded display metadata and the track timescale. Share the outline between history, player and viewer before tackling dual-camera layouts. |
| News | The current path uses feed.translatePosts. Check the client paths that use messages.translateText before adding a news ref. Review non-Premium translation gates. |
| Account | Exercise the restricted SIM state with a fake server, including reconnect and notification suppression. |
| Other protocol changes | Review staked wallet balances, channel top-message hints, collectible usernames, agent bot settings and gift resale. |
| History and dialogs | Plan plain mode and multi-selection separately from the protocol upgrade. |

For a live check, receive a voice and a video message with attached text,
then reopen offline and search for a word in the transcript. Use a test
forum to verify a remote deletion in one topic while another stays open.
