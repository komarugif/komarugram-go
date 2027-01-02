# Messenger UI components

The messenger's UI (`internal/messenger/ui`) is built from a small set of its
own components on top of Gio and a few `gio-mw` widgets. New UI reuses them,
so that the same thing looks and moves the same everywhere: a tab row is a
`tabRow`, a clickable row is a `surface`, a dialog is a `modal`. Before
writing a new one, look here; when a component is missing, make it general,
put it next to these, and add it to this page.

## Rules

- **Update, then Layout.** A component handles its input in `Update` (or a
  `Clicked` method) before the frame is drawn, and only draws in `Layout`.
  `App.Update` runs before `App.Layout`; a component that is only laid out
  handles its events at the start of its own `Layout`, as `modal` does.
- **The caller keeps the state.** Components keep what they need to draw
  and animate (clicks, tweens, scroll positions), not what is shown: the
  active tab of a `tabRow`, the section of the chat list or the text of a
  message come from the caller or the `Store`.
- **Colors and type come from the theme.** `scheme(gtx)` returns the MD3
  color scheme. The messenger derives its light and dark palettes from
  `#3DAEE9` by default. The system accent preference can supply the seed
  for the main window. Components draw with scheme colors and use
  `token.Typestyle…` for text.
- **Text comes from the catalog.** Every string is a key of
  `localization.Catalog` (`l.T`, `l.Format`, `l.Count`), with a value in
  each file of `localization/languages`. When Telegram Desktop shows the
  same text, the key maps to its `lng_…` key in `telegram_keys.strings`,
  and the server's language pack wins. A store hands data, not words: a
  chat's last message is a `model.Preview` the interface words
  (`l.Preview`), Saved Messages' title is `l.ChatTitle`. See
  `docs/LOCALIZATION.md`.
- **Motion follows the settings.** Animations use `wdk` tweens with `token`
  durations and easings; pass `animate` (from `Window.Motion`) where a
  component can do without, as the spoiler does.
- **Images are uploaded once per frame.** Draw decoded pictures through
  `imageOps.Op`, whose `BeginFrame`/`EndFrame` drop textures not drawn.
- **Stores change in the background.** A store calls its `changed` callback,
  which invalidates the window; components read the store again on the next
  frame and never block on it.
- **Every control tells what it is.** A clickable element is named to
  accessibility, text or not: see "Semantics" below.

## Semantics

The router builds a semantic tree of each frame
(`input.Router.AppendSemantics`): what a screen reader is given, and what
the tests find controls by. A node is a clip area that declares something:
a class (`semantic.Button`, `CheckBox`, `Switch`, `RadioButton`, `Editor`),
a label, a description, whether it is selected or enabled, and the
gestures its handlers take. Every `widget.Clickable` declares itself
enabled, so a clickable that says nothing else is a node too, a nameless
"button" to a reader.

- **Declare inside the clickable.** The class and the label go into the
  area the input is in: inside the content a `widget.Clickable` lays out
  (it has pushed its area by then), or after `clip….Push` and before
  `event.Op`. Added before `Clickable.Layout`, they land on the area
  around it, as tabs and the search field's icons of `gio-mw` had them.
- **`surface` does it for you.** `surfaceStyle.button` names the element,
  a button; `role` makes it a `semantic.Switch`, `CheckBox` or
  `RadioButton` instead, and `checkable` with `selected` tells whether it
  is on, picked, or the tab or section shown. Every surface sets `button`:
  its text, or what its icon stands for.
- **Elsewhere, `wdk.Semantic`.** `Add` declares a class, a label and a
  selection in the current area; `Layout` lays out a control that takes no
  input, a disabled one, in an area of its own, still there to a reader,
  disabled. The `gio-mw` widgets (buttons, check boxes, switches, radio
  buttons, tabs, the rail, the search field's icons, sliders) declare
  themselves through it.
- **An editor is named by its `Label`.** `widget.Editor` pushes its own
  area, so nothing outside can name it: set `Editor.Label` (the fork's,
  `komarugif/gio/LOCAL_CHANGES.md`) to its hint or the field's title, or
  `wdk.EditorPresentation.Label`. Its text is its description, unless it
  has a `Mask`.
- **Text drawn as runs declares itself.** `chatPage.richText` and `richLabel`
  label their areas with `spokenRuns`, where a covered spoiler is "[•••]".
  Whatever else draws text without `label` has to say it too, and never what
  it hides.
- **Labels are keys of the catalog** or data (a chat's title, an emoji),
  never literals.
- **A handler that only takes keys or Enter and Leave adds nothing**, and
  takes nothing away: a label survives it (the fork's
  `pointerQueue.Frame`; before, such a handler on the root dropped whole
  overlays from the tree).
- **In a browser the tree is what a screen reader gets**, as elements of the
  page: `docs/BUILD_WEB.md`, "Screen readers".

Tests read the tree through `semanticTree` (`semantics_helpers_test.go`),
not walks of their own: `semanticsOf(router)` after a frame;
`labeled(text)` and `controls(class, text)` find nodes in the order drawn;
`control(t, class, text)` is the first enabled one, for a click
(`queueClick(router, center(bounds))`); `requireSemantics(t, tree,
semanticWant{class, label}…)` fails, with the tree as text, for each
control missing or taking no click. Only what hangs from the root counts,
so a lost subtree is caught. A screen that gains a control adds it to
`semantics_test.go` when a reader must find it; `TestDumpSemantics`
(`SEMANTICS_DIR`) saves the trees of the window's screens as text, with
the list of what takes clicks there without a class or a name.

## Fingers

A touch has no buttons (`pointer.Event.Buttons` is empty for it), no right
click and no hover. What a widget takes from the mouse it takes from a finger
through `touch.go`:

- **A press** is `primaryPress(e)`, not `e.Buttons == pointer.ButtonPrimary`.
- **A menu** opens by `menuPress`: at a right click, or once a finger has been
  held in place for `touchHold`. It takes the pointer then, so lifting it
  clicks nothing. Its tag is laid out over what has the menu, under a
  `pointer.PassOp`; the lists keep one for each row (`menuHold`). What only
  notes where a menu would open asks `maybeMenuPress(e)`.
- **A drag** in a list waits for the hold as well (`pinReorder`, `dragTiles`):
  a finger that moves at once scrolls. On a pinned chat the hold opens the
  menu, and moving on closes it and lifts the row.
- **The keyboard** is on the screen, over what is read. `touchInput` tells that
  the window is used with fingers: a chat opened and the picker leave it down
  until a field is tapped.
- **The field's menu** opened by a finger also cuts, copies, pastes and selects
  all. Other fields have no menu, for the mouse neither.
- **The viewer** (`viewer_touch.go`): two fingers zoom and move the picture; one
  moves an enlarged one, and swipes to a neighbour or down or up to close; a
  double tap on a photo enlarges it there, or fits it again. The mouse drags to
  a neighbour too. The pictures lie in a row a window apart (`viewer_swipe.go`):
  the neighbour comes in with the finger, a swipe past the edge of an enlarged
  one reaches it, and an arrow, a key or a thumbnail moves the row the same way.
  To a picture further off, the two crossfade in place. Both are the music
  player's motions between covers, on its spring (`playerSpring`); a key held
  shows each at once. A window narrower than 600 dp (`viewerSides`) has no
  buttons beside the picture, which takes all of the width, and a video's bar
  has a row of its own where the buttons leave it under 180 dp. Of its bar's
  buttons such a window keeps Forward (Send for an inline result), a story's
  heart and Close; the rest are in a menu (`viewer_more.go`), when they are two
  or more. A new button goes into `barActions`, which both the bar and the menu
  are made of. `VIEWER_PHONE`, `VIEWER_SWIPE` and `VIEWER_MORE` render these.

Nothing may be reached by hover alone. Text in messages is selected with the
mouse only; a finger copies it from the menu. Tests send touches with `finger`
(`touch_test.go`).

A control that its click takes off the screen reads the click through
`clickedAway`: a finger lifted leaves the control in the same frame, and one
no longer laid out would miss that and look hovered when it is back.

## One column

A window narrower than the list and a page need side by side (`listMinWidth` +
`pageMinWidth`, 580 dp) shows one of them over its whole width, on every
system, as Telegram Desktop's `OneColumn` does (`one_column.go`,
`App.oneColumn`):

- **The chat is shown while one is open** (`App.chatOpen`), the list
  otherwise. There is no other state: Back leaves the chat (`App.leaveChat`),
  and a window made wide again has both columns. A list the user dragged down
  to its avatars stays one only where both fit.
- **The way back** is the button in the headers of chats, forums and
  communities (`App.returnButton`), and Escape. Both go a step at a time: out
  of the comments or a topic, to the chat this one was opened from, to the
  list, or to what the search found. Escape goes on from the other sections,
  a page of the settings at a time, to the list of all chats
  (`App.leaveSection`), where nothing takes it: Android's Back leaves the
  client there ([BUILD_ANDROID.md](BUILD_ANDROID.md)).
- **Escape is asked for last** (`App.updateBackKey`, at the end of the frame):
  a key goes to who asks for it first. Whatever closes on Escape asks for it
  in its own `Update` or `Layout`, and needs nothing more.
- **Asking for a list** (a folder, the archive, the search) leaves the chat,
  which would cover it.
- **Settings, news and the other sections** take the whole width as in any
  window without a sidebar. The index beside the news is not shown.
- **The bar of what plays** is over the list too.

`miniAppWindow` (`webapp_window.go`) shows a Mini App there and on any Android
device: the title, the app's buttons and what the user is asked or told, around
a page that covers all Gio draws. What the app asks of the user (its popup, the
phone number, the clipboard) is an `appQuestion` (`webapp_question.go`): under
the page there, and in a window of its own, `questionWindow`, over a browser.
`awayApp` is the bar of one put away.
`MINIAPP_PNG_DIR` renders both.

`ONE_COLUMN_PNG_DIR` renders a phone's window: the list, a chat and what opens
in it, and the widths on both sides of the limit.

## Building blocks (`common.go`, `surface.go`, `buttons.go`)

| Component | Use it for |
|---|---|
| `surface` + `surfaceStyle` | Anything clickable: background of the selected state, hover and press state layer, ripple, pointer cursor, its class, name and selection to accessibility (see "Semantics"). Rows, chips, tabs and text buttons all embed it. |
| `calendar` (`calendar.go`) | A month grid with Monday first. Pass the selected day and inclusive limits in one time zone to `Update`, keep its returned day and pass it to `Layout`. Browsing months leaves the selection alone. |
| `timePicker` (`calendar.go`) | Two numeric `textField`s for local hours and minutes. Call `Set` when opening a form, then `Update` before `Layout`. `On(day)` rejects invalid numbers and local times skipped by daylight saving. The caller checks its own date limits. |
| `textButton(gtx, *surface, text)` | A text-only button in the primary color, as in dialogs and status lines. |
| `tonalButton(gtx, *surface, text, count)` | A filled button in the secondary container color with an optional count, as the actions over selected messages. Where those do not fit the header, as in a phone's window, `selectionBar.layoutNarrow` draws them as Telegram for Android does: the cross and the count at the start, icons with tooltips at the end. |
| `navigationButton` | Icon and title with a 48 dp target, for navigation controls. Header back buttons keep `backButtonGap` (8 dp) before the following title or avatar, as settings and comments do. |
| `revealButton` (`reveal_button.go`) | An icon whose text shows beside it, in the same line, while the pointer is on it or it has the focus: the button widens to the text and the text fades in (`token.DurationMedium2`, at once without animations). The actions of a channel's bottom bar, where the account does not post (direct messages, discussion, notifications, a gift), are these, and so is Add to News in a channel not joined where its text does not fit beside them (`newsTextFits`); `COMPOSER_VIEW=channel-readonly-hover` renders one open. |
| `button.Filled()` / `button.Text()` (gio-mw) | The main and the secondary action of a dialog or a card, side by side with a `layout.Spacer{Width: 8}`. |
| `label`, `centeredLabel` | Text in a typestyle and color, limited to a number of lines (0 is unlimited). |
| `card(gtx, content, padding)` | A rounded surface container; `defaultCardPadding` for settings and profile cards. |
| `pill(gtx, text)` | Text on a rounded plate, like service messages and the "Choose a chat" hint. |
| `toast` (`toast.go`) | Every error and outcome of an action (sent, copied, saved, failed): a grey plate at the bottom of the list or dialog it is about, gone after four seconds, a new one replacing it. Never keep such a message as text on screen. The history's is `chatPage.toast`, over the composer, floating or classic; a dialog's is `modal.Toast`, under the dialog when there is room; the chat list, `scrollPage` (settings, profile), the picker and the media viewer have their own. A failure that repeats on every refresh is told once: compare with the one told last. A load that failed keeps a round retry button (icon only, `history_jump.go`, with the ones that scroll to the start and the end of the history), without the error text. The buttons that scroll are not there at the end of the history, nor within 480 dp of it, as in Telegram Desktop (`jumpReserve`), and the one to the start not within the same of the start; the retry stays. Errors of fields with room beside them (sign-in, passwords, profile, program paths) stay under the field. |
| `undoBar` (`undo.go`) | The toast that undoes the window's last action, `App.undo`: `offer` shows it with Undo for five seconds, as Telegram Desktop's `UndoToast`, and the next one commits the one before. An action with a `commit` is put off till then, with the seconds left in a ring beside the button; one without is done already, and `undo` takes it back. What waits is hidden by the store (`model.Withholder`, `model.Withholding`), so that every window of the account shows the same; `commit` runs away from the window's goroutine and calls the release itself, for the window may be closed by then. A client that quits meanwhile has not done it. It is drawn over all the window, over the message field of the page open, and the other toasts show above it (`toast.raise`). Deleting chats and clearing histories go through `App.takeChats`, one or many, and folders through `App.removeFolder`. An action whose place may close gives `stands`, which takes the offer away with it. Ctrl+Z is the button's: `inField` takes it from the chat's field while that is as it was when the action was offered, and `shortcut`, after the window's content, where no field took it. `cmd/render-all -only '^undo-'` renders it. |
| `tooltips` (`tooltip.go`) | What a button does, as Chromium's own tooltips show it (`ui/views/corewm`): half a second after the pointer came over the button, for ten seconds at most, gone on a press (and not again over that button until the pointer leaves it), a key or the pointer leaving; 10 dp right of and 15 dp below the pointer, slid back into the area and above the pointer where there is no room below; text of `TypestyleBodySmall`, wrapped at 800 dp or half the area, on Chromium's colors, white or #292A2D, in a 1 dp border of the text's color, padded 4, 8, 5, 8, without rounding or shadow. One shows at a time over an area: `begin` at the start of its frame, `target(gtx, clickable, text)` inside each button's own area, and `layout` at its end, over all of it. The media viewer's buttons have them (`viewerButton`, `sideZone`, `plateButton`, `layoutLike`), and the editor's icons (`editIcon`), which show theirs when they cannot be pressed too, as Chromium's buttons do; its text buttons say what they do already. Elsewhere a disabled button shows none. A `surface` shows its `button` label as its tooltip when its style has `tips`, as the buttons over the files of the box of files do (`filesBox.tips`, an area of its own over the box). `VIEWER_TIP` renders one, the editor's Undo with `VIEWER_EDIT`, and `COMPOSER_VIEW=files-spoiler` the box's spoiler button's. |
| `infoTable(gtx, rows)` (`info_table.go`) | A table of what something is, as Telegram Desktop's `Ui::Table` of a gift: an `infoRow` is a label and a value, with a pill after the value (`badge`, a rarity) or the value in the primary color (`accent`, a peer, an address); rounded border, the labels' column tinted, lines between rows. Not clickable, but for a pill with an `action`, which goes under the value where there is no room beside it: `giftConvert` (`gift_convert.go`) gives a gift back for its Stars with it, after a dialog over the gift's asks. The gift's dialog draws its details with it (`giftFields`); `SHARED_PNG` renders them (`gift-details…`). A row with `open` is a peer: its avatar and name on a plate that reacts to the pointer (`infoPeer`), which `giftDialog.linkPeers` makes of the peers of a gift, whose info a click opens in the gift's place (`App.openGiftPeer`). |
| `vspace(dp)` | Vertical gap in a `layout.Flex`. |
| `fillRect`, `fillRounded` | Filling a size with a theme color. |
| `offset`, `inRect`, `exact` | Placing a widget at a point, in a rectangle or at an exact size. |
| `avatar` / `App.layoutAvatar` | A chat's photo, or its colored initials; pass `layoutAvatar` down as `avatarLayout`. The avatar in a chat's header and at the top of its info (and the account's own on the profile page) opens the photos of its profile in the media viewer (`layoutAvatarTarget`, `mediaViewer.OpenProfile`). |
| `withBadges` / `App.badges` | A name with the Premium star, emoji status, check mark or scam marks around it. |
| `drawBadge`, `drawBadgeRight` | Unread counters. |
| `flatEditor` | A borderless one-line editor with a hint, as in the composer and the picker's search. |
| `textField` | A one-line outlined field with a label, which can mask what is typed (passwords). A field for a password to be chosen has an eye (`newPasswordField`, `peekButton`) at its end, which shows what is typed for as long as it is held down, and takes no focus from the field; the master password of the offer to protect local data has it, in the sign-in and in the settings. In a list that scrolls, `fieldFollower` keeps the field that has the focus in view when the keyboard of a screen takes the room under it (the message of a gift). |
| `searchClear` (`search_field.go`) | The button inside a search field, at its end, that empties it, there while there is something to clear; the field keeps the keyboard. `layoutSearchFieldHint` draws a field with it over a header (the searches in a chat, a forum, the feed, an article, the queue of music), `layoutDialogSearch` over a list in a dialog (chats, countries, languages). `searchBar` is one on its own, of the list of chats and of Storage Usage. All are 40 dp high (`searchFieldHeight`): gio-mw's `search.Bar`, of 56, is not used. `SEARCH_FIELDS_PNG_DIR` renders them. |
| `phoneField` (`phone_field.go`) | The phone number of the sign-in, as Telegram's web client has it: a country field over the number, which finds the country from the calling code as it is typed (`internal/messenger/countries`, where several countries share a code the digits after it tell them, and a country picked from the list stays the one of its code) and opens `countryPicker` (`country_picker.go`, a `modal` with a search that takes names in the language and in English, and calling codes) on a click; the number is written in groups as it is typed or pasted, "+7 900 123 45 67", the caret staying after the digit it was after, and a Backspace or Delete over a separator taking the digit beside it. The list shows each country's flag emoji (`Country.Flag`): where the font has no flags, as Windows' has not (0 of 231 are drawn there), it is the two letters of the country's code, and an emoji set that has flags (Apple, Twemoji, Android, JoyPixels) draws them as pictures; where the fonts show not even letters, only the box of a missing character (a system with no emoji font, as Haiku), the column is left out (`emojiDrawn.shows`). The names of the countries are the keys `country.<ISO>`. `PHONE_PNG_DIR` renders the step. |
| `codeInput` (`code_input.go`) | The login code, a box for each digit, as many sites have it, where Telegram has told how many digits it has (up to 8; otherwise the field is a plain `textField`). It is one editor under the boxes, which takes digits only, pastes and deletes as a line does, keeps the caret after the last digit (the box that has it is outlined), and has no label: the step's title says what it is for. A code that is all there takes itself at once, and the button needs all the digits. The cloud password is not one: it is a `textField`, whatever the user types. |
| `qrView` (`login_qr.go`) | The first step of the sign-in, as Telegram Desktop's (`intro_qr.cpp`): the QR code of a login token to scan with a device where the account is signed in, in round modules with rounded finder patterns in the theme's primary color (`drawKomaruQR`, `computeKomaruQRPalette`), dark on a white plate in a light theme and light on a dark one in a dark theme, which Telegram reads, with a button beside it that makes it dark on white for scanners that read only that (`rsc.io/qr`, Quartile correction as tdesktop's). The logo in its middle is the icon's symbol in the same color (`drawKomaruCenterLogo`, `appicon.Symbol`), 44 dp wide as tdesktop's round one, in a hole of whole modules around it (`qrHole`), which Quartile correction makes up for, the title, the three numbered steps of scanning it, and the button to the phone number, whose step has the button back. A loading ring stands in for the code until its token comes; `account` replaces the token when it expires and when it is accepted. In a window too low for the card the code shrinks, to `qrMinSize`. `PHONE_PNG_DIR` renders it too (`qr`, `qr-waiting`, and `qr-dark…` in a dark theme). |
| `proxyView` (`proxy_view.go`) | The proxies of `internal/messenger/proxy`, as a list and a field: "No proxy", Telegram over WebSocket and the user's own, each with how long it takes to answer (`proxy.Ping`, measured when the view opens, when one is added and on "Check"; `Services.PingProxy` replaces it in the demo) and, where it is the user's, a button that removes it. A link typed in the field is read as it is typed (what it is is told under it) and added with the button or Enter; the one added is the one in use. `LayoutForm`, `LayoutList` and `LayoutCheck` are its parts, for a dialog that keeps the field in sight while the list scrolls; `Layout` is all of them, for the settings' section of the proxies. |
| `proxyDialog` (`login_corner.go`) | `proxyView` in a dialog, which the sign-in has to hold the proxies: it has no settings. |
| `qrPage` (`profile_qr.go`) | The page of a profile's QR code in its info (`chatInfo.OpenQR`), as Telegram Desktop's box of it was before it took Telegram's themes (`peer_qr_box.cpp`): the button in the info's header opposite the one that closes or edits it, where the loading ring is while the info loads (`iconQRCode`, Material Symbols' `qr_code` drawn from its squares), for a chat that has a username. The code of `https://t.me/<username>` is drawn in square modules (`qrShape`), not in the sign-in's round ones, and without its logo, which is the sign-in's only, in the colors of a gradient, on a card that is white in every theme, for a scanner to read, under the avatar and over the username in the same colors (`gradientLabel`); below are the gradients to choose from, `qrGradients`, four colors each for `chattheme.Gradient`, none of them light, and the button that copies the card on its gradient as a PNG (rendered off the frame, as a snapshot is). The choice lasts while the window does. `PROFILE_PNG_DIR` renders it (`profile-qr`, `profile-qr-dark`). |
| `loginCorner` (`login_corner.go`) | The three buttons in the top corner of the sign-in: the language, the theme (each goes on to the next at a click) and the proxy, which opens `proxyDialog` and has a dot where one is in use. The card keeps `cornerMargin` away from the corner, above and below. In the other corner is the way back to the account the sign-in took the window of, where accounts take turns in one (`Services.LeaveSignIn`); the system's Back does it at the first step. |
| `strengthMeter` (`password_strength.go`) | How strong the master password being typed is: five segments and the level in words under them, from `internal/messenger/passwordstrength`, beside the password field of the offer to protect local data and of the settings. It is an indicator and nothing more: a weak password holds nothing back, though the segments are colored by level, from red to green (`strengthColors`, one set for the light themes and one for the dark ones). The estimate is lowered by what is common, the passwords, words and first names of the dictionaries (English and Russian, typed in the other layout too, in capitals or with digits for letters), runs of one character, sequences, walks over the keyboard, keys pressed at random in a small area of it (a mash, such as `dfssfdsdfsfd`) and strings of a few different characters, and dates, and raised by what is none of them. It is not strict about length: eight random characters of every kind are the highest level, and four or five random words are not asked for. The highest level is given only to a password with the usual kinds of characters, lower and upper case, a digit and a special character (`passwordstrength.KindsOf`), however many bits it has; the letters of a script without case count as both cases. The list of the 1000 commonest passwords is SecLists' (MIT; `docs/THIRD_PARTY_LICENSES.md`), the other words are written for it, and words of a language that are in no dictionary are told by how their letters read. |
| `openBrowser` | Opening a link in the system browser; call it off the frame goroutine. |

## Containers and navigation

| Component | Use it for |
|---|---|
| `tabRow` (`tabs.go`) | Tabs of equal width: centered titles, the active one in the primary color, an indicator that slides to the tab switched to, ripple on each tab. `Slide` brings in the content of the tab switched to from its side. Used by the composer's picker and the search. |
| `folderChip` (`folderbar.go`) | A capsule that is selected or not, with an optional counter: folders in the compact layout, sections of the search, a profile's collectible usernames. Put several in a horizontal `scroll.List`. |
| `richLabel` (`rich_label.go`) | A label of `model.TextRun`s: bold and italic parts, custom emoji drawn as their pictures in a square of their own. A custom emoji Telegram marks of the text's color (`MessageMedia.TextColor`, `chatmedia.Manager.TextColored`) is its shape in the text's color, as Telegram Desktop draws it, here and wherever custom emoji are drawn: `emojiFrame`, `imageOps.Colored`. `maxLines: 1` cuts one line with an ellipsis. `markedRuns` makes the runs of a catalog's text whose bold parts are between `**`, as Telegram Desktop's `lng_…` texts mark them. |
| `motionTrack`, `drawStreak` (`motion_blur.go`) | Motion blur, as a camera's 180° shutter: `motionTrack.Streak` is how far a picture moved while the shutter was open (none on its first frame or after it stood still), and `drawStreak` draws the picture as the average of where it was, in premultiplied colors, which blending lays over the background exactly (drawing copies half transparent would not). It asks for the next frame, in which a picture that stopped is sharp. Only with `animate`; the picture must be an image: `App.avatarSprite` makes one of an avatar, a photo cut to its shape or the initials drawn once by the GPU off the frame. The cover's gifts streak in flight, its avatar as it moves into the header. |
| `modal` (`modal.go`) | Enter clicks the button its owner names with `confirms`, and Tab stays in it ("Navigation with the keyboard"). Its optional `canClose` callback may defer dismissal, including clicks on the scrim, while the owner asks about unsaved changes. A dialog over a scrim: animates in and out, closes on Escape or a click beside it, takes the focus: for its `field`, a search or a caption the owner sets before `Open`, or for itself, which keeps what is typed out of the message field under it. A field focused before `Open` loses to the dialog's own request. The owner keeps what it shows until `Layout` reports it closed. Examples: `sessionEndedDialog`, `connectionFailedDialog`, `emojiOffer`, `frozenView`, the delete dialog. |
| `chatRemoval` (`chat_removal.go`) | The one dialog that clears a chat's history, deletes the chat or leaves it, of the window (`App.removal`): the menus of the list and of the header open it with `open(chat, clear)`. It asks the store what that comes to (`model.ChatRemover.PlanRemoval`), then shows its boxes (for the others too, block the bot) and who a group is left to. `App.updateChatDialogs` takes its input before what it lies over. `FOLDER_MENU_PNG_DIR` with `TestChatRemoval` renders it. |
| `userBlocking` (`block_user.go`), `blockedSettings` (`settings_blocked.go`) | Blocks and unblocks a user, a person after a question (`App.askBlock`), from the list, the info and the button in the place of the field of a user blocked; the settings' list of the blocked, with its choice of another (a `chatPickerList`). `TestBlockUser` and `TestBlockFromInfo` render them, as above. |
| `shownMark`, `drawMarkBadge`, `markButtons` (`unread_marks.go`) | The unread mentions and reactions: the badge of a row (one, a mention before a reaction), and the buttons over the history that go from one to the next, with a menu that reads all. `seenMarks` tells the store which were on screen. The frame's calm hides them (`calmMentions`, `calmReactions`). `TestUnreadMarks` renders them, as above. |
| `chatInfo` (`shared.go`, `profile_cover.go`) | A profile: the cover, the cards, the sections of media. Another's is a dialog (`Layout`); the account's own is the same info drawn as a page (`LayoutPage`, `profilePage` in `profile.go`), whose pencil puts the form of the name, username and bio in a card in place of the cards that show them, and whose sections are the archive of its stories and its gifts. Its phone number, username and ID are covered in visual privacy mode. The song a user put on the profile (`PeerProfile.Music`) is a card over their channel's, its cover as big as the channel's avatar (`cardAvatarSize`), which opens their playlist (`SharedSavedMusic`, `users.getSavedMusic`) as a section; its songs play in the window's player, and a click on the bar of one goes back to the playlist (`App.openPlaylist`), the songs being in no chat (`Message.Playlist`). A song in a chat goes on the account's profile from its menu, Save to Profile, while it is not there (`model.SavedMusicStore`, `account.saveMusic`). The account's own playlist is reordered by handles at the songs' right (`reorderRows`, the drag the settings' menus reorder with too); a song's menu has Forward, which sends it anew, and on the account's own Delete (`shared_music.go`). A profile opened from a gift takes the dialog's place rather than lying over it: `chatInfo.steps` (`info_steps.go`) keep the profile before it, its section, scroll and gift, or the gift of a chat, and the header has a back button before the QR code's, which Escape and Android's Back are too; the cross closes it whole. Every way the dialog closes or is opened anew drops the steps (`Open`, `Close`), and so does leaving what showed the gift (`trimSteps`): `TestInfoStepsAreLetGo` checks that they are collected. What opens a profile from within the info goes through `openStep`. |
| `giftSend`, `giftOrderDialog` (`gift_send.go`, `gift_send_order.go`) | The dialogs over the window that send a gift, opened by `App.openGiftSend` from a chat's menu, its info, a channel's footer and the message field: the gifts the peer takes (three in a row, `giftRibbon` for what is limited, sold out or Premium's, `giftPrice`), and over it the one that sends a gift, with the message as the receiver will see it (`layoutGiftMessage`), its words, the switches and a button with all of the price. It is locked while it pays (`giftSend.paid`, one at a time), and tells a refusal over the button (`note`) rather than in a toast, which would lie on the button and its new price in a low window; after an outcome not known the button only opens the chat. With too few Stars it has a link to where they are sold (`buyStars`, by `askLink` as any link), and asks for the balance again once the window has the focus back (`returned`). `giftSend.shown` disables what is under it and hides the site beside the news. `GIFT_SEND_PNG_DIR` renders them, with the pointer over a gift, the button and each place they are opened from. |
| `giftMarketPage`, `marketPicker`, `giftOffer`, `giftBuying` (`gift_market.go`, `gift_market_filter.go`, `gift_market_listing.go`) | The Gift Market, a section of its own (`sectionMarket`): a search, chips (the order, whose menu is `marketSortMenu`; the collection, models, backdrops and symbols, each opening `marketPicker`, a dialog with a search and ticks; the currency), and a grid of cards (`chatPage.drawGiftCard`, shared with a profile's gifts) with a price on each (`marketAmount`, `marketCost` in words). A card opens the `giftDialog` of a profile's gift, whose `offer` puts the prices in its table and the buttons that buy it under it. `giftBuying` is over it, step by step: how it is paid and the words with it, then all it costs, then the password where the wallet signs; it is locked while it pays (`paid`, one at a time), a new price goes on the button for another click, and after an outcome not known it has no button at all. The dialogs are drawn over the whole window (`layoutDialogs`), and a panic in one closes it. `GIFT_MARKET_PNG_DIR` renders all of it, with the pointer over a card, a chip, a row and the buttons. |
| `contextMenu` (`contextmenu.go`) | A menu that grows from a corner of a rectangle, such as the attachment menu. Draws its own shadow. |
| `submenu`, `menuCheckRow`, `submenuArrow` (`submenu.go`) | A menu beside a row of another, as Telegram Desktop's: the folders of a chat (`chatlist_folders.go`). See "Submenus". `TestChatFolderSubmenu` and `TestChatFolderSubmenuLast` render it, with the pointer over it, with `FOLDER_MENU_PNG_DIR`. |
| `drawShadow` (`shadow.go`) | The soft shadow of a rounded rectangle, with `dialogShadow` and `menuShadow`: `modal` and `contextMenu` draw them, so a dialog or a menu built on those needs nothing more. Its intensity is a setting of the appearance section (`preferences.Overlays.Shadow`, in percent of the usual shadow, put in the frame by `withShadowIntensity`). Darker on dark themes; faint where the page is nearly black already. It is a picture made once per radius, blur and color and drawn in nine pieces: a shadow made of a fill per layer cost 20 times the frame without it on a rasterizer without a GPU (`BenchmarkDialogShadowFrame`). |
| `scrollPage` (`pages.go`) | A centered scrollable column for a page, such as the profile. `fullWidth` lays a card of a list out from edge to edge in a page under 480 dp, over the page's margins, as the downloads and the wallet's transfers have it; wider pages keep the margins. |
| `settingsPage.layoutUnderHeader` (`settings_header.go`) | A section of the settings under its header, which stays at the top as the section scrolls, as the info's does. It is laid out within the scrolled content, and the section is clipped under it: no click goes through it, and the wheel works over it. Checked live by the maintainer. `SETTINGS_SECTION=header-scrolled`, `header-scrolled-dark` and `header-two-lines` render it. |
| `speechTools`, `speechSettings`, `spokenWords` (`speech.go`, `settings_speech.go`, `composer_words.go`) | Speech recognized on the device ([EXTERNAL_INTEGRATIONS.md](EXTERNAL_INTEGRATIONS.md#speech-recognition)). `speechSettings` are two cards: the models, in the rows of the emoji packs (`settingsPackRow`), and what recognizes voice messages, locked without one. `chatPage.transcriber` tells who recognizes a recording, Telegram or the device (`deviceTranscriber`, a `model.Transcriber` too, so that the history draws both the same). `spokenWords` is a strip over the composer with the last lines of what is being recorded; a click takes the text in place of the recording. Tests have `speechtest`, a recognizer that hears a word in every half a second. `SPEECH_PNG_DIR` renders all of it. |
| `translateTools`, `deviceTranslationSettings`, `languageDownload` (`translation_device.go`, `settings_translation.go`) | Translation on the device ([EXTERNAL_INTEGRATIONS.md](EXTERNAL_INTEGRATIONS.md#translation-on-the-device)). `translateTools.device` tells whether texts are translated here; the translate box, a chat's translation and the feed's ask it, and then `translate`. An error `translateLacks` names the languages to be downloaded: `translateTools.get` is the dialog that offers them, drawn by the app over the window, and goes on with what it was given once they are there. `liveTranslations` (`translation_place.go`) are the translations on their way, which the history and the feed show in their messages. `deviceTranslationSettings` are two cards, as the speech's. Tests have `translationtest`, a translator that answers what it was told to. `DEVICE_TRANSLATE_PNG_DIR` renders all of it. |
| `shortcutSettings` (`settings_shortcuts.go`) | Context-grouped command cards, physical-key recording and manual-entry dialog, local collision validation and asynchronous desktop collision checks. |
| `menuSettings` (`settings_menus.go`) | One card per menu, stable action IDs, drag handles and hide/show controls. Applies user order only after host availability checks; unknown contributions keep their saved position. |
| `settingsItem`, `settingsChoiceCard` (`settings.go`) | A settings row with an icon, title and optional subtitle. A title alone is vertically centered. With `alignValue`, a value fits on the right or moves below a long title. A `trailing` control after the chevron takes its own clicks. A choice card has a title, choices and a hint. |
| `graphicsView` (`settings_graphics.go`) | The section of hardware acceleration, beside Power Saving: the graphics API, the device and the driver the windows are drawn with (`app.GPUInfo`), and where there is a choice (Wayland, `app.GraphicsChoice`) the API, the automatic one telling what it drew with ("Automatic (Vulkan)", `autoAPILabel`: Vulkan first, OpenGL where Vulkan fails), and the Vulkan device (`app.SetGraphics` through `ApplyGraphics`, at start and on a change). The devices known from the last listing (`preferences.Graphics.Known`) are offered at once; they are listed anew (`app.VulkanDevices`, in the background, once) only when Vulkan is chosen, since listing loads every driver and wakes a discrete GPU asleep, and the listing replaces them when done. The automatic choice is the device it last drew with (`Graphics.Auto`, remembered by `rememberVulkan` from `app.GPUInfo`), loaded with its driver alone. The cards have no hints; the device's tells only that a start takes longer while a discrete GPU sleeps, when one draws (`drawsOnDiscrete`), and the first listing and its error. A device chosen is drawn with its driver alone loaded. A change of the API, or of the device while Vulkan may draw, chosen or automatically (`graphicsChanged`), applies at once: every window makes its GPU anew (`app.ResetGPUs`), the window itself staying. On Windows (`app.D3D11AdapterChoice`) there is no choice of the API, Direct3D 11 drawing: the card of the D3D11 device offers the system's default, named as the first adapter, and the adapters `app.D3D11Adapters` lists, once, the first time it is shown, since listing them wakes no GPU (`layoutAdapters`); the one chosen is kept in `preferences.Graphics.D3D11` and applies at once as the Vulkan device does, an adapter gone keeping its place as not found. The note of a discrete GPU asleep is told when one draws, chosen or the default (`drawsOnDiscreteAdapter`). |
| `buttonRow` (`security.go`) | A secondary action at the start of a row and the main one at its end. |
| `navButton`, `sidebar` | The sidebar's sections and folders, and the switches of the theme and of Ghost Mode (`drawerKey.toggle`). A switch that is on (`drawerEntry.on`) is told by the primary color of its icon and title, in the sidebar, its More menu and the drawer alike; the filled background stays with the section open. |
| `iconGhost`, `iconGhostOn` (`icon_ghost.go`) | The ghost of Ghost Mode, off and on, which Material's icons lack: drawn on their grid of 24, outlined and filled. `GHOST_ICON_PNG` renders them beside Material's. |
| `folderIcon`, `emojiIcon` (`icons.go`) | A folder's icon by the chats it holds, or its emoji. `emojiIcon` centers an emoji in the square an icon takes: a label by itself stands at the top of the room it is given. |
| `walletPage` (`wallet_page.go`) | The Money section. The card displays its address in the configured monospace font, on two lines in groups of four characters, alternating between bold white and regular muted text. The balance and address copy their exact values when clicked. Visual privacy rounds the displayed balance to whole Grams and covers both address lines with one spoiler. Populated lists keep their rows during refresh. `WALLET_SECTION=private` renders the covered card, and `WALLET_SECTION=navigation` renders the sidebar before and after opening Money. |
| `walletStaking` (`wallet_staking.go`) | The Grams in staking, for a wallet that has any: rows under the Money section's card with the stake and with what is on its way back, and the dialog both open. Visual privacy rounds the amounts and leaves out what they earn. `WALLET_SECTION=staking` and `staking-private` render the rows, the dialog and the transactions. |
| `splitter` | The draggable edge between the chat list and the page, where both fit ("One column"). |
| `spoiler` | Covering a value, such as a phone number in visual privacy mode, until it is clicked. |
| `paintSpoiler`, `paintLineSpoiler` (`history_text.go`) | The cover of a text under a spoiler, in a message, a `richLabel` or the `spoiler` above: a rounded plate, the dust of `paintDust` drifting over it in the text's color, cut by the circle of the wave that uncovers it. The chat list's previews draw the same plate and dust. |
| `effects`, `paintDust`, `paintMediaDust` (`spoiler_dust.go`) | The particles of spoilers, as Telegram for Android's (`docs/PORT_ANDROID_EFFECTS.md`): a dust of points over text, one square of 150 dp that repeats, drawn in the color asked; and white points a slow flow carries over media, each beginning its cycle at a random place so that they stay even however long they drift, one square of 320 dp repeated at native resolution over each attachment, turned or mirrored by its index. Both are moved and drawn by the CPU about 30 times a second into one picture a window, kept in its `effects` (`withEffects` puts them in the frame's `Values`; a window without them shows plain covers) and let go of five seconds after the last spoiler drew them. With animations off the text has no dust and the media's stands still. In a window paused while inactive both stand still. Message snapshots own a frozen copy of the particles, and pictures of deleted messages use `withoutEffects`. `paintMediaDust` goes inside the clip of the media, over its blurred picture: the tiles of the box of files, the history's attachments and the chat list's thumbnails have it. In the history a click reveals one attachment with the same circular wave as the text. `EFFECTS_PNG_DIR` saves frames of both. |
| `leaving`, `rowMoves`, `dissolve` (`history_leave.go`) | A message erased while in view leaving the history, as in Telegram for Android: `leavers` finds the rows gone from the snapshot whose messages the store says were erased (`model.ErasedMessages`; all the parts of an album), before `rebuild` forgets them, and `startLeaving` sets them leaving and the rows that stay moving from where they were into their places (250 ms, Android's curve, after a wait: `leaveHold`, 1 s, while a message dissolves, so its dust is seen over the place it left and not over the rows that take it, and 250 ms while one fades, until it is gone; `moveShift` is how far a row is from its place, which the list's rows and the sticky avatars are drawn by). A row under one that left may get its date and its sender's name, and is then higher: its bubble's bottom stays where it was, the date goes to its place from the old one, and the name shows as the room is taken (`rowParts`). The rows that left are drawn over the history where their bubbles were, following it as it scrolls: fading out in the same 250 ms, or, by the chats' setting (`preferences.DeleteEffect`), dissolving: the GPU draws their bubbles off the frame (`askPicture`, `renderSnapshot`), and once the picture comes `dissolve` cuts it into pieces of about a pixel, at most 100 000 for the messages that left together, which fly off from the left edge of each bubble to its right, rise and fade, moved and drawn by the CPU into one picture; until then, and if the picture does not come in half a second, the rows stand, then fade. Not for a message on its way, one kept deleted, one younger than 2 s in a group or a bot's chat, or with animations off: those go at once. A panic in their layout drops them (`recoverLeaving`). `EFFECTS_PNG_DIR` saves the frames. |
| `loadingIndicator` | The [Material 3 Expressive loading indicator](https://m3.material.io/components/loading-indicator/specs), labeled for accessibility. Seven shapes morph as they rotate. The classic ring stands still with animations off. `page` fills a page, `sized` draws it d wide, and `centered` puts it in the middle of a line. `LOADING_PNG` renders both modes. |
| `mediaRules` (`settings_media_rules.go`) | What goes from the cached media on its own, in Storage Usage: rows of the ages by type of chat, the exceptions and the maximum size, and the dialogs that change them (radios, saved with a button; the list of the exceptions; `chatPickerList` to add one, a click picks). `USAGE_PNG_DIR` renders them (`rule…`), with the pointer over the rows too. |
| `clearMessages` (`settings_messages.go`) | Clearing messages in Storage Usage: a row under the history database and on a chat's page, and a dialog in three steps, how much to keep, what would go and what stays, and the progress (`model.MessagesCleaner`). `USAGE_PNG_DIR` renders it. |
| `diskFullBar` (`disk_full.go`), `layoutNotice` | The bar over the chat list while the account's cache finds no room on the disk (`model.DiskState`): a click opens Storage Usage, and where the list is too narrow for it a toast tells it once. `layoutNotice` draws its text, a title in the error color over a line of details, as the bar and the composer of a frozen account have it. `SESSION_PNG_DIR` renders it, with the pointer over it too. |
| `selectionMark` (`common.go`) | The round mark of a thing that can be picked: a check on the primary color when picked, an outline when not. A row that has one draws it, and its buttons, over the row's `surface`, not in it: the row's area would take their clicks. Downloads and Storage Usage share `selectionControl` (`selection_control.go`). It animates the 22 dp mark (`selectionMarkAt`, `markChange`) with the setting of selections, `wdk.AnimationSelection`. Use its 40 dp button for files and chats, or its mark inside a selectable category row. |
| `downloadsPage` (`downloads_page.go`) | The Downloads section of the sidebar and the drawer, as Telegram Desktop's: the files on their way (the window's `attachmentFiles`, which its pages share, so a download goes on in another chat), each with its `downloadRing`, a click cancelling; then the files downloaded, newest or largest first (two `folderChip`s), with their size, date and what became of them (deleted or moved, changed since), the count and size of those there above. A row opens its file and its button goes to the message; the header's button shows the folder they are all downloaded into (made if it is not there yet); marks pick files, which "Delete from disk" deletes after a dialog, as Telegram Desktop asks. A file is the user's: nothing else deletes it. `DOWNLOADS_PNG` renders it, sorted and picked, the dialog and empty. |
| `downloadRing` | A download in a circle (`download_ring.go`): an arc as long as the part received over a faint track, turning while the size is not known, around the mark of what a click does (cancel, load again). The media tiles and the file rows draw theirs in their own circle; each row keeps its own, for the arc to grow smoothly. A video or a GIF on its way into the user's downloads, alone or with its album, has it in the middle of its tile (`downloadMark`), over a plate of how much came: a `surface` laid over the tile, whose click cancels that file, while one beside it plays the video. The menu's item that started it cancels it then too (`menuDownloads`). What comes into the cache on its own (`model.AutoDownloader`, `chatPage.autoDownloading`) draws and cancels the same way, a file in its row; a photo or a GIF the settings do not download shows the mark to load it and its size. `DOWNLOAD_MARK_PNG_DIR` renders all of it, with the pointer over the ring. |
| `scroll.List`, `search.Bar` (gio-mw) | Scrolling lists with a scrollbar; the search field of the chat list. |
| `toggle`, `checkbox`, `radio`, `slider` (gio-mw) | Settings controls. For radio buttons with explanations, `LayoutWithDescriptions` takes labels and a separate map of optional descriptions. The whole row selects the option, as in the channel and group type editor. |

## Messages (`history_bubble.go`)

The history is drawn as materialgram draws it:

- Edits and reaction changes animate the bubble's height through
  `messageResize` (`history_resize.go`), whose state survives message
  revisions. The list follows the visible height; only settled heights
  enter the layout cache. Quotes and accordions keep their own transitions
  without another animation around them. Initial layouts, width changes
  and disabled motion use the final height immediately.
  `MESSAGE_RESIZE_PNG_DIR` renders frames of edits, first reactions and
  reaction wrapping, including messages without a bubble.
- `messageJoins` groups a sender's messages in a row (same sender, same
  day, less than 15 minutes apart): the group shows the sender's name at
  its top and one avatar, which sticks to the bottom of the view while the
  group is in it (`stickyAvatars`). In a group, a member's avatar goes
  to the account's chat with them, or, with none yet, opens their info
  over the group (`chatInfo.OpenOver`), whose first card goes to the chat
  (`model.SenderChatSource`, `sender_chat.go`). A channel's that posted
  there opens it, followed or not; one the account is banned from, with
  nothing of it cached, shows only its info (`chatInfo.OpenClosed`).
  The avatars in the comments and in a forum's topics do the same.
- **Messages of a chat in its info** (`shared_archive.go`): the last row of the card of details, for a chat, group or channel, tells
  "n messages (n in the local cache)": Telegram's count is what a search for "-" in the chat returns
  (`model.ChatArchiver.MessageTotal`), the cache's a count of its rows. A click saves the messages the cache lacks, newest
  first, in a `modal` with `progressRows` and a Cancel button (`ChatArchiver.ArchiveChat`, `tgstore/archive.go`): pages of
  100 at the pace of the history's pages (`historyPacer`), a FLOOD_WAIT told in the dialog and waited out. The messages go
  to the cache with their span, so that the history scrolls through them offline; the history on screen and the room it
  reserves for rows not loaded do not grow by them: the runs saved are kept apart (kv key `archive/<chat>`), and the
  measurer, which lays out the rows of a span of no height known and has the reserve grow by them, does not go into them
  (`Store.CachedFrom` stops at the run); the rows the user scrolls over are kept with their heights and reserved as ever.
  The runs saved are jumped over with the spans by a next saving, after a Cancel or later, which goes on from where it was.
  The media's locations of a saved page go to the cache, not to memory (`archivingKey`). The demo's saving is made up
  (`mockstore/archive.go`).
- **The way back** (`chat_return.go`): a chat opened from another, as a
  sender's from the group or the comments, or a channel's discussion
  from its Discussion button, gets a back button before the avatar in
  its header (the `back` of `layoutChatPage`), a forum's too.
  `App.openReturning` keeps the steps, so the way goes back through each
  in turn, opening again the comments or the topic it was left from; a
  chat opened off it forgets it.
- `bubbleShape`/`shapeOf` round a bubble 16 dp, and 6 dp where it touches
  its group; `chatThemeController.Bubble` takes the same shape.
- `senderColor` colors a sender's name from its avatar color, readable on
  both themes; `datePill` is the tinted date over the history.
- `replyQuote` is the quote of a replied message, which jumps to it;
  `messageFooter` has the comments, views, author, edit mark and time;
  `reactions` wraps reaction chips.
- A photo or a video in the history is at most 420 dp wide and 430 dp
  high (`mediaMaxHeight`, Telegram Desktop's `maxMediaSize`): an upright
  video was half the width of its bubble at 360.
- A photo, a video or a GIF in a bubble, and an album of them
  (`edgeMedia`, `tiledAlbum`), come `mediaInset` from the bubble's sides,
  the gap between an album's tiles (`albumGap`, 3 dp), not the 12 dp of
  the rest (`bubblePadSide`), as in Telegram for Android; from its top
  too where nothing is over them, their top corners then as round as the
  bubble's less the inset (`tileCorners`). Files, stickers, round videos
  and a link preview's media keep the bubble's padding.
  `TestMediaInsetInBubble`; `MEDIA_INSET_PNG` renders them.
- **Media narrower than their bubble** (`media_backdrop.go`) — a tall video
  over a long caption, a photo over wide buttons or a comments bar, an album
  of 500 dp in a bubble of 660 — are drawn in a tile as wide as the bubble
  (`messageRow.fill`), the picture in the middle as large as before, over
  itself stretched to cover the tile and blurred. `bubbleBody` measures them
  (`edgeMediaSize`) with what takes its own width, and draws them last, once
  the bubble's width is known. Only the tile's width follows the bubble: what
  decides the row's height (`timeFits`, `captionWidth`) goes by the media's
  own size, so heights kept of rows and their profiles stay right; keep it so.
  The tiles of an album each take their share of the rest (`widenTile`): one
  cropped at its sides shows more first. A tile barely wider than its picture
  is filled by it (`tilePicture`). The same lies beside any picture of other
  proportions than its tile, as a tall video of the feed's, and in a link
  preview's video; a plain message has no bubble, and its media stay as they
  are. A picture whose two sides are each of one color, give or take the noise
  of compression and a few lines across, goes on in those colors instead
  (`sideColors`): a caption in a black frame, a screenshot. Of a GIF each frame
  is told so, until one that is not: it is then blurred for good
  (`messageRow.blurSides`), not by turns. The blurred picture is 40 px across, made on the processor from 16
  samples a pixel (`imageOps.Backdrop`), for each frame of a GIF that plays:
  about 0.1 ms whatever the frame's size, a 25th of reading it whole
  (`BenchmarkBackdropPicture`). In a browser, where the page plays GIFs, it is
  of the GIF's still. `TestMediaFillTheirBubble`; `MEDIA_BACKDROP_PNG_DIR`
  renders them.
- Media that end a bubble carry its time (`timePlate`, `mediaFooter`) on
  a plate in their bottom right corner, the last tile's in an album, and
  the bubble ends `mediaInset` under them, as in Telegram for Android,
  their bottom corners then as round as the bubble's less the inset, as
  the top ones (`tileCorners`; an album's bottom row, placed before it is
  drawn), but over a comments bar; where the plate does not fit the tile,
  the time stays on its line. `TestMediaBottomCorners`,
  `TestAlbumBottomCorners`. It
  fades out under the pointer, for the picture to be seen whole, as a
  video's own plate does; on a GIF that plays here it fades in, as the
  GIF's time does. A video's own plate, or a GIF's time, that does not go
  beside it moves to the top corner. The time over the corner of a
  sticker or lone emoji the account sent shows only under the pointer.
  Time beside them stays visible. A video
  message has the time it was sent inside, under the circle's right, for
  anyone's, as its duration is under its left (Telegram Desktop's).
  `TestTimeOnVideo`, `TestTimeOnGIF`, `TestTimeOnPhotoHides`,
  `TestStickerTimeOnHover`, `TestRoundTimeInside`; `MEDIA_TIME_PNG` renders
  them.
- `bubbleContent` lists what a bubble holds as `bubblePart`s, and
  `bubbleBody` lays them out itself, not in a `layout.Flex`: what takes
  its own width first, then the quote of the reply and the reactions,
  which fit around it.
- `bubbleBody` puts the footer at the bubble's bottom right: on the
  text's last line when it fits there 10 dp after the text (`footerGap`),
  or in the middle of the reactions' last row when they end the bubble
  and it fits there (Telegram Desktop's `InlineList::updateSkipBlock`),
  the bubble widening for it up to its width, as Telegram Desktop's skip
  block and Telegram for Android do; on a line of its own otherwise, and
  under media, a link preview, a quote or code that ends the text, a last
  line that does not start at the left (right to left), and a bot's text
  while it streams. The footer's own width decides, so the seconds and the
  edit mark move it off the line sooner. `TestTimeOnLastLine`,
  `TestTimeOnReactionsRow`.
- What would make a bubble much wider than the rest of what it holds
  wraps. `captionWidth` wraps a text under media narrower than it (a
  tall video) at the narrowest width that keeps its lines, or, where a
  line more saves 64 dp and a quarter of it, on a line more, not narrower
  than `minCaptionWidth`; measured with `textFlow` once and kept in the
  row (`captionFit`). A caption with a quote that does not fold wraps so
  too, and an album's caption, on its member's row, as narrow as the
  album (`TestQuoteCaptionWraps`, `TestAlbumCaptionWraps`). A quote that
  does not fold is as wide as its text; `richText` draws its plate as
  wide as all the text (`textInteraction.plates`), as Telegram Desktop
  does (`TestQuoteTakesItsWidth`); one that folds, and code, keep the
  whole width, their buttons at the right. `reactionFit` chooses where the reactions wrap, the narrowest
  bubble of no more height, or a row more when that saves a fifth of the
  width and at least 64 dp, or 64 dp alone where the reactions then keep
  to the rest of the bubble; of each the one within 32 dp of the narrowest
  with the time beside the chips rather than alone on a line, then the
  lowest, then the one whose last row is no wider than its first, then
  the rows most even; a row more of chips keeps two each on average
  (`minChipsPerRow`), so that one or two chips go to a row of their own
  under an upright video (`TestFewReactionsWrapUnderVideo`). Eight reactions with a post's views and
  time beside them go on two rows of four, the time on the second, under
  a caption narrower than the one row (`TestReactionsWrapWithTime`). The time goes on their last row
  where it fits the width they wrap at, or the rest of the bubble, and on
  a line of its own otherwise, which counts as a row more: a long
  signature of a post's author no longer widens the bubble beside them
  (`TestLongSignatureUnderReactions`). Telegram Desktop wraps them at the
  widest a bubble may be. `replyLines` puts the text of a
  quote on two lines, about half as wide, where that saves 48 dp and an
  eighth of the width, the second cut with an ellipsis (`richLabel.flat`).
  `BUBBLE_FIT_PNG` renders them, with a post as
  https://t.me/uxfromhell/12666 is (`postLikeChannel`).
- Channel posts have no avatar; groups, channels and bots have an icon of
  their kind before the title in the chat list (`chatKindIcon`).

### Code and quote entities (`history_text_blocks.go`)

`chatPage.richText` groups `model.TextRuns` into inline flows and `pre`/quote
blocks, retaining source rune offsets for selection across them. The block
plate uses theme colors. Code copying uses a compact `ContentContentCopy` icon button; a collapsed quote
reserves a 24 dp right gutter with a 16 dp expand/collapse icon on `surface`,
without a footer row. Quotes animate their height; while contracting they
keep the full text behind a moving clip. Selection fragments and clusters
are clipped too, so hidden lines have no hit regions. Code wraps by graphemes. Source newlines beside
blocks remain in copied text without adding empty lines to the layout.

`TEXT_BLOCKS_PNG_DIR=/tmp/text-blocks go test ./internal/messenger/ui -run
TestRenderTextBlocks` draws both themes, narrow/wide and collapsed/expanded.
`go run ./cmd/render-all -only text-blocks /tmp/text-blocks` runs the same
scenes. The live demo includes the same example at the end of each history.

A code block with a language is colored (`code_colors.go`): its text goes
to `internal/messenger/codehighlight`, which tokenizes it with Prism's
grammars on a goroutine of its own and redraws the window when the colors
come; until then it is plain. Its runs are cut into spans where the color
changes, each still mapped to its run, so selection, links and spoilers
work as before. The eight colors, in `codePalettes`, are the theme's for
light and dark. `CODE_COLORS_PNG_DIR=/tmp/code go test
./internal/messenger/ui -run TestRenderCodeColors` (`render-all -only
code-colors`) draws JavaScript, Python, HTML and a diff in both themes.

A rich message is an article (`article.go`, `article_layout.go`,
`article_blocks.go`): `prepareArticle` makes its blocks' texts one
sequence of runs, each block's a leaf that `textFlow` sets in its role
(`flowStyle`), so the text selects across blocks; `articleLayout` stacks
the blocks, registers one text area of the article's size and lays the
controls over it (code's copy, details' headers, media, buttons, cards).
`articleState` on the row keeps details opened, slideshows' items and
the surfaces, and where its anchors were laid out (`tops`): a link to
`#name` opens the details over the anchor and scrolls to it in the next
frame (`article_anchors.go`; the history with `restore`, under
`bubblePadTop` and `messageRow.articleAbove`). An article Telegram sent
cut short has "Show more" under it (`showMore`), which opens
`articleWindow` (`article_window.go`): a window of its own whose
`chatPage` draws the article as the history does, with its own photo
viewer, dialogs and toasts; `newArticleView` is the same without the
window, for tests. Its bar steps back and ahead once it went to an anchor
(`articleWindow.step`), and holds the search, sharing and zoom
(`article_window_tools.go`): the match gone to is the text's selection,
the others are tinted over the text (under it, the plates of code and
tables would hide them); the zoom scales the window's `Metric`, the same
in every window and kept in the settings. What the bar holds is laid out
with `Constraints.Min` zeroed, and an icon button's content is given its
exact size, since `surface.Layout` passes its caller's constraints on.
Until a rich message's row is laid out, the
history guesses its height from its article (`article_height.go`, sharing
the media's sizes with the layout). A row learns where its article is in
the view (`messageRow.viewTop`, from `chatPage.rowTop`), and media far
from it are not laid out, nor loaded. A table wider than its article
scrolls sideways under its view (`tableScroll`), its view passing presses
to the text under it. `ARTICLE_PNG_DIR=/tmp/article go test
./internal/messenger/ui -run TestRenderArticle` (`render-all -only
article`) draws every kind of block, and a part with its button, narrow
and wide, in both themes.

A message's link preview is a card under its text (`web_preview.go`),
in the style of a reply's quote; a page with an Instant View has a
button under it, as wide, in the style of "Show more". An Instant View
and a Markdown file (`markdown_viewer.go`) are made into a message with
a rich page off the frame (`chatPage.openSource`), which
`sourceEvents` gives to `openSourceWindow`: the article window, whose
bar has a button that opens the source as the system would
(`articleSource`).

Formulas (`formulas.go`) are laid out by `internal/messenger/formula`:
RaTeX (`pkg/ratex`) in a sandbox on a goroutine of its own, as code is
colored. `chatPage.formula` asks for one and redraws when it comes; until
then, and when RaTeX cannot read it or it is too large to draw, its
source shows in the code's font. An inline formula is one `styledtext`
box (`SpanStyle.Box`), its baseline on the line's, scaled down to fit
the line, to half its size at most; a block's is centred, 1.21 times the
text, and scrolls sideways as a wide table does. Either is one cluster
of all its source (`formulaFragment`), so it selects and copies as its
source. `ratex.List.Draw` fills KaTeX's glyphs from their outlines, and
draws what those fonts lack, Cyrillic in `\text`, with the client's text
font (`formulaGlyph`); a formula without a colour of its own takes the
text's. The article's render test draws them once they are laid out
(`waitFormulas`).

The drafts bots stream are messages with `Streaming` set at the end of
the history (`streamed_drafts.go`): a ring (`chatPage.writing`) turns in
their footer, their buttons do nothing, they have no menu and no place
in a selection, and while one may be stopped the composer's Stop
(`messageComposer.stopDraft`) takes the place of Send. Their text types
itself in (`typing.go`): `typingStep` moves a caret along the lines of the
text's fragments and gives the height to show, down to the caret's line;
`typed` replays the recorded text area clipped to what the caret passed,
the caret's line under an edge drawn in strips of falling opacity. The
message a draft becomes takes its caret over in `rebuild`
(`handOverTyping`). Details in an article unfold through a
`heightTransition` of their body (`articleState.opening`), its blocks
faded and the arrow turned with it.

Hashtags, commands, email, phone and card numbers and formatted dates
act on a click (`history_entities.go`, `chatPage.activateRun`). A phone
number, a card or a date opens `entityMenu`, a context menu at the press
(`contextMenu.Place`) with lines that may tell only, or say more in a
second line; what it asks Telegram comes into it while it is open. It
takes the presses itself, before the messages take their clicks, since
menus that read them after open at the previous press when a click comes
in one frame. Formatted dates are written in the reader's language when
the row is made (`messageRuns`), and again when a relative one changes.

### Height transitions (`height.go`)

A view owns a `heightTransition`. `Value` moves from the displayed height
when a target changes or reverses; `Card` measures once, paints the shared
card background at the animated size and clips both drawing and input.
First layout, width changes and disabled animations snap to the target.
Transitions use `token.DurationMedium2` and `token.EasingStandard`.

The disclosure audit covers code quotes, open context menus (including
expanded reactions), modal cards, settings cards (logout confirmation,
privacy/security, fonts, emoji, appearance and integrations), profile editing,
login/lock forms, chat-info cards, reply strips, bot reply keyboards and the
player's height reservation. These views keep independent height state;
`modal.Card` resets with its dialog; one with a card of its own takes the
height from the same `modal.height` (the collectible username's). Fixed-size pickers and attachment forms
retain their existing entrance/exit transition and now also animate changes
to an open panel's height. Menu backdrop sampling follows the displayed
origin so blur does not slide independently of the panel. Cursor menus use
`contextMenu.Place`: choose a side only on opening, then clamp growth to
the window edge instead of flipping the whole menu across the pointer.
A viewport resize snaps both menu position and height and finishes any
entrance in progress; it does not retarget the content animation each frame.

Use `heightTransition.Card` for a stateful card whose contents change height;
plain `card` remains suitable for static or virtualized list items. Keep
source data until a closing strip has reached zero height and disable its
controls as it closes. Avoid animating normal window resizing. The Gio blur capture is aligned to
the deepest downsampling grid so moving the whole capture, as when a menu
grows upward, does not change the blur sampling phase. The older clip- and
size-stability fixes remain in place.

### Pages that open over another (`page_slide.go`)

`App.slide` slides what opens over a chat's page or a forum's list, in from the
right and out to it: the comments to a post, a topic, the history of a
message's edits, a chat's journal, scheduled messages or welcome messages. `newsPage.slide` does it in the discussion
beside the feed. `pageSlide.layout` draws the page and is told what it drew, a
`pagePath`: a page of a new kind joins it by a value of `pageOver`, and
`opensOver` tells which pages slide over which; others change at once.

Only the page open is laid out. The other is drawn as its last frame was, its
operations kept in a list of the slide's own: a page closed holds no media and
no history, and tells the store nothing. That frame takes no input. A page
panicking, a window hidden or locked `forget`s the frames. Lists drawn in one
frame each number the states of `op.Defer` from a place of their own
(`pageSlide.list`), or a tooltip deferred in one would land in another.

### Statistics charts (`chart.go`, `chart_draw.go`, `chart_details.go`, `chart_pie.go`)

Keep one `newChart(&data, titleKey)` per immutable `model.Chart` and call
`c.layout(gtx, catalog)` from the row of a scrolling list. Each line has
one value per X. The range endpoints are inclusive. Replace the chart when
its data changes. `statsChart` in `channel_stats_graph.go` maps each metric
to a presentation and connects it to the page's graph queue.

- `chartLines` follows the visible minimum and maximum. `chartDual` gives
  two lines separate axes. `chartSteps` and `chartBars` centre a step or a
  stack of columns on each sample. `chartShares` normalizes each nonempty
  column and can open a pie over up to nine neighbouring days.
- The plot, miniature and date labels each record their own Gio operations.
  Their keys include size, metric, theme, dataset and line visibility.
  Range and scale changes leave the miniature intact. Handles, details and
  pointer input remain live. A selected column changes the plot's shading.
- The chart claims horizontal drags. A vertical gesture scrolls the parent
  list. For a remote zoom the page sends the original X value and keeps the
  parent chart until zoom out. A pie needs no request. Daily dates use UTC,
  intraday labels use local time and hour indices stay in UTC.

The statistics dialog owns the list and the pending work of each page.
`pageSlide` switches between a chat and its post. Returning keeps the
original list position. Export waits for the page's graph queue and uses
the underlying series, including hidden lines.
Use `go run ./cmd/render-all -only stats` to see the menus, overviews,
controls, zoom and lists at both widths. `TestRenderChannelStats` also
accepts `STATS_PNG_DIR` on its own.

### Boosts (`boost.go`, `boosts_page.go`, `boost_gauge.go`, `boost_rules.go`)

`boostDialogs` are two dialogs over the window: `give(chat)` boosts a channel
or a group, as Telegram Desktop's `BoostBox`, and `page.open(chat)` is what
its admins see. The menu of a chat's header opens both, a link to boost from
the first.

- Work goes off the frame by `boostDialog.run`, which returns what to do in the
  next one; the dialog keeps the results of the opening that asked. A boost
  that is going locks the dialog, and the chat is asked about again after it,
  failed or not: its answer may be lost with the boost given.
- `boostDialog.choose` is all of the reasons not to boost, and the only place
  that gives a boost without a question: a free one. The questions and the
  boosts to take from other chats are `boostAsk`, over the dialog.
- `boostGauge` draws a level and the way to the next one. It takes the counters
  as they are, and fills once its dialog has come to rest.
- `ask(chat, need)` is the same dialog for an admin whose channel lacks a
  level (`AskBoostBox`): it gives nothing, and has the link to ask by. The
  management asks through `managePage.locked`, which a new setting with a level
  uses with a `boostNeedKind` of its own. `lift(chat, n)` is for one who may
  not write until they boost, and closes once they may.
- `boostRules` is the card of a group's page that frees who boosts it of the
  restrictions. It saves a choice once it has rested, and as the page goes.
- What a level lets a chat do is `model.BoostFeatures.At`; a new kind needs its
  text and icon in `boostPerks`.

`linkShare` (`link_share.go`) sends a link to a chat picked over any dialog;
`metricGrid` and `metricCell` (`channel_stats.go`) draw an overview's numbers.
`go run ./cmd/render-all -only boosts` draws both dialogs at both widths.

### Bars over a chat's header (`head_bars.go`)

What takes the header's place, the buttons over selected messages and the
search, comes down from over it and pushes it out, and goes back up. Each has
a `headBar`, which tells how much of it is down, and is drawn by
`layoutHeadBar`; on its way out it takes no input, and shows what it last told
(the count of messages, the text searched). The background of the header is
one for all of them, as a translucent one is drawn once. A page that is not a
chat's, as the topics of a forum, gives its own to `layoutChatPageHead` as a
`pageBar`, with what it has over the header, which moves with it.

### Counters (`badge_motion.go`)

The badges of a chat's row, and of a topic's, are `rowBadges`: they pop in,
shrink away and roll from count to count, as WebK's do. They are kept with the
row's `previewLine`. `inSight` tells whether the row was drawn in the frame
before, by the window's frame number (`withFrameNumber`): what changed out of
sight is there at once. A badge that leaves takes no room, and is drawn over
what takes it. The buttons to unread mentions and reactions
(`layoutMarkButtons`) come and go beside them, with a `rollingCount` each. All
the buttons of the history's corner, those to its ends and the retry too, move
by a `cornerMotion` (`history_jump.go`).

### To a message (`history_glide.go`)

`chatPage.jumpTo` goes to a message and tints it, as Telegram Desktop does: a
reply's quote, the pinned bar, the search in a chat, unread mentions and
reactions; `openAt` does it in a chat opened at one. The history scrolls for 240 ms until the message is in the middle of what
the composer leaves of the view; from one further than a view away it goes the
last view of the way, and one that is not loaded is just there once it is.
`historyGlide` puts the message's row where it is to be in each frame, not the
list, for rows of unknown height and pages that come not to move it, and gives
way as soon as the user scrolls. So the history goes to its end, by the button
and as a message is sent from up in it, where the glide follows the end as the
message comes, and to its start, by the menu of the chat or of the thread:
there is no button for it, as in Telegram Desktop, but over the journal, which
has no menu (`startButton`). Where the start is not loaded and the source cannot
open there, as the journal's, the glide waits at the top for each page of older
ones and ends at the first. `messageTint` comes in half a second and goes
in three.

The glide goes by the switch of lists, `wdk.AnimationListScroll`, and so does
the rise of the history as a message comes at its end (`historyLift`,
`sendFlight.rise`): the message's own flight has another, and either goes
without the other. The tint goes by none but the one for all animations, with
which off it is there for three seconds.

### What is selected (`selection_control.go`)

A selection fades in and out, a message of a chat twice as fast as the rest
(`messageFading`). A row has a `selectionFade`, the color under it:
a message, a link in a profile. A tile has a `tileSelection`: its mark, which
is there while anything around it is selected, in an album of the chat and in
a profile's sections, and the check that grows over the empty mark as it does
in Downloads (`markChange`). Cleared, a mark leaves as it was, with its check.
What was not in sight a frame ago has its selection at once (`inSight`). The
chats picked to forward to, in folders and invites go by the same switch.

The switches of all of these are in the settings (`settings_animations.go`):
`wdk.AnimationSection`, `AnimationHeaderButtons`, `AnimationSelection` and
`AnimationCounter`. A
message has three, side by side: `AnimationMessageSend` for one on its way in,
`AnimationMessageContent` for what is in
one (spoilers, polls, quotes, a video's plates, a bot's text as it comes), and
`AnimationMessageDelete` for one that leaves. One switch was for all three:
settings with it off are read with the three off
(`preferences.splitMessageAnimations`).
`CHAT_MOTION_PNG_DIR` renders them, a sheet of frames for each.

## Messenger views worth copying

- **Chat list rows** (`chatlist.go`): `layoutRowWith` draws any row that looks
  like a chat (avatar, title, time, line, counter) with a `surface` of the
  caller's; search results reuse it for found messages.
- **Chat archive cards** (`chat_archive.go`) sit below stories in **All chats**
  and in the archive. Both use the chat row's size, with the destination's
  icon and latest chat titles. The same sidebar folders and compact chips
  filter whichever list is open.
- **Last message line** (`chatlist_preview.go`): `previewLine` draws a chat's
  or a topic's last message as Telegram Desktop's list does: the sender, the
  arrow of a forward, up to three thumbnails (a video's with a play mark, a
  video message's round, one under a spoiler only blurred), the interface's
  words in the accent colour, and the text with italic, underline, strike,
  code, covered spoilers and custom emoji, which keep playing (Telegram Desktop's
  stop after two loops; the maintainer's choice). It
  is made from `model.Preview` once a message, each run a label of its own,
  so a frame of the list allocates no more than plain text did; its
  thumbnails are Telegram's inline pictures, which come with the message:
  only media without one is downloaded, by `previewMedia`
  (`chatmedia.NewPreviews`), and a thumbnail that failed is asked again
  only after a wait that doubles. `CHAT_PREVIEW_PNG` draws both beside
  each other (`-files`, `-2x-files`).
  A chat's draft takes the message's place, its mark in the error colour,
  unless messages are unread, and what someone does in the chat now takes
  both's (`activityLine`, `activity.go`): a mark stepping a few times a
  second, dots or a swelling dot for a recording, and the words, in the
  accent; the chat's header shows it in place of the status.
  `CHAT_PREVIEW_PNG` saves a list of every kind, light, dark and narrow.
- **Row of stories** (`stories_row.go`): `storiesRow` is the first row of
  all chats and the archive. Like Telegram Desktop's `Dialogs::Stories::List`,
  it shows who has stories now (`model.StorySource`), each an avatar in a ring of a
  segment a story, the unread ones thick in the accent's gradient and the
  seen ones thin and dim, the name under it. It scrolls sideways, and a
  mouse drags it (`dragOnlyHorizontalStrip`, which leaves the wheel to the
  list), and goes up with the chats rather than staying over them; the
  chats in view stay where they are as it comes or goes. A click opens
  the stories in the media viewer (`mediaViewer.OpenStories`), from the
  first unread: the stories of the whole row are one gallery, each one's
  oldest first, the arrows and the strip going on from one's to the
  next one's (`viewer_stories.go`, which keys them apart and asks for a
  neighbour's as the strip nears it); each shown is told seen, as Ghost
  Mode allows. `CHAT_PREVIEW_PNG` draws
  it, `VIEWER_STORIES` the viewer on them.
- **Stories in a chat** (`model.StoryRef`): a message carrying a story is
  a photo or a video headed "Story from …", as Telegram Desktop's
  `MediaStory`, one gone or not told yet a line saying so; a mention in
  a story is a service line, a reply to one a quote of it. A click on one
  opens the stories the history carries in the media viewer
  (`mediaViewer.OpenChatStories`), paged from the history's cache
  (`model.ChatStoryGallery`), not the profile's; a reply's opens the story
  alone (`OpenStory`). The store asks for those Telegram left out of the
  messages once, a peer's together (`tgstore/chat_stories.go`).
- **Opening the media viewer from a chat** (`viewer_opening.go`): a photo,
  video preview or GIF moves from the clicked tile to the viewer's stage, and
  the controls fade in once it arrives. The picture on the page stays where it
  is all along: it is a copy that flies. The
  same thumbnail covers the stage while the full picture loads. With
  animations off the viewer opens at once. Dismissing it during the
  entrance plays the transition back to the tile from the last drawn
  frame. Once open, the controls fade out and the picture shrinks and
  fades in place. While the viewer closes, the chat receives input and
  the overlay keeps requesting frames. `VIEWER_OPEN_PNG_DIR` renders an
  album's opening, closing and interrupted transitions frame by frame.
  A picture anywhere else goes the same way: in the sections of an info, the
  news, a bot's results, the box of files about to go, an article's window, and
  a video message, which keeps its outline. Such a place keeps a `viewerSource`
  of the picture: `update` before its click is taken, `track` after what takes
  the click is drawn, and `mediaViewer.travelFrom` once the viewer is open;
  `mediaTile` does all of it. `VIEWER_PLACES_PNG_DIR` renders each place.
  Avatars use the same transition from the chat or forum header, the info
  dialog and the account's profile. Their mask opens from the avatar's
  configured roundness to square corners. Set `VIEWER_OPEN_AVATAR` to
  `header`, `forum`, `info` or `profile` to render those sources.
  Reopening the same avatar after an interrupted entrance resumes its
  gallery, including any page still loading.
- **Held preview** (`hold_preview.go`): an emoji, a sticker or a GIF of the
  composer's panel or of the box of a set, held half a second, shows large
  over the whole window on the viewer's backdrop, as Telegram Desktop's
  MediaPreviewWidget; moved over the grid with the button held, it shows
  the item under the pointer, and the release closes it and chooses
  nothing. A pass-through area over the grid reads the pointer, and takes it
  from the grid once the item shows, for the grid not to scroll by it: by a
  finger, and on Android by the mouse as well. The grid tells its rows'
  heights and its items' places, Gio telling no item of the pointer over it
  while the button is held on another. A grid that uses it calls `Update`, `row`, `tile` and `area`;
  `Menu` tells the tile right-clicked, by the same places.
- **Menu of an item of the picker** (`composer_picker_menu.go`): a right
  click on a GIF or a recent sticker of the panel opens a `contextMenu`
  over the panel, its items drawn by the message menu's `menuRow`: a saved
  GIF is deleted, one a search found added to the saved ones, a recent
  sticker taken off the recent, as Telegram Desktop's panel offers
  (`model.SavedGIFStore`, `model.RecentStickerStore`). The list changes at
  once; a failure is told and the list asked for again. The message menu
  adds a GIF to the saved ones too (`actionSaveGIF`).
- **Forwarding** (`forward_picker.go`): `forwardPicker` is the dialog that
  picks the chat to forward to, Saved Messages first, with a search:
  the history's selected messages and its message menu use it, and so does
  the media viewer, whose button beside copy forwards what it shows, a
  message or a story (`viewer_share.go`), unless it protects its content;
  a story has its heart there too, red once put, with how many put theirs.
  Online users have the chat list's green dot on their avatars, respecting
  the setting that hides online status. `COMPOSER_VIEW=forward` with
  `COMPOSER_PNG` renders the dialog.
  A click picks a chat or takes it out (`chatPickerList` with a
  `selection`), up to `model.ForwardChatsMost`, and Next opens a
  confirmation step, without navigating to any chat. A folder link and a
  bot's message go to one chat, which a click chooses. Several chats are
  small avatars in one row under the title (`avatarRow`), with their titles
  in tooltips; those that do not fit lie over one another. Under them is
  what goes to the chats (`forwardPreview`): a `chatPage` of its own draws
  the messages as they come, outgoing, with their author and captions or
  without as the switches say (`model.Message.Forwarded`, which the outgoing
  queue shows them by too). It takes no clicks, scrolls past
  `forwardPreviewMost`, and is let go of with the dialog. Back (or Escape)
  restores the picker with the chats picked.
  `FORWARD_SEVERAL_PNG_DIR` renders the steps.
  Messages to several chats are marked `Paced`: the outgoing queue sends
  them one after another with a pause (`outgoingPace`), and a FLOOD_WAIT told
  for one holds them all; what is written meanwhile does not wait. After a
  PEER_FLOOD the rest are not asked for: they stay failed, to be sent again
  or taken back. Telegram publishes no numbers for accounts. Its [bots'
  FAQ](https://core.telegram.org/bots/faq) names a message a second to a
  chat, 20 a minute to a group and 30 a second in all.
  Message forwards can omit the author and, with that selected, media
  captions; omitting the author changes Forward to Send. The choices are
  kept in the outgoing queue across retries and restarts. Stories and
  profile music ask for confirmation without message-forwarding options.
  In the history's selection mode, a click on a standalone attachment
  toggles its message. A click on an album member toggles that attachment,
  and a click in a gap or gutter toggles the whole album. The
  confirmation locks the caption checkbox when an album is only partly
  selected. The outgoing queue strips those captions and keeps the
  captions of complete albums in the same forward.
  `ALBUM_SELECTION_PNG_DIR` renders the selection and its confirmation.
  With one chat picked, an optional Go to forwarded message checkbox opens it at the
  end of its history after success, ignoring the saved scroll position;
  with the author hidden its label changes to Go to sent message. A media
  viewer closes when making this transition, including its separate window.
  `COMPOSER_VIEW=forward-confirm`, `forward-send` and `forward-text`
  render the confirmation's default, selected and text-only states.
- **Saving a video as a GIF** (`viewer_gif.go`): the viewer's GIF button,
  beside forwarding, on a video that does not protect its content, saves it
  among the saved GIFs (`model.GIFMaker`): `video.ConvertGIF` encodes it
  with FFmpeg (H.264 without sound, within 1280×720 and 10 MB, as the GIF
  bot does), or, without FFmpeg, it is forwarded to `model.GIFBot`, whose
  edited status message tells the progress (`model.ParseGIFBot`). The
  dialog is a `modal` with `progressRows`, the rows of the dialog that saves
  a Lottie sticker as a video (`sticker_video.go`); its Cancel stops FFmpeg
  or the wait, and sends the bot `/cancel`. The bot's messages are marked
  read once done with (as Ghost's ReadOnInteract allows), and a video made
  again saves the GIF it made (`MadeGIF`), which Telegram keeps once.
  `VIEWER_SAVE_GIF` renders it.
- **The media editor** (`viewer_edit*.go`, `internal/messenger/photoedit`):
  the viewer's brush, on a photo or, with FFmpeg, a video or a GIF of a message that
  does not protect its content and may be replied to or replaced, opens over
  the viewer, as a mode of it, an editor in the manner of Telegram Desktop's: a crop with its
  proportions, turning and mirroring; pen, arrow, marker, eraser and blur; text
  in four styles; figures; stickers (the composer's picker, `messageComposer`
  with `pick` set, its stickers alone: one that plays is its first frame, on a
  video too); undo and redo; and on a video what is kept of its length. All of
  it is a `photoedit.Scene`, in the picture's pixels: no frames are kept.
  **It is drawn by `photoedit`, not by Gio, on purpose**: Gio blends in linear
  light while FFmpeg's overlay and Telegram Desktop blend in the values the
  pixels hold, so a marker drawn by Gio would come out otherwise on a video,
  and Gio has no eraser or blur. The view is a picture made on the CPU
  (`photoedit.Preview`, which keeps what lies under what changes), a photo is
  `Flatten`, a video gets `Layers`, passes of a picture or of a blur's mask, the
  blur being done by FFmpeg on the frames as they go by, under a mask that stays
  in place (something moving may leave it). Only a text goes through the GPU
  (`renderSnapshot`, `photoedit.Straighten`), for Gio alone shapes text; its edges
  are in linear light. Frames go through RGB for the overlay with their colors'
  matrix stated (`pkg/video/edit.go`): the mean difference from what the view
  shows is about 1.3 of 255, more at the edges of what is drawn, which 4:2:0 cuts.
  Done replies by default (`model.OutboxStore`, its progress and cancel the
  history's); where `model.CanReplaceMedia` allows it a dialog of radio buttons
  asks first, and `model.MediaEditor` replaces the file, keeping the caption, as
  `api_editing.cpp` does. A replacement has no queue: it runs in the dialog, and
  one that fails, on a lost connection or a time limit passed, keeps its file to
  try again or to send as a reply. Escape goes back a step at a time and never
  reaches the viewer (`v.edit.opened()` comes before its keys). The box of files
  (`galleryBox`) edits too: `mediaViewer.editSink` takes the result in place of a
  message (`boxMedia.edit`), without a dialog, under the name the file had, a
  picture not a JPEG staying lossless as a PNG. The file chosen stays as it is on
  the disk; the result is temporary as a pasted picture (`c.pasted`), removed with
  the box or once sent. `stickerStore` gives its stickers from the account's store,
  its source reading only the box's files.
  A GIF stays a GIF: without sound, within 10 MB (encoded again under a lower cap
  if not), and sent with `OutgoingFiles.Animated`. Its plate in the viewer is the
  video's (`playState`), without the sound's and the speed's buttons, played and
  moved by what shows it (`Manager.SeekGIF`).
  The mode is no page of its own: `mediaViewer.layout` goes on drawing the
  backdrop and the picture, and one number (`viewer_edit_transition.go`) takes
  all the way there and back: the bar fades, the strip goes down, the picture
  moves to the stage, the rows fade in, and running backward it reverses them.
  The viewer's picture stays until the editor's has come and is over it, a
  video being paused for it and played on after; with animations off all of it
  is at once.
  A window under 600 dp (`viewerSides`) has rows of its own
  (`viewer_edit_narrow.go`): Undo, Redo and the size over the picture, the
  colors in a row apart, Cancel and Done as icons. A
  tool added goes into `toolsNow`, which both are made of, and must fit 340 dp
  (`TestEditFitsPhone`).
  `VIEWER_EDIT` renders it, with `VIEWER_PHONE` the narrow one: paint, crop, text, shapes, turned, stickers, opening, opening-late, choice,
  work, failed, discard, with `VIEWER_DARK` for dialogs of a dark theme.
- **A profile photo that plays** stays a photo in the viewer (`model.MessagePhoto`, its
  video in `MessageMedia.Motion`, of which `motionOf` makes a GIF): the video's pictures
  go over the photo's, with animations off too, as a GIF opened plays, and anything that
  fails of them leaves the photo. The first photo a profile opens with is known from the chat alone, which does not
  tell its video: the first page tells it (`tellMotion`). Saved, it is an MP4. The demo's
  first photo of each profile plays.
- **Colors of video in the sandboxes**: `resample.Colors` says how a frame's planes are
  read, as its stream tells (VP9's frame header, H.264's parameter set, `colr`), and by
  its size where it tells nothing, as players guess; the zero value is JPEG's. Read as
  JPEG's, as they once were, a video's black is gray and its white dim. FFmpeg does this
  by itself. The viewer's GIFs always play in the sandbox (`configureViewerDecoders`); a
  video it does not take goes to FFmpeg, where there is one.
- **Videos Telegram does not keep as videos**: a WebM, MKV, AVI or OGV comes back a
  file. With an FFmpeg and an ffprobe, Send in the box of files asks first
  (`boxConvert`, `composer_send_convert.go`; radios, converting chosen): the MP4s go
  in place of the files, temporary as pasted pictures are, or the files as they are.
  It runs in the dialog, cancelled as a whole; without FFmpeg, or as documents, nothing
  is asked. `COMPOSER_VIEW=files-convert` renders it.
- **A video without sound**: Telegram makes a GIF of one sent alone (`uploadMedia`
  answers with it animated), unless `nosound_video` says otherwise, and an album
  takes no GIF, so a video in one always says it (or `sendMultiMedia` fails with
  `MEDIA_EMPTY`). The settings of chats choose for one alone,
  `preferences.Global.SilentVideoAsVideo`, by default a GIF; the box of files and
  the editor's reply follow them, in `OutgoingFiles.SilentAsVideo`.
- **Storage channel** (`storage_offer.go`): when Local Premium's sync is ticked
  and no channel of `model.StorageChannelTitle` is found, a `modal` offers to
  keep the lists in a private channel, existing or new; a channel without GIFs
  can then take the whole list, with a warning. Its `progressRows` dialog is
  locked, and shows by itself when a pass goes on after a restart or runs from
  another window. `STORAGE_PNG_DIR` renders the pages.
- **Storage usage** (`settings_usage.go`): Data and Storage → Storage
  Usage (docs/DATA_AND_STORAGE.md). Three cards: the media (the scopes as
  a `tabRow`, a plate of the accounts that could not be read, a bar a
  volume, the ring of categories with a semantic description, the legend,
  Refresh); the data of the application by owner, with the Mini App
  profiles under an accordion and the decoders leading to their
  integrations, and the history database; and the chats (a `search.Bar`
  as the chat list's, `settingsItem` rows with the chats' photos). A
  chat's own page is the first card alone. A legend row is a `surface` of 52 dp with
  its text centred in it, and its check mark inside the plate; a chat's
  check mark is the row's `trailing` control, inside its plate too. Past
  five categories the rest fold under Other, whose arrow turns and whose
  rows unfold as a message's collapsible block does. `USAGE_PNG_DIR`
  renders the page in both themes, narrow, a chat, a selection, its
  states, the Mini App profiles open, and the pointer over the ring, a
  legend row and a chat. Data and Storage opens it at once while it is
  its only page.
- **Devices** (`sessions.go`): the settings section of the account's
  sessions, grouped as Telegram Desktop's Active Sessions, with a dialog of a
  session's details; it asks again every minute while it is open.
- **Search** (`search.go`): a `tabRow` over `folderChip` capsules over a list
  of results with a status line and its action button: a pattern for any
  panel with modes and filters. `recentSearch` (`search_recent.go`) is its
  history while nothing is typed, with a menu on a right click that takes
  the keyboard for its Escape (`key.FocusFilter`, then `key.FocusCmd`).
- **Box for sending files** (`composer_send_files.go`): a `modal` of what was
  chosen in the attachment menu. Photos and videos offer Attachment and File
  tabs along the card's top edge, like the reactions dialog. The selected tab
  determines how the files are sent and how they are shown: media as a grid
  (one picture alone keeps its shape), documents as rows with a thumbnail.
  Ordinary files keep the title and rows. The caption takes the composer's
  text and Enter to send. The group and quality checkboxes depend on what
  `sendfiles` says applies. Files are looked at in the background
  (`sendfiles.Inspect`, `Thumbnail`; a click on a photo, a video or a GIF
  opens them in a viewer of their own, which reads them from the disk and
  knows no chat, with nothing to forward or save: `viewer_box.go`; music as
  "Performer – Title" with its
  cover, from `pkg/audiotag`; the first frame of a video from
  FFmpeg, when there is one); a file that cannot be sent is told in the
  dialog's toast. What it sends is `model.OutgoingFiles` in an
  `OutgoingMessage`, so retries reuse the composer's identity handling.
  The clock on a tile opens `attachmentTimer` in
  `composer_attachment_timer.go`. In a personal cloud chat, a photo or
  video can have a timer or use View Once. The setting follows each file
  through reordering. With any timer set, the selection goes as separate
  messages. Switching to File requires clearing the timers first. The
  outbox also rejects scheduled delivery and videos that would fall back
  to documents. In a secret chat, file rows also have a clock, and the
  default follows the chat timer. See [Secret chats](SECRET_CHATS.md).
- **Incoming cloud attachment timers** (`cloud_media.go`). Timed photos
  and videos show a covered preview with the duration or a 1× mark.
  Opening one gives it a viewer of its own. The first decoded picture
  starts the timer. A voice or round message starts it when playback is
  ready. View Once ends when the viewer closes, a video finishes, or the
  recording stops.
  The account keeps deadlines across reconnects and restarts. On expiry
  it applies the same local deletion policy as for a Telegram deletion.
  With Keep Deleted Messages on, the message stays marked deleted and its
  cached media are protected. Streamed recordings finish downloading
  before playback in this mode. A remote expiry cannot recover bytes that
  were never downloaded. `EFFECTS_PNG_DIR` with `TestCloudMediaTile` shows
  both covers. `VIEWER_TIMED=1` with `VIEWER_PNG` shows the countdown.
- **Dropping files** (`drop.go`): `fileDrop`, the App's, follows the
  `app.DropEvent`s of a drag from another program (`appwindow` hands them
  over, less its own title bar) and draws Telegram Desktop's areas over the
  page of the open chat when it takes files (`chatPage.takesFiles`): one
  for documents, and one for photos or media when `sendfiles.DropStateOf`
  says the files are pictures, or pictures and videos. A drop goes to the
  box above with the Attachment or File tab selected by the drop area. Files
  dropped over an open box join it in its current mode. Where the page is
  comes from the last frame. A browser tells the types of the files at most
  before the drop (`sendfiles.DropStateOfTypes`).
- **Editing a message** (`composer_edit.go`): "Edit" in the message menu, or
  the Up arrow in an empty field (the last message `model.Editable` allows),
  puts the message in the field as Telegram Desktop does: the reply strip
  shows "Edit message" and the text, its cross or Escape gives the field back
  what it had (a reply too), and a check in Send's place saves it through
  `model.MessageEditor` (`messages.editMessage`). A text that did not change
  ends the edit without asking Telegram; an empty one asks to delete the
  message; one too long, or a message that can no longer be edited, is told
  in the toast with Telegram Desktop's texts. `COMPOSER_VIEW=edit`,
  `edit-classic` and `edit-menu` render it.
- **Formatting in the field** (`composer_format.go`): the draft keeps its
  formatting as entities (`messageDraft.entities`, UTF-16, as Telegram's),
  which `shiftEntities` moves with what is typed or deleted. Telegram
  Desktop's shortcuts (Ctrl+B, I, U, Ctrl+Shift+X, ., M, P, N, Ctrl+K, by
  the keys' places) and a menu on a right click over a selection format it;
  Ctrl+K opens `linkDialog`. `formattedEditor` draws the field's text itself
  (the Gio fork's `Editor.HideText` and `PaintText`), run by run: links in
  the accent color, plates under code and spoilers, lines under and through,
  bold thickened and italic slanted from the one face the field has.
  Custom emoji use the history's media manager, clipped to the editor's
  visible rune regions, with the ordinary emoji as fallback while loading.
  `COMPOSER_VIEW=custom-emoji` with `COMPOSER_PNG` renders this field;
  `OUTBOX_PNG` renders pending photos, files, stickers and voice with delivery
  marks. Durable delivery and Local Premium: `docs/LOCAL_PREMIUM.md`.
- **Bots** (`bot.go`): `botPage` on the chat page. The buttons under a message
  are `textButton`s in the bubble (`history_bubble.go`); a callback asks the store
  (`model.BotStore`) in a goroutine and comes back through `botUpdate` to the
  toast. The reply keyboard is a strip under the composer's bar, over which the
  reply strip stacks: `keyboardHeight` is added to `replyHeight` wherever the
  history reserves room for the composer, and `composer.Layout` draws it.
  Its keys take the whole width: the button that hides it is in the bar, left
  of the emoji button (`toggleKeyboard`), and shows it again while hidden,
  as Telegram Desktop's does; `COMPOSER_VIEW=bot-keyboard` and
  `bot-keyboard-hidden` render both.
  An empty chat with a bot draws `layoutStart` in the bar's place. Typing
  `/` lists commands over the composer (`layoutCommands`).
- **Ephemeral messages**. The store merges session-only rows into the
  displayed window by time and thread. The local row id stays stable
  across edits and differs from Telegram's id even for anchored content.
  The original remains in history. Read receipts, cloud drafts, the
  outbox, search and saved layouts exclude private rows. The composer
  uses a lock for a private command or a private reply. The message menu
  uses the server's report options and allows reverting an updated
  version. `EPHEMERAL_PNG_DIR` renders the demo group.
- **Overlays and blur** (`overlay.go`): the floating composer, the context menus
  (including the composer picker) and the toasts may blur what is behind them
  and let it show through
  (`preferences.Overlays`: one transparency for all, a switch each for menus and
  toasts, and `ComposerBlur` for the composer; all off while animations are).
  How it is done, as the composer did it first: the owner of the content records
  it while drawing (`chatPage.layoutHistory`, `chatList.Layout`) into a
  `blurBackdrop` and draws the recording as usual; an overlay calls
  `overlayFill`/`overlayPlate` with it and its own origin in the coordinates
  the recording was made in (`shifted` for overlays drawn in others, as the
  page header's menu), which draws the recording again under a blur and the
  fill over it at the chosen opacity. An overlay whose owner gives none is
  opaque. A toast is never less than 80% opaque (`toastMinOpacity`): its
  light text is only readable on its dark plate. A new overlay: take `p.menuBackdrop()` / `p.toastBackdrop()` (or the
  list's), fill with `overlayFill`. The media viewer's plates over the
  picture, of the caption and of a video's controls, blur what is under
  them with the toasts' switch (`mediaViewer.plateFill`: the picture is
  recorded as it is drawn, and drawn again blurred under the plate's dark
  fill, which stays as it is for its white text; `VIEWER_BLUR` in the
  viewer's render test). Not covered: forms, dialogs' toasts, the viewer's
  own toast and bar, the viewer of an article's window,
  and the toast of the search results.
- **Main window surfaces** (`window_surface.go`): on Wayland and Windows the
  sidebar, chat list (including the compact folder bar) and chat header let
  the desktop show through at `preferences.Global.WindowTransparency`. The
  compositor supplies blur through the same effects as the media viewer's
  window, which follows the same settings (blur, the window's own blur and
  frame; `windowEffects`, `WindowEffectOptions`) and not a blur of its own:
  `appwindow.Options.Transparent` / `BlurBehind`, and
  `Window.SetEffects` to change them; do not pass `app.Transparent` or
  `app.BlurBehind` to a window yourself. `fillWindowSurface` changes only the fill alpha; text, avatars and
  history stay opaque. Other backends retain opaque surfaces. Never paint an
  opaque root behind translucent panels, or stack replacement headers over
  each other. Search and selection replace the ordinary header. The separate
  slider is in Appearance → Transparency and blur; zero disables compositor
  blur and keeps the window opaque. `WindowBlur`, a separate checkbox in the
  same card, can turn compositor blur off without changing transparency; it
  does not depend on animation settings. The media viewer's window has a
  checkbox of its own, `ViewerBlur`, on by default and not tied to the main
  window's blur or transparency (`viewerWindowBlur`; its backdrop has its
  own alphas). The viewer's window draws a frame only for an event or an
  animation, so it subscribes to the settings and asks for a redraw
  (`Window.Invalidate`, safe from any goroutine) when they change anywhere;
  its state is still changed by its own goroutine, in `Update`.
  `TestWindowSurfacePixels` checks actual
  frame alpha, with `WINDOW_SURFACES_PNG_DIR` saving the frames.
- **The window's own blur** (`internal/wallpaper`, `internal/appwindow/backdrop.go`):
  the window can blur the desktop by itself, without the compositor. It
  reads the wallpaper, makes a picture of each screen several times smaller
  and blurred once on the CPU (`wallpaper.Render`: 320 px on the longer
  side, three passes of a box), and draws the part of it the window is over
  under its surfaces (`Window.LayoutDesktop`, called first in
  `App.layoutWindow`), stretched by the GPU. The window is then opaque to
  the system, with the system's frame, and the surfaces are filled as those
  of a transparent window are. The picture stays where it is on the screen
  while the window moves, so it looks as the compositor's blur does while
  only the wallpaper is behind the window; other windows behind it do not
  show. The picture is not drawn as it is blurred: `wallpaper.Acrylic`
  makes of it, for the color of the surfaces and how much they show, the
  one under which they look as over the acrylic of Windows, which lifts
  dark colors toward a gray, and whose compositor adds what shows through
  to the window's pixel as bytes, where Gio mixes in linear light. Its
  numbers are measured on Windows 10: a window drawn both ways at the same
  places differs by a level of 255 on average at 35% and 70%, light and
  dark, and by 4 to 9 at a point, where the blurs differ in shape; the
  noise of acrylic is not drawn. The picture is made anew when the
  theme or the transparency changes (320 px, under a millisecond). `Window.OwnBlurSupported` tells whether it can be done,
  `CompositorBlurs` whether the compositor could; `App.updateWindowEffects`
  picks: the window's own where the compositor has none (X11), the
  compositor's otherwise unless `preferences.Global.WindowBlurOwn`, which
  the two radio buttons at the end of the card set for the main window and
  the viewer's alike, shown where both can, and never locked. Where
  the wallpaper comes from and how its change and the window's moves are
  noticed is the system's (`wallpaper_*.go`): on Windows the file
  `SystemParametersInfo` names, placed on each monitor as
  `Control Panel\Desktop` tells, a change of that key and of the file's
  folder (Windows 7's themes write the file in place, with the key left
  as it is; `TestWatcherSeesTheFileWrittenInPlace`), and the window's
  place asked at every frame (Gio draws one at every move); on X11 the
  pixmap of the root window (`_XROOTPMAP_ID`), its `PropertyNotify`, and
  the window's `ConfigureNotify`, on a connection of the watcher's own; on
  Haiku Gio's driver tells both in events (`app.HaikuPlaceEvent`,
  `app.HaikuDesktopEvent`: Tracker's wallpaper of the current workspace),
  which the window gives its watcher (`Window.desktopEvent`), and the
  picture is read only once the desktop is drawn. A
  desktop that keeps no such pixmap (Plasma) has nothing to draw, and
  Wayland tells a window nothing of its place: there the compositor's blur
  is all there is. macOS is not done. A wallpaper per monitor
  (Windows 8 and later) is not read: every monitor gets the one
  `SystemParametersInfo` names. `TestDesktopStaysInPlaceUnderAMovingWindow`
  checks the drawing under a window that moves.
- **Aero's glass of Windows 7, measured** (2026-11-15, Windows 7 SP1 in a
  VM, one monitor of 1920×953): the glass of `DwmEnableBlurBehindWindow`,
  which a Gio window asks for there, photographed over windows of known
  colors, at 23 places and sizes, under 21 settings of the colorization
  for a window without the system's frame and 18 for one with it, active
  and not, each written in `HKCU\Software\Microsoft\Windows\DWM` with the
  DWM restarted after (`net stop uxsms`, `net start uxsms`). The values of the
  key: `ColorizationColor` C and `ColorizationAfterglow` A, colors whose
  alpha does nothing (0x20, 0x80 and 0xFF give the same glass), and
  `ColorizationColorBalance` cb, `ColorizationAfterglowBalance` ab,
  `ColorizationBlurBalance` bb and `ColorizationGlassReflectionIntensity`
  ri, percents taken here as 0 to 1. Everything is in sRGB bytes, not in
  linear light, and clamped to 0..255 before the next step. Every formula
  below is within two levels of 255 of what the DWM drew (the
  coefficients fitted to each setting alone, within half a level, are
  near the round numbers given: 0.7794 for 0.6 + 0.4·0.44). **The glass
  is of three kinds**, and the first measures, of windows without the
  system's frame, missed the one that matters most: a window with the
  system's frame has another glass while it is active, a popup without
  it (`WS_POPUP`) has the inactive one's, active or not. "With the
  system's frame" is the window's style, not what it shows: Gio's window
  that draws its own frame keeps `WS_OVERLAPPEDWINDOW` and takes the frame
  off its client area only, and the DWM gives it the glass of a framed
  window; Gio's window is a popup only full screen:
  - **Blur:** a Gaussian of σ ≈ 2.4 px reaching ±7 px, at the screen's
    pixels: about a tenth of acrylic's. The detail of the backdrop shows
    through it.
  - **Color:** with B the blurred backdrop and luma its Rec. 709 luma
    (0.2126, 0.7152, 0.0722), and s the share of the colorization, 1 for
    the active window with the system's frame and 0.4 for the others,
    `glass = (1 − s)·B + s·(bb·B + cb·C) + ab·A·luma(B)`: the active
    window's is `bb·B + cb·C + ab·A·luma(B)`, the others'
    `(0.6 + 0.4·bb)·B + 0.4·cb·C + ab·A·luma(B)`. Checked with each balance
    alone at 0 to 100 (bb 0, 44, 80, 100; cb 0, 24, 50, 100; ab 0, 32, 64),
    all three at 0 (black, and 0.6·B), and another color and afterglow.
  - **Opaque** (`ColorizationOpaqueBlend` 1, the personalization's
    "Enable transparency" off): the backdrop is not seen;
    `glass = 221·(1 − s·cb) + s·cb·C` (223 without the system's frame),
    whatever bb and ab are.
  - **The reflection** (the diagonal streaks): part 40 of the theme's class
    `DWMWINDOW`, an image in the atlas of the current theme (in Aero's,
    802×604 at 555,0 of a PNG of 1357×780, which also has the frames'
    highlights, parts 34 and 43, and the caption's buttons). A program
    reads it from uxtheme: `OpenThemeData(hwnd, "DWMWINDOW")` (in a process
    that has made a window, or the process is not themed yet),
    `GetThemeRect(theme, 40, 0, TMT_ATLASRECT = 8002)`, and the atlas from
    `GetThemeStream(theme, 0, 0, TMT_DISKSTREAM = 213, …)` with the theme's
    file (`GetCurrentThemeName`) loaded as a module of data. It is
    stretched over the screen, stays in its place vertically, and moves
    with the window horizontally by an eighth of how far the window's
    center is from the screen's: at the screen's pixel X, Y, with cx the
    window's center, W×H the screen and w×h the image,
    `u = (X − (cx − W/2)/8)·w/W`, `v = Y·h/H` (R² 0.994 over the 23
    windows; a window at the screen's center sees it as stretched). It is
    laid over the glass in its own colors,
    `out = glass·(1 − k·a) + k·a·T` with a its alpha and T its color, and
    k by the window: `0.745·min(1, 1.79·ri)` for the active window with the
    system's frame (ri 0.25 → 0.34, 0.5 → 0.67, 1 → 0.74),
    `0.745·min(1, 1.49·ri)` for another (0.27, 0.56, 0.75), and
    `min(1, 1.49·ri)` without the frame (0.37, 0.745, and 1 from 0.75).
    It is laid over the opaque color as well. The streaks of a window with
    the frame are where they are without it, within a few pixels.
  - **A window's own pixels** go over all of it as acrylic's compositor
    has them: `out = P + (1 − α)·glass`, P the premultiplied bytes Gio
    wrote (a surface of 200 at α 0.6, and of 40, 60, 90 at 0.3, within 0.6
    over every glass).
  - **Without Aero:** the Basic theme turns composition off and keeps
    `Aero.msstyles`, part 40 is read as with Aero; the Classic theme has no
    visual styles, `OpenThemeData` fails, and there is no reflection to
    read. Applying a theme writes its colorization in the key (Basic and
    Classic: Sky, 0x6b74b8fc), which stays there while composition is off.
  Not measured: a second monitor (the reflection's screen may be the
  monitor or the whole desktop), and other themes' reflections.
  On Windows 7 the window's own blur draws this glass instead of acrylic
  (`wallpaper/glass.go`; `aeroGlass` in `glass_windows.go`): the watcher
  reads the key (`glassSettings`, Sky where it lacks a value) and the
  theme's streaks (`reflectionStreaks`), follows the key and
  `ThemeManager`'s besides the wallpaper's, and makes each screen's
  picture with `RenderGlass` (about half the screen, 960 px on the longer
  side of 1920, and the Gaussian at that scale) with the streaks
  stretched to the picture's size (`StretchReflection`); the Desktop has
  the colorization (`Desktop.Glass`). The window draws `GlassUnder`, the
  glass with the streaks, made for its surfaces as `Acrylic` is (tables of
  the bytes to draw, not a power per pixel: 12 ms for 960×540), of the
  kind the window has (`GlassState`, from `app.Config`'s `Focused`, and
  `Mode` for a full-screen window): it keeps a picture of each kind it has
  had, and is redrawn at once when it is activated or not. The
  colorization is the DWM's as it is now (`DwmGetColorizationParameters`,
  ordinal 127 of dwmapi.dll, the values of the key in its order), the key
  only where the DWM does not tell: the personalization's Window Color
  previews a color on the frames and the taskbar before it is saved, and
  the key has it only then, and the two differ after a program wrote the
  key. The watcher asks the DWM once a second besides following the keys;
  a change of the colorization alone gives a Desktop of the same pictures
  (the wallpaper is not read again, as a slider dragged in the preview
  would have it every second). The theme's accent on Windows 7 is the
  DWM's color now too (gio-mw's `appearance`, `DwmGetColorizationColor`),
  polled every 5 s. The
  streaks move with the window (`ReflectionShift`), so a window that moved
  far enough for them to move by a pixel of the picture (16 px at 1920)
  has its picture made anew in the background, and draws the one it has
  meanwhile; the first is made in the frame. Under the Basic and Classic
  themes composition is off, `CompositorBlurs` is false, and the window
  blurs by itself whatever the radio buttons say; the Classic theme's
  glass has no streaks. Other systems keep acrylic: the glass of Windows 7
  is its own, and Plasma's blur is close enough to acrylic.
- **The application's icon** (`settings_app_icon.go`,
  `preferences.Global.AppIcon`): a card of the Appearance section with a tile
  (`surface`) for each of `appicon.Choices`: Automatic, which shows the icon of
  the day, the default and the New Year's. It is there where the icon can be
  changed (`appicon.Offered`): the windows' on X11, Wayland and Windows, the launcher's
  on Android (`docs/BUILD_ANDROID.md`). `followAppIcon` (`cmd/messenger`)
  applies the choice, and the days. Plasma shows the desktop file's icon for
  the windows of an installed copy, not theirs, so `install.ShowIcon` changes
  that too. On Windows, it follows the current user's Desktop, Start menu
  and pinned taskbar shortcuts that point to this executable and use its
  default or a generated icon. A shortcut with a custom icon keeps it.
  What is built into packages (`appicon.Images`) is always the
  default: a build of December must not wear the snow in June. Renders:
  `appearance` and `app-icon-hover`.
- **The color of the windows without Aero** (`settings_window_color.go`,
  `preferences.Global.WindowColor`): under Windows 7's Basic and Classic
  themes Windows offers no color for the windows (Window Color is the
  classic dialog there), and the glass keeps the one the theme wrote, Sky,
  its reflection at 0. The Appearance section then has a card of
  Window color (`appwindow.WindowColorOffered`: Windows 7, the desktop not
  composed): the personalization's sixteen colors (`wallpaper.WindowColors`,
  each at the intensity it starts with, measured from the DWM's
  colorization once each was clicked), the name of the one the windows
  have, "As in Windows" back to the system's, and the intensity, 10 to 85 %
  in steps of 5, the alpha of the color as Windows' slider has it
  (`wallpaper.IntensityMin`, `IntensityMax`: 0x1a to 0xd9). The glass is
  `wallpaper.GlassOfColor`: the color and the afterglow alike, the balances
  as the personalization makes them of the intensity, checked against what
  it wrote for every color and both ends of its slider; the reflection at
  half. The color is the settings' only, Windows is not told of it; the
  window draws it (`Window.SetWindowColor`, from the windows' effects) and,
  with the system accent color, the accent is it (`App.accent`). With Aero
  the card is not shown, and the colors are the system's.
- **The window's own frame by choice**: `preferences.Global.WindowOwnFrame`,
  the last checkbox of the Transparency and blur card, has the main window
  draw the frame below in place of the system's (`Window.SetOwnFrame`,
  `appwindow.OwnFrameSupported`: Windows and Haiku; the box is not shown
  elsewhere). A window the compositor of Windows 10 or 11 blurs behind has
  it anyway (`Window.OwnFrameForced`): the box is then checked and
  disabled, and shows what the user chose again once that blur is off. With
  the window's own blur the blurred desktop is under the caption too: the
  window draws it before its frame (`layoutBackdrop`), for the look the
  content asked for in the frame before (`LayoutDesktop`). On Haiku the
  window has no frame of the system's then (`B_NO_BORDER_WINDOW_LOOK`), and
  Gio's driver moves it by the caption, zooms it by a double click there and
  resizes it by its right and bottom edges. The window stays where it is
  seen when the frame changes: its content takes the place of the system's
  tab and border, and gives it back (checked on Haiku: a window at 5,29 to
  1018,741 is at 0,0 to 1023,746 with its own frame, and back).
- **A content over the window** (`internal/appwindow/layer.go`), where the
  system gives one window (Android; `Host.Overlay`): what `OpenWindow` opens
  shows there, over all of a phone or as a card with its title and a cross.
  The content is the same `appwindow.Content` and calls its `Window` as
  elsewhere: `Perform` closes and raises it, `Option(app.Size)` resizes the
  card, `Resizable` is false. An Escape its own `Layout` does not take
  closes it. `PANIC_PNG_DIR` saves it on a phone and on a tablet.
  `Options.PutAway` has Back put it away rather than close it, until
  `system.ActionRaise`; `Placed` tells the content its place in the window, for
  a view of the system's over it, and `LayoutTitle` draws a title of its own.
- **The window's own frame** (`internal/appwindow/frame.go`): on Windows blur
  is acrylic, which is drawn right only behind a window without the system's
  frame, so a window that blurs has none and `appwindow` draws one: a caption
  of 31 dp, the height of the system's at 100%, with the title and the minimize, maximize and close buttons, above
  the content, which gets the rest of the window. The caption moves the
  window, and the system maximizes it on a double click and snaps it; the
  buttons are beside the move area, not over it, or the system would take
  their pointer. Without blur the window has the system's frame again. The
  caption is of the theme's `SurfaceContainer` unless the content implements
  `appwindow.FrameFiller`, as the main window (its sidebar's translucent
  fill) and the photo window (its backdrop) do. A button lights up under the
  pointer and fades once it has left, as the system's buttons on Windows 10
  do (80 ms in, 220 ms out, by eye), and switches at once with animations
  off; the close button is red with a white glyph. The window has a
  border of a pixel all round, of the theme's `OutlineVariant`, drawn over
  the content (`layoutBorder`): the system draws a white line of a pixel
  along the top of such a window behind the content, which showed through a
  translucent caption, and the border covers it. A maximized window has no
  line and no border. `TestOwnFrameIsDrawn`
  draws the frame, and saves both themes with `FRAME_PNG_DIR`.
- **WebKit on macOS** (`pkg/miniapp/webkit_darwin.go` and `.m`): the news
  panel places a WKWebView inside the NSView from Gio's AppKitViewEvent.
  The panel has its own data store and no Telegram transport. On macOS 14
  and later, the messenger and kitchen also offer WebKit for Mini Apps
  and trusted sites in separate windows. WebKit manages named stores
  identified by the profile directory, or a fresh nonpersistent store for
  each ephemeral launch. Earlier systems use a nonpersistent news panel
  and keep external browsers for Mini Apps. Commands run asynchronously
  on AppKit's main queue. A frame must never wait for the queue.
  Run `KOMARUGRAM_TEST_WEBKIT=1 go test -count=1 ./pkg/miniapp` on macOS
  to open test windows with a local site and the bundled Telegram SDK.
- **Mini Apps** (`webapp.go`, `internal/messenger/miniapps`): the window's
  `webApps` owns a `miniapps.Runner`, which asks the store for the link, opens
  it with `pkg/miniapp` and answers the app's events on its own goroutines;
  what it needs the window for (a link to confirm, a failure) is queued and
  taken by `updateMiniApps` on the next frame, shown in the page's `toast` and
  `askLink`. Buttons call `chatPage.openWebApp`; the bot's menu button is
  `layoutBotMenu`, a pill beside the paperclip. A link to a site the user
  trusted opens in the same browser without asking (`chatPage.openSite` →
  `App.openTrustedSite`, the list kept in the preferences' `TrustedSites`); the
  link dialog offers the way there with a checkbox (`chatPage.linkSite`,
  `openLinkTarget`), which trusts the site (`App.trustSite`) and opens it
  there. The trusted list is the settings section «Открывать в браузере Mini
  Apps» (`settings_trusted_sites.go`), under the Mini Apps card of the privacy
  section: a site a row, with its favicon — `internal/messenger/favicons`
  fetches it from the site itself (the icon the page names in its `<link
  rel="icon">`, then `favicon.ico` for the pages that name none; PNG/GIF/JPEG
  and ICO's PNG and BMP entries decode, a BMP without alpha of its own
  taking its cutout from the AND mask under the picture, as Chromium's
  decoder does) and keeps it beside the settings, a vector icon as the SVG
  it came, drawn at the size asked (`oksvg`, as the client draws its own
  marks) — one drawn in `currentColor`, as flathub.org's is, takes the
  theme's text color: the keyword is replaced in the text before parsing
  (`favicons.ReplaceCurrentColor`), the original kept, and a change of
  theme parses and draws it again — a picture as a PNG — and a button
  that takes the site off the list. A vector the renderer cannot parse at
  all is not taken: the next icon the page names is. Icons are drawn as
  they are, as Chromium shows them, not rounded; until an icon is fetched,
  or where there is none, the row shows the site's first letter, as an
  avatar.
- **Menu of a chat in the list** (`chatlist_menu.go`): a right click on a row
  opens it at the pointer, as a `contextMenu` in the header menu's style. The
  rows and the list take the presses as `search_recent.go`'s do (`PassOp` areas
  over what is clicked). Items are `chatRowPin`/`chatRowUnpin` (only in the list
  of all chats) and `chatRowRead`; a pin over the limit is answered by the
  list's `toast` without asking the store, and a store's failure comes back to
  the toast on the next frame. A pinned chat with nothing unread draws
  `drawPin` where its counter would be.
- **Queue panel** (`chatlist_queue.go`): in the place of the bar of the
  chats selected, which it makes way for, how far went what the store does one
  after another (`model.WorkQueue`: messages sent to several chats, pins and
  unpins), for how long Telegram has it wait, and a button that calls the rest
  off: a row for each kind. In the column of avatars it is a ring that opens a
  menu. One alone is not told of until it waits. `cmd/render-all -only
  '^queue-panel$'` renders it.
- **Selecting chats** (`chatlist_selection.go`, `chatlist_batch.go`,
  `chatlist_confirm.go`): choose Select chats from a row's menu or click
  with Ctrl (Command on macOS) or Shift. While selecting, a click toggles
  a chat, Shift extends the selection in list order and Ctrl+A selects
  the current list. Escape or the cross clears the selection. Changing
  folders ends selection. Secret chats and collapsed community rows have
  their own actions and are excluded.
  The avatar shrinks into the same ring and check as in a recipient picker
  (`selectableAvatar`). The action bar floats at the foot of the list.
  The last chat scrolls clear of it. Actions that do not fit move into
  More. A batch uses a snapshot of the selected chats. Folder edits use
  one draft, archive moves one folder request and reads the folder read
  path. A batch removal asks once, after checking the individual plans.
  `FOLDER_MENU_PNG_DIR` with `TestRenderChatSelection` saves both themes,
  phone and avatar layouts, hover states and a sheet of the animation.
- **Channel management** (`channel_manage.go`, `channel_save.go` and the
  other `channel_*.go` pages) lives in the chat info dialog. A pencil and
  the chat menu open the same `managePage` for channel and group
  administrators and for group members allowed to edit the group's
  information. `ChannelManage.CanEdit` gates each step of the draft in the
  store. `CanEditInfo` includes a member's permission to edit the title
  and description. Reactions still require the admin right. Groups use
  All, Some or None, with the same reaction grid for Some. `manageText`
  picks the group wording for the entry points, section headers, rows and
  confirmations, falling back to the common text.
  Each `manageSection` owns its scroll position, controls and pending
  request. Back pops a section. Opening a member profile keeps the list
  in an `infoStep`. The home page saves a draft one change at a time.
  `peoplePage` lists both channel subscribers and supergroup members.
  `CanList` gates each list, including its picker. `CanAddMembers` also
  accounts for direct invitations allowed to everyone in a group.
  When Telegram lists a missing invitee, a single confirmation names the
  user and shows the invite link. Sending uses the selected user ID even
  if no dialog with that user exists. Manual link sharing keeps the picker.
  Member visibility and anti-spam are saved above the corresponding list
  with `manageWrite`. Their confirmed values survive a discarded home draft.
  Group admin rights follow `AdminSections`, with shared permissions on
  and locked, a reason below them and topic management in forums only.
  Subscribers, group members and Removed Users share multiple selection for bans and unbans
  with `chatPickerList.row` and a counted action. A separate `modal` uses
  `progressRows` for the removal queue. Cancel stops pending work, including
  the wait before a retry after Telegram rate limits a request.
  The dialog uses `modal.canClose` to ask about unsaved changes.
  `CHANNEL_MANAGE_PNG_DIR` saves light and dark views, narrow Russian and
  English views, pointer states and frames during card transitions.
  `GROUP_MANAGE_PNG_DIR` covers the owner, an invite administrator and
  a member, the type editor, reaction modes, links, requests and prompts.
  It also covers member and admin lists, pickers, searches, bulk selection,
  admin rights and the two list settings in a small group and a forum.
  `permissionEditor` in `group_permissions.go` draws both the defaults
  and a member's overrides. The media row has a switch and an independent
  expand button. A locked switch explains the reason when clicked.
  `model.GroupRestrictions` keeps the original flags and term separately
  from what the inherited permissions disable on screen. Save uses
  `NextEdit` and `Accept` to commit defaults, slow mode, the boost
  threshold and the group message price in order. Eligible supergroups
  expose `groupMessagePrice` before slow mode. Its switch turns charging
  on or off. The slider follows Telegram Desktop's steps and includes
  the exact price from the numeric field. The income estimate uses the
  configured share and withdrawal rate as in Telegram for Android.
  `group-message-price` in `cmd/render-all` renders both switch states.
  `boostControls` is shared with the boosts page,
  which retains its own delayed save. A member's term uses `calendar`
  and `timePicker`. `peoplePage` keeps its parent when picking a member
  for an exception, so a change returns to the list within permissions.
  `GROUP_MANAGE_PNG_DIR` also covers media, locked permissions, boosts,
  terms, exceptions, removed users and their confirmations.
  Basic groups use these same editors and a single locally filtered
  roster. The owner can preview supergroup settings. Only a save that
  requires migration opens the irreversible change prompt. A full admin
  grant, common permissions and ordinary group edits stay on the basic
  peer. `group_migration.go` moves the profile, preserves the home draft
  and reloads the supergroup's rights before resuming the interrupted
  save. The active chat follows the new dialog. `history_migration.go`
  joins the end of the basic group to the beginning of the supergroup.
  Each keeps its own cache, revisions and paging cursors. The older rows
  are read-only and use separate row numbers so a reply or read receipt
  cannot address a message with the same id in the new chat.
  `GROUP_MANAGE_PNG_DIR` includes the basic group's home, members,
  rights, permissions, history choices and confirmation with hover.
  It also covers the broadcast group offer, explanation and final
  confirmation in `gigagroup.go`. The owner sees the offer in Permissions
  within 1,000 members of the supergroup limit or on a server suggestion.
  Conversion runs separately from Save and keeps the same chat. Members
  get the mute button in place of the composer. Admins can post and use
  invite links but cannot add members directly. Run
  `go run ./cmd/messenger -demo -demo-open gigagroup -demo-quiet`
  for a large supergroup as owner and two converted groups as admin
  and ordinary member.
  The linked channel uses the discussion page without its group picker.
  Unlinking edits the home draft. In a linked group the type editor
  shows approval only while sending requires membership. In a private
  group without a link, location or topics, the history editor uses
  the same radio buttons with descriptions as the type editor.
  Enabling topics makes history visible first. Turning topics back off
  before saving restores the draft choice. The locked switch explains
  the link or the minimum group size. The demo links group 3 to channel 4.
  The group profile opens the member list directly (`group_roster.go`),
  even for accounts that cannot manage the group. The directory uses
  the same search and paginated list, with the account first and no
  administrative actions. A hidden roster can still show the account
  and its own tag. Demo groups 7 and 10 show the non-admin view.
  The participant menu opens the member tag editor (`group_tag.go`)
  in either kind of group. Its message preview uses the sender colour
  and a badge. Removing the tag clears the field until Save. The write
  checks membership and rights again, leaving the current list in place.
  Run `cmd/render-all -only group-manage` for these views.
- **Deleting others' messages in a supergroup** (`history_moderate.go`): for an
  admin who may delete everyone's messages or ban, the `modal` that deletes
  messages (`history_delete.go`) also offers to report the senders, delete all
  their messages or reactions, and ban or restrict them, as Telegram Desktop's
  `CreateModerateMessagesBox`. `model.MessageModerator` tells what to offer:
  nothing when a message is the account's own, the group's or its channel's.
  With several senders each `moderationOption` opens a list to pick from.
  "Partially restrict" opens the `permissionSwitches` that the group's editors
  have too. A single sender's show what they may do now, and of several nobody's
  own restrictions are lifted. The steps go in order (report, restrict, delete,
  then the rest), and a retry after a failure goes on from the one that failed.
  Enter deletes only while nothing else is chosen. `expander` is the button with
  an arrow to what it opens. `cmd/render-all -only moderate` renders it.
- **People in lists** (`personRow` in `settings_blocked.go`) share the
  avatar, centered name or name with detail, and a separate area for
  actions. The blocked list, admin list and join requests use it.
  Channel subscribers and both group member lists use `memberRow`
  (`member_row.go`). One surface spans the row including the action,
  which takes its own clicks. Activity comes from cached presence and
  follows the online visibility setting. The tag is right-aligned, in a
  green pill for admins and owners. When the name needs the first line
  the tag moves beside the status, which can elide to make room.
- **A chat's info** (`shared.go`, `profile_cover.go`,
  `collectible_username.go`): a `modal` whose first page scrolls under its
  header, which shows the name only once the cover's has gone under it.
  The cover, as Telegram Desktop's profile, centers the avatar, the name
  with its badges (`badgesLayout`, emoji status included) and the status
  over the backdrop of the gift the emoji status is (a radial gradient,
  its pattern's emoji around the avatar in `patternTone`) or the profile's
  color, with the gifts pinned to the profile around the avatar, which
  open in the gift's dialog. On a profile whose gifts the account manages
  (`gift_manage.go`), the gift's dialog ends in a button across its width
  that shows the gift on the profile or hides it, and a gift's menu
  (`giftMenu`, drawn by `layoutActionMenu` over the dialog too) opens
  under the dialog's dots and at a right click on the gift in the list;
  the marks of a gift hidden or pinned are white on a round plate of the
  card blurred under it (`giftMarks`, `layoutBackdropOver`). The gifts
  pinned go in another order by a drag (`gift_reorder.go`): the drag of
  the collectible usernames' chips (`chipDrag`, `shared_usernames.go`),
  whose places are the grid's cells, registered over the grid in its own
  coordinates (the list's rows scroll them); the gift taken is drawn over
  the others, which slide (`linkMotion`), and a tap opens it. Under the cover, `settingsItem` cards: a user's
  channel (`settingsItem.layout` with its avatar for the icon), the
  username, collectible usernames as `folderChip`s in lines, the details,
  the theme and the sections. A collectible opens its own `modal`.
  The name fits on one line over the colors from Fragment
  (`collectible_cover.go`). The dialog waits for the account's cached
  palette before its first frame, reading it off the UI thread. A new
  palette fades in over a neutral surface or the previous cover. An
  unchanged palette stays in place while the details refresh.
  `CHAT_MOTION=collectible` shows the first and subsequent openings.
  The gifts' `infoTable` shows the owner's wallet
  address when supplied, the purchase date and the price. A click on a
  grouped address copies it without spaces. The name copies the mention,
  the `filledButton` copies the link and the menu also offers sharing and
  opening the Fragment page. The table begins with what the name leads to, a
  peer whose info a click opens in the card's place (`App.openLinked`). The
  card does not belong to the info: a `collectibleHost` tells it where it is
  shown, and the wallet's list of collectibles shows it too. For a name in the
  account's own wallet, "Link to…" opens `usernameLinking`
  (`collectible_link.go`) over the card: rows of `chatPickerList` under the
  kinds of chats, then a question of what the name leaves; it is locked while
  Telegram is asked, and makes no payment. `PROFILE_PNG_DIR` saves the card and
  its hover states as `profile-username-*`, the linking as
  `profile-username-link-*`.
  `model.PeerProfileSource` gives the profile; `SHARED_PNG` saves it.
  On the account's own profile page, the cover background and its fade
  span the page's full width while the avatar and cards stay in their
  centered column. `PROFILE_PNG_DIR` includes light and dark own-cover
  variants for checking this on a wide page.
  A profile's song, personal channel and bio share one reusable card
  (`chatInfo.layoutSummary`) in both dialogs and the account's page, with
  an animated height. Missing rows are omitted; editing replaces the bio
  with the profile's form while the song and channel stay available.
- **Forum page** (`forum.go`): the topics of a forum chat in place of its
  history, under the chat's header (which opens its info). A row is drawn as the
  chat list's: `surface`, icon plate (`fillRounded`, the topic's colour, a house
  for General, `drawPin`/lock for the marks), badges through `drawBadgeRight`.
  A topic opens as `commentsView{topic: true}` shown by `layoutComments` on
  the thread's `chatPage`, whose `topic` flag makes it read what it shows;
  its header tells how many messages it has (`topicCount`, from the
  thread's `History.Count`, the topic's first message not counted, as
  Telegram Desktop's). The search button at the end of the forum's header
  (`forum_search.go`, `model.ForumSearcher`) searches all the topics: a
  field over the header, as a chat's search has it (`layoutSearchField`),
  and what is found in place of the topics, each message drawn as its
  topic's row draws its last one; a click opens the topic at the message
  (`OpenTopicAt`), tinted. Going back finds the search as it was.
  `FORUM_PNG` saves the list.
- **The history of a message's edits** (`edits.go`, `editsView`): a page of
  versions over the page of the chat, in its header's and history's place,
  as the comments are over their channel. It is a `chatPage` like any other,
  without a composer, over a store of its own (`overlaySourceOf`): its history
  is `model.Versions`, the versions the cache kept as messages of a chat, so
  that whatever a message can be is drawn by what draws it in the chat. Its
  other methods are the account's store's, only those that draw a message
  and open what it links to (`editsParts`, `editsOnline`): what a page may do
  to a message it finds by asking its store for an interface, and finds none
  here. A version has an id of its own, below zero, and `VersionOf` the
  message's: it is `Local()`, and `Original()` is what to ask Telegram about.
  Every `chatPage` has the view (`openEdits`, `closeEdits`), and
  `layoutChatPageHead` draws it, so it opens over a chat, comments, a topic
  and the discussion beside the feed alike; `top()` is the page seen, and
  `App.chatPages()` are all of them, for what goes over the pages of a
  window. A page that shows messages of its own making is made the same way.
  `EDITS_PNG_DIR` saves it.
- **The event journal** (`journal.go`, `journal_chat.go`, `journal_admin.go`).
  The sidebar opens a virtual list of events and dates, newest first. The
  chat menu opens a read-only `overlayView` like the history of edits.
  `overlayHistory` supplies the messages and `overlaySourceOf` exposes
  only the parts of the underlying store needed for display. A journal
  event occupies a service message and up to two albums. Its local ids
  stay put as earlier pages arrive. The row carries the original id for
  media and navigation. The journal and search share `layoutFilterHeader`.
  Only administrators of eligible channels and supergroups get the
  Telegram tab. The other tab merges local events with versions from
  the edit history. What is shown stays while anything is read. A look
  for newer events tells nothing of itself. Events of other filters take
  the place of those shown in one frame, once they come
  (`journalHistory.replace`, `replaced`). The ring is for a read the user
  waits for that takes over `ringDelay`. The online sessions of one user
  that follow one another within a day, with nothing at all between them
  in the list, are together (`joinVisits`): in the account's journal one row lists them all, in a
  chat's each has a plate of its own under one with the name. `JOURNAL_PNG_DIR` saves the lists, tabs, filter,
  hover, empty and offline states at desktop and phone widths.
- **Communities** (`community.go`, `model.CommunitySource`): a community
  shown as one chat (`Chat.Collapsed`) has one row in the list of all
  chats in place of its chats (`communityRows`), where the newest of them
  would be: the number of them with something unread, their names for its
  line, as Telegram Desktop's; shown apart, it has none, and its chats'
  menus and the badge with an arrow on their avatars open it ("View
  community info"), as does the badge over the avatar in the header of a
  chat of one not in the list, found or opened by a link
  (`LinkedCommunity`). It opens, as a forum does, as a
  page in place of a history (`communityPage`): its description, the
  "Show as One Chat" switch, then its chats as Telegram for Android
  divides them (`CommunityPeer.Type`, the maintainer's choice over
  Telegram Desktop): those the account is in, those it can read (users and
  bots always, public groups and channels, hidden or not), those it can ask
  to join, and the hidden ones, which only tell, in the toast, that they
  cannot be opened; the others open with the way back to the community. A
  community shown apart has no chat in the list: its page is made of what
  the store knows of it (`App.openCommunity`), with a spinner while it is
  read, the toast and a retry when it cannot be.
  The row's menu marks all its chats read and ungroups it. Folders and the
  search list the chats as they are. `COMMUNITY_PNG` saves the page, and
  the lists beside it, as one chat and apart.
- **Community management** uses the chat management stack in
  `community_manage.go` and `community_settings.go`. Channel and supergroup
  owners can pick a joined community or create one together with the first
  chat. The visibility choice belongs to the link and cannot be edited.
  From the community page, members can suggest a chat they own or create
  a group or channel first. The settings page uses community rights for
  name, photo, approval policy, requests, administrators and bans.
  `model.CommunityManager` distinguishes a pending request from an accepted
  link. `COMMUNITY_MANAGE_PNG_DIR` saves the creation and settings screens.
- **Message sent** (`history_send.go`): a message the composer sent, when it
  shows at the end of a history that is at its end, flies up from the
  composer to its place while it fades in (300 ms). The history over it goes up
  by its height meanwhile, as in Telegram Desktop: the list is laid out as much
  higher as is left of the way (`historyLift`), cut at the view, so that every
  row is under its place and those that leave at the top are still there. A
  message that comes is never over the rows. The composer notes each send (`noteSent`) and the page takes
  a note for each message of the user that comes (an outgoing one, or any in
  Saved Messages, where Telegram does not mark them outgoing). A text message
  shows on its way, with a clock (`Message.Sending`), and flies; the message
  Telegram makes of it goes on with the same flight. Any other message that
  comes at the end (of other users, from another device) goes up with the
  history as it fades in, when it is less than two minutes old: older ones come
  with pages. A new version of a message flies so to the history of its
  edits while it is open, from the bottom of the page, which has no
  composer (`flyVersions`). With the animations off, by the setting or the window, or
  when the history is not at its end, the message is in its place at once.
- **Composer picker** (`composer_picker.go`): installed sticker/emoji packs and
  a Trending section for server-featured packs. The saved GIFs play a row
  with one FFmpeg (`chatmedia.GIFRow`): each tile draws its still, and over
  it its part of the row's picture (`drawRowTile`); where a row cannot play
  so (GIFs in the sandbox, animations off, a row that failed) its GIFs play
  one by one as before. `COMPOSER_VIEW=gif-playing` renders the rows
  playing. A featured sticker is sent
  like an installed one; the pack's title row opens the sticker set dialog.
  The emoji tab has Telegram Desktop's seven static sections (people, nature,
  food, activity, travel, objects, symbols and flags), each with a title, and a
  button in the footer for each that takes the list to it; the button of the
  section in view is lit. Their emoji are in `internal/messenger/emojis`, and their
  names and keywords, in English, Russian and Ukrainian, in `emoji_keywords.go`: both are
  generated by `go run ./cmd/emoji-sections -unicode emoji-test.txt -cldr cldr/common`
  from Unicode's `emoji-test.txt` (https://unicode.org/Public/emoji/16.0/) and
  CLDR's annotations (`common/annotations` and `annotationsDerived` of
  release-46, https://github.com/unicode-org/cldr). They are shown once the
  tab's page has come, not while it loads: the recent emoji arrive with it,
  above them, and only the first page is waited for (`pageLoaded`).
  The search of the emoji tab (`emoji_search.go`) is done by the client, at
  once, offline: by the words of the names and keywords in the language and in
  English, an exact name or keyword first; Telegram's own results, custom
  emoji, come after them. What a search found stays until the next one has
  come, and it keeps the recent and the packs of the page, so that the list
  does not empty and fill as a query is typed or cleared.
- **Frozen account** (`frozen.go`): one view shared by a bar over the chat
  list, a bar in place of the composer and a `modal`.
  It also tells of an account paused or limited until its SIM card is
  confirmed (`model.SimBind`, `layoutSim`): paused, `Frozen` is true, as
  nothing can be written, and the dialog opens by itself, once; limited, only
  the bar over the list is shown (`Told`). `simErrorText` words the requests
  refused for it. `TestPausedAccountIsTold`; `SESSION_PNG_DIR` renders both,
  in the window too (`TestRenderPausedAccount`).
- **Group appearance** (`channel_look.go`, `channel_wallpaper.go`):
  supergroup owners and admins with Change Info share the channel editor's
  profile controls. The group level links to boosts. Profile colors use
  Telegram's group thresholds. Only broadcasts have a name and reply preview.
  Wallpaper and emoji pack changes save separately and leave any pending
  profile changes in place. The emoji editor accepts `addemoji` links and
  calls `channels.setEmojiStickers`. Members can use the shared pack in the
  emoji panel of the chat and its topics without adding it to their account.
  `TestRenderGroupLook` writes to `GROUP_MANAGE_PNG_DIR`.
- **Group stickers** (`group_stickers.go`, `composer_group_stickers.go`): a
  supergroup with `channelFull.can_set_stickers` offers a pack in management
  and a shortcut in the sticker panel. The editor accepts a short name,
  an addstickers link or an installed pack, falling back to trending packs
  when none are installed. Its preview cannot send or change personal packs.
  Save changes the group via `channels.setStickers`. Clearing the selection
  uses `inputStickerSetEmpty`. The chat and its topics share the pack without
  adding it to the account catalogue. `TestRenderGroupStickers` writes to
  `GROUP_MANAGE_PNG_DIR`.
- **Sticker set** (`sticker_set.go`): a `modal` with an animated media grid and
  add/remove action, shared by sticker and custom emoji packs. The header's
  more menu exports the original documents as a ZIP archive. A click sends the
  sticker or puts the emoji into the draft (`messageComposer.chooseIn`), added
  set or not; emoji cells are 40 dp, sticker cells 64 dp. Stickers animate on hover even
  when automatic animations are off (also in chat and the composer picker).
  In the set's grid and the picker a sticker starts once the pointer has
  rested on it for 100 ms and no list has scrolled for 250 ms (`hoverPlay`),
  so sweeps and scrolls start no decoder. What is cheap to play
  (`chatmedia.Manager.CheapToPlay`: Lottie, drawn by the in-process WASM
  runtime, and a video sticker whose loop is decoded already) plays at once,
  as does anything in chat.
  A set opened again shows at once as last fetched (`model.StickerSetCache`),
  with its stickers' first frames, and is fetched again behind it; offline,
  it stays as cached. Loading stays at the center of the dialog. The creator menu action opens
  an accessible user or copies the creator ID hint, decoded from known pack
  ID formats; this is undocumented Telegram metadata, not verified authorship.
  A user known only by that ID is asked for by a message of theirs the cache
  has in a group or a channel (`historycache.SenderMessage`, then
  `inputUserFromMessage`), as a group's min member is; then the bot
  @oLolsBot is asked the ID inline (`tgstore/user_lookup.go`), which sends
  no message but tells the bot the ID: its answer about a user mentions
  them, and Telegram sends the user mentioned with an access hash of the
  account's, which opens the chat; of a bot it tells the username, which is
  resolved and checked to be the author's. The bot is asked by its ID too,
  so that its username gone to another bot is not. Checked on the
  maintainer's account, 2026-10-22: a user with no username (777000) and
  one with came with their access hashes, BotFather by its username, a bad
  ID with nothing. With none of these, the ID is copied and the toast says
  only that. Telegram gives no username for an ID itself: AyuGram asked
  third-party bots (tgdb, usinfobot) for it, and stopped in April 2026, as
  they want a subscription or a /start. The
  messages are read without an index, in batches of 5000 rows, the cache's
  lock let go between them: 205 ms for 100,000 messages none of which is the
  author's (2026-10-22).
- **Message menu** (`history_menu.go`): a right click on a message opens a
  `contextMenu` at the pointer with Telegram Desktop's actions in its order.
  The area that takes right clicks passes every input on, and a closing menu
  lets clicks through. Actions reuse the selection's forward and delete
  dialogs (`openForwardParts`, `openDeleteParts`, `rightsFor`). The emoji
  packs item lists several sets in `emojiPacksDialog` (`emoji_packs.go`).
- **External player** (`player.go`; what the whole section of external
  integrations does on each system is in `docs/EXTERNAL_INTEGRATIONS.md`): media opens through `chatPage.play`,
  which asks once in a `modal` when both mpv and VLC are installed and none
  is chosen; `playerSettings` is the same choice in the settings.
  `programSetting` (`programs.go`) is a card for a program the app runs — the
  one found, or a file the user picks, kept only after it passed a check. Use
  it for any new external program. `fontSettings` (`settings_fonts.go`) is
  the same for font files, a row per role in one card of the appearance
  settings: a file is kept once `internal/messenger/fonts` loaded it, and
  the windows' themes are made anew (`defaults.FontsVersion`). In a browser
  the file is copied beside the settings, and fonts of scripts come by
  themselves (`docs/BUILD_WEB.md`, "Fonts").
  `emojiSettings` (`settings_emoji.go`) is the card of the emoji packs, the
  emoji sets of Telegram Desktop of the catalog built in (those of
  Telegram's cloud are left out where there is no account to download them
  through, as in the demo): a row a pack with its state (to download, downloading, installed, in use,
  outdated) and the buttons of that state; downloads run off the frame and
  report through a channel, as `programSetting`'s checks do. FFmpeg uses the same picker and validation;
  its path also applies to GIFs and animated avatars (with a companion
  `ffprobe` beside it, or on PATH). The internal WebM sticker player defaults
  to FFmpeg when found and falls back to WASM on decode failures; WASM can
  also be selected explicitly. Static WebM previews always decode one frame
  through WASM, then close the decoder instances. FFmpeg only starts for
  playback; dormant previews wait for an event without a frame timer. The
  choice does not affect Lottie, GIFs or avatars. Stickers do not require
  `ffprobe`. On Android the codecs of the system (`pkg/mediacodec`,
  `system_decoders.go`) stand in FFmpeg's place in these choices, and M4A
  sound has them too (`docs/BUILD_ANDROID.md`, "Android's codecs"); stickers
  there have a choice "Auto" besides, the default, which takes the sandbox
  first. The internal MP4 animation player (`decoderSettings.animations`,
  `sticker_player.go`) is the same choice for GIFs and animated avatars:
  FFmpeg when found, otherwise, or when chosen, FFmpeg's H.264 decoder in a
  WASM sandbox, one GIF at a time on hover, and its MPEG-4 Part 2 one for
  GIFs in that (Telegram's video codec "mpeg4", MP4's mp4v; `pkg/mp4` reads
  its esds), since 2026-10-22: before, such a GIF asked to play with FFmpeg
  or in the external player (`gif_fallback.go`), as it still does with a
  module of the user's without it. That decoder is not in the
  binary: `wasmmodule.AVCDec` downloads it the first time it is needed
  from [libavcodec-wasm](https://github.com/komarugif/libavcodec-wasm), at a
  pinned commit, zstd-compressed (`avcdec.wasm.zst`, 490 KB instead of
  2.4 MB; 70 KB more with MPEG-4 Part 2), checks its SHA-256 and keeps it in the cache directory as it came,
  unpacking it as it loads it; `KOMARUGRAM_AVCDEC` names a build of the
  user's instead (a path or a URL, plain or `.zst`). MP4 GIFs played through
  the compressed module were checked live by the maintainer on 2026-10-13.
  Every FFmpeg the client runs, voice messages' and the `ffprobe` beside it
  for videos sent as media included, is `video.ResolveFFmpeg` of the path in
  the settings, then PATH, then on macOS the Homebrew directories
  `/opt/homebrew/bin` and `/usr/local/bin`. Without one, the microphone (`composer_voice.go`)
  opens the system's file chooser for Opus in OGG, MP3 or M4A
  (`voice.FileExtensions`) and sends the file as a voice message, its
  duration read from its headers (`voice.FileDuration`), without a waveform;
  the file is the user's and is not removed. `program.LookPath` and
  `FindFlatpak` are the only searches for external programs:
  `-no-integrations` turns them off. Voice messages and music play in the
  client (`audio_player.go`): `audioPlayer`, one per account, which the
  chat pages of its window share, so that what plays goes on in another
  chat. The account's session keeps it in a `Music` (`music_owner.go`,
  `Services.Music`), with the slot of the music window, and each main
  window attaches to it: closed to the tray, the window leaves what
  plays and the music window going on, and the window opened again tells
  it in its bar. What only the main window does (forwarding a song,
  Save As, collapsing into the bar) opens it when it is not; closed by
  the user with no main window, the music window stops what plays, as
  Telegram Desktop's player does on close. The bar
  over the chat (`audio_bar.go`, `layoutAudioBar`) tells what plays, with
  play or pause, the speed of what changes its speed (`speedChanges`,
  `audio.Stretched`), the buttons of the track before and after
  (`neighborAudio`), the volume button with its vertical slider under it
  (`volumeSlider`, shown while the pointer is over either) and a button
  that ends it, and what follows plays
  after the end (`nextAudio`). A chat's playback queue (`audio_pages.go`)
  pages the music index or the combined voice and video message index in
  both directions, independently of the visible history. The queue keeps
  the order it opened in, oldest first in history and newest first in
  shared media. The music bar opens a separate
  `musicWindow` sharing this player and queue. Its controls, cover motion,
  appearance, lyrics and menu are local to the child. See
  [Music player](MUSIC_PLAYER.md) for the reference and render commands.
  The rows in history use
  `voiceLayout`, the row with its button, waveform (`drawWaveform`) and
  time, and `musicLayout`, with the title, the performer and a bar
  (`drawBar`), its button on the track's cover (`songCover`), shaded under
  a white icon (`audioPlate`); `audioRow.update` takes their clicks and
  drags. A file on its way draws `downloadRing` of how far it went
  (`history_upload.go`, `model.UploadSource`), whatever it is and in an
  album each by itself; the ring's cross cancels that file alone. A video
  message (`model.MessageRound`) plays in the same player, as the voice
  messages' kind (`listenable`, `audioKind`): `roundLayout`
  (`history_round.go`) draws its frame, without a bubble, its ring of what
  was seen and its time, `roundSeek` takes its clicks and the drags round
  its ring, and `roundVideo` (`round_player.go`) decodes its pictures with
  pkg/h264 as its sound comes to them, none while the circle is not drawn.
  When the row scrolls away, `floatingRound` draws the same player in a
  corner. Click to pause or resume, double-click to return to the message,
  drag to another corner or drag it out of the chat to stop. A middle click
  on either circle opens the chat's `roundStrip`, shared with inline video
  messages. Telegram has a round-video filter for both directions. For a
  source with only the combined voice section, the strip follows the raw
  cursor past pages without video messages. `ROUND_FLOAT_PNG` renders the
  floating player and `VIEWER_PNG` with `VIEWER_ROUNDS` the strip.
  [Shaped video messages](LAYER_239.md#shaped-video-messages) share
  `round_outline.go` across these views. `ROUND_SHAPES_PNG` renders
  both themes and `VIEWER_ROUNDS=shapes` shows the shaped posters.
  `showWaveform`
  works one out, as soon as it is shown, for a voice message sent without
  one. `audioFormat` picks libopus, dr_libs or fdk-aac. A format none
  takes goes to the external player (`takeExternal`) only on direct
  playback from a message. The queue skips it in the direction of travel,
  even on a manual skip or selection in the queue. Tests give
  `audioPlayer.play` a silent playback, so that nothing is heard. A GIF shown still starts no process either: it shows Telegram's
  thumbnail, fetched before the file (a real GIF file's first frame is
  decoded in Go); large GIFs have none and stay blank until played, as in the
  official clients. `ffprobe` and `ffmpeg` start when it plays, and `ffmpeg`
  exits a second after it stops. A GIF that plays in the chat
  (`gifControls`, `history_gif.go`) pauses on a click and plays on from the
  picture it stood on (`chatmedia.Manager.ToggleGIF`; a new decoder starts
  there, `-ss` for FFmpeg, `h264.Video.Seek` in the sandbox); the middle
  button opens it in the viewer. It shows nothing over it while it plays:
  its time fades in while the pointer is over it, the bar along its bottom,
  which moves it (`SeekGIF`), while the pointer is over the bar, and play
  while it is paused, as on a video message. Moved by its bar, a paused GIF
  stays paused and shows the picture there; a timestamp plays it on.
- **Videos in the viewer** (`viewer_video.go`, `viewer_controls.go`): a
  click on a video, in the chat or in the viewer, plays it in the viewer,
  unless the video player of the settings is the external one
  (`videoEngineOf`): with FFmpeg, as MP4 animations play, any video, its
  pictures from one `ffmpeg` and its sound from another
  (`video.NewFrames`, `video.NewSound`, over a loopback stream of the
  file); in the sandbox, HD videos in MP4, the H.264 track read where it
  lies (`mp4.DemuxAt`, `h264.Runtime.OpenFile`) and AAC sound through
  fdk-aac; anything else, and what neither takes, goes to the external
  player. A window drawn by a software rasterizer, as in a virtual
  machine, makes the external player the default, as it turns animations
  off (`preferences.DefaultVideoExternal`), unless the user chose. The
  sound is the clock the pictures follow (`roundVideo`, for
  the sandbox, `ffmpegVideo`), a silent video's silence as long as it. It
  goes on evenly between the pieces an output takes the sound in, large ones
  on Android (`clock` in `pkg/audio`);
  one video plays at a time, and it pauses what the window's audio
  player plays. `videoControls` are a plate over the bottom of the stage:
  play, the time, the bar that moves it, the speed, the volume (the
  client's, `volumeSlider` above its button) and the external player,
  from where it is; they fade out while it plays and the pointer rests,
  and a press where they were shows them. Space or K plays or pauses it, J
  and L move it 5 s, M mutes it (shortcuts `viewer.play_pause`,
  `viewer.seek_back`, `viewer.seek_forward`, `viewer.mute`). Another item,
  or closing the viewer, stops it. Every FFmpeg and ffprobe that reads a
  stranger's file runs with its memory bounded (`program.StartLimited`:
  a job object on Windows, RLIMIT_DATA and a watch on Linux, a watch of
  its footprint on macOS and of its areas on Haiku; `video.DecodeMemory`)
  and `-max_alloc`, and a reader is told `program.ErrMemory` when it was
  killed for it.
- **Without a bubble** (`history_unwrapped.go`): stickers, video messages
  and a lone emoji (half a sticker's size) lie on the chat's background, as in the official
  clients; `infoPlate` is their time, and a reply or forward goes in a card
  at the side.
- **Reactions** (`reactions.go`): chips under a message toggle a reaction
  (`model.Reactor`); `reactionStrip` is the row at the top of the message
  menu that expands into all the chat's reactions. A double click on a
  bubble, off its text, puts the default reaction (`model.QuickReactor`);
  `reactedDialog` (`reacted.go`) lists who reacted, a tab for each reaction.
- **Comments** (`comments.go`): `commentsBar` ends a channel post's bubble,
  clipped to its shape; the comments open in a second `chatPage` under a
  `chatHead` — `layoutChatPageHead` with a back button in place of the
  avatar — over their channel. An empty discussion shows a service plate
  under the post, within the scrolling history.
- **Service messages** (`history_service.go`): an action, as a user added or
  a message pinned, is its words on a plate across the middle of the
  history (`servicePill`), worded in the UI's language by
  `localization.Catalog.Service` from `model.ServiceAction`. A pin's plate
  quotes the message and shows it on a click; a call is a bubble.
- **Plain messages** (`history_plain.go`, `look_plain.go`): with
  `preferences.Look.Plain` others' messages have no bubble, as in Telegram
  Desktop's plain mode; the account's own keep theirs. They go through the
  bubbles' code, not a copy of it: `bubbleless` tells which are plain,
  `padsOf` gives them no padding, and `plainHead` puts the lines of the reply
  and of the name over what the bubble would hold (`partHead`). What is new in
  a bubble is to be looked at plain too (`PLAIN_PNG_DIR`). `canPlain` is set
  for the pages of chats, not for the history of edits or the preview of a
  forward; snapshots keep the bubbles. The page under them is
  `chatThemeController.plainPage`'s, in place of the wallpaper.
  Their text is up to `plainMaxWidth` wide, and what is not text no wider than
  in a bubble (`widgetWidth`); `rowsWidth`, past which heights are kept as
  one width's, is wider with them.
  A group ends five minutes after its first message (`plainJoins`), which may
  not be loaded: the heights of the rows that hangs on are not kept in the
  cache (`joinsUnsure`, `edgeRow`). The mode is in `lookRevision`, which is as
  it was with bubbles. A row's profile tells that it is plain
  (`bubbleProfile.plain`), and its skeleton draws lines on the page, with no
  bubble around them. Turning the mode over drops the heights, the profiles
  and where each chat was left (`model.LayoutKeeper`; the cache notes the mode
  they are of, for an account closed meanwhile): the settings warn of it, and
  the chat open starts at its end.
- **Themes and wallpapers** (`chat_theme.go`, `chat_theme_page.go`,
  `settings_chats.go`, `wallpaper_thumbs.go`; how they are chosen:
  `docs/CHAT_APPEARANCE_AND_MEDIA.md`). `chatThemeController`, one a window,
  is what the open chat is drawn in: `Background` draws its wallpaper,
  rendered off the frame at the size of the page, which the bars over the
  history cover (`barsHeight`): it does not move when they come and go.
  A chat opened is drawn in its own look from the first frame, not in the
  last chat's until its own is made: its colors are known (`known`, from the
  store's cache by `model.CachedChatThemeSource`), its wallpaper is one of
  the last few kept (`keep`, bounded by `keptWallpaperBytes`), or its colors
  without the picture (`chattheme.Plain`) until the picture is rendered; a
  chat whose look only Telegram knows is drawn as the settings say until it
  answers. `Backdrop` draws the same for a view of another size,
  `historyContext` gives the plates of dates and service messages the
  wallpaper's hue, and `messageContext` a bubble's colors; both make their values once a frame, not once a message.
  `themeScene` draws a chat as a theme will make it look (a date and a
  message each way), `themePreview` a theme small, as the cards of themes,
  and `wallpaperThumbs` renders wallpapers small in the background for
  cards and galleries. `actionRow` is a row of a dialog that does
  something, an icon and its words in the primary color.
- **Header actions** (`chat_menu.go`, `chat_search.go`): the search and
  menu buttons at the end of a chat's header. The search is a field over
  the header (`model.ChatSearcher`) with a counter and buttons to the older
  and newer found messages; the one shown is tinted for a moment
  (`messageTint`). The menu is a `contextMenu` under its button. A thread's,
  a topic's or a post's comments', has what is of the thread itself
  (`threadMenuActions`): the way to its beginning, the messages filtered,
  the translation hidden; with all of it hidden in the settings the button
  is not there. The search of a thread searches it (`top_msg_id`), and a
  found message the thread has not loaded loads it around the message
  (`Reveal`). A hashtag clicked searches the chat it is in the same way.
- **Message shot** (`snapshot.go`): the dialog the selection's snapshot
  button opens, as AyuGram's message shot box: a preview rendered off the
  frame (`buildSnapshot`, `renderSnapshot`), the theme and what it shows,
  and buttons that save the PNG or copy it (`clipboard.WriteCmd` with
  `image/png`). The PNG is at most 1,000 pixels wide including its margins.
  The message columns fit their contents within that limit independently
  of the window width. The reveal option controls text and attachment
  spoilers in the snapshot independently of the history.
  `SHOT_SPOILERS_PNG_DIR` saves examples of both states.
- **Pinned bar** (`pinned_bar.go`): under the chat's header, the latest
  pinned message above the history's bottom (`model.PinnedSource`); a click
  goes to it and shows the one before, as Telegram Desktop's does. Its line
  has a segment for each pinned message, up to four; before the text is the
  picture of what the message carries, as in the list of chats, and after it
  the button of a bot's message that has one alone. A right click goes to the
  next pinned message. Its button hides it, or opens the menu that unpins
  (`unpin.go`) where the account may, and with several pinned another one opens
  the list of them. A message is pinned from its menu, up to 20 selected at
  once, after a question (`pinDialog`, `pin_message.go`); those that wait in
  the store's queue show pinned already, and the bar tells in its title how
  many are left (`pinsLeft`, `model.PinQueue`). A topic has a bar
  and a list of its own.
- **List of pinned messages** (`pinned_list.go`): a page over the chat's or
  the topic's (`overlayView`), a whole `chatPage` without a composer, whose
  history the store makes of the pinned messages (`model.PinnedListSource`).
  Under it a button unpins them all, or hides them where the account may not;
  it closes with the last of them. Only on its page `chatPage.pins` is set.
  A page over a page over a chat is found by `chatPage.pageOver` and `top`:
  the list may have the edits of a message over it.
  `cmd/render-all -only '^(pin|undo-unpin)'` renders the bar, the list and the
  questions.
- **Composer's bar** (`composer_bar.go`): as tall as the text of its field,
  56 dp with one line and a line more with each, in the floating composer and
  the classic one. Over a limit the text scrolls: 224 dp of text, as in
  Telegram Desktop, six lines in a page narrower than 480 dp, as in Telegram
  for Android, and never so much that less than 48 dp of the history is left
  over the bar and its strips; whole lines always. `barHeight` measures the
  text before the history is laid out (`fieldText.measure`, by the same
  parameters as the field's editor, only when the text, the width or the
  theme changed) and animates the height (`heightTransition`), so the
  history, the strips and the bar have one height in a frame; a chat opens
  with the bar at the height of its draft. `composer.Layout` draws the bar at
  `bar.value`. The buttons stay in a row of 56 dp at the bottom, and the text
  stands on the bar's bottom, so the line written does not move while the bar
  does. What stands over the composer starts from its top (`composer.top`);
  a `contextMenu`, which animates its own place, is given where the composer
  comes to rest (`bar.target` and the targets of the strips), or it lags
  behind. What takes room from the field, a new button beside it, goes in
  `fieldSides`, which both the measure and the drawing read.
  `COMPOSER_VIEW=lines-two`, `lines-many`, `lines-limit`, `lines-reply` (each
  also with `-classic`) and `lines-picker` render it.
- **Reply strip** (`composer_reply.go`): the message a draft replies to, over
  the composer; the history's end and what opens from the composer move up by
  its height (`replyHeight`).

## Don'ts

- Don't bring in another `gio-mw` widget for something listed here, such as
  `tab.Group` for tabs: it looks and moves differently from the rest.
- Don't show loading as text ("Loading…", "Searching…"): use a
  `loadingIndicator` where the content will appear. Text is for what went
  wrong or what the user can do.
- Don't use `widget.Clickable` alone for a visible element: without a
  `surface` it has no hover, press or ripple, and no name to a reader.
- Don't keep a copy of store data in a component beyond a frame, except
  what an animation needs to finish, as `modal` does.

## Checking UI changes

Look at the result, not only at the tests: alignment, centering and how the
new piece sits next to its neighbours.

- **Render tests.** `renderFrames` in `session_ended_render_test.go` draws a
  component headlessly for enough frames to finish its animations and saves a
  PNG; `TestRenderComposer`, `TestRenderSettingsAccounts` and
  `TestRenderSessionEnded` show how. `TestRenderStickerSet` saves both sticker
  and emoji pack states; `TestRenderMessageMenu`, the message menu over a
  reply, with a floating and a classic composer. They are skipped unless their
  variable (`STATS_PNG_DIR` for channel statistics, `BOOST_PNG_DIR` for boosts,
  `COMPOSER_PNG`, `COMPOSER_MOTION_PNG`, `SETTINGS_PNG`,
  `ACCOUNTS_PNG_DIR`, `PHONE_PNG_DIR`, `SESSION_PNG_DIR`, `STICKER_SET_PNG_DIR`, `MENU_PNG`, `KEYBOARD_PNG_DIR`, `SAVED_EMPTY_PNG`, `VIEWER_PNG`, `PLAYER_PNG`, `COMMENTS_PNG`, `EDITS_PNG_DIR`, `UNWRAPPED_PNG`, `SERVICE_PNG`, `POLL_PNG`, `JUMP_PNG_DIR`, `PINNED_PNG`, `BUBBLE_FIT_PNG`, `MEDIA_INSET_PNG`, `MEDIA_TIME_PNG`, `REACTED_PNG`, `CHAT_SEARCH_PNG`, `SHOT_PNG`, `PROFILE_PNG_DIR`, `SESSIONS_PNG`, `DOWNLOADS_PNG`, `DOWNLOAD_MARK_PNG_DIR`, `FORUM_PNG`, `COMMUNITY_PNG`, `CHAT_PREVIEW_PNG`, `SHARED_PNG`, `TOAST_PNG_DIR`, `AUDIO_PNG_DIR`, `EFFECTS_PNG_DIR`) is set; `go run ./cmd/render-all` runs them all. `TOAST_PNG_DIR` gets a toast in every place that has one, light and dark. The last one shows Saved Messages before its
  first dialog exists. `COMPOSER_VIEW=emoji-search`, the picker's emoji found for a word;
  `COMPOSER_VIEW=featured-stickers` or `featured-emoji`
  with `COMPOSER_PNG` shows the picker's recommendations; `COMPOSER_VIEW=voice`,
  a voice message being recorded; `files`, `files-one`, `files-documents`,
  `files-many`, `files-caption` and `files-music`, the box for sending files,
  `files-spoiler` with pictures hidden under a spoiler, `files-timer` and
  `files-timer-menu` with attachment timers and the picker, and `files-drag`
  with one dragged to another place,
  `drop-photos`, `drop-media` and `drop-files`, the areas files dragged over
  the chat are dropped on; `text` and `text-classic`, a message written,
  with Send in the microphone's place; `classic-translucent` and `floating-translucent`,
  the composer of a half-transparent window over stripes, as over a desktop:
  the classic bar is a surface of the window and shows them, the history
  and the floating capsule, which casts a shadow, do not.
  The settings' renders draw the window as the client builds it:
  `newSettingsApp` (`settings_app_test.go`) is `New` on the demo's store,
  so what `app.go` connects to the settings is in them without a word in
  the test. What a section shows is set where the user sets it, in the
  preferences (`newSettingsPrefs`); only what comes from the system or
  Telegram (the players found, the keys the desktop takes, Premium) is set
  on the page, and a section opens as a click opens it (`settingsPage.show`).
  `SETTINGS_SECTION=premium` with `SETTINGS_PNG` shows the Premium section of
  an account without Premium and with Local Premium on (`LOCAL_PREMIUM=off`,
  off).
  `SETTINGS_SECTION=chats` with `SETTINGS_PNG` shows Chat Settings: the
  themes, the wallpaper, the composer and the look of messages;
  `wallpapers`, the gallery of wallpapers over it. `SHARED_PNG` saves the
  page of a chat's theme (`-themes`) and the chat in the theme (`-chat`).
  `SETTINGS_SECTION=power` with `SETTINGS_PNG` shows Power Saving: the
  animation mode, the switch that pauses media in an inactive window, and
  the card that enables or disables individual effects.
  `SETTINGS_SECTION=graphics` with `SETTINGS_PNG` shows Hardware
  Acceleration on Wayland with two GPUs, the automatic choice of Vulkan
  having remembered the Intel one; `graphics-discrete`, the NVIDIA one
  chosen, with the note that a start takes longer while it sleeps;
  `graphics-auto`, the API chosen automatically, "Automatic (Vulkan)";
  `graphics-d3d11`, Windows with two GPUs, the NVIDIA one chosen as the
  D3D11 device.
  `SETTINGS_SECTION=integrations` with `SETTINGS_PNG` shows the rows of the
  external integrations; `integrations-players`, `integrations-browser` and
  `integrations-recognition`, their pages, the first with the choice of the
  external player; `PLAYER_PNG`, the dialog that asks for it. `MENU_PNG` also
  saves the menu with reactions (`-reactions*.png`), and the menu of a
  recent sticker and of a saved GIF over the picker (`-picker*.png`); `COMMENTS_PNG`, the
  header and an empty discussion; `UNWRAPPED_PNG`, stickers and lone emoji; `SERVICE_PNG`, service messages
  and calls; `POLL_PNG`, polls, a quiz and checklists in their states (and
  `.2.png`, the rest of them; `.reveal.png`, a poll a moment after a vote, its
  results coming in; `.votes.png`, the dialog of who voted).
- **A phone's width.** `RENDER_PHONE=1` has a render test draw what it draws
  in a window 360 dp wide: a harness takes its size through `renderSize`
  (`render_phone_test.go`). `cmd/render-all` runs the screens a phone
  shows (`phoneRenders`) once more with it, into the directory `phone`
  (`-only '^phone-'` for them alone). A new screen, dialog or menu a phone
  shows goes into that list, and its narrow render is looked at like the
  wide one: a name cut to a letter shows there and nowhere else.
- **A styled QR code is checked with a real scanner.** A phone's camera or
  a scanner site finds and cleans up the code before it decodes it, and
  reads round modules, rounded finder patterns and finder patterns in
  color. A decoding library given a raw screenshot, with no preprocessing,
  often stops at exactly these: that it fails says nothing about what
  people scan with. The sign-in's code was "fixed" once on such a failure,
  its look lost for nothing; the maintainer has since checked the style as
  it is on a phone and on scanner sites, and it reads. Do not square,
  darken or recolor a code because a script did not read it: say that it
  did not, and leave the check with a phone to the maintainer.
- **Renders that compare.** `cmd/render-all -compare DIR` lists the renders
  that differ from those of an earlier run in `DIR`; it works because two
  runs draw the same pixels. It is for a regression, or a shared change
  whose reach cannot be named, not for every change: two full runs of the
  renders, where a look at those of the places touched does (AGENTS.md). A render test's body runs in `rendering`
  (`render_clock_test.go`), a `testing/synctest` bubble: `time.Now` starts
  at 2000-01-01 00:00 UTC and moves only when every goroutine of the test
  waits, so the dates, the hours and an animation's phase are the same in
  every run, and the local zone is UTC. A test that also checks behaviour
  and saves PNGs only when its variable is set goes in it by
  `renderingWith` (`renderingRun` for a subtest: the bubble takes no
  `t.Run`). What keeps a render the same:
  - **Nothing waits on the world outside.** A goroutine that reads a pipe,
    a socket or D-Bus stops the bubble's clock for good, and the test
    hangs until its `-timeout`. `rendering` turns off looking for
    programs (FFmpeg, players, browsers), as `-no-integrations` does, and
    the window's motion settings are `motion.Unwatched()`, which reads
    no power state. A render of what such a program draws runs outside
    the bubble (`COMPOSER_VIEW=gif-playing`), and is not one to compare.
  - **A frame waits for what the last one started.** `settleBubble` lets
    every goroutine of the bubble finish before the frame is drawn: a
    picture decoded, a page loaded, a frame of an animation. A harness
    calls it before each frame (`renderFrames`, `renderPNG`, `imageOf`,
    `sharedContext`, `walletApp.context`, `settingsApp.context`), and
    `waitFor` before each look.
  - **No chance and no clock read at start-up.** What is random each
    time (the order of a profile cover's gifts) takes a fixed seed in
    the bubble (`coverPerm`); a clock read when the package starts (the
    ticks animations share, `chatmedia.clockEpoch`) is aligned to its
    own ticks, so that the bubble's clock meets them alike. What the
    process keeps for good is made before the first bubble (the zstd
    decoder of the embedded modules): one made in a bubble may not be
    used from the next.
  - **The process's own numbers are made up.** The profiler's render takes
    its memory samples from `diagnostics.EnableSampled`.
- **The app itself.** `go run ./cmd/messenger -demo` runs without an account.
  On Linux under X11, `xdotool` drives a window (`mousemove --window … click`)
  and `xfce4-screenshooter -w` saves the active one.

## The message field's keyboard

As in Telegram Desktop, the message field holds the keyboard whenever
nobody else wants it (`messageComposer.takeKeyboard`, at the top of
`chatPage.Layout`): in a chat just opened, in the window activated again,
after a menu, dialog, search or recording is gone. Whatever takes the
keyboard (`key.FocusCmd`) keeps it while it is there, and text selected in
the history keeps it for copying (`chatPage.holdsKeyboard`) until Escape or
a click drops the selection. While the composer's picker is open, its
search takes the field's place: it holds the keyboard from the frame the
picker is first drawn in, and a picked emoji gives it to the field, to go on
typing; once the picker closes, the field takes it back, even while the
picker fades. The picker also opens under the pointer over the emoji button,
as Telegram Desktop's tabbed panel (`messageComposer.hoverPicker`): that one
leaves the keyboard to the field, stays while the pointer is over it or the
button, closes 300ms after it left both, and a click on either pins it. The
settings' Chats section has both off switches (`preferences.Global`'s
`ManualFocus`, the field taking the keyboard only when clicked, and
`PickerOnClick`). The field asks only in a frame after one it was
laid out in, before anything else of the frame, so that what asks later in
the same frame wins; the Gio fork asks for a frame once the focused handler
is gone (`komarugif/gio/LOCAL_CHANGES.md`). A new overlay needs nothing
for this: take the keyboard when it opens, and the field gets it back. A `modal` takes it on its own; a dialog whose
search or caption should have it names that as the modal's `field`.

## Sending later

Each Send button owns a `sendMenu`. It uses `menuPress` and `contextMenu`
for a right click or a held finger. Run `update` before handling a click
or the Enter key. Draw the menu above the parent card with `over`.
`sendTarget` describes the recipient and available choices. `undated` leaves
only sending without sound: in a secret chat, which keeps nothing for later,
and for files with a timer of their own, which Telegram schedules none of. A
forward takes the recipient and the choices from its destination. A recording stops before the menu opens
and stays ready for review if the user dismisses the menu or calendar.

`scheduleDialog` combines the shared calendar and time picker in a
scrollable `modal`. It owns the ten-second minimum, one-year horizon,
reminders in Saved Messages, silent delivery and Premium repeat choices.
Only single messages can repeat, and inline results cannot. File conversion
retains the chosen `delivery`. Picker and inline menus capture the item
or query result before opening the calendar.

Render the states with `COMPOSER_VIEW=send-menu`, `schedule`, `reminder`,
`schedule-repeat`, `media-menu`, `media-schedule`, `forward-schedule` or
`inline-schedule`. The `picker-menu` render covers stickers and GIFs.

The calendar button in an empty composer opens `scheduledView` for the
chat or topic. It uses `overlayView` for the list, message bubbles and
selection bar. The list assigns negative row numbers in delivery order, and
a message keeps its own while others come and go. What the user deletes
(`scheduledView.erase`) leaves with the effect of a deleted message in a
chat, and what is sent only goes.

The page has the chat's own composer (`messageComposer.queue`), with its
draft. Whatever it sends asks for the date: `submit` keeps a message without
one for the calendar, and the box of files and a recording ask before they
let go of what they hold (`sendTarget.asks`). A new way to send goes through
`submit`. "Edit" edits in the field, an album by its caption, and the edit ends with
the page. An album goes to another date whole, by one of its messages.
Typing there tells the chat nothing.

Use the `ScheduledID` from the attached queue entry for every operation.
A negative queue ID identifies a local request Telegram has not taken. On
its way it shows the sending mark and how far its file went, and can be
cancelled. Failed, it can also be retried or rescheduled, which sends it
again. Both use its original outbox key. Ghost delays stay
in chat as pending messages until delivery, even with this overlay open.
Capture those IDs before showing a confirmation, since updates from other
devices can reorder the list. Rescheduling reuses `scheduleDialog` with
the original time and repeat period. Render these states with
`COMPOSER_VIEW=queue-button`, `queue`, `queue-menu`, `queue-reminders`,
`queue-edit`, `queue-album`, `queue-new`, `queue-reschedule`, `queue-failed` or
`queue-send`.

## Welcome messages

The management row for groups and channels needs `AdminWelcome` or ownership.
It hands the preview read to `welcomeView`, an `overlayView` with the same chat page,
bubbles, selection, file dialog and composer as a conversation. Back returns to
the dialog or forum. The field has separate in-memory drafts per peer.
`welcomeHistory` exposes the picker and a sender for templates only. Never pass
an ordinary chat sender, cloud draft store or outbox to this composer.

The list comes from `ephemeral.getWelcomeMessages`. Its rows preview what a new
member will see, from the chat itself, without dates or delivery state.
Use `WelcomeID` for edits and deletions. The negative row keys only order the
preview. The limit comes from `ephemeral_welcome_messages_max` (default 5), and
at the limit editing still works. Welcome and scheduled messages use
`orderedHistory` to keep surviving rows in place while deleted ones dissolve
or fade. The last bubbles finish leaving before the empty state appears.
`TestRenderWelcome` writes to `GROUP_MANAGE_PNG_DIR`, and `TestRenderWelcomeLeaves`
writes the animation frames to `EFFECTS_PNG_DIR`.

## Copying and pasting formatted text

Text copied from a message (`copySelection`, Copy Text) or from the message field
and the caption of files is pasted there with its formatting, links and custom
emoji (`copied_text.go`). The clipboard takes the text alone: `copyRich` keeps the
formatting of what was copied last in the process, for all windows and accounts,
and `updatePaste` puts it back when the text pasted is the same. So it is not kept
over a restart, nor exchanged with Telegram Desktop, which has a clipboard format
of its own for it. A new place that copies a message's text calls `copyRich`; a
new formatted field calls `updateCopy` before its editor's `Update`, as the editor
copies plain text by itself.

## Emoji in the caption of files

The box of files has the composer's picker for its caption
(`composer_send_emoji.go`): a composer of its own with `pick` and `emojiOnly`
set, as stickers and GIFs are messages of their own. It stands beside the box,
which moves aside for it (`modal.shift`), and over the files, above the caption,
where both do not fit. Escape and a click beside the box close it first. The
caption keeps its formatting and custom emoji (`filesBox.captionEntities`), those
of the composer's text it starts with too. Render it with
`COMPOSER_VIEW=files-emoji` and `files-emoji-narrow`.

## A GIF with a caption

The menu of a GIF in the picker has "Send GIF with caption"
(`composer_send_gif.go`): the box of files opens with the GIF, playing, in place
of files (`filesBox.gif`), and with all else of the box: the caption that begins
as the field's text, its emoji, sending later or without sound. Sent, it empties
the field (`submitWith`). A GIF the search's bot found goes as the bot has it and
offers none, as in Telegram Desktop; its box also edits the GIF and hides it under
a spoiler, which ours does not. Render it with `COMPOSER_VIEW=gif-caption` and
`gif-caption-emoji`.

## Changing the files of a message

`composer_attach.go` has the box of files change those of a message there is
(`filesBox.edit`, a `boxEdit`): give a text its first file, replace one, alone
or a part of an album, or add to a scheduled message. It opens from the message's
menu (`attachActions`, by the part of the album pressed), from the paper clip
while a message is edited, and from files dropped or pasted then. The box keeps
the caption with its formatting and closes at once: the message shows the new
file and how far it went over it, as one being sent does (`fileEditsShown`,
`chatPage.uploading`), and a click there stops it. One that failed opens the box
again as it was. An album takes files of its own kind only
(`model.AlbumTypeOf`).

What Telegram cannot do is not offered: adding to an album that was sent, and
taking the only file out of a message. A scheduled message is added to by
scheduling it anew for the same time and deleting the old one
(`tgstore.AddScheduledFiles`). A part taken out of an album is deleted, and its
caption goes over to another part (`carriedCaption`), unless it is deleted for
the account alone.

The viewer opened from the scheduled messages goes through theirs alone
(`galleryQueue`), and its editor replaces the file: it offers no reply and no
forwarding. Render the box with `COMPOSER_VIEW=attach-menu`, `attach-replace`,
`attach-progress`, `attach-add` or `attach-add-progress`.

## Navigation with the keyboard

Tab and Shift+Tab leave the message field for the buttons and rows of the
window, the arrows go over them, Enter and Space click, and Escape, or a
press of the pointer anywhere, gives the keyboard back to the field. The
mechanism is `gio-mw/wdk/keynav`, which `appwindow` puts around the `Update`
and the `Layout` of every window's content (`keynav.Layout`), as fields take
their keys in either; Gio itself moves the focus with Tab alone on a
desktop.

- **What is drawn over a `surface` needs nothing**: it takes part, and shows
  the keyboard on it with a state layer and a ring along its edge, inside it
  (`wdk.FocusRing`, in the color of its content), so that no size changes and
  no list cuts the ring. The gio-mw buttons, switches, check boxes and radio
  buttons do too. A `widget.Clickable` of its own is laid out with
  `clickTarget` instead of its `Layout`; its ring is in two colors, as it may
  lie over a photo. What only closes something by a click beside it is a
  `wdk.ClickArea`, which Tab never comes to: a scrim, a menu's surroundings.
- **A list** is a `scroll.List`, or a `layout.List` laid out with
  `keynav.PlainList`: the arrows scroll it for the next row, past headings too,
  with Page Up, Page Down, Home and End. `OneStop` makes a list too long to go
  through with Tab one stop of it (the chats, the topics, a chat's messages):
  Tab comes to the row whose content is open (`surfaceStyle.current`), and
  leaves the list.
- **A search field over a list** keeps the keyboard, to go on typing, while Up
  and Down move a cursor over the rows, drawn as the focus is: a
  `keynav.Keys`, whose `Field` lays out the rows. Enter clicks the row under
  the cursor; `Entered` tells of an Enter with none, for the first row
  (`EnterFirst`) or the dialog's button (`modal.enter`). `chatPickerList` has it
  for every picker of chats.
- **A menu** is laid out with `contextMenu.LayoutItems`, not `Layout`, which is
  for panels: while it is open it has the keyboard, the arrows and Tab go round
  its items, and right and left open and close a `submenu`. A menu whose owner
  gives the focus to a tag of its own names it as `holder`. One opened by a
  finger leaves the keyboard where it is (`quiet`).
- **A dialog** names the button of its main action in every frame, before
  `Layout`, with `modal.confirms`: Enter clicks it, let go after one press,
  while the keyboard is with the dialog or in a field of one line that passes
  Enter on (`modal.enter`), and not with another button. An Enter held down
  since it opened the dialog does not count, and a button not laid out or
  disabled is not clicked. `confirmsPayment` is for what sends money, after a
  step an Enter may have ended. A dialog that comes unasked, over what the
  user may be typing (the offers, the ended session), names none. With two
  ways to do it, the one that does less harm: a message is deleted for
  oneself. Tab and the arrows do not leave a dialog.

A panel that stands beside a dialog, as the emoji beside the box of files, is
laid out in a `keynav.Dialog` with the dialog's `modal` as its `Holder`: Tab
goes over both.

In the media viewer Enter sends the result of an inline bot shown
(`viewerEnter`), unless Tab came to a button.

Without a `keynav.Nav` in the frame's context, as in most harnesses of the
tests, all of this is off, and only the focus itself is drawn: a test of the
keyboard wraps its frame in `keynav.Layout`, `Update` with it, and does for Tab what the window
does (`keyWindow` in `keyboard_nav_test.go`). `KEYBOARD_PNG_DIR` renders where
the keyboard is, in both themes. The cursor of a `Keys` is not told to screen
readers, which are told of the field.

Not reached by the keyboard: the links in a message's text, its quick
reaction, the sliders, and what only a right click opens, as the menus of a
chat, of a message, of Send and of the picker's items (opened by the mouse, they
take the keys). The whole list is in `docs/TECH_DEBT.md`.

## Composer permissions

`model.SendPermissionsSource` separates default group bans from personal
restrictions and their expiry. The Telegram store reads every sending flag of
`chatBannedRights`, exempts group admins, and requires `post_messages` in
broadcast channels. Full peer refreshes supply the linked discussion group and
boost exemptions. Unknown group rights from old caches do not grant permission.

The composer preserves drafts while permissions change, disables individual
picker tabs and the microphone, and replaces forbidden text input with its
restriction and expiry. Media captions remain available when only plain text is
restricted. Files are checked in the selected upload mode (music remains music
in document mode); errors appear in the file dialog's toast. `Store.Send` checks
again before uploading anything. The channel bar has a local notification
placeholder and opens the linked discussion without joining it.

Slow mode (`composer_slow.go`) keeps the draft editable. The send slot
shows a countdown without sparks. Hover, click or Enter explains the wait.
Edits and scheduled delivery remain available. The group and its topics
share the deadline, adjusted for Telegram's clock. A pending message shows a clock without
numbers until Telegram acknowledges delivery. Only then does the countdown
start. Admins and members exempted by boosts
do not wait. Render with `COMPOSER_VIEW=slow`, `slow-hover`, `slow-enter`,
`slow-long`, `slow-pending` or `slow-empty`.

Render variants: `COMPOSER_VIEW=channel-readonly`, `restricted-text`, and
`restricted-media`, with `COMPOSER_PNG`; included in `cmd/render-all`.

`model.MembershipStore` tracks membership separately from send permissions. A
nonmember channel shows Join instead of the local notification placeholder.
The header menu offers a destructive Leave action for members of groups and
channels, with a confirmation. Joining and leaving apply returned updates and
change the dialog list only after server acceptance; cached history is retained.

Before an owner leaves, `messages.getFutureChatCreatorAfterLeave` supplies the
successor for the warning: transfer after seven days in channels/supergroups,
immediately in basic groups. The store refreshes and rechecks this plan on
confirmation. RPC errors from the preflight use Telegram's ordinary leave flow;
transport errors do not bypass it. Choosing another successor requires the
ownership-transfer flow in Telegram Desktop for now. Leaving never calls the
methods that delete a group/channel or revoke history for everyone.

Peer display metadata (badges, forum kind and known member count) is cached
independently of membership. Joining, receiving a first message, or rebuilding
a search result all use the same metadata conversion; an omitted count is not
zero. Full peer refreshes can change or clear these facts without overwriting
unread counts, pins, notification settings or message previews. Leave notices
use the operation's captured channel/group kind and are delivered to the chat
list, which remains visible after the dialog is removed.

### Menu customization

Settings → Menu item order uses `menuSettings`, with one card for the sidebar and
its navigation drawer, and separate cards for the message menu, chat list, chat header, attachments, recent
searches, sticker sets, phone numbers, bank cards and dates. Conditional pairs
(pin/unpin, forward/forward selected, delete/delete selected, copy text/selection,
select/clear selection) share a user-facing slot. Bank-provided links share one
slot while retaining their server order. The shared navigation menu has one Chat
Folders slot. Moving or hiding it affects the entire group, including All chats. The
folders within it follow the active account's order from Settings → Chat Folders.

The grabbed row follows the pointer above its neighbors, which slide into the
new slots. Release persists the order and settles the row into its slot; cancel
discards the preview. Motion follows the global animation/power-saving setting.
Labels and icons share the vertical center of the row. The right
`ContentRemoveCircleOutline` / `ContentRemoveCircle` button hides or restores a row, which remains in the settings. Reset affects
only that menu. `Ctrl+,` (`⌘,` on macOS) opens settings even if its menu entry is
hidden. The sidebar shows the expanded Chat Folders group and the first three
other visible entries, in the configured order. The entries after the folder
group sit together at the bottom, above More when it is present. More opens
any remaining entries in order and has no slot in Menu item order. The compact
drawer shows all visible entries in the same configured order.

`SETTINGS_SECTION=menus SETTINGS_PNG=/tmp/menus.png go test
./internal/messenger/ui -run TestRenderSettingsAccounts` renders every menu card;
`cmd/render-all -only settings-menus` runs the same scene.

### Submenus

`submenu` (`submenu.go`) is a second menu beside a row of the first. It is
drawn with a `contextMenu` of its own, so it opens, blurs and casts its
shadow as the menu does, and scrolls when its rows do not fit the window. The
owner keeps the first menu, numbers its rows and calls, in every frame:

1. `submenuSide`, to know whether there is room for the submenu: to the right of
   the menu, or else to the left, and three rows high. Without it the owner
   opens something else on a click, as a dialog, and draws no arrow.
2. `follow`, in its update, before it takes the clicks of its rows: with the row
   at a point of the window, and which rows have a submenu. A click on such a
   row calls `show`, for a finger and the keyboard, and leaves the menu open.
   Escape calls `dismiss` first, and closes the menu when that says there was
   no submenu.
3. `layout`, after the menu is drawn, over the whole window: with the menu's
   rectangle, the top of the row, and its rows. A row that has a submenu ends
   in `submenuArrow`, and keeps its hover's color while the submenu is open.
4. `track`, last: it takes where the pointer is, over both menus.

The submenu opens as the pointer comes over its row and goes when the pointer
comes over another. On the way to it the pointer may cross other rows: within
the triangle between where it left the row and the near edge of the submenu it
is taken as still going there, until it stands still for 300 ms
(`submenuAim`), as in Telegram Desktop. Closed by Escape, it does not open
again until the pointer visits another row.

`menuCheckRow` is a row of a submenu with an icon, a title and, when it can be
checked, a check at its end; it is told to accessibility as a check box.

What a row does by opening a page (`createFolder`) waits for the next update
of the window: the menu is updated as the list is laid out, after the settings
were.

### Chat folders

The Chat Folders section sits below Chat Settings. It lists the account's
folders in Telegram order. The list uses the same drag handles as the menu settings.
All chats stays first for accounts without Premium. The creation form accepts
any combination of contacts, non-contacts, groups, channels and bots. Selecting
one type suggests a name, and typing a name keeps it across selection changes.
Click a folder name to edit its rules and icon. Included and excluded chats have
separate settings cards. Leaving a changed draft through Back, the sidebar or
the drawer asks whether to save it. A successful save or an explicit discard
continues to the chosen page. Both peer selectors share the forwarding dialog's
chat rows. The avatar shrinks and its check scales in over 150 ms, reversing on deselection. The checkbox animation setting controls both. The list searches known chats by title
and public username, including with a leading @. Applying a selection removes
the chosen peers from the opposite list. Cancelling keeps the draft. Shared
folders offer explicit inclusion. Folder selectors filter by chat kind, and the
forwarding selector filters by account folder. Changing a chip preserves the
query and the selection. Recommended folders open as editable templates.

Opening a folder invite shows its title and the chats available to import.
Folder titles render Telegram’s inline custom emoji on the text baseline. Static titles and disabled emoji animations show a still frame. Eligible chats start selected. A second visit shows existing members with a
neutral check and offers the missing chats. The button count includes only
the selection to be submitted. An invitation with all chats already added opens
the existing folder. The secondary Only subscribe button joins the selected groups and channels individually. If Telegram refuses a direct join, that chat stays selected for retry. Render the two previews with `COMPOSER_VIEW=folder-invite`
and `COMPOSER_VIEW=folder-invite-already`, setting `COMPOSER_PNG` to the output path.

Wide chat rows show the colored titles of matching folders under the preview, in
Telegram order, skipping All Chats and the open folder. The tag palette in
a saved folder's editor applies immediately. The **Show folder tags** switch in
Chat Folders uses Telegram Premium and the account filter cache. **Folder tags
on this device** under Local Premium uses per-account device colors. The
`folder-tags` and `settings-folder-tag-colors` renders show the rows and palette.

A visible shared folder polls for new chats at Telegram's configured interval.
Its banner opens the avatar picker. Closing the preview keeps the offer;
confirming an empty selection dismisses it. Removing a shared folder opens a
separate picker with Telegram’s suggested departures preselected. The dedicated
keep-all action sends an empty leave list regardless of the checked rows.
Render the banner and both pickers with `cmd/render-all -only shared-folder-flows`.

An explicit-chat folder has Invite links in its editor. Saving a new or changed
folder opens the manager. Each link has its own optional name and selection.
Opening an invitation shows a sharing card with the folder sticker loaded from Telegram’s UtyaDuckFull set and cached per account. Copy takes the complete URL. Share opens the account recipient picker and confirms the chat and link before sending. The pencil opens the link editor. The editor offers public channels and supergroups without join requests, and
groups or channels where the account can create invite links. Revocation asks
for confirmation and affects the chosen URL. The folder link renders are
`settings-folder-links`, `settings-folder-link-edit` and `settings-folder-link-revoke`.

Add to folder in the context menu of a chat row opens a submenu, as in
Telegram Desktop: every folder in account order, those with the chat checked. A
click adds the chat or takes it out and closes the menus; with Shift or Ctrl
(`⌘` on macOS) they stay for another folder. A folder the chat is the last
of, without rules, is pale. Create folder at the end opens the editor with the
chat in the new folder, within the account's limit. Where the window has no
room for a submenu, Add to folder and Remove from folder open the dialog of
`chatFolderChoice` instead, which lists the eligible folders under the chat's
name. Remove from folder is shown only then, or when Add to folder is hidden in
the settings.
In a folder, Pin and Unpin change its pinned list. Unpinning retains explicit
membership. Removing a pinned chat also removes its folder pin. A chat
selected by a type rule can be excluded and later restored to that rule.

Secondary-click a sidebar folder or horizontal folder tab to edit it, mark
its chats as read, or remove it. The menu belongs to the clicked folder.
All chats opens folder settings and offers a read when applicable. Bulk read
includes muted and off-screen members. Removing a folder asks for confirmation
and keeps every chat. The folder-menu render shows both navigation layouts
and their confirmation dialogs.

Use `SETTINGS_SECTION` with `folders`, `folders-hover`, `folders-empty`, `folder-create`, `folder-edit`,
`folder-icons`, `folder-peers` or `folder-save` and set `SETTINGS_PNG` to a file path.
`TestRenderSettingsAccounts` renders the selected view.
[Folder behavior and API references](CHAT_FOLDERS.md)

### Command panel

`commandPanel` (`panel.go`), by F1 (`app.commands`, to be assigned another), is a
`modal` at the top of the window (`modal.top`) over everything: a search field, and
under it the functions, the accounts, the sidebar's entries and the sections of
the settings; with something written, every setting too. `cmd/cli` has the same
(`internal/messenger/cli/panel.go`), and both find by `settingrules.Matching`.

The settings are not listed for it. `settingsPage.read` (`panel_index.go`) lays a
section out aside, in a router of its own, and takes the rows from its semantic
tree: a new switch, box or button is in the panel once it is on its page and says
what it is ("Semantics"). While a section is read (`reading`), `label` and the
cards mark in the tree the titles and the names of sliders. A switch, a box or a
radio button is changed by a click in that layout, on the page's own widget; one
that did not change asks for something first, and its page opens. All else
opens its section scrolled to it (`settingsPage.reveal`), and is not pressed.
Reading all sections takes about 17 ms, ten times that the first time, as the
texts are shaped: it goes over several frames (`readTime`). A section whose layout
asks for something, not only its opening (`settingsPage.show`), would do so with
the panel. What loads once its page is open is not found before: Storage Usage.

`PANEL_PNG_DIR` with `TestRenderPanel`, or `cmd/render-all -only panel`.

### Keyboard shortcuts

`shortcutSettings` lists shared stable command IDs from `internal/messenger/shortcuts`,
Record is a `modal` with an explicit
keyboard focus tag; a `textField` permits manual entry of intercepted system
combinations. The application command route pauses while recording. Standard
editing/navigation keys remain read-only. Local conflicts block Save; KDE
system matches are advisory and shown before Save. Desktop probes run as
cancellable jobs. Full architecture and
manual KDE/Wayland checks: `KEYBOARD_SHORTCUTS.md`.

`SETTINGS_SECTION=shortcuts` and `shortcut-record` use `SETTINGS_PNG` with
`TestRenderSettingsAccounts`; `cmd/render-all -only settings-shortcut` runs both.
