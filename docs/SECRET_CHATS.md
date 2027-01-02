# Secret chats in KomaruGram

**Implementation and verification.** Native desktop clients can
start and accept Telegram secret chats. The [public API](https://core.telegram.org/api/end-to-end)
defines both roles and [TDLib](https://core.telegram.org/tdlib/docs/classtd_1_1td__api_1_1set_tdlib_parameters.html)
exposes the feature through `use_secret_chats_`. Each authorization uses
its existing gotd client.

The maintainer confirmed connections with Telegram for Android and between
two KomaruGram accounts, and on 30 December 2026 found the chats ready for
everyday use after live checks of attachments, timers and the controls. The
client no longer calls them experimental. What was not checked live yet is in
`docs/TECH_DEBT.md`. The [map picker](#map-picker-decision) is deferred.

## What the user gets

A new one-to-one conversation on this installation, separate from the
ordinary dialog with the same person. Several such chats may coexist.
The initiating authorization owns its end. On the other side the device
that accepts wins and the other devices receive a discard. A phone's
existing secret history cannot be downloaded. Importing an authorization
from tdata does not supply the conversation keys or history.

Telegram keeps a [temporary queue](https://core.telegram.org/api/end-to-end)
and may remove acknowledged events and anything over seven days old.
Offline reading therefore depends on durable local storage. A long absence
can leave a gap even with a correct client. Explain this before creation
and warn about local loss before logout or removal of the account.

## Evidence from the source trees

Paths for Android are relative to `TMessagesProj/src/main/java/org/telegram`.

| Source | What to follow |
| --- | --- |
| [SecretChatHelper.java](https://github.com/DrKLO/Telegram/blob/master/TMessagesProj/src/main/java/org/telegram/messenger/SecretChatHelper.java) | `startSecretChat`, `processUpdateEncryption`, `acceptSecretChat`, `processAcceptedSecretChat` and `declineSecretChat` cover both roles. The inspected version calls accept for a new request. Follow the API's explicit prompt here so the desktop does not take requests away from a phone. |
| Same helper and `tgnet/TLRPC.java` | Android advertises secret layer 151. Trace `decryptMessage`, `checkSecretHoles`, `resendMessages`, `requestNewSecretChatKey` and the service actions. Negotiate this layer independently of the cloud API layer. |
| `messenger/MessagesController.java` | Both live updates and `new_encrypted_messages` in differences reach the helper. Look for `TL_messages_receivedQueue` for delivery acknowledgements. |
| `messenger/MessagesStorage.java`, `messenger/DialogObject.java` | `enc_chats` keeps exchange state, keys, layer, counters and TTL. `enc_tasks_v4` persists deletion tasks. `makeEncryptedDialogId` separates chats from users. Use KomaruGram's own ID conventions here. |
| Telegram Desktop, AyuGram, Materialgram and KomaruGram Desktop, `Telegram/SourceFiles/api/api_updates.cpp` | The inspected switches leave `updateEncryption` and `updateNewEncryptedMessage` empty. This establishes the missing implementation. The sources give no reason for the product decision. |

The pinned gotd fork (`a3e5d144e2ba`) provides outer RPCs in `tg` and
inner TL codecs in `tg/e2e`. Its `_schema/encrypted.tl` matches Android's
constructors for the layer wrapper, text and service message
(`1be31789`, `91cc4674`, `73164160`). These are codecs. KomaruGram must
own the conversation state machine and verify the full negotiated schema.

## Implementation order

### 1. Durable delivery with simulated updates

Implemented in `internal/messenger/secretchat` and
`tgstore.Store.UpdatesWithInbox`. Stage 2 supplies the protected database.

1. Open a dedicated SQLite database per authorization. The inbox checks
   both the user ID and the authorization fingerprint. Its saved qts takes
   precedence over the history cache and the server's current snapshot,
   including timestamp resets. Start at zero for a new inbox. Keep a common
   checkpoint as a fallback if the history cache is cleared.
2. gotd orders live qts updates and puts lifecycle events before encrypted
   messages in differences. The handler commits each dispatch's secret
   events together before passing the remaining updates to `Store.Handle`.
   It stores TL bytes in a JSON blob, stripping the transport qts (including
   the synthetic -1 from differences). Exact replays do nothing. Empty
   ciphertext, malformed envelopes and conflicting versions of the same
   chat/random ID are quarantined. Typing is transient.
3. Only after dispatch succeeds does gotd call the checkpoint setter.
   Persist the live qts or the difference's own state synchronously, ahead
   of the deferred cloud checkpoint. A failure stops this manager via
   `StopOnApplyError`. A new manager can replay the committed inbox safely.
4. [messages.receivedQueue](https://core.telegram.org/method/messages.receivedQueue)
   coalesces live acknowledgements. The **input** qts of
   [updates.getDifference](https://core.telegram.org/method/updates.getDifference)
   also acknowledges delivery, including on slice continuation. Both are
   bounded by committed progress. Read-only mode suppresses explicit
   acknowledgements and sends zero qts. If continuing a slice requires
   advancing only qts, the read-only middleware refuses to loop.

Run the fault and recovery scenarios with
`go test -json -short -run TestSecretQueue ./internal/messenger/tgstore | go run ./cmd/test-failures`.
The fake API checks queue positions across retries, gaps, resets, reopened
databases and ordinary chat and channel updates. SQLite triggers simulate
a failed batch and interruption between inbox commit and checkpoint.
These tests cover receipt of opaque envelopes. Stages 3 and 4 cover
authentication, per-chat ordering and atomic consumption.

### 2. Protected local storage

Implemented for native accounts. `account.Manager.SecretInbox(ctx, a, false)`
checks for an existing store on each connection. The account host selects
the inbox manager before connecting. The account store keeps the local
reader available after a disconnect and closes it before reopening the
account, retiring the inbox or shutting down. Ordinary accounts still use
the existing updates manager.
The first-use call with `create=true` is gated by a start or acceptance
command. Enabling local protection alone never creates an inbox.

* `accounts/<id>/secret.db` uses the existing Adiantum VFS. The local
  root key derives a key under `sqlite-secret/<account>/<authorization>`.
  The database records the user ID and authorization fingerprint too.
  Initialization uses a private temporary file, closed before publication.
  Reopening uses SQLite mode `rw` and verifies the state and inbox schema.
* The empty `secret.db.required` marker distinguishes loss of the file
  from first use. A database without a marker is validated before the
  marker is restored. A marker without a database stops connection, as
  do a locked key and a broken database. Loss of both files cannot be
  distinguished from first use. File names reveal that a store exists.
* The protection settings explain why decryption is unavailable. Before
  writing a disable marker or resuming a plaintext migration, security
  rechecks all account directories, including inactive accounts. Neither
  the secret database nor a plaintext copy is part of cache cleanup or
  migration. Logout removes the account directory. Backups and filesystem
  snapshots can retain older copies.
* The existing window lock is visual. It keeps the connection and the
  unsealed local key in memory. Startup unlock gates the database.
  The client currently has no in-place master password change. A future
  password change must rewrap the same root key or migrate every store.

`TestSecretStoreLifecycle` and `TestLostSecretStore` in
`internal/messenger/account` use temporary profiles, a simulated TPM and
synthetic updates. They exercise key separation, marker recovery, a cache
reset, unlock, a blocked decryption and removal of the account.

### 3. Establish and verify a conversation

Implemented and tested offline. The account host runs a
`secretchat.Controller` on the existing connection after the updates
manager starts, except in read-only mode. Stage 5 connects its commands
to the native UI.

* Before first use, incoming invitations are held only in memory. An
  application restart can lose them. There is no automatic acceptance.
  `Start` or `Accept` stops the ordinary manager, provisions the encrypted
  store and reconnects before sending any handshake RPC. An unprotected
  profile returns `security.ErrNotProtected` for the setup form. Enabling
  protection does not imply consent to a chat. The controller checks the
  current authorization's [request setting](https://core.telegram.org/method/account.changeAuthorizationSettings)
  before acceptance and never changes it.
* `secret_exchanges` holds the [exchange](https://core.telegram.org/api/end-to-end)
  and its pending operation. An outgoing [request ID](https://core.telegram.org/method/messages.requestEncryption)
  is also the chat ID. Explicit retries reuse the saved parameters after
  ambiguous results. A lost acceptance race never discards the winning
  device's conversation. A rejected fingerprint closes the exchange.
  Consuming an update and changing state share a transaction. The inbox
  retains the digest for deduplication and drops the consumed payload.
* `Discard` retires key material before the RPC. Closed rows prevent
  replay. A separate `Retire` command, between connections, removes the
  database and marker only when all exchanges are closed and no unrelated
  queue entries remain. This also covers a cancelled first attempt.
* A chat the other side closes, or one a protocol fault ends, loses its
  keys, outbox and draft. Its messages stay readable on this device until
  the user deletes the chat, as on Android, unless the discard carries
  `history_deleted`. Closing a chat here deletes its messages at once. A
  removed chat leaves a tombstone, so that a late event cannot revive it.
* gotd checks the DH group and both public values. Both roles mix 256
  local random bytes with the server random. The initial service packet
  uses the layer 46 wrapper, advertises layer 151 and uses MTProto 2.0 in
  both directions. The initiator uses x=0 and the participant x=8.
  `NotifyLayer` takes the first slot in the durable outbox.
* `TestIndependentExchange` checks the shared key, little-endian
  fingerprint, visualization and both directions against independent
  fixtures. `TestTwoAccounts` and `TestSwitchOnConsent` use simulated
  accounts and a local RPC double. The key view follows Android's
  `IdenticonDrawable` and `IdenticonActivity`. Compare it over an
  independent channel. The view takes no raw keys and hides on lock.

**Known limits.** Go's `math/big.Int.Exp` does not guarantee
constant-time execution. The private exponents are of one use, but review
or replace it for them.
Clearing byte slices cannot guarantee erasure of compiler, heap or SQLite
copies. These tests establish neither live interoperability nor a security
audit. Keep decrypted content out of cloud dialogs, FTS, edit archives,
logs, notification previews and shared media caches throughout the next stages.

### 4. Make text reliable before exposing it

Implemented in `internal/messenger/secretchat` and tested offline.
`Controller.Messages` accepts a secret chat ID and an `Operation`. It
has no cloud peer resolver, ordinary send method, preview or search index.
History reads never mark messages as read. The UI requests a separate receipt.

* **Delivery.** The encrypted database holds JSON text in `secret_messages`
  and complete encrypted packets in `secret_outbox`. Creating a slot,
  changing the counters and adding history share a transaction. Every local
  action commits this way with or without a connection. One sender for each
  chat submits its packets in turn. `Inbox.exchanges` guards the state and is
  released for the length of each request, which reloads the state after it:
  a large upload holds back neither other chats, nor what arrives, nor
  closing the chat. One inbox serves an account across reconnects. Files are
  encrypted into the database before the transaction that queues them.
  On ambiguous failure, retry the chat or
  reconnect to reuse the same random ID, sequence numbers and ciphertext.
  A successful RPC gives the message a server date. The peer's acknowledgement
  determines which packets can be retired.
* **Failures of the database.** One (`faults.go`) stops only what cannot do without
  it. The counters, the packet and the key of its file are written before
  anything goes out, as the peer closes a chat where a number comes twice:
  they are tried again, and then the user is told why. The draft, the renewal
  of the key and what is overdue are `optional`: they fail alone, within the
  transaction. A queue or an update left by such a failure is tried again
  with a growing delay, without waiting for a connection. A row that cannot
  be read costs its own content, not the other messages and chats.
* **[Ordering](https://core.telegram.org/api/end-to-end/seq_no).** Text
  and service actions share both counters. History preserves each direction's
  sequence and places replies after the sends they acknowledge. For messages
  crossing in flight, it merges the two streams by server date, keeping the
  acknowledged boundary on ties. A gap can span up to 1000 slots with
  at most 2 MiB of authenticated layers buffered per chat. Resend requests
  inside a gap take effect immediately and only once. An invalid sequence,
  excessive gap or unavailable requested slot closes the exchange.
  Android fills the slot of a message it has deleted with a deletion whose
  `in_seq_no` is `out_seq_no + 1`: in a slot we asked for, that number
  acknowledges nothing.
* **Unknown constructors.** Android writes entities of its cloud layer into
  the private one: `messageEntityBlockquote#f1ccaaac`, TON addresses,
  mentions. `lenient.go` reads those it knows. Of the rest it keeps the
  text, or a placeholder, and the slot. An unknown service action is passed
  over, as on Android. `ErrUnsupported` remains for a peer below layer 73;
  the history stays readable, and the next connection tries again.
* **[Key renewal](https://core.telegram.org/api/end-to-end/pfs).** The
  worker checks on activity for 100 sent and received packets combined,
  or seven days with at least one outgoing packet. Simultaneous proposals
  use the larger signed exchange ID. Proposals, candidate keys and commit
  packets survive restart. A new-key packet ahead of a missing commit can
  trigger a resend. Both sides retain the previous receive key until the
  first ordered packet under the new one: after its commit Android goes on
  sending under the old key until our confirmation reaches it. The original verification display stays fixed.
* **Reads and removal.** History receipts use
  [messages.readEncryptedHistory](https://core.telegram.org/method/messages.readEncryptedHistory).
  Opening content is a separate encrypted action. A timer change applies
  to subsequent messages. Read or opened messages keep the first absolute
  deadline. Expiry runs independently of slow network requests, on startup,
  before a history snapshot and before retries, and with no
  connection too. A deadline is never further away than the whole timer, so
  a clock that was ahead once cannot keep a message. Deletion or expiry replaces
  unacknowledged text with a pre-encrypted self-delete in its original slot.
  Manual deletion also sends a fresh delete action. Clearing the history
  replaces every unacknowledged text and sends a flush action.
  SQLite secure deletion is enabled for this database. Snapshots and
  backups may still retain older copies. Elapsed time across a shutdown
  depends on the system clock.

`history_test.go`, `renewal_test.go` and `recovery_test.go` simulate two
authorizations, loss in both directions, out-of-order delivery, duplicate
RPCs, restarts, blocked exchanges, failed SQLite statements and clock
changes. No live Telegram account participated.

### 5. Integrate the desktop UI and verify on Android

The browser, demo and read-only sessions have no secret chat actions. The
demo of the client in a terminal has: `mockstore.Secrets` pretends the other
side, and encrypts nothing.

The client in a terminal (`cmd/cli`) has secret chats too (`cli/secret.go`).
What the two share is `internal/messenger/secretview`: the conversation in the
terms of an ordinary chat, sending, the picker, the texts. An open one is a
store of its own there (`privateChat`), with none of the cloud's interfaces.
Leaving it keeps the draft in the protected database, has the terminal forget
its pictures, and closes the windows that show its media. The account's
inbox is opened by `accountrun.Runner` for both, while the store holds the
account, and closed before it lets go.
Starting a secret chat from a profile also offers this account's existing
chats and pending invitations with that peer, most recent first. Closed
and closing chats are omitted. The picker uses local dialog metadata
and only reads the chosen history. With no matches the original creation
prompt is unchanged.

All Chats shows private rows with a green lock among ordinary conversations,
with local pins immediately after the cloud pins. The newest visible
message sets the date, falling back
to the start of an empty conversation. Only the displayed positions are
merged. Private rows use `model.KindSecret` and a signed
32-bit interval around gotd's `constant.ZeroTDLibSecretChatID`. The user ID
is separate. Local message IDs identify stream slots within one conversation.
Selection follows display order across both streams. Deletion resolves
the selected messages to their 64-bit random IDs at confirmation, drops
expired targets and queues the deletion in one local transaction. Each
encrypted service message carries at most 1024 IDs. Private rows stay outside
`Store.Chats`, which also supplies cloud destinations.

Visible messages deleted by either participant or by the timer use the
history's fade or dissolve effect. The transcript, search and viewer
drop the message immediately. The effect replays a drawing in memory
using only decoded pictures. It starts no download and is discarded
when the history is hidden.

The private viewer tracks the clicked tile before the first opening and
uses the same transition settings as the ordinary viewer. Expiry interrupts
the transition and releases the thumbnail along with the gallery.

The standard `chatPage` renders the history, message menus and composer.
Replies use the peer's random message identifier on the wire and the
signed local slot in the UI. The protected database stores only the link.
The history resolves it inside one conversation, excluding expired and
deleted targets. No quoted text is copied into the reply.
Text formatting and caption entities use checked UTF-16 boundaries.
Their protected rows disappear with the message. Peers on layer 73
can still exchange text, bold, italics, code and links. Underlining,
strikethrough, quotes and spoilers require an advertised layer of at
least 151. A send with incompatible formatting fails before queuing.
Each open private conversation has its own instance. Its source in
`ui/secret_conversation.go` implements `model.ConversationStore` and
`model.ComposerStore` with local snapshots and the private sender.
Search runs on the visible history, including filenames and contact cards.
It retains only matching keys and drops expired results on refresh.
Layouts and scroll positions stay out of the ordinary cache. Leaving
drops the editor and transcript from the view. Locking also drops the
private rows, at once for a window out of sight. Leaving overwrites the
decoded pictures, previews, files and voice buffers a second later, once no
frame draws them, and drops the window's textures. Text cannot be
overwritten: Go strings and the text shaper's cache of layouts, shared by
the window, keep it until the memory is reused. The window lock cannot
guarantee memory erasure or screenshot prevention.

#### Everyday controls

* The header menu pins a conversation on this device. The Chats search
  tab matches the names of secret peers locally, including multiple
  conversations with one peer. These rows never enter recent cloud
  searches or the cloud dialog list. The normal
  Telegram search tab still sends its search query to Telegram.
* Beside its time a message with a timer tells how long that is, and once
  it runs counts down in a ring that burns away. Covered media count on
  their tile and in the viewer. The ring gives off sparks as in Android's
  `TimerParticles` (`countdown_sparks.go`), beside a time in its last ten
  seconds only: a line may count for a week.
* There is no spoiler for a photo or a video: the layer has one for text
  alone, and Android hides the item in a secret chat too
  (`ChatAttachAlertPhotoLayout`). A timer is what covers a picture here.
* A timed file comes whole before it opens. How far it came shows on the
  file itself, in the ring an upload has, and a click there stops it before
  the timer starts (`chatPage.transferring`).
* A right click on a row of the list pins the conversation, clears its
  history or deletes it without opening it (`secret_removal.go`), as its
  state allows. Deleting closes the exchange for both sides, which takes a
  connection, and removes the row left of it at once.
* Draft text, formatting and the signed local reply slot live in
  `secret_local` in the protected database. The editor saves during
  composition and on leaving. It restores the reply only if the target
  remains visible. Sending clears the matching draft in the outbox
  transaction. Closing the exchange removes the draft and pin.
* Text and prepared files enter the same durable outbox online and
  offline. Reconnection drains pending slots in order. A public sticker
  or saved GIF that needs a download may still require a connection.
  Reading and deleting work offline too, and are sent on reconnecting.
* Text can be copied and attachments saved, except those with a short
  timer. Nothing can be forwarded out of a secret chat.
* Messages of other chats are forwarded into one, as in Android's
  `processForwardFromMyName`: as new messages, with nothing of who wrote
  them or where. The forward picker lists the chats that can take them
  (`model.SecretForwarder`, `tgstore/secret_forward.go`) with a lock after
  the name, asks for no date, and refuses polls, checklists, articles and stories, which
  the protocol lacks. A text keeps its formatting and its link's preview:
  Telegram told the page already, so nothing is asked. A file is read from
  the cache or from Telegram and encrypted as it comes, in the background
  and in order; one that fails is told, and the rest goes. What is not
  encrypted yet when the client is closed is not sent. Albums stay albums,
  a sticker goes by reference.
* The menu of Send, by a right click or a held finger, has **Send without
  sound** alone, for a text, files, a recording, a sticker, a GIF, a contact
  and a place: it is the menu of the other chats (`sendTarget.undated` in
  `composer_schedule.go`), and nothing here waits for a date. The encrypted
  message and the text or file RPC carry the silent flag. The outbox
  keeps it for retries. A notification after an incoming commit contains
  only the application name and generic new-message text. It obeys
  private notification settings, focus and silent delivery.
* Text copied in the client is pasted with its formatting here too. What
  keeps the formatting of the text copied last has a digest of the text, not
  the text.
* Custom emoji come and go as `messageEntityCustomEmoji`, and the picker has
  their sets. The menu of a message names the sets of its emoji and opens
  them, as in other chats. A peer of a layer before `formatLayer` gets the ordinary emoji
  of the text. Its picture is asked of Telegram by its id, as in any chat and
  as Android does: Telegram learns which emoji, not the message or the chat. A
  paid one goes only from an account with Premium, whatever Local Premium
  has on, or in a forward, as Android forwards them. Messages received before
  this was kept have lost theirs.
* The questions over the window (start, accept, close, clear, the timer) take
  the keyboard as a dialog does: Enter does what is asked, the arrows and Tab
  go over the buttons and the periods. In the question about a link's preview
  Enter sends without it until it was fetched.
* Typing uses `messages.setEncryptedTyping` and
  `updateEncryptedChatTyping`. Ghost Mode controls sending. The indicator
  is transient and ends on receipt or after six seconds.
* The timer offers every second from 1 through 15, then 30 seconds,
  one minute, one hour, one day and one week, as in Android's
  `AlertsCreator.createTTLAlert`. A changed value occupies its service
  packet's slot on each side. The history shows the actor, local date,
  time and duration or removal. These events have no expiry of their own.
  Cloud auto-delete uses `messages.setHistoryTTL` and starts on sending.
  It is independent of the attachment and secret chat timers.

Private message search stays local. Forwarding out of a secret chat, bots
and translation are unavailable. The link preview dialog shows the exact URL and explains
that Telegram may contact the site. Only an explicit request sends that URL
to Telegram via `messages.getWebPagePreview`. It omits the surrounding
text and chat identity. Cancelling after this request cannot recall the URL.
The sender can still send plain text. If sent with a preview, only the URL
goes in the encrypted web page field. The sender keeps the text card locally.
The recipient can request a preview separately. Cloud chats keep the
automatic previews Telegram makes.

**Manual Android checkpoint**

1. Use two dedicated test accounts with separate authorizations. Keep
   other devices from accepting requests. Use synthetic data only.
2. In KomaruGram open the other user's profile and choose **Start secret
   chat**. If a chat already exists, choose **Start a new chat**.
   If prompted, enable local protection for all accounts, then
   confirm the chat separately. The first request reconnects the account.
3. Check that the request reaches Android and the waiting state changes to
   a chat. Compare the key icon's picture and hexadecimal code in person
   or over a call. Stop and close the chat if either differs.
4. Send short Unicode text in both directions. Check read receipts. With
   automatic receipts disabled, use the manual read button. Set a 30-second
   timer, send a new message and check both ends after reading it.
5. Restart offline without logging out. Open the chat and check its saved
   history. Reconnect, open a test message's context menu and confirm
   deletion. Try clearing history, then close the chat.
6. Reverse roles. Look for an invitation in All Chats in KomaruGram.
   Check the session's encrypted request setting if invitations are disabled.
   Try both declining and explicitly accepting separate requests.
7. Once all chats are closed the closed row offers to remove this account's
   private database. This requires another confirmation. Record the step,
   client versions and visible state for failures. Omit keys, codes, message
   text, credentials and database files from reports.

Also check a reply draft across lock and restart, a deleted draft target,
two pinned private chats with the same peer, a name search and a click
on a notification after a cold start. Queue a silent text and a silent
file offline, restart, reconnect and check for single delivery and no
sound. Check typing with Ghost Mode both ways, and changing then
disabling a 13-second timer. Repeat silent sends and reply drafts in a
cloud chat. Use dedicated accounts for the cloud auto-delete check.

`TestSecretPageInput` exercises the controls using a simulated peer and
temporary protection settings. `TestSecretWindow` opens an offline chat in
the regular window and switches back to a cloud conversation.
`go run ./cmd/render-all -only secret-chats`
draws the profile, invitation, confirmation, conversation and settings.

**Release gate.** Run two KomaruGram accounts against each other. Initiate
in both directions, compare key displays, send Unicode text, restart offline,
reconnect, trigger renewal, delete, expire and close. Check a third device
losing the acceptance race. Verify no cloud RPC exposes private text or an unapproved link.
Require independent review of protocol and storage before public rollout.
Run focused Go tests through `cmd/test-failures` and inspect renders for
desktop widths and both themes. Check native integrations on each target OS.

### 6. Encrypted media

The paperclip offers photos and videos, original files, contact cards
and coordinates entered by hand. The composer also accepts recordings,
stickers, saved GIFs, pasted and dropped files. Photos and videos can
share a group ID in batches of ten. A caption goes with the first file.
Video detection can fall back to a document when inspection fails.
Picker text is filtered locally against the catalogue. Fetching installed
sticker packs and saved GIFs can still contact Telegram.

* [File delivery](https://core.telegram.org/api/end-to-end#sending-files)
  uses a fresh key and IV per file, random padding and AES-IGE. The
  private layer carries the key, IV, attributes and small preview.
  The worker uploads ciphertext, calls `messages.sendEncryptedFile`,
  and remembers the returned encrypted location for resends. A public
  Telegram sticker can use an external document reference in the private
  layer. Its public document is fetched by ID, outside the file cipher.
  The sticker attribute carries the pack's short name, which Android
  uses to verify animated stickers. The shared pack dialog can fetch,
  install and remove a public set. Only the public set reference goes
  to the catalogue. A missing or expired file reference can be renewed
  through the set. The private history stays local.
* For older external stickers missing their pack name, the client matches
  the document ID against another copy in the same conversation, the
  account's cached catalogue and saved document locations. A placeholder
  from a text-only build has no document ID or file to recover.
* The profile indexes the current private chat's local history by photo,
  video (including GIFs), file, music and voice (including round videos).
  It skips hidden, deleted and pending media. Two secret chats with the
  same person have separate indexes. No cloud search or shared cache is
  involved.
* `secret_media` holds presentation metadata, the location and any legacy
  body in the protected database. Encrypted downloads check the key fingerprint,
  size, chat, stream slot and visibility. The fingerprint checks the key,
  not the integrity of the file contents. A delete trigger removes the
  attachment with the message. A download finishing after removal cannot
  recreate the row. The viewer and audio player belong to the private page.
* The sender stages encrypted files in the protected database before
  uploading. Allow disk space for the whole selection. Each file can use
  up to 4,000 parts of 512 KiB (2,000 MiB). The 64 MiB cap still applies
  to callers that need a whole file in memory. `secret_parts` stores
  ciphertext and the state needed to read a part independently. A seek
  beyond the cache first fetches the intervening parts. Reopening an
  interrupted download reuses the saved prefix. Deleting a message also
  deletes its parts and upload state.
* Active uploads show progress and can be cancelled. A cancelled private
  upload uses the reserved sequence number for a deletion, so the next
  message can be delivered. A retry reuses confirmed parts for up to an
  hour after the last private checkpoint in `secret_uploads`. Cloud
  uploads use an hour from the start of the attempt and compare each
  part with its saved digest before skipping it.
* Unknown media can have a placeholder. Media spoilers and single-view
  mode are unavailable. Incoming screenshot notices are shown. Desktop
  capture detection and prevention are absent.
* **Attachment timers.** In the file preview, the clock on each tile
  or file row sets a timer for that attachment alone. **Use chat settings**
  uses the chat timer at send time. Reordering the selection keeps each
  timer with its file. The sender writes the override into that message's
  TTL without changing the chat timer or sending a timer service action.
  Voice messages and round videos recorded in the composer use the chat
  timer directly.
  A recording's effective timer lasts at least
  its duration rounded up plus one second. For photos, videos, GIFs,
  voice messages and round videos with an effective timer of 1–60 seconds,
  reading the chat leaves the deadline unset. Other timers start on read.
  The history shows only a blurred embedded preview of short-lived media.
  Each item opens separately and never as a gallery neighbour or through
  autoplay. Playback requires the built-in player.
* On first opening an incoming item the client waits for the file, checks
  that the chat is still visible and commits both the deadline and an
  encrypted read-content receipt. Viewing can start before the network
  acknowledges the receipt. The sender starts the countdown on receiving
  it. Reopening does not extend the deadline.
* Explicitly opening a document in another application may write a
  temporary plaintext file. The page requests cleanup on removal or close.
  External applications can retain copies. Check file handling, playback,
  recording and temporary-file cleanup separately on each target OS.

`TestPrivateFiles` uses two local endpoints and a simulated upload API.
It covers interruption, retry, offline reuse and history removal.
`TestLargePrivateStream` interrupts both directions above 64 MiB and
restarts each endpoint. `TestCancelPrivateUpload` checks the next delivery.
`TestPrivatePreview` checks local retention and plain reception.
`TestSecretPreviewConsent` and `TestPreviewRequest` cover consent and the
contents of the request. `android_test.go` replays packets written as
Android writes them, `lifecycle_test.go` a chat used during an upload,
lost replies and a wrong clock.
`TestSecretAttachmentTimer` covers the picker, resetting the choice and
reordering. `TestPrivateAttachmentTimers` checks both ends of a mixed album.
`TestPrivateMediaExpiry`, `TestPrivateMediaReadAndOpen` and
`TestControllerOpenReceipt` cover deadlines and receipts.
`TestPrivateStickerDocument` and `TestSecretUpload` cover public stickers
and file preparation.
Repeat the manual checkpoint in both directions with Android and with
two KomaruGram accounts. Send each media kind, a reply to a photo, an
album with a caption and a file over 64 MiB. Interrupt each transfer,
restart and retry. Cancel another upload and send a short message. Open
two private profiles for the same peer and check that each lists only its
own media. Check the original file
bytes, preview, offline playback, an expired open photo and a failed
upload followed by restart and retry.
With the chat timer off, attach two photos. Set a 10-second timer on just
one, send both, then send a text. Read the conversation. After 15 seconds
both photos should remain. Open the timed one and close it early.
Check that only that photo disappears on both devices at the deadline
and that the text and the other photo have no timer.
Then set the chat timer to 10 seconds and check that playing a short voice
message and a round video starts each countdown independently.

#### Map picker decision

Use [Leaflet](https://leafletjs.com/) in a local page opened by the Mini
Apps browser. One picker will serve ordinary and secret chats. Leaflet
handles panning, zooming and touch gestures. The client already hosts a
local page for its [video player](../pkg/player/chromium.go). The picker
is planned. No Leaflet assets ship yet. Manual coordinate entry remains
available in secret chats, including when the browser is unavailable.

* Bundle the page, scripts, styles and images with `go:embed`. Pin the
  Leaflet release and include its BSD-2-Clause license in the distribution
  and [license inventory](THIRD_PARTY_LICENSES.md). Load scripts locally.
* Use [`miniapp.OpenPage`](../pkg/miniapp/bridge.go) with its temporary
  profile and Telegram transport disabled. Serve the page on loopback
  under a random path on desktop. On Android adapt the [local asset
  handler](../pkg/miniapp/demo_android.go) for a dedicated virtual HTTPS
  origin. Keep account, chat and message data out of the page.
* The tile provider is still undecided. Check its attribution and cache
  terms. Before loading remote tiles in a secret chat, explain that the
  provider can see the IP address and the area being viewed. Request
  consent first. Declining leaves manual entry available.
* Read only the chosen latitude and longitude through `Bridge.Eval`
  from the expected local page. Validate both values in Go and confirm
  sending in the original chat. Discard the result on cancellation,
  account lock or a change of conversation. Close the page and its local
  server when the picker exits.
