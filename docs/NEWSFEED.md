# Telegram News feed

Source review dated 2026-12-06. Telegram Desktop's `dev` branch at
`b6595496ca487b5ab480243de8b7589d26d3769e` and Telegram for Android
13.4.4 (7407) at `7606ec2c479e52973bb7f6bee76ce30dfa925370` both use
MTProto layer 236. The behavior below comes from those revisions. Server
rollout and account-specific behavior still need a live check.
A later review of Telegram for Android master (2026-12-09) found layer 237,
which gotd released in `v0.180.0`; KomaruGram moved to it and is adopting
its feed additions ("Layer 237, in progress" below).
The Desktop code was re-verified against stable `v7.5.1`
(`ba156448df18114601c1ede75cfc7a654a553ed1`, 2026-12-04): every
News-related file compared is identical to the reviewed revision, and
7.5.1 carries the same layer-236 feed schema.
[Desktop schema][desktop-tl] · [Android layer][android-tl]

## Protocol and gotd

KomaruGram previously used gotd `v0.166.1` (layer 233), whose generated
registry lacks the feed methods. The `v0.168.0` registry is layer 234,
and `v0.169.0` already exposes the core News calls and read update.
The feed was built on `v0.177.0` (layer 236). The next upgrade was to
`v0.180.0` (2026-12-13), the first tagged release on layer 237. Its
generated `tg` package includes the feed methods, the tagged response
variants, channel membership fields, `*tg.UpdateReadFeed` and layer 237's
settings, hidden channels and translation. Gotd also exposes
`UpdateDispatcher.OnReadFeed`.
KomaruGram currently routes raw update batches through `Store.Handle`.
[Old registry][gotd-old] · [First layer-236 tag checked][gotd-first] ·
[Current registry][gotd-now] · [Update handler][komaru-updates]

| Operation | Layer 236 contract |
| --- | --- |
| Read Added | `feed.getFeed` → `feed.feedMessages` or `feed.feedMessagesNotModified`. Both clients use `filter_id = 0`, `add_offset = 0`, `hash = 0` and an optional `offset_position`. The schema also offers `offset_to_max_read` and min/max bounds. |
| Read For You or search | `feed.getForYou` → `feed.forYouFeed` with `items`, peers and optional `recommendation_id`. The request takes a limit and optional `query`; `refresh` asks for new recommendations rather than the next ones: Android sets it when the list is pulled, Desktop since 7.6 when the user comes back. |
| Mark Added as read | `feed.readFeed(filter_id, max_position)` → `Updates`. `updateReadFeed` carries a filter ID, the new position and an optional pair of total and muted unread counts. The page can also supply `read_max_position`. |
| Manage interests | `feed.getInterestCategories(hash)` returns categories plus selected IDs, or a not-modified variant. `feed.setInterestCategories(category_ids)` returns `Bool`. Categories can include plain emoji or a custom emoji document ID. |
| Manage channel membership | `channels.joinChannel(for_news)` returns `messages.ChatInviteJoinResult`. In gotd it now takes `*tg.ChannelsJoinChannelRequest`; ordinary joins leave `ForNews` unset. `channels.editChannelNews(news)` and `channels.leaveChannel` return `Updates`. `channel.in_news` is `flags2.21`. |
| Rate and report activity | `feed.likePost` and `feed.dislikePost` take the source peer and message ID. `messages.reportFeedEvents` takes a vector of `inputFeedEvent`, with optional recommendation attribution, kind, duration, event time and random ID. |
| Sponsored posts | `feed.getSponsoredMessages(for_you)` returns the existing `messages.SponsoredMessages` variants. Views, clicks and reports use the normal sponsored-message RPCs keyed by the ad's `random_id`. |

[Desktop schema][desktop-tl] · [Android feed serializers][android-feed] ·
[Generated Go calls][gotd-now]

A `FeedPosition` is `(date, peer, id)`. An Added response has optional
`min_position`, `max_position` and `read_max_position`. Both clients
load users and chats before resolving messages. Keep post identity scoped
to the source peer and message ID. Keep album identity scoped to the peer
and grouped ID. A For You batch can contain a single message, a group,
or a marker for the interests picker. Preserve server order and assign a
rank per recommended post or group. The marker consumes no rank. Page
length, new message count and displayed row count can differ.
[Desktop loader][desktop-api] · [Android loader][android-news]

## Layer 237, in progress

Telegram for Android master at `4a0740dc2a41e53bbb563eee9dafdcf3999bb8d7`
(2026-12-08, the clone in this repository) moved to MTProto layer 237. The
feed schema grew by seven methods around a server-kept `FeedSettings`. The
contract below is gotd `v0.180.0`'s schema, a little wider than what that
Android revision uses (`feed.setExpandedView`, `expanded_view`,
`for_you_do_not_translate_langs` and `inputFeedPostText` are not in it):

| Operation | Layer 237 contract |
| --- | --- |
| Feed settings | `feed.getSettings` returns `FeedSettings`: `exclude_archive`, `filter_ids` (Added's folder sources), `open_added` (the selected tab), `expanded_view`, `for_you_translate_to_lang` and `for_you_do_not_translate_langs`. `feed.setSelectedTab(open_added)`, `feed.setExpandedView(expanded_view)` and `feed.setForYouSettings` save parts of it and answer the whole; `updateForYouSettings` carries changes. Android keeps only a local cache, replaced by every server answer. |
| Added's answer and sources | `feed.feedMessages` and `feed.feedMessagesNotModified` now carry `settings: FeedSettings` in every answer. `feed.getFeed` takes an optional `settings: FeedSourcesSettings` (`exclude_archive`, `filter_ids`), the folders Added reads from. |
| Hidden channels | `feed.getHiddenChannels` (paged by `next_offset`, with server-side search by title and username) answers `feed.hiddenChannels` with each channel's `hidden_at`; `feed.setChannelHidden(channel, hidden)` answers `Bool`: the channels "Not interested" removes from For You, kept on the server. Android lists them under Hidden Channels. |
| Post translation | `feed.translatePosts(posts, to_lang)` → `messages.TranslatedText` translates posts of any channels (`inputFeedPost`, or free text as `inputFeedPostText`), up to 20 posts and 32000 characters per batch. For You's target language comes from `FeedSettings`, is Premium-only, and the device detects a post's language and keeps a skip list. |

Android master also consumes `updateReadFeed` in its updates processor, which
the reviewed 13.4.4 controller did not.

KomaruGram now uses the [layer 239 fork](LAYER_239.md) of gotd.
The following stages describe the earlier move to layer 237:

1. **Move to the layer.** gotd `v0.180.0`; this document. Done.
2. **Hide the channel on Not interested.** Done: once its Undo has passed,
   the held `feed.dislikePost` goes with `feed.setChannelHidden(true)`,
   each whatever the other answers, the telemetry on or off. A failure,
   `HIDDEN_CHANNELS_LIMIT` included, is only logged: Android's toast for
   the limit waits for the list of stage 4, where a slot can be freed.
   The posts of that channel already loaded stay until the next refresh.
3. **Server settings.** Done, `expanded_view` aside. The store keeps
   Telegram's `FeedSettings` beside the account's history cache
   (`news/settings`) and replaces it with every answer that carries them:
   `feed.getSettings` as News opens, the `settings` of every Added page,
   the setters and `updateForYouSettings`. News opens on the kept tab and
   moves to Telegram's answer unless the user picked a tab meanwhile; a
   tab the user picks goes with `feed.setSelectedTab`. The feed's settings
   show Added's sources: the archived channels' switch and, as Android
   offers them, the user's folders of picked chats (no chat kinds, not
   leaving out the read or the muted) that hold a channel, as chips after
   an All channels chip, no folder kept. Android ticks every folder for
   every channel and keeps the last one ticked, so that with one folder
   nothing can be chosen, and the folders picked never limit Added to
   them: here a folder picked leaves All channels, and the last one
   unpicked comes back to it. The caption says that the channels added
   to News without joining show whatever the folders: Telegram keeps them
   in Added, as Android does (`in_news`), and no folder can hold them.
   They go as the settings close, in a `feed.getFeed` of one
   post with `settings: FeedSourcesSettings` — the layer has no setter of
   its own for them, and Android saves them so — and Added loads again.
   `expanded_view` is kept but not used: KomaruGram's posts are always
   expanded, and whether to sync it is still open.
4. **Hidden channels.** Done. The feed's settings show how many channels
   are hidden (`feed.getHiddenChannels` of one), only while some are, and
   open them in the chat picker the forwards and the folders use
   (`chatPickerList`): the whole list, loaded page after page as it opens
   so the picker's search finds in all of it, every channel checked;
   Done brings back the unchecked with `feed.setChannelHidden(false)`.
   The store tells `HIDDEN_CHANNELS_LIMIT` apart
   (`model.ErrHiddenChannelsLimit`), but nothing shows it yet: a hide
   goes from a held dislike, off the frame.

   **Channels added without joining** have no list. Neither Telegram
   Desktop nor Android shows one, the layer has no method for it, and
   `messages.getDialogs` does not send them: a reading of a whole dialog
   list (844 dialogs, 291 broadcast channels) found none with `left` or
   `in_news`. A list gathered from what this client joins and leaves, or
   from the channels of posts Added loaded, would look whole and never
   be, so there is none.
5. **Translation.** A post is translated when the user asks: Translate,
   among the post's actions (the last of the rail, so the first in its
   menu when the rail is short), sends its messages with text in one
   `feed.translatePosts` (`model.NewsTranslator`), to the interface's
   language, and the card shows the translation in place of the text,
   formatting kept, with "Translation to …" under it; Show Original puts
   it aside, and Translate shows it again with no request. An article
   comes back as plain text. Neither Telegram Desktop nor Android has
   this: both call `feed.translatePosts` only for For You's automatic
   translation. It was checked live on a Premium account: News is
   Premium's for now (`news_feed` = `premium`), so whether Telegram
   translates without Premium cannot be checked yet; Android stops its
   automatic translation on a `PREMIUM` error.

   For You's automatic translation is not done: it needs a post's
   language detected on the device, a dependency the maintainer chooses,
   and the same should come to the channels' history.

   **How the clients translate For You.** Both translate For You alone
   (not Added, not a search), only posts on screen, to
   `for_you_translate_to_lang`, skipping it and
   `for_you_do_not_translate_langs`; both send `feed.translatePosts` in
   batches of 20 posts and 32000 characters.
   - *Telegram Desktop* had no Premium check before 7.6, which follows
     the keys below. It detects at most 10 posts'
     languages a pass with `Platform::Language::Recognize`
     (`lib_spellcheck`): Windows' ELS (`elscore.dll`), macOS'
     `NLLanguageRecognizer`, CLD3 on Linux; counts a text's entities as
     markup towards the 32000; keeps translations in memory by post, edit
     and text. After For You's third post it offers the translation
     ("Translate posts in other languages into {language}?") with the
     languages met as chips for Don't translate, answered once
     (a local flag); the settings have Translate Posts, the language
     and Don't translate posts in, saved with `feed.setForYouSettings`.
     A post says "Translating..." or "Translated from {language}", and
     its menu has Don't translate {language}. There is no Show Original.
   - *Android* translates only with Premium. It detects with ML Kit's
     language identification (Google's, on the device), with a fallback
     to the main language of a script (Cyrillic, Arabic, Han) for short
     mixed posts; detects ahead of the screen; groups posts for 80 ms;
     keeps translations on the device by post, edit and language; stops
     for the session on a `QUOTA`, `PREMIUM` or `FLOOD` error; has Show
     Original and Don't translate.
   - *Chats* (both): the history's language is detected from about ten
     messages, and a bar offers to translate the whole chat with
     `messages.translateText` by ids, 20 a request — with Premium, or in a
     channel with `autotranslation` without it. The chat's Do not
     translate list is the client's own, apart from For You's.

[gotd v0.180.0][gotd-237] · [Android feed settings][android-settings] · [Android hidden channels][android-hidden] · [Android translator][android-translate]

## How the clients differ

| Area | Telegram Desktop | Telegram for Android |
| --- | --- | --- |
| Entry and access | News in the main menu opens a section over the dialogs pane. If News is already open for the account in another window, that window is activated. `news_feed` defaults to `enabled`; `premium` checks the account and `disabled` hides the feature. Feed RPCs can close the section on `ACCESS_DENIED` or `PREMIUM_ACCOUNT_REQUIRED`. [Availability][desktop-api] · [Window controller][desktop-window] | News becomes the first main tab and Chats the second. When access changes, it rearranges the tabs while preserving the Chats fragment. `news_feed` defaults to `premium`; only `enabled` and qualifying `premium` grant access. [Config][android-config] · [Access][android-access] · [Main tabs][android-tabs] |
| Lists and navigation | For You and Added have separate lists and scroll areas. The header offers compact and expanded modes and a separate search list. A post opens its source channel at the post ID. The list shares messages with session history and has its own row renderer. [Section][desktop-section] · [List][desktop-list] · [Row][desktop-row] | A swipeable pager contains For You and Added. Each uses a recycler list. The initial view is compact (`news_expanded` defaults to `false`), with a global preference and per-post expansion. The screen also has long-press previews and routes media through the existing viewer. Opening a post passes the source message and ID into `ChatActivity`. [Activity][android-news] · [Post cell][android-cell] |
| Added pagination | Prefetches ahead of the viewport, asks for up to 200 messages and uses the server minimum when it is at least as old as the oldest message in the page. A cursor must move backwards for automatic paging to continue. An empty page marks the feed complete. [Loader][desktop-api] · [Paging][desktop-paging] | Uses 30 messages per call, prefers `min_position` and falls back to the last message. Ends the current run on a short page or a page adding no messages. An explicit pull-to-refresh starts at the top. [Loader][android-load] |
| For You and search | Requests additional recommendation batches with an adaptive limit. The list auto-loads while it gains rows. Search debounces for 900 ms, supports immediate submission and can request again at the end of the search list. A batch with no new search posts ends that search. [Loader][desktop-api] · [Search][desktop-search] · [Paging][desktop-paging] | Uses 30 items per call and allows short recommendation batches. Search debounces for 500 ms, rejects responses for superseded queries and ends after the first successful result. Its source records that a repeated query without a cursor produced the same results. [Search and loader][android-load] |
| Persistence and live updates | The feed list is session-backed. It feeds posts into ordinary history objects, listens for new messages, edits, removals and peer changes, and unloads heavyweight media far from the viewport. Added buffers live items until initial coverage is known, then admits eligible posts within the loaded range or members of known albums. [Loader][desktop-api] · [List updates][desktop-list] · [Paging][desktop-paging] | SQLite stores a snapshot of For You and Added, capped at 300 posts, plus a cursor and read position. It renders cached posts first. On opening, it can prepend new results without moving the visible rows. An entire first Added page with no overlap triggers the “New Posts” gap state. For You revalidation on reopening is throttled to ten minutes. Membership changes refresh Added, and live broadcast posts prepend under a preserved scroll anchor. [Storage][android-cache] · [Revalidation][android-reopen] · [Live updates][android-live] |
| Read position | Uses whole visible rows, active read state, known coverage and the first unseen post as a barrier. It will not advance through unresolved album edits or a gap above the previous mark. The comparator uses date, then peer (smaller peer first in newest order), then message ID. The client reconciles `updateReadFeed`, confirms with a one-item fetch when the response lacks the update and refreshes affected channel dialogs. [Visibility and barrier][desktop-paging] · [Read sync][desktop-read] · [Update handling][desktop-update] | Takes the newest message in the visible recycler range on Added, comparing date then message ID. It saves the position optimistically, debounces the RPC by 500 ms and hands returned updates to the standard updates processor. The shown position is also advanced by `read_max_position` from fetched pages. The reviewed controller has no dedicated `TL_updateReadFeed` consumer. [Read code][android-read] · [Loader][android-load] |

### Post actions and membership

Desktop offers a context menu with copy-link and forward actions when
the source post permits them. It checks every album member before
forwarding the group. Android uses a channel preview from a compact row,
and a lifted post card from an expanded row. Both paths use the existing
share flow. Keep the original source peer, message ID, album and protection
flags available to the action handlers.
[Desktop context menu][desktop-context] · [Android post menu][android-menu]

Added includes posts from ordinary subscribed broadcast channels as well
as News-only subscriptions. Represent channel participation and placement
in the Chats list separately. Desktop treats a broadcast channel with both
`left` and `in_news` as a participant when the channel is accessible. A
News-only channel still needs an access hash, updates, media and source
history even though its dialog is hidden from the normal folder and unread
badge lists. Adding a new channel to News uses
`joinChannel(for_news=true)`. Moving a Chats subscription to News uses
`editChannelNews(true)`. Moving a News-only subscription into Chats uses
a normal join on Desktop and `editChannelNews(false)` on Android.
Removing a News-only channel uses `leaveChannel`; Desktop confirms
for channels without a username. Desktop checks the self-participant
record to reconcile some joins and leaves. Android normalizes stale
`in_news` on returned channel objects during membership transitions.
[Desktop channel state][desktop-channel] · [Desktop channel menu][desktop-members] · [Desktop RPCs][desktop-join] ·
[Android channel menu][android-members] · [Android dialog filtering][android-dialogs]

### Interests, feedback and sponsored posts

- **Interests.** The server marker identifies where the onboarding picker
  belongs. Desktop waits for the category response and skips the inline
  picker when selections already exist. Its separate editor queues saves
  and reloads server state after a failure. Android shows the marker in
  For You, tracks draft and saved IDs independently, and removes the
  picker after a successful explicit save. The two clients can render
  custom emoji at the category label.
  [Desktop picker][desktop-list] · [Desktop saves][desktop-interests] ·
  [Android picker][android-interests]
- **Feedback and activity.** Desktop offers Undo through a temporary
  hidden-post card and holds the dislike until that action is confirmed
  or released. Android removes the post after the tap animation and queues
  the dislike immediately without Undo. Both clients send ratings as
  dedicated RPCs and batch other feed events through an account-scoped
  persistent outbox. Recommendation ID and rank follow the post into its
  source channel. Feed interaction reports, feed read state and ordinary
  message view counters are distinct. Album feedback uses a stable post ID
  rather than the caption-bearing message when those differ.
  The ratings are no reaction counters: `feed.likePost` and
  `feed.dislikePost` answer `Bool` and neither client shows a count on a
  post. They are the Interesting / Not interested menu of a For You post —
  only there, and not while a search is open (`ratesRows` on Desktop) —
  and a dislike hides the channel from For You besides: the
  `hide_channel` event on Desktop's layer 236, `feed.setChannelHidden` on
  Android's 237. The batched actions are `open_post`, `open_link`,
  `open_iv`, `forward`, `open_media`, `list_view`, `open_channel` and
  `hide_channel`, each with an optional kind and duration, an event time,
  a random id and the recommendation attribution.
  [Desktop feedback][desktop-feedback] · [Desktop outbox][desktop-events] ·
  [Android feedback][android-feedback] · [Android outbox][android-events]
- **Ads.** Both clients maintain a queue per feed tab. Search does not
  insert ads. Placement uses `first_after_posts` and `posts_between`
  when provided and makes later ads wait for roughly two screens of
  content. Desktop keeps existing placements during relayout. It requires
  the entire ad within the reading area and checks for occlusion before
  reporting an impression. Android inserts new ads below the visible
  content during scrolling and counts an impression once half the ad is
  visible. KomaruGram carries no ads in the feed: a deliberate choice,
  not a gap.
  [Desktop placement][desktop-ads] · [Android placement][android-ads] ·
  [Android queue][android-ad-queue]

## Choices for KomaruGram

1. **Use the Desktop read rules and Android's cache-first opening.** Feed
   membership and order belong in a per-account feed index alongside the
   existing encrypted history cache. Reuse shared message and peer storage,
   but store the feed kind, cursor, read position and order independently.
   Checkpoint the cursor with the retained window. Android truncates the
   saved rows but writes the current cursor alongside them. After a long
   scroll, that cursor can point past the saved tail.
   A page from For You or Added does not establish a contiguous range in
   any source channel's history. There is no revalidation at all: the
   saved lists open as they were left, and new posts arrive only by the
   user's own refresh of the feed, so nothing ever races the scroll
   anchor or advances the read frontier over unloaded posts. Keep
   server-confirmed and pending read positions distinct. Apply incoming
   `updateReadFeed` monotonically through the existing update pipeline.
   [Android snapshot][android-reopen] · [Cache][komaru-cache] ·
   [Update pipeline][komaru-updates]
2. **Use explicit state for both pagination models.** For Added, advance
   only with an older cursor, and stop on empty or non-advancing responses.
   A short page alone does not establish that the server history is
   exhausted. For You, append fresh batches in server order and pause
   automatic loading when there are no new displayable posts. Start search
   with Android's single-request behavior and a generation check for late
   responses. Revisit paging if a live account demonstrates that repeated
   requests with a query return additional results.
   [Desktop loader][desktop-api] · [Android loader][android-load]
3. **Give News its own full-page view.** The first version uses the main
   content area for News and gives For You and Added independent scroll
   positions. Posts are expanded by default as a deliberate KomaruGram
   choice. Present them in one vertical column like a social feed. On
   wide windows, cap the column width and centre it horizontally.
   [KomaruGram UI components](UI_COMPONENTS.md) · [Android activity][android-news]

   Selecting a post opens its source channel at that message. A **Back**
   button in the channel header returns to the same feed tab, post and
   scroll offset. Preserve the visible post when refreshes prepend new
   items or an album gains messages. Use a “New Posts” action when items
   accumulate above the anchor. Reuse KomaruGram's existing message,
   gallery, link and channel navigation behavior.
   [Android revalidation][android-reopen]

   The compact post index occupies the chat list column beside the expanded
   feed. It shares the chat list’s width and draggable divider. Selecting a
   row scrolls the main feed to the corresponding post in the current tab
   or search results. When the main feed moves, the index scrolls just enough
   to keep the active row visible. The two-line preview uses chat-list media
   icons and thumbnails, including spoiler covers. The index collapses to channel avatars at the chat
   list’s narrow width and hides when the main page needs that space.
   [Desktop section][desktop-section]
4. **Keep availability, membership and optional surfaces explicit.**
   Read `news_feed` through the existing app-config path and react to
   account changes. A conservative rollout can use Android's handling
   of unknown config values and Desktop's handling of access errors.
   Store News-only membership separately from ordinary subscription and
   confirm the returned channel state before changing dialog visibility.
   The interests picker, feedback and activity reports can each be added
   after the list and membership contract are verified; ads are
   deliberately left out. Preserve recommendation metadata in the model
   so later features can use it.
   [KomaruGram app config][komaru-config] · [Desktop availability][desktop-api] ·
   [Android availability][android-access]

Before wiring the UI to live actions, verify the rollout values on
eligible and ineligible accounts, Added read behavior with mixed
channel IDs and unread counts, and both directions of membership moves.
Exercise an empty page, a repeated cursor, a late search result, a live
post during an open refresh, an album split across pages, and a delete
that arrives while a cached page is being revalidated. These scenarios
check the areas where the clients make different assumptions.

## First implementation

The sidebar and compact drawer share the News entry and its visibility
setting. The expanded page centres a column of up to 680 dp. For You
preserves the server order. Added pages backwards by date, channel and
message ID. Both tabs retain their posts and scroll position while the
window is open. Selecting the channel name or avatar opens the channel at the post.
The channel header's Back button restores the feed.

The toolbar switches between tabs and search. Its overflow menu opens
search or the Interests dialog. Search sends the trimmed query to For You
after a pause in typing. Clicking a hashtag searches the feed immediately. Closing
search restores the active feed. Interest pills toggle immediately and save in order, even when the dialog closes.

Under each channel name, cards show the view count followed by the local
publication time. Earlier calendar days also show the date. The full page accepts scrolling, including the margins outside the centred
cards. A rail to the left of each card follows its visible bottom edge. It
anchors the channel avatar at the bottom, with comments, reactions and forwarding above it. The round controls are 54 dp across with 4 dp gaps.
Short cards move excess actions into More. The reactions action toggles the channel-style reaction chips
below that post. With always-visible chips enabled, the action does nothing. Forwarding includes the whole album. The viewer follows the photos,
videos and GIFs in the active tab or search results, preserving feed and album
order across channels. Near the end it loads the next feed page, including
across pages containing only text. Moving between attachments also scrolls the
feed to the selected post. Reply previews resolve the parent by channel and
message ID. Clicking a quote opens that parent in its channel. Inline GIFs use
the chat playback controls, and tapping a sticker opens its preview.

At 1000 dp of available page width, comments open beside the feed. Each column
gets half the space after a 12 dp gap, up to 680 dp. Leaving News hides its discussion and returning restores it at its saved
position. Both column headers share the chat header height and surface. The
discussion omits the root post. Feed settings can enable
following the post at the top during scrolling. The final post can reach that
position even if it is short. Click another post’s comment action to switch
discussions, or the same action or the header close button to dismiss the
panel. Narrow windows use the channel discussion page. Album members share a
card. Both tabs use the history’s smooth scrolling and load the next page near
the end. Failed loads offer Retry. Feed settings can also show the channel-
style reaction chips under posts. Both switches default to off.

The feed's interaction events — `open_post` when a post opens its channel,
`forward`, and `open_media` of a photo, a video or a GIF — are batched through
`messages.reportFeedEvents` with the surface they acted on and the
recommendation that showed the post: the id names the For You batch and the
rank counts its recommendations, the interests marker apart, both riding on
the message. The outbox lives in memory, waits a moment to batch, prunes what
ages past an hour and sits out floods. It reports only what the News settings
turn on: the switch is off by default — the ratings are feedback enough for
most, and telemetry is the user's choice. Read metrics, `list_view`,
`open_link` and `open_iv` are not reported.

For You, without a search, ends the rail with **Interesting** and **Not
interested** (`feed.likePost`, `feed.dislikePost`): the tuning of
recommendations, with no counter on the post. A liked post answers with a
toast. A disliked one folds down to its channel and an **Undo** beside
the title — the rail keeps the avatar, the actions go — as Telegram
Desktop's hidden card does, and the answer is held in the store's queue:
Undo drops it without a request, the card leaving the visible range
releases it, and closing the page releases what is still held. An album
is rated under its lowest message id.

The Added tab is read like Android reads it: the newest message of the
topmost visible row marks the feed read, one debounced `feed.readFeed`
(500 ms) tells everything seen while it waited, and the position moves
forward only — kept distinct as confirmed and pending until Telegram
answers. A page's `read_max_position` and `updateReadFeed` advance the
confirmed frontier the same way, and the update's unread counts, its
muted ones apart, badge the News entry in the sidebar and the drawer.
The frontier travels with the saved Added list, before any page tells it
again. For You and search mark nothing read.

The feed keeps its own index beside the account's history cache, one
list per tab, as Android keeps its feed in SQLite: the posts in their
order with the channels that name them, the Added cursor, the read
frontier and where the list stood — its first visible post and the
pixels past its top, as the chats keep their place. The lists are
written a moment after they change and as the page closes, capped at
their newest 300 posts with the cursor checkpointed at the retained
tail, a folded post on its way out kept out. The feed opens with them,
without a round trip, and stays where it was left: new posts arrive only
by the user's own **Refresh feed** in the menu, which drops the lists
and loads them again. A refresh that finds nothing offline keeps the
saved list, so nothing is lost to a failed refresh.

Telegram Desktop 7.6 asks For You for new recommendations
(`feed.getForYou` with `refresh`) when the user comes back after ten
minutes, puts them above the others and leads to them with a **New posts**
button. KomaruGram had this, and sent `refresh` with Refresh feed, in
January 2027. Checked live, both brought posts already seen, while
Refresh feed without the flag gave new ones. Both were taken out.

The posts of a channel the account lost (`channelForbidden`, or
`CHANNEL_PRIVATE` when its history is read) leave both tabs.

Android 13.5 also replaces the posts of For You not seen yet once Telegram
has answered a **Not interested**. This was tried too and taken out: live
it made no visible difference, and posts dropped unseen may never come
again.

When News is available, an unsubscribed broadcast channel offers **Join
Channel** followed by **Add to News**. Adding it keeps the channel out of
Chats. The channel header menu then offers **Remove from News**, and **Join
Channel** remains available to move the subscription into Chats. Removing a
news-only channel rechecks its membership before leaving. The header menu of
a joined broadcast channel offers **Remove from Chats**, which moves the
subscription into News (`channels.editChannelNews`): the dialog leaves Chats
and the posts stay in the Added tab, as Telegram Desktop's channel menu does.
Successful
membership changes refresh the Added tab.

To inspect the tabs, narrow layout, channel navigation, search and interests,
run the following from the build environment in [BUILD_CODEX_CLOUD.md](BUILD_CODEX_CLOUD.md).

```sh
EGL_PLATFORM=surfaceless NEWS_PNG=/tmp/news.png \
  go test -count=1 -run '^TestRenderNews$' ./internal/messenger/ui
```

[desktop-tl]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/mtproto/scheme/api.tl#L3384-L3393
[desktop-api]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/api/api_news_feed.cpp#L235-L472
[desktop-read]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/api/api_news_feed.cpp#L475-L734
[desktop-update]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/api/api_updates.cpp#L1985
[desktop-window]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/window/window_session_controller.cpp#L2391
[desktop-section]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/dialogs/dialogs_news_section.cpp
[desktop-search]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/dialogs/dialogs_news_section.cpp#L690-L756
[desktop-list]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/dialogs/dialogs_news_list.cpp
[desktop-row]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/dialogs/ui/dialogs_news_row.cpp
[desktop-paging]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/dialogs/dialogs_news_list.cpp#L1489-L1624
[desktop-channel]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/data/data_channel.h#L261-L272
[desktop-members]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/history/view/controls/history_view_channel_bar.cpp
[desktop-join]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/apiwrap.cpp#L1967-L2096
[desktop-interests]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/api/api_news_interests.cpp
[desktop-feedback]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/dialogs/dialogs_news_list.cpp#L1102-L1245
[desktop-context]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/dialogs/dialogs_news_list.cpp#L1909-L1983
[desktop-events]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/api/api_feed_events.cpp
[desktop-ads]: https://github.com/telegramdesktop/tdesktop/blob/b6595496ca487b5ab480243de8b7589d26d3769e/Telegram/SourceFiles/dialogs/dialogs_news_list.cpp#L781-L1006
[android-tl]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/tgnet/TLRPC.java#L76
[android-feed]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/tgnet/tl/TL_feed.java
[android-config]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/messenger/AppGlobalConfig.java#L183
[android-access]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/messenger/MessagesController.java#L21997
[android-tabs]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/MainTabsActivity.java#L1082
[android-news]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/NewsActivity.java
[android-cell]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/Cells/FeedItemCell.java
[android-load]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/NewsActivity.java#L800-L1029
[android-live]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/NewsActivity.java#L227-L287
[android-reopen]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/NewsActivity.java#L2981-L3242
[android-cache]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/messenger/MessagesStorage.java#L1921-L2114
[android-read]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/NewsActivity.java#L1083-L1117
[android-members]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/ChatActivity.java#L17533-L17769
[android-dialogs]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/messenger/MessagesController.java#L20834
[android-interests]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/NewsActivity.java#L1181-L1315
[android-feedback]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/NewsActivity.java#L1634-L1653
[android-menu]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/NewsActivity.java#L1521-L1573
[android-events]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/messenger/FeedReports.java#L318
[android-ads]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/NewsActivity.java#L1810-L1915
[android-ad-queue]: https://github.com/DrKLO/Telegram/blob/7606ec2c479e52973bb7f6bee76ce30dfa925370/TMessagesProj/src/main/java/org/telegram/ui/NewsAds.java
[gotd-old]: https://github.com/gotd/td/blob/v0.166.1/tg/tl_registry_gen.go
[gotd-first]: https://github.com/gotd/td/blob/v0.169.0/tg/tl_registry_gen.go
[gotd-now]: https://github.com/gotd/td/blob/v0.180.0/tg/tl_registry_gen.go
[gotd-237]: https://github.com/gotd/td/releases/tag/v0.180.0
[android-settings]: https://github.com/DrKLO/Telegram/blob/4a0740dc2a41e53bbb563eee9dafdcf3999bb8d7/TMessagesProj/src/main/java/org/telegram/ui/NewsSettings.java
[android-hidden]: https://github.com/DrKLO/Telegram/blob/4a0740dc2a41e53bbb563eee9dafdcf3999bb8d7/TMessagesProj/src/main/java/org/telegram/ui/NewsHiddenChannelsActivity.java
[android-translate]: https://github.com/DrKLO/Telegram/blob/4a0740dc2a41e53bbb563eee9dafdcf3999bb8d7/TMessagesProj/src/main/java/org/telegram/ui/NewsTranslator.java
[komaru-cache]: ../internal/messenger/historycache
[komaru-updates]: ../internal/messenger/tgstore/history.go
[komaru-config]: ../internal/messenger/tgstore/premium.go


### Expanded post content

Android sets the expanded body’s link color and attaches tap and long-press
handlers. It removes clickable spans in the compact preview. KomaruGram
keeps link styling in expanded posts. The feed uses the history text blocks
for quotes, spoilers and code, and sizes the album grid to the card width.
[Android feed cell][android-cell]
