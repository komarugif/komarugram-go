# Automatic translation

How Telegram's clients translate a feed or a chat without being asked
for each message, and what KomaruGram takes from them. One message
translated on request is under ["In place"](#in-place). The For You side of the protocol is in
[NEWSFEED.md](NEWSFEED.md). Both use `internal/messenger/langdetect`
to identify the source language on the device.

The sources read are the local clones of Telegram Desktop and Telegram
for Android (see AGENTS.md, "Telegram sources"), December 2026. The
paths below are inside them.

## For You

Both clients translate For You alone: not Added, not a search. They
translate the posts on screen, to `for_you_translate_to_lang`, skipping
that language and `for_you_do_not_translate_langs`. The two settings are
the account's, kept by Telegram (`feed.setForYouSettings`); translation
is on while the target is set. Both send `feed.translatePosts` in batches
of 20 posts and 32000 characters.

Since Desktop 7.6 and Android 13.5 two keys of the app config give the
translation without Premium: `feed_translations_mode_nopremium` for the
posts, and `feed_translations_neighbors_nopremium` for the channels opened
from them. News itself needs Premium still (`news_feed` = `premium`), so
neither could be checked.

### The offer

| | Telegram Desktop | Telegram for Android |
| --- | --- | --- |
| When | After For You's third post, in the list, while translation is off, the offer was never answered and the interests picker is not shown. The posts loaded are detected first. The offer appears only when one of them is in another language than the target. | After For You's third post, while translation is off and the offer was never answered. Premium only. It does not wait for a post in another language. |
| Text | "Translate posts in other languages into {language}?", with Translate and Not now. The language is the app's translation target. | The same text and buttons (`NewsTranslatePrompt`). The language is the target the app would use. |
| Translate | The offer turns into "Don't translate posts in" with chips: the languages detected in the loaded posts, the most frequent first. The user picks and saves. Saving writes the target and the picked languages with `feed.setForYouSettings`, and answers the offer. | The same heading with chips. Offered are the target (always picked, it cannot be unpicked), the app's and the device's languages, the chats' Do Not Translate list and the keyboards' languages, then More for the full list. Preselected is the server's list, or the device's languages when there is none. Saving writes the settings and says "Settings saved". |
| Not now | Answers the offer: a flag of the account on the device (`kTranslationOfferAnswered`). It is never shown again. | The same: `news_tr_answered` in the account's preferences. |

Code: `dialogs/dialogs_news_list.cpp` (`updateOffer`, `checkOffer`,
`showOffer`, `saveTranslation`), `dialogs/dialogs_news_interests.cpp`
(`NewsTranslationBlock`), `api/api_news_settings.cpp`
(`answerTranslationOffer`); Android `ui/NewsActivity.java`
(`translatePrompt`, `answerTranslate`, `addDontTranslateChips`),
`ui/NewsHints.java`.

### A translated post

- **Telegram Desktop.** The post shows its translation in place of the
  text. The line under it says "Translating..." while the request runs,
  then "Translated from {language}", or "Translated" when the language
  has no name. There is no Show Original. The post's menu has "Don't
  translate {language}". It adds the language to the server's list. A
  toast says "{language} added to the Do Not Translate list." and has a
  Settings button that opens the News settings.
- **Telegram for Android.** The same line, with a Show Original button.
  The button turns into Show Translation after it is pressed. The menu
  and the preview have Don't translate {language}.
- **Detection and requests.** Desktop detects at most 10 posts a pass.
  It sends a batch when a held post comes on screen or when nothing is
  left to detect. It keeps translations in memory by post, edit and
  text. Android detects 12 posts ahead of the screen and groups posts
  for 80 ms. It keeps translations on the device by post, edit and
  target. After a `QUOTA`, `PREMIUM` or `FLOOD` error it stops for the
  session.
- **Length.** Desktop counts a text's entities as markup toward the
  32000. It adds 7 for bold, italic or underline, 15 plus the link for a
  link, and 62 for any other entity. A post over the limit is not
  translated.

Code: `dialogs/dialogs_news_translate.cpp`, `dialogs/ui/dialogs_news_row.cpp`;
Android `ui/NewsTranslator.java`, `ui/Cells/FeedItemCell.java`.

### Turning it off

The News settings have Translate Posts (the switch), the target
language and Don't translate posts in (the chips), in both clients. Off
clears the target on the server. Desktop: `settings/sections/settings_news.cpp`;
Android: `ui/NewsSettingsActivity.java`.

### A channel opened from For You

Desktop 7.6 and Android 13.5 go on translating the channel, into the
feed's language.

- **Desktop** (`History::startNewsTranslation`) does so for any post opened
  while the feed's translation is on. It skips the feed's list of languages,
  not the chats', starts with the first message in another language, and
  ends when the user hides the bar. A translation the user chose for the
  channel stands.
- **Android** (`TranslateController.openedNewsTranslation`) does so for a
  post shown translated, if Translate Entire Chats is on.
- Both show the feed's translation of the post without asking again, and
  send `ref` = `news` with `messages.translateText`. Android's code says it
  is for statistics only.

## Chats

The chats' translation is apart from For You's. It has its own settings,
which are the client's, not the server's, except for one flag per chat.

### When a chat is offered translation

- **Who.** Desktop requires Translate Entire Chats on (Settings,
  Language; on by default) and Premium. A channel with `autotranslation`
  set by its owner does not need Premium. Android has the same rule. The
  switch is `translate_chat_button`, and the server's
  `translations_auto_enabled` must allow it.
- **What is counted.** Text messages, not service ones, not only emoji.
  The user's own messages are counted only in a channel with
  `autotranslation`.
- **The rule.**
  - Desktop detects up to 10 messages around the view. It offers when at
    least 6 of them are in a language not on the Do Not Translate list.
    It offers the most frequent such language. With more messages the
    rule stays 6 in 10.
  - Android counts at least 6 messages. It needs 60% of the known ones
    translatable and under 65% unknown. In an `autotranslation` channel
    it needs 2 messages, 2 translatable and under 80% unknown.
- **Which messages, and for how long.**
  - Desktop adds every message it draws, and keeps those added before,
    up to the screen's count plus ten. When older messages are loaded,
    it also goes through the loaded history until ten messages have a
    language.
  - Android detects the language of every message a page of the history
    brings, not only those on screen. Once a chat is offered, the offer
    is not taken back for the session, and it is kept on the device.
  - In both, scrolling to the end of the history does not take the bar
    away.
- **Hidden.** No offer for a chat whose bar the user hid:
  `translations_disabled` in `userFull` and `channelFull`, set with
  `messages.togglePeerTranslations`. This is the one setting Telegram
  keeps.

### The bar

A bar over the history.

- **Offered:** "Translate to {language}". A click translates the whole
  chat: every message on screen, 20 per `messages.translateText` by ids.
  The client keeps no per-message choice.
- **Translated:** "Show Original". In an `autotranslation` channel the
  bar says "View Original ({language})". A click goes back to the
  original.
- **Auto.** A channel with `autotranslation` starts translated as soon
  as its language is detected.
- **Persistence.** Desktop keeps the translated state in memory for the
  session. Android saves it per chat on the device (`translatingDialogs`).

The bar's menu, the same in both:

| Item | What it does |
| --- | --- |
| Translate To {language} | Picks another target for this chat. Desktop keeps it for the session. |
| Don't translate {language} | Adds the detected language to the Do Not Translate list. It also hides the bar in this chat (`togglePeerTranslations(disabled)`). A toast says "{language} added to the Do Not Translate list." with Settings. Desktop opens the list from there and shows the bar again if the user takes the language off. Android shows the item only with Premium. |
| Hide | `togglePeerTranslations(disabled)`. A toast says "Translation bar is now hidden for this channel." (or group, or chat) with Undo. |

After Hide, the chat's own menu has Translate on Desktop. It shows the
bar again (`togglePeerTranslations` without `disabled`).

The target is the app's translation language. On Desktop it is the
saved choice, else the first Do Not Translate language that can be a
target, else the interface language. When the detected language is that
same one, it is English, else Spanish.

### The Do Not Translate list

One list for all chats and accounts, in the app's settings.

- **Desktop.** It defaults to the interface language and the system's.
  It cannot be empty. It also limits the Translate button in a
  message's menu.
- **Android.** It defaults to the interface language.
  `RestrictedLanguagesSelectActivity` edits it.
- **For You** keeps its own list on the server. Android offers the
  chats' list as chips in For You's offer.

Code:
- Desktop:
  - `history/view/history_view_translate_tracker.cpp`: detection, the
    rule and the requests.
  - `history/view/history_view_translate_bar.cpp`: the bar, its menu
    and its toasts.
  - `history/history.cpp` (`translateOfferFrom`): `autotranslation`.
  - `data/data_peer.cpp` (`saveTranslationDisabled`).
  - `window/window_peer_menu.cpp` (`addTranslate`).
  - `boxes/translate_box.cpp` (`ChooseTranslateTo`).
  - `core/core_settings.cpp` (`DefaultSkipLanguages`).
  - `boxes/language_box.cpp`: the settings.
- Android:
  - `messenger/TranslateController.java`.
  - `ui/Components/TranslateButton.java`.
  - `ui/RestrictedLanguagesSelectActivity.java`.

## KomaruGram

Chat and feed workers share a cache keyed by the first 2,000 bytes
of each trimmed text, ending at a UTF-8 character boundary. A guess
below 0.5 counts as unknown. Telegram performs the translation, unless the
user chose the device ("[On the device](#on-the-device)").

- macOS builds with cgo use Apple's [NLLanguageRecognizer](https://developer.apple.com/documentation/naturallanguage/nllanguagerecognizer)
  independently for each message. For texts under 30 code points the
  threshold is 0.8 because isolated words can easily be misclassified.
  No fastText module is loaded, even for an unknown language.
- Other builds share one fastText `lid.176` instance in `pkg/langid`.
  The sandboxed module is fetched on the first text and the instance
  closed after two minutes without texts.

### Language names

The client needs the names of the languages Telegram translates into,
108 codes (`langnames.Targets`). It needs them in the interface's
language, and each language's name in itself. `cmd/language-names`
takes them from the CLDR tables of `golang.org/x/text/language/display`.

- **What is kept.** The names in every base language CLDR has, 191 of
  them, so a new interface language finds its names already there. The
  file is packed with zstd into `names.zst`: 72 KB, 219 KB unpacked. The
  output is the same on every run.
- **How it is read.** The client unpacks the file on the first name it
  needs and keeps only the rows of the languages asked for.
- **Why not display itself.** It would link the whole of CLDR's tables:
  names of 614 languages, of scripts and of regions, for 261 locales,
  uncompressed. That is 2.2 MB of strings and `uint16` indexes, and
  their structure keeps all of it in the binary.
- **Size.** A stripped build grew by 2.65 MB with display, and grows by
  0.34 MB with `langnames`. That 0.34 MB is all of the automatic
  translation's code and data.
- **When to run the generator.** After a change of `Targets` or of
  x/text's version. A test (`TestFileNamesTargets`) fails when the file
  names other codes than `Targets`.

### For You

`ui/news_translate.go`, `ui/news_translate_offer.go`,
`ui/news_translate_settings.go`:

- **Detection and requests.** Languages are detected for the posts on
  screen and six below. Visible posts go to `feed.translatePosts`, one
  batch of 20 posts and 32000 characters at a time, counted as Desktop
  counts them.
- **A translated post.** The line under it says "Translating..." and
  then "Translated from {language}". The post's rail has Show Original,
  which the feed's translation then leaves alone, and Don't translate
  {language}. The toast after Don't translate has Settings, which opens
  the feed's settings.
- **The offer.** It follows Desktop: it stands before the fourth post,
  and only once a loaded post is in another language. Its chips are the
  languages detected. Either answer is kept per account
  (`preferences.Account.NewsTranslateAnswered`).
- **The feed's settings** have Translate Posts, the language and the
  chips with More. They are saved with `feed.setForYouSettings` when the
  settings close.
- **A refusal** with `QUOTA`, `PREMIUM` or `FLOOD` stops the feed's
  translation for the session, as on Android.
- **Without Premium** everything of the above, a post's Translate button
  too, shows only with `feed_translations_mode_nopremium`.
- **A channel opened from For You** goes on translated, by Desktop's rules
  but for two: Translate Entire Chats turned off stops it, as on Android,
  and so does Show Original on the post. It lasts for the session, and
  nothing is asked for before the channel is known not to have its
  translation hidden. The code is in `ui/news_translate_chat.go`.

### Chats

`ui/chat_translate.go`, `ui/settings_translate.go`,
`tgstore/chat_translate.go`:

- **Who.** Every kind of chat but Saved Messages. It needs Premium, or a
  channel with `autotranslation` or opened from For You, and Translate Entire Chats on. The
  switch is in Settings, Chat Settings, above how messages look. It is
  locked without Premium.
- **When the bar is offered.** By Android's rule, over every message
  whose language was detected while the chat is open. Detection starts
  with the messages on screen and goes on to every loaded message, the
  newest first. An offer stays until the chat is opened again, unless
  its language is added to Do Not Translate.
- **The translation** is put into the messages before the history lays
  them out. A new `ContentRevision` makes the rows lay out again, as
  after an edit.
- **The bar's menu** has Translate To, Don't translate {language} and
  Hide. Hide and Don't translate show toasts with Undo or Settings.
  Settings opens the Do Not Translate list. Taking the language off that
  list shows the bar again. The chat's own menu has Translate while the
  bar is hidden.
- **Persistence.** As Android does, the user's choice for a chat (on or
  off, and its language) is kept per account
  (`preferences.Account.ChatTranslations`). The language and the Do Not
  Translate list are kept for every account (`preferences.Translation`).
  The list defaults to the interface language.

### In place

`ui/translation_place.go`. Telegram Desktop translates one message in a
dialog, and both clients put a chat's translations in without a word.
KomaruGram shows a translation coming, whoever makes it:

- **A message's menu** has Translate, which translates the message where
  it is, an album's texts together, and then Show Original. The language is
  the chat's own, the settings', or the interface's. The user's own messages
  can be translated too; an edit edits what was written. In a chat
  translated whole, Show Original gives back one message of it.
- **On its way,** the message's own text is fainter
  (`model.EntityUntranslated`). Telegram's answer replaces it at once. The
  device's goes over it word by word, ten times a second: what is
  translated, then the rest of the original from about the same place
  (`translation.Coming`), so that the bubble keeps about its height.
- **The mark** before a message's time tells that it shows a translation.
- **The same in a chat translated whole and in the feed.**
- **Text selected** in a message is translated in a dialog, as before.
- Translations are kept while the chat is open, and a message edited loses
  its own. The cache keeps the heights of the originals alone.

### On the device

`ui/translation_device.go`, `ui/settings_translation.go`. With a language
downloaded, the external integrations (Speech recognition and translation)
have Translate on this device
([EXTERNAL_INTEGRATIONS.md](EXTERNAL_INTEGRATIONS.md#translation-on-the-device)),
and Telegram is then given no text to translate:

- **Everything above works as it does**, by the same rules, without
  Premium. A chat's hidden bar and the feed's settings are still kept by
  Telegram, which may refuse the latter without Premium: not checked.
- **One at a time.** Messages and posts go to the model one after
  another, what is on screen first, and each shows once it is done.
  Show Original and leaving the chat end the work.
- **Languages that are not there.** The bar still offers the chat's
  translation, and a click on it offers the download first. In a chat of
  several languages, and in the feed, those that are not there are left
  as they are. A chat in a language the model does not know has no bar.
- **A text in the language asked for** already is not translated, and the
  user is told so. The dialog of a selected text says that it was
  translated here.
- **Secret chats** have Translate in a message's menu, and no bar.

### Differences from the official clients

- Posts and messages of no language detected are not translated. Desktop
  and Android translate them anyway, which would send texts of a word or
  an emoji.
- Own messages are not translated with the chat, even in a channel with
  `autotranslation`, only from their menu. Their text stays the one the message field edits.
- Desktop's default Do Not Translate list adds the system language. The
  client reads no system language, so the default is the interface
  language alone, as on Android.
