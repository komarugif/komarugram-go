# Inline bots: research and plan

Inline mode is how a user calls a bot from any chat: typing `@bot query` at
the start of the message field asks the bot, a panel of its answers opens
over the field, and a click sends the answer to the chat as the user's own
message, signed "via @bot". This document is the research for porting it:
what Telegram's protocol defines, how the official clients do it and where
they differ, what KomaruGram has today, and the plan, in stages.

Researched on the branch `feat/inline-query`; the
maintainer's decisions on the open questions are in section 5. All six stages
are complete (section 6). Section 3 describes the client before this work.
Sources read for the research:

- Telegram Desktop (`tdesktop/`, layer 237): `inline_bots/`,
  `history/history_widget.cpp`, `chat_helpers/message_field.cpp`,
  `chat_helpers/field_autocomplete.cpp`, `api/api_bot.cpp`, `apiwrap.cpp`.
- Telegram for Android (`telegram-android/`): `ui/Adapters/MentionsAdapter.java`,
  `ui/Components/MentionsContainerView.java`, `ui/ChatActivity.java`,
  `messenger/SendMessagesHelper.java`, `messenger/MediaDataController.java`.
- WebK (`tweb/`): `lib/appManagers/appInlineBotsManager.ts`,
  `components/chat/inlineHelper.ts`, `components/chat/input.ts`.
- Telegram for iOS, a sparse checkout of these files (not
  kept in the tree): `TelegramCore/.../RequestChatContextResults.swift`,
  `TelegramUI/Sources/ChatInterfaceStateContextQueries.swift`,
  `ChatInterfaceInputContextPanels.swift`.
- https://core.telegram.org/api/bots/inline, `/bots/inline`, the pages of
  `messages.getInlineBotResults` and `messages.sendInlineBotResult`,
  `/api/bots/webapps`.

The TL types of inline mode in gotd v0.177.0 (layer 236, then in `go.mod`)
were the same as tdesktop's layer 237, line for line: no update of gotd was
needed. The [layer 239 fork](LAYER_239.md) now carries attached
transcripts in botInlineMediaResult. An automatic voice or video message
keeps this text separate from its caption.

Checks against real bots are up to the maintainer. Agents use the offline
demo and never send from a developer’s account (AGENTS.md).

## 1. The protocol

### 1.1 Methods

| Method | Who | What |
|---|---|---|
| `messages.getInlineBotResults bot peer geo_point? query offset` | user | Asks the bot. `peer` is the chat typed in, also for the GIF search (tdesktop's `gifs_list_widget.cpp` sends `_inlineQueryPeer->input()`); `inputPeerEmpty` where there is none, as for secret chats; `geo_point` only for a bot with `bot_inline_geo`; `offset` is `next_offset` of the page before, `""` for the first. |
| `messages.sendInlineBotResult silent background clear_draft hide_via peer reply_to? random_id query_id id schedule_date? send_as? quick_reply_shortcut? allow_paid_stars?` | user | Sends result `id` of the answer `query_id`. Returns `Updates` with the new message. |
| `contacts.resolveUsername` | user | Finds the bot typed when it is not known. |
| `contacts.getTopPeers bots_inline` / `contacts.resetTopPeerRating topPeerCategoryBotsInline` | user | Telegram's rating of the inline bots the account uses (Android, iOS, WebK). |
| `messages.startBot bot peer random_id start_param` | user | The `switch_pm` button: opens the bot's chat with a parameter. |
| `messages.requestSimpleWebView from_switch_webview url` | user | The `switch_webview` button: an "inline mode" Mini App. |
| `messages.getPreparedInlineMessage bot id` | user | A Mini App's `web_app_send_prepared_message` (Bot API `shareMessage`): a result prepared by the bot, sent with `sendInlineBotResult` into a chat the user picks. |
| `messages.setInlineBotResults`, `messages.editInlineBotMessage`, `messages.savePreparedInlineMessage`, `messages.sendWebViewResultMessage` | bot | The bot's side; the client never calls them. |

### 1.2 The answer

`messages.botResults flags gallery query_id next_offset? switch_pm? switch_webview? results cache_time users`

- `gallery`: the bot asks for a grid of media rather than a list of rows.
  The clients read it differently (section 2).
- `next_offset`: there are more results; ask again with it when the user
  scrolls to the end. An empty page ends the list.
- `switch_pm` (`inlineBotSwitchPM text start_param`) or `switch_webview`
  (`inlineBotWebView text url`): a button over the results (or instead of
  them).
- `cache_time`: seconds the answer may be reused for the same query.
- `users`: users mentioned in the results.
- Errors of the request: `BOT_INLINE_DISABLED`, `BOT_INVALID`,
  `BOT_RESPONSE_TIMEOUT` (the bot did not answer in time: show nothing),
  `BOT_INLINE_GEO_REQUIRED` (iOS handles it), `CHANNEL_INVALID`,
  `CHANNEL_PRIVATE`, `INPUT_USER_DEACTIVATED`, `MSG_ID_INVALID`, `-503`.

### 1.3 Results

Two constructors carry a result:

- `botInlineResult id type title? description? url? thumb:WebDocument? content:WebDocument? send_message`
  — the media are web documents the bot gave by URL (`webDocument` through
  Telegram's proxy with an access hash, or `webDocumentNoProxy`): the client
  downloads them with `upload.getWebFile` on the config's `webfile_dc_id`, as
  the GIF search does now.
- `botInlineMediaResult id type photo? document? title? description? send_message`
  — the media are Telegram's own `Photo` / `Document`.

The `type` string says how to draw the row. Telegram does not document the
list; tdesktop's (`inline_bot_result.cpp`, `kStringToTypeMap`) is:

| `type` | tdesktop's type | Drawn as (list) | Needs |
|---|---|---|---|
| `article` | Article | row: thumbnail or first letter, title (2 lines), description, domain of `url` | — |
| `photo` | Photo | tile in the grid | a photo (or web `content`) |
| `gif` (also `mpeg4_gif` in the Bot API: it arrives as `gif`) | Gif | tile, plays | a document |
| `sticker` | Sticker | tile | a document |
| `video` | Video | row: thumbnail with duration, title, description | — |
| `audio`, `voice` | Audio | row: file icon / play, title, performer or duration | a document |
| `file` | File | row: file icon, name, size | a document |
| `contact` | Contact | row: initials circle, name, phone | — |
| `geo`, `venue` | Geo, Venue | row: map thumbnail, title, address | — |
| `game` | Game | row: thumbnail, title, description | — |
| (any, with `botInlineMessageWidget`) | Widget | row, like an article | — |

A result of an unknown `type`, or one whose required media is missing or
empty, is dropped (tdesktop returns `nullptr` from `Result::Create`; Android
drops a `botInlineMessageMediaAuto` result with neither media nor `content`).

### 1.4 What a result sends

`send_message` is the message the click sends. The server builds it; the
client builds the same message locally to show it at once, before the
answer (tdesktop's `SendData::makeMessage`, WebK's `messageMediaPending`).

| `BotInlineMessage` | The message sent | Shown in our history today? |
|---|---|---|
| `botInlineMessageMediaAuto message entities` | the result's photo / document (or game, for `type` `game`) with the caption | photo, video, file, voice, music, sticker, GIF: yes; game: no |
| `botInlineMessageText message entities no_webpage invert_media` | text | yes |
| `botInlineMessageMediaWebPage message entities url force_large_media force_small_media invert_media` | text with a link preview of `url` (tdesktop sends it as plain text with entities: its local copy loses the preview options) | yes |
| `botInlineMessageMediaGeo geo heading? period? proximity_notification_radius?` | a location, live when `period` is set | **no** |
| `botInlineMessageMediaVenue geo title address provider venue_id venue_type` | a venue | **no** |
| `botInlineMessageMediaContact phone_number first_name last_name vcard` | a contact | **no** |
| `botInlineMessageMediaInvoice title description photo? currency total_amount` | an invoice | **no** (no payments) |
| `botInlineMessageRichMessage rich_message` | a rich message | yes (`docs/RICH_TEXT.md`) |
| `botInlineMessageWidget width height payload public_data? chat_data? widget_id? message entities` | an HTML widget (`messageMediaWidget`, layer 233) | no in `main`; drawn on the unmerged branches with HTML widgets |

Every kind may carry `reply_markup`: the message's inline keyboard, shown on
the local copy too.

### 1.5 The bot's flags

On `user`:

- `bot_inline_placeholder:string` — present means the bot supports inline
  mode; its text is shown greyed in the field after `@bot `. All clients
  take a bot without it as not inline (tdesktop: `inlinePlaceholder` empty;
  Android: `bot_inline_placeholder != null`; WebK the same).
- `bot_inline_geo` — the bot wants the user's location with each query.

### 1.6 Buttons and Mini Apps that start inline mode

- `inlineButtonTypeSwitchInline same_peer query peer_types` on a message's
  keyboard (the "switch inline" button):
  - `same_peer`: put `@bot query` into this chat's field;
  - else, when the user came to the bot's chat from `switch_pm`, go back to
    the chat they came from with `@bot query` in its field;
  - else let the user choose a chat (of `peer_types`:
    `inlineQueryPeerTypeSameBotPM`, `PM`, `BotPM`, `Chat`, `Megagroup`,
    `Broadcast`; all when empty) and put it there.
  - A forwarded message's `same_peer` button becomes an ordinary one
    (tdesktop, `history_item_reply_markup.cpp`).
- `switch_pm` on the answer: open the bot's chat and `messages.startBot` with
  `start_param`; remember the chat to return to.
- `switch_webview` on the answer: `messages.requestSimpleWebView` with
  `from_switch_webview` and its `url`.
- A Mini App's `web_app_switch_inline_query {query, chat_types}`: the same as
  the button (`chat_types` empty means the current chat).
- A Mini App's `web_app_send_prepared_message {id}`:
  `messages.getPreparedInlineMessage`, a preview, a chat picker filtered by
  `peer_types`, `sendInlineBotResult`; the app is told `prepared_message_sent`
  or `prepared_message_failed` (tdesktop: `inline_bot_confirm_prepared.cpp`).

### 1.7 Rights and sending errors

The right is `send_inline` of `chatBannedRights` (`model.SendInline` here).
Sending can also need the right of what is sent — tdesktop checks
`SendPhotos` for a photo result, `SendOther` for text, a rich message and the
rest (`inline_bot_send_data.cpp`, `getErrorOnSend`), falling back to
`SendInline`; Android checks `canSendStickers` for the whole inline panel.

Errors of `sendInlineBotResult` worth a message of their own:
`INLINE_RESULT_EXPIRED` and `QUERY_ID_EMPTY` / `RESULT_ID_INVALID` (the
answer is too old: query again), `CHAT_SEND_INLINE_FORBIDDEN` and the other
`CHAT_SEND_*_FORBIDDEN`, `SLOWMODE_WAIT_%d`, `ALLOW_PAYMENT_REQUIRED_%d`,
`YOU_BLOCKED_USER`, `TOPIC_DELETED`, `RANDOM_ID_DUPLICATE` (already sent).

### 1.8 Attribution

The message sent has `via_bot_id`: clients show "via @bot" in its header,
and a click on it puts `@bot ` into the field (tdesktop: Ctrl+click opens the
bot's profile; a bot without inline mode opens its chat). `hide_via` drops it,
but only for the bots of the config (the GIF and other search bots):
tdesktop sends `hide_via` for every GIF its panel sends
(`gifs_list_widget.cpp`, `options.hideViaBot = true`).

## 2. The official clients compared

| | tdesktop | Android | iOS | WebK |
|---|---|---|---|---|
| Trigger | `@` + letter at the very start of the field, username of letters/digits/`_`, then a space; `@…bot` alone resolves the bot too. A text entity inside the username cancels it (`ParseInlineBotQuery`) | the same, ASCII usernames | `@username query` (`ChatInterfaceInputContexts.swift`) | `matchInlineBotQuery`; a guest-chat bot (`bot_guestchat`) at the start is plain text, not a query |
| Bot lookup | known peer, else `contacts.resolveUsername`; a bot without a placeholder is no inline bot | the same | the same (`botInfo.inlinePlaceholder`) | the same |
| Delay before the query | 400 ms (`kInlineBotRequestDelay`) | 400 ms | 400 ms (not for the next page) | 200 ms debounce |
| Cache | per query in memory, dropped when the bot changes; ignores `cache_time` | in the database for `cache_time`, by chat, bot, query, offset, place | in the database when `cache_time` > 10 s, the first page without a place only; stale answers shown while asking again | none |
| Pages (`next_offset`) | yes, on scroll | yes | yes | no |
| Location (`bot_inline_geo`) | never sent | asked once per bot, then sent | asked once per bot, sent; `BOT_INLINE_GEO_REQUIRED` asks again | never sent |
| `gallery` | grid when set; a list when not, its photos, stickers and GIFs drawn as articles (and list kinds drawn as tiles in a grid) | grid of media when set, list otherwise | horizontal strip of media when set, list otherwise | grid when set |
| `switch_pm` / `switch_webview` | button over the results | button row first in the list | yes | button over the list |
| Forbidden chat | a label in place of results ("admins restricted inline…") | the panel shows the ban | a "disabled" panel | the panel shows "can't send" |
| Click on a result | sends at once (photo/GIF only once its thumbnail has loaded) | photo, GIF, video: opens a viewer to send from (with a caption); the rest sends at once | long press peeks (`ChatContextResultPeekContent`); a click not checked | sends at once |
| Send options | right-click: send menu (silent, schedule); no keyboard navigation; Enter does nothing while an inline bot is in the field | in the chat of scheduled messages, a click asks for the time | silent and schedule (the send path takes them; how the user picks them not checked) | the chat's send parameters, `clear_draft` (not checked further) |
| Send button | becomes Cancel: clears to `@bot ` | normal | normal | normal |
| Recent inline bots | 10, local, shown first in `@` autocomplete at the start of the field | Telegram's top peers `bots_inline`, rating raised locally, removable (`resetTopPeerRating`) | not checked | top peers, rating raised locally |
| `hide_via` | GIF search only | when sent from the GIF picker | supported by the send path; who sets it not checked | never |
| Local message | built from `send_message` | built | built (`OutgoingMessageWithChatContextResult.swift`) | built (`messageMediaPending` for media) |
| Prepared messages | yes (`inline_bot_confirm_prepared.cpp`) | yes (`BotShareSheet`) | not checked | yes (`appBotsManager`) |

The iOS column comes from a sparse checkout of the files named at the top:
its request, cache, location, delay and presentation were read; a cell
saying "not checked" was not.

Differences that needed a decision (section 5 has them):

1. **Location.** tdesktop and WebK never send it; Android and iOS ask once
   per bot. A desktop has no location of its own without a service.
2. **Click on media.** Android previews photos, GIFs and videos before
   sending; the others send at once.
3. **Cache.** tdesktop keeps answers for the session only and ignores
   `cache_time`; the mobile clients keep them on disk for it.
4. **Recent bots.** tdesktop keeps its own ten locally; the others use
   Telegram's rating.
5. **`gallery` = false with media results.** tdesktop forces a list (media
   as article rows) and forces list kinds into tiles in a gallery; the
   others mix.

## 3. KomaruGram before stage 1

- **GIF search through the config's bot** (`help.getConfig` →
  `gif_search_username`, `@gif` by default): `tgstore/composer.go`, `Picker`
  for `model.PickerGIF` with a query asks `getInlineBotResults` and turns
  `botInlineResult` (web documents, `pickerWebItem`) and
  `botInlineMediaResult` into `model.PickerItem` with `QueryID` and
  `ResultID`; `OutgoingMessage.Item` with a `ResultID` is sent by
  `sendInlineBotResult` (`composer.go`, `MessagesSendInlineBotResult`).
  **It sends without `hide_via`**, so the GIFs it sends say "via @gif" in
  other clients, unlike tdesktop's. A fix for that belongs in stage 1.
- **User lookup through a bot** (`tgstore/user_lookup.go`): an inline query
  to a reference bot with `inputPeerEmpty`, to get a user's access hash.
- **The right** `model.SendInline` is parsed and checked before sending a
  picker item with a `ResultID` (`ui/composer_permissions.go`,
  `checkMessage`).
- **The switch-inline button** is drawn disabled (`tgstore/convert.go`,
  `inlineButton`: everything but URL, callback, copy and web view stays
  `"action"`).
- **"via @bot"** is not shown in `main`. Commit `841056a` on
  `origin/neon/vibecode` adds `Message.ViaBotID`/`ViaBot`, a line under the
  forward header in bubbles and beside unwrapped media, and
  `history.via_bot`; it does not bump `rendererRevision` although it adds a
  line to a message's height, and it puts the line on its own rather than on
  the name line as tdesktop does. It looks the username up in `peerRecord`,
  whose `Username` is kept for users too (`rememberPeers`, `userUsername`),
  though its comment said channels and supergroups only.
- **Autocomplete over the field**: bot commands only, in a chat with a bot
  (`ui/bot.go`, `layoutCommands`: a rounded panel over the composer, rows of
  48 dp). No `@` mentions and no hashtags.
- **Messages a result can send that the history cannot show**: location,
  live location, venue, contact, game, invoice (`convert.go` handles photo,
  web page, to-do, poll, document, story). The chat list names a location
  and a contact (`tgstore/store.go`, `mediaKey`), but the history draws
  nothing of them: an inline bot that sends a venue makes a message our
  client shows as empty or as its caption.
- **Send options**: no silent sending, no scheduling, no "send as" in the
  composer (`ARE_WE_TDESKTOP_YET.md`, section 4).
- **The outbox keeps requests across restarts** (`tgstore/outbox.go`): an
  inline result retried later than the answer's life fails with
  `INLINE_RESULT_EXPIRED` and must not be retried for ever.
- **Mini Apps**: `messages.requestSimpleWebView` exists
  (`tgstore/webapp.go`), but neither `from_switch_webview` nor the events
  `web_app_switch_inline_query` / `web_app_send_prepared_message` are
  handled (`pkg/miniapp`, `internal/messenger/miniapps`).
- **No `messages.startBot` with a parameter** (`?start=` of links is parsed
  but not passed, `ARE_WE_TDESKTOP_YET.md`, section 9).

## 4. Design

Follow tdesktop wherever the clients agree or the question is open; take
from the others where tdesktop does less, and say so. Where the
maintainer decided otherwise, section 5 says so, and the design below
follows it.

### 4.1 Model (`internal/messenger/model/inline.go`)

- `InlineBot`: the bot's id, username, placeholder. Its `bot_inline_geo`
  is not kept: the client never sends a location (section 5).
- `InlineQuery`: chat (and topic), bot, query text, offset.
- `InlineAnswer`: `QueryID`, `Gallery`, `Next`, `Switch` (text, and either a
  start parameter or a Mini App URL), `Results`, the time it may be reused
  until.
- `InlineResult`: `ID`, `Kind` (the types of 1.3), `Title`, `Description`,
  `URL`, a thumbnail and content as `MessageMedia` (web or Telegram's, the way
  `pickerWebItem` and `pickerItems` make them), and `Message`: the
  `model.Message` it sends, built from `send_message` (text and entities,
  media, location, venue, contact, keyboard) — the local copy, and what the
  row's own drawing reads for a location's map or a contact's name.
- `InlineChoice{Bot, QueryID, ResultID, HideVia}`: what
  `OutgoingMessage` carries to send a result. `PickerItem`'s `QueryID` and
  `ResultID` become this, so the GIF search sends through the same path
  (with `HideVia`).

As built in stage 1, besides the above: `InlineAnswer` names its `Bot`
(and `Choose` makes the choice of one of its results); `InlineResult` has
`ContentKind` (what `Content` is) and `DocumentID` (Telegram's document, for
"Save GIF"); `InlineChoice` has `BotName` (for "via @bot" on the local copy)
and `Shown`, the result's `Message`, which the outbox shows until Telegram
has the message (nil for a picker item, whose media is shown).
`OutgoingMessage.Inline` carries a choice of its own, `PickerItem.Inline` a
picker item's; `OutgoingMessage.InlineChoice()` is either. A picker item kept
before (in the outbox) with `QueryID`/`ResultID` is read as a choice with
`HideVia`. `ErrNotInlineBot` and `ErrInlineExpired` are the model's errors.
- A source interface the UI asks, as the others in `model`:
  `InlineBotSource` with `InlineBot(ctx, chat, username)` and
  `InlineResults(ctx, InlineQuery)`; `mockstore` implements it.

### 4.2 Store (`internal/messenger/tgstore/inline.go`)

- Resolve: a known peer first, then `contacts.resolveUsername`; keep the
  bot's placeholder and username in `peerRecord` (the username of users
  too: "via @bot" needs it).
- Query: `peer.input()`, also for the GIF search (as tdesktop), or
  `inputPeerEmpty` where there is no chat; `offset` for the next page;
  never `geo_point`, also for a bot with `bot_inline_geo`, which gets the
  query as from tdesktop. Results through one converter, which the GIF
  search uses too.
- Cache: in memory per account, by bot, chat, query and offset, for
  `cache_time` (tdesktop keeps none past the session either; Android's disk
  cache is not worth its rows). A first page is shown from the cache at once
  and not asked again while it is fresh.
- Send: `sendInlineBotResult` with `random_id`, reply and topic as now,
  `clear_draft` only for the panel when the saved draft still matches
  the outbox snapshot, and `hide_via` from the choice. The GIF picker
  leaves the field intact. The outbox shows `InlineResult.Message`
  with `ViaBotID`. `INLINE_RESULT_EXPIRED`, `QUERY_ID_EMPTY` and
  `RESULT_ID_INVALID` fail the message for good, with a message saying to
  choose the result again, instead of retrying.
- Offline: no query (`errNotConnected`); the panel says so.

### 4.3 The panel over the field (`internal/messenger/ui/inline_results.go`)

- Parse the field as tdesktop's `ParseInlineBotQuery` does, on every change
  of the text; nothing while editing a message.
- After 400 ms without typing, ask (a cached first page at once). A newer
  query cancels the older one's request; an answer to an older query is
  dropped.
- Draw over the composer where `layoutCommands` draws commands, with the
  same `surface` and radius, up to a height like tdesktop's
  (`inlineResultsMinHeight` 278, `inlineResultsMaxHeight` 640 px, here in dp
  and bounded by the window); a list, scrolled, asking the next page near its
  end.
- List rows by kind (1.3): thumbnail 64 dp or a first-letter circle, title up
  to two lines, description, domain of the URL; files with their icon;
  contact with initials; location and venue with a map thumbnail
  (only if the client can draw one; else a pin icon).
- Gallery: the rows of tiles of the GIF tab (`gifRowCount`, `gifWidths` in
  `composer_picker.go`), photos, GIFs and stickers as tiles, other kinds as
  tiles of their thumbnail; `gallery` unset makes photos, GIFs and stickers
  rows, as tdesktop does.
- `switch_pm` / `switch_webview` as a button over the results.
- The bot's placeholder greyed in the field after `@bot `, until text is
  typed.
- A forbidden chat (`SendInline` not allowed) shows the restriction's text in
  place of the results, as tdesktop's label does.
- `BOT_RESPONSE_TIMEOUT` and other errors: no results, no toast (all
  clients).
- Escape and the composer's cross clear a nonempty query back to `@bot `.
  The panel stays hidden until the bot returns default results or a switch
  button. An empty answer stays hidden here, while an explicit query still
  shows the no-results message. With just the bot prefix, either action
  clears the field.
- Clicking an audio row or tile, or pressing Enter, plays or pauses it
  in the mini-player. The arrow button and the context menu send the
  original bot result. Voices and music have separate queues in result
  order. The player keeps the loaded entries when the query changes.
  Click or drag on a voice waveform or a track's progress bar to seek.
  Clicking the mini-player title returns to the original chat and
  reveals the current result. The queue retains the bot's pages and
  playback keys, so reopening a query does not depend on getting the
  same results again. An unrelated draft is restored when the query
  closes or a result is sent. Try `@demo_bot audio` for both kinds of
  audio across two pages.
- In a list, clicking a link row sends the result immediately. Its thumbnail
  opens the viewer with a Send button. This includes web videos such as
  `@vid`, whose `video` results can carry a `text/html` page and a poster
  with no separate `url` field. The viewer shows the poster in that case.
  Photo, GIF and video tiles and ordinary media rows still open the
  viewer. Closing it leaves the panel intact and sends nothing.
- The viewer's arrows and thumbnail strip follow the query's results in
  order, skipping rows without a preview. Each preview, including a link
  poster, shows the result row's text as a caption. This text is not
  added to the outgoing message. Near the end the viewer asks
  the panel for the next page. Send uses the displayed row's result id
  and its page's query id, even when two rows show the same file.
  Enter sends it too, a circle of the strip below as well, once let go
  (`viewer_enter.go`): the Enter that opened the viewer from the field,
  held down, sends nothing.
- A `video` result can carry a round video message. The viewer gets a
  video preview so it decodes the thumbnail as a picture and plays the MP4.
  The inline choice keeps `MessageRound` for permissions and local history.
  Try `@demo_bot round` to see this case.
- When a query returns two or more round videos and no other media,
  opening a video shows a horizontal strip of circles. Link cards stay
  outside the strip. Drag, scroll, use the arrow keys or click a neighbour
  to bring it to the centre. The caption sits below the active circle.
  Clicking the centre plays or pauses it.
  If a later page adds other media, the regular viewer takes over at the
  same result. Try `@demo_bot rounds` for two pages with link cards.
- Every result, the switch button and the panel itself get names in the
  semantic tree (`docs/UI_COMPONENTS.md`, "Semantics"); arrows move through
  the results (in a gallery, through its rows of tiles too), Enter acts on
  the one chosen as a click on the row or tile does,
  Escape leaves the panel for the field — more than tdesktop, which has no
  keyboard there.
- Right-click a result to send it immediately, schedule it, open a photo
  or video, or save a GIF. The recipient determines whether silent sending
  and sending when online are available. The calendar retains the result ID
  and query ID of the chosen row. Telegram's inline send method accepts
  a scheduled date but has no repeat option.

### 4.4 Messages and buttons

- **"via @bot"**: commit `841056a` (svatoshgpt, `origin/neon/vibecode`)
  added a line under the forward header in bubbles and beside unwrapped
  media, with both values of `rendererRevision` bumped. Clicking the line
  puts `@bot ` in the current chat's composer and focuses it, including
  after dismissal. The bot's current username takes precedence over the
  name cached in the message. The forward header's "via" (`lng_forwarded_via`)
  and placing the attribution on the sender's line remain for later.
- **Location, venue, contact** in the history, as part of this work: a
  minimal message of each (a pin with coordinates or the address and a link
  to a map site; a contact's name and phone with "open chat" when Telegram
  knows the user), for the messages of these kinds that arrive, whoever sent
  them. A live location is drawn as a location; its updates are out of
  scope.
- **Location and venue results** (the bot's coordinates, not the user's)
  are allowed (section 5, decision 1) and, with contact results, are sent
  once the history draws their messages (stage 2).
- **Game and invoice** results: shown in the panel but disabled with a
  tooltip, like the disabled actions of messages, until games and payments
  come (`ARE_WE_TDESKTOP_YET.md`, section 9).
- **Widget** results: as article rows; sendable once HTML widgets are in
  `main`.
- **The switch-inline button** (`inlineButtonTypeSwitchInline`): kind
  `"switch_inline"` in `inlineButton`, with `same_peer`, the query and the
  peer types. A chat picker for it is the forward picker
  (`ui/forward_picker.go`) filtered by the peer types and the `SendInline`
  right; "Sorry, no way to write here" (`lng_inline_switch_cant`) where the
  right is missing.
- **`switch_pm`**: `messages.startBot` with the parameter
  (`tgstore/inline_switch.go`), the return chat kept per bot for the session (WebK keeps
  it an hour), used by the bot's switch-inline button.
- **`switch_webview`**: `RequestWebView` with `from_switch_webview`; the
  bridge's `web_app_switch_inline_query` puts the query into the field (the
  current chat, or a picker by `chat_types`).

### 4.5 Recent inline bots

Type `@` at the start of the field to see up to 20 inline bots from
`contacts.getTopPeers bots_inline`. Further letters filter usernames
without regard to case. Click a bot or use Up or Down and Enter to fill
in `@username `. Escape dismisses the list and keeps the text.

Each account keeps the rating in its own `historycache`. The first
lookup after startup refreshes it in the background. Later lookups
refresh it after an hour, or retry after a minute on failure. A successful
inline send raises the bot's rating using `rating_e_decay` from
`help.getConfig`. GIF picker and prepared Mini App sends leave it alone.
The cross removes a bot once Telegram accepts `contacts.resetTopPeerRating`
for `topPeerCategoryBotsInline`. A stale response cannot undo a removal
or a send. A `contacts.topPeersDisabled` response clears the cache and
stops local rating updates until Telegram enables them again.

### 4.6 Demo and render tests

- `mockstore`: two or three inline bots, one answering with every kind of
  1.3 in a list (with pages), one in a gallery, one with a `switch_pm`
  button, one that is "restricted" in a group of the demo; a landmark for
  `-demo-open`.
- A render test of the panel, `INLINE_PNG_DIR`: list, gallery, switch button,
  restricted, loading, empty, with the pointer over a row and a tile (the
  hover rule of AGENTS.md, "Tests"), light and dark; added to
  `cmd/render-all` and to AGENTS.md's list.
- Semantics of the panel in `SEMANTICS_DIR`.

### 4.7 Strings

Keys of `internal/messenger/localization` mapped in
`telegram_keys.strings` (`docs/LOCALIZATION.md`):

| Key | tdesktop |
|---|---|
| `inline.via` | `lng_inline_bot_via` ("via {inline_bot}") |
| `inline.forwarded_via` | `lng_forwarded_via` |
| `inline.no_results` | `lng_inline_bot_no_results` |
| `inline.switch_choose` | `lng_inline_switch_choose` |
| `inline.switch_cant` | `lng_inline_switch_cant` |
| `inline.share_title`, `inline.share_about`, `inline.share_button` | `lng_bot_share_prepared_title`, `lng_bot_share_prepared_about`, `lng_bot_share_prepared_button` |
| `inline.send_to` | Local confirmation naming the recipient |
| `inline.restricted`, `…_until`, `…_all` | `lng_restricted_send_inline`, `…_until`, `…_all` |
| `inline.expired` | — (our own: the result is too old, choose it again) |

## 5. Decisions

The maintainer's answers to the questions of the research.

1. **The user's location is never sent: a deliberate refusal.** Nothing
   that sends the user's location is implemented — no `geo_point` in
   `getInlineBotResults` for `bot_inline_geo` bots (as tdesktop and WebK),
   no prompt, no location source of the system. Recorded as deliberate in
   `ARE_WE_TDESKTOP_YET.md`, section 9. What a bot gives the user is not
   covered: results of kind `geo` and `venue` send the bot's coordinates,
   not the user's, and are sent like any other result (4.4). The refusal is
   of what goes from the user to the bot.
2. **Photo, GIF and video results open a preview** with a send button.
   Link rows send directly and reserve the thumbnail for preview (4.3).
3. **Recent inline bots come from Telegram's rating**,
   `contacts.getTopPeers bots_inline` (4.5).
4. **Location, venue and contact messages are drawn in the history** as
   part of this work (4.4, stage 2).
5. **The panel works from the keyboard**: arrows, Enter, Escape (4.3).
6. **"via @bot" is commit `841056a`** of `neon/vibecode`, taken into this
   branch, with `rendererRevision` bumped (4.4, stage 1).

## 6. Stages

Each stage ends in something that works on its own, with its tests and
renders; `ARE_WE_TDESKTOP_YET.md` (section 9, "Inline-режим") and
`TECH_DEBT.md` are updated with each.

1. **One path for inline results.** `841056a` taken into the branch with
   `rendererRevision` bumped; the model of 4.1, the store's converter and
   send of 4.2 (cache, expired answers, `hide_via`, never `geo_point`), the
   GIF search moved onto them, sending GIFs with `hide_via`. Done when the
   GIF tab works as before, a GIF it sends has no "via", and a message sent
   via a bot from another client shows "via @bot".

   **Done**: `model/inline.go`, `tgstore/inline.go`
   (`InlineBot`, `InlineResults`, the converter `inlineResult`,
   `sendInline`), `searchGIFs` in `tgstore/composer.go`; `rendererRevision`
   33 and 34. The GIF search finds its bot and reads the configuration
   once a session, where it asked for both with every query. `mockstore`
   answers for `@demo_bot` with articles in two pages (stage 3 makes it the
   demo's bots), its GIF search's results are choices with `HideVia`, and
   one message of the demo's history is "via @demo_bot" (`-demo-open via`).
   Checked by the store's tests (`inline_test.go`: every kind and what is
   dropped, the cache, the bot's placeholder, sending with and without
   `hide_via` and the local copy with "via", an expired result failing for
   good, "via @bot" of a message from Telegram) and by the renders
   `BUBBLE_FIT_PNG` and `UNWRAPPED_PNG`, which now have messages via a bot.
   Not checked live: the GIF tab against Telegram, and that a GIF sent has
   no "via" in other clients, are the maintainer's (AGENTS.md: nothing is
   sent from a developer's account).
2. **Location, venue and contact in the history** (4.4). Done when messages
   of these kinds, sent from another client, show in the history and the
   chat list, with their renders looked at.

   **Done**: `model.Place` (a location, a live one by its
   period, a venue) and `model.Contact` on `Message`, converted in
   `tgstore/convert.go`, and so the results of inline bots that send them
   (stage 1's converter goes through it); cards in the bubble
   (`ui/history_place.go`): a pin with the name and the address or the
   coordinates, which opens a map in the browser by Telegram Desktop's URL
   (through the link's confirmation); a contact's userpic or initials, name
   and phone, which opens the contact's chat when Telegram knows the user.
   The chat list and the news name them (`Message.PreviewMediaKey`).
   `rendererRevision` 39 and 40: one bump for this stage and the work
   that came with it (gift cards, replies and quotes, the colors peers
   chose), which all change how high rows are; 35 to 38 were its steps
   on the way, used by caches of the maintainer's, and are not taken
   again.
   No map picture (Telegram Desktop's comes from Telegram's
   `inputWebFileGeoPointLocation`), no updates of a live location.
   Checked by `TestPlacesAndContactsConverted`,
   `TestPlaceContactAndGiftCardsOpen`, the demo (`-demo-open location`,
   `venue`, `contact`) and the render `GIFT_PNG_DIR`; not checked on
   messages of a live account.
3. **The panel, list mode.** Parsing and resolving, the delay, the panel
   with rows of every kind, pages, placeholder, cancel, restriction, the
   keyboard, sending with the local message, the preview of photo, GIF and
   video results; demo bots; the render test. Done when `@demo_bot q` in the
   demo lists results of every kind, previews the media ones, sends the
   rest, and the renders are looked at.

   **Done**. `ui/inline_query.go` resolves the name and
   waits 400 ms after the last edit unless the store has a cached page.
   Each request has its own reply channel. Each row keeps the query id
   of its page. `ui/inline_results.go` draws the list.
   Up and Down select a row. Enter acts only on
   a selection. Escape and the cross request defaults, then clear the bot prefix.
   Try `@demo_bot links` for video and article links. Click a thumbnail to
   preview it or the title to send. Games, invoices and widgets stay disabled.

   Run `-demo -demo-quiet -demo-open inline`, then type `@demo_bot q`.
   Scroll for contacts and places on page two. Try `@empty_bot q` for
   an empty answer and chat 7 (“Соседи по дому”) for the restriction.
   Live Linux demo checks covered the hint, keyboard selection, media
   previews, closing a preview, sending a photo, and choosing a place
   and a contact on the second page. See `TestInlineKeyboard`,
   `TestInlinePages`, `TestInlineDelayAndCancellation`, `TestRenderInline`
   (`INLINE_PNG_DIR`, both themes), and `inline.tree.txt` in `SEMANTICS_DIR`.
4. **Gallery mode** and the right-click menu (send, open, save GIF), the
   keyboard through the tiles.

   **Done**. The first page's `gallery` flag selects the
   layout. `ui/inline_gallery.go` uses the GIF picker's row sizes for the
   grid. Left and Right step through tiles after a selection. Up and Down
   choose the tile under the current tile's centre in the adjacent row.
   Enter and a click have the same effect in both layouts.

   Right-click a list row or a tile (`ui/inline_menu.go`) to send it
   immediately. Photos and videos also offer Open for a preview. GIFs
   backed by a Telegram document offer Add to GIFs unless already saved.
   Escape or a click outside dismisses the menu and leaves the query intact.

   Try `@gallery_bot q` in the same demo chat as stage 3. Live Linux demo
   checks covered navigation, scrolling, previewing a photo, saving a GIF
   and sending a photo from the menu. See `TestInlineGallery`,
   `TestInlineMenu`, `TestRenderInline` (tiles, hover, keyboard selection
   and menus in both themes) and `inline-gallery.tree.txt` in `SEMANTICS_DIR`.
5. **Switch buttons.** `switch_pm` (with `messages.startBot` and the return
   chat), the switch-inline button of messages with its chat picker,
   `switch_webview` and the Mini App events (`web_app_switch_inline_query`,
   then `web_app_send_prepared_message` with its preview).

   **Done**. A switch button on a forwarded message opens
   the picker even if the original asked for the current chat. The account
   window remembers the return destination per bot, including a topic, and
   consumes it on return. The picker uses the bot's peer types and the
   chat's send permissions. A prepared message needs a preview, a recipient
   and confirmation. The Mini App receives the outcome of delivery. The
   recipient's draft survives the send.

   In `-demo -demo-quiet -demo-open inline`, try the two buttons under the
   message via `@demo_bot`. Enter `@weather_bot q` for the private chat
   and return, or `@weather_bot app` for a button with no result rows.
   The local Mini App offers a query here, a query limited to groups,
   and sharing a forecast. The SDK needs version 8.0 for `shareMessage`.
   See `TestInlineSwitch`, `TestInlineAppRequests`, `TestInlineSwitchAndShare`,
   `TestRenderInline` and `inline-switch.tree.txt` in `SEMANTICS_DIR`.
6. **Recent inline bots** from Telegram's rating (4.5).

   **Done**. See `tgstore/inline_recent.go` and
   `ui/inline_recent.go`. In the Linux demo, typing `@` showed three bots.
   Removing `@demo_bot` kept the draft. Typing `@We` narrowed the list to
   the weather bot. Selecting it and sending a forecast moved it to the
   top of the list. See `TestInlineRecent`, `TestInlineRatingDisabled`,
   `TestInlineSuggestions`, `TestRenderInline` (both themes and hover)
   and `inline-recent.tree.txt` in `SEMANTICS_DIR`.

Later, with the features they need: game and invoice results (with games
and payments), widget results (with HTML widgets). Never: the user's location for
`bot_inline_geo` bots (decision 1).

### Checking with a real account

1. Start the regular client and open Saved Messages. Type `@` in an empty
   draft. Give the first refresh time to finish. An empty list is normal
   for an account with no inline history or with top peers disabled.
2. Try a mixed-case prefix of a listed bot. Press Escape and check that
   the prefix remains. Edit it and use Down and Enter to choose a bot.
   Verify that the field contains its username and a space.
3. Also try typing a full query such as `@gif cat`. Use a harmless query
   since Telegram forwards it to the bot. Scroll for another page if
   available. Open a GIF and close the preview. Check that the draft
   survives. Then send one to Saved Messages and check the attribution
   and delivery after restarting the client.
4. Type `@` again and check the list. A newly used bot can still rank
   below a frequently used one. If another account is available, check
   that it shows its own list. **Only test the cross on a bot whose
   rating you want to reset.** It changes the account's rating on
   Telegram across devices. The bot's chat stays intact.
5. In a group that restricts inline messages, check that a full query
   shows the restriction. With a bot offering a switch button, check
   the return to the original chat. For a Mini App offering a prepared
   message, cancel the preview and check that nothing was sent.

## 7. The track-link shortcut

A link to a track pasted alone into the field — Spotify's
`open.spotify.com/…/track/<id>` (with the `intl-…` locale segment and a
`?si=` tail, or a `spotify:track:<id>` URI) or SoundCloud's
`soundcloud.com/<artist>/<track>` — asks `@komarusavebot` inline, as if
its name were typed before the link, without the field changing. This is
our own feature: no official client does it, and tdesktop has nothing to
port.

- The patterns mirror the bot's own link parsing, of the komarusavebot
  project (`ui/inline_music.go`). A link with text around it is the
  message being written, not a query.
- The query is *implicit*: the panel behaves as the typed one — the
  400 ms delay, the cache, pages, the restriction of a chat, keyboard
  navigation, the preview — but the field stays the user's own message
  to be. Escape closes the panel and keeps the link, and the same text
  does not reopen it until the field changes. Send stays Send (the
  cross of an explicit query would eat the user's message), and Enter
  with nothing chosen sends the link as the text it is; a chosen row,
  or a click on one, sends the bot's result and clears the field as
  any inline send does. Typing `@komarusavebot …` is still the explicit
  query it always was, over the same panel.
- The demo answers for the bot as `@komarusavebot` (`mockstore`'s
  `demoSaveBot`, 900104): a link or a name returns one article row.
  Checked by `TestInlineMusicLink`, `TestInlineMusicLinkNotAlone` and
  `TestInlineMusicLinkRestricted` (`ui/inline_music_test.go`); live
  checks against the real bot are the maintainer's.

## 8. Out of scope

- Live location updates and the map of a live location.
- Editing inline messages (`editInlineBotMessage` is the bot's).
- Quick reply shortcuts (`quick_reply_shortcut`) and business bots.
- Inline queries in stories' replies (`media_stories_reply.cpp`).
