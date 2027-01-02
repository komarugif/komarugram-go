// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"komarugram/internal/crash"
	"komarugram/internal/diagnostics"
	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/codehighlight"
	"komarugram/internal/messenger/fonts"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/styledtext"
	"komarugram/pkg/player"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/checkbox"
	"gio-mw/widget/scroll"

	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

type messageRow struct {
	// boosts is the mark beside the sender's name of the boosts they gave.
	boosts     surface
	transcript *transcriptView
	news       bool
	// shown is the message as the row was drawn last, which what draws it
	// reads in its closures instead of capturing a copy of its own.
	shown model.Message
	// parts is what bubbleContent made of the row last, and laid where
	// bubbleBody laid them out, kept to be filled again.
	parts []bubblePart
	laid  []laidPart
	// spoken is the text for screen readers, kept with textBlocks, and
	// whether its spoilers are revealed there.
	spoken struct {
		text     string
		revealed bool
	}
	// mediaTold is the failure to load the row's media told in the toast
	// last, so that a failure is told once, not on every frame.
	mediaTold error
	// avatarPoint is where the sender's avatar is drawn; bodyLeft, where
	// the message with it starts.
	avatarPoint image.Point
	bodyLeft    int
	bodySize    image.Point
	bodyTop     int
	// avatarTop is where in the body the avatar of a plain message is, and
	// under the space under the body.
	avatarTop, under int
	resize           messageResize
	album            map[model.MessageID]*messageRow
	// albumSizes are the sizes of the pictures of the album the row shows,
	// kept for its tiles to be placed by in the next frame.
	albumSizes []image.Point
	// fill is how wide the row's media are drawn in their bubble, where
	// that is wider than they: see media_backdrop.go.
	fill int
	// blurSides is the GIF that had a frame whose sides are not of one
	// color: what lies beside it is blurred from then on, not by turns.
	blurSides      string
	attachmentPick gesture.Click
	// attachmentPressed is the album member under the press, or zero
	// when the click would select the whole message.
	attachmentPressed model.MessageID
	// tint is the selection's color under the row, and pick the mark over
	// its tile, in an album or a section of a profile.
	tint selectionFade
	pick tileSelection
	// partPress takes right presses on a part of an album, which tell the
	// menu the part.
	partPress byte
	// textLast is set while the text is the last of what the bubble
	// holds, whose last line its time may go on.
	textLast bool
	// capture is what the layout takes of the row's profile, profiled
	// whether the history has it (row_profile.go).
	capture    rowCapture
	profiled   bool
	revision   uint64
	runs       []model.TextRun
	textBlocks []messageTextBlock
	noCopy     bool
	text       textInteraction
	buttons    [][]surface
	// stampable is set when the text may have timestamps, and stamp is
	// what they name times of (refreshStamps).
	stampable bool
	stamp     stampTarget
	// reactions are the message's reaction chips, which choose or take
	// back a reaction.
	reactions []surface
	// shownReactions are the message's reactions in the order of the
	// chips.
	shownReactions []model.Reaction
	// chips are the reactions' chips measured in this frame, and
	// chipWidths their widths, for the bubble to choose where they wrap;
	// lastChips is the row of chips placed last, in the reactions'
	// coordinates, which the time may go on.
	chips []reactionChip
	// caption is the width the text wraps at under narrower media.
	caption captionFit
	// corners are the corners of the row's tile where it is at the top or
	// the bottom of its bubble; tiles are where the album members were
	// laid out, in album coordinates.
	corners tileCorners
	tiles   []image.Rectangle
	// time is the plate of the time the bubble asks the row's tile to draw
	// in its corner, and timeFade how much of it shows.
	time       timePlate
	timeFade   wdk.FloatTween
	timeHover  gesture.Hover
	chipWidths []int
	lastChips  image.Rectangle
	// comments is the bar that opens a channel post's comments.
	comments surface
	// reply is the quote of the message replied to, which shows it.
	reply surface
	// place is the card of the message's location, which opens the map,
	// or of its contact, which opens the contact's chat; gift, the card of
	// its gift.
	place surface
	gift  *giftCard
	// contactButtons are the buttons under a contact: write, add.
	contactButtons [2]surface
	// preview is the card of the link preview, and instantView its
	// Instant View button.
	preview, instantView surface
	// previewVideo is the row of the preview's video, which plays as a
	// video message's does.
	previewVideo *messageRow
	// gif are the controls of the row's GIF, while it plays in the chat.
	gif gifControls
	// quick takes double clicks on the bubble, which react to it.
	quick gesture.Click
	media widget.Clickable
	// The tile's spoiler has its own reveal, separate from the caption's.
	mediaReveal   spoilerReveal
	mediaRevealed bool
	// A separate tag observes the click position without taking the click.
	viewerSource viewerSource
	// ring shows how far the row's media or file downloaded; plate is
	// how much the plate over its video shows, which hovering hides.
	ring  downloadRing
	plate wdk.FloatTween
	// cancel is the ring of a video or a GIF on its way into the user's
	// downloads: a click on it cancels that, one beside it plays the tile.
	cancel surface
	// avatar is the sender's avatar the row draws for its group of
	// messages, which opens the chat with them.
	avatar widget.Clickable
	// forward is the line of whom the message was forwarded from, which
	// opens their chat when Telegram told who they are.
	forward  widget.Clickable
	via      *widget.Clickable
	sticker  surface
	audio    audioRow
	revealed bool
	// tile shows the variant of the media chosen for tileSize pixels.
	tile     model.Message
	tileSize image.Point
	// sender is who sent the message, for the commands in it; source, its
	// text as sent, for a calendar event of a date in it.
	sender int64
	source string
	// language is the one the dates of runs are written in, and datesDue
	// when a relative one among them changes next.
	language localization.Language
	datesDue time.Time
	// key is the message's; article, a rich message prepared for drawing,
	// and articleState what is kept of it between frames.
	key          model.MessageKey
	article      *articleDoc
	articleState articleState
	// articleAbove is how high what is over the article in the bubble
	// is, as the last frame drew it.
	articleAbove int
	// streaming is set for a draft a bot streams, whose buttons do
	// nothing until it is a message.
	streaming bool
	// viewTop is where the top of the article is in the view that shows
	// it, when viewKnown: media out of sight are not loaded.
	viewTop   int
	viewKnown bool
	// viewExact is set when viewTop is this frame's, not the last one's,
	// so that text out of sight need not be drawn.
	viewExact bool
	// flows is what of the article's text is drawn, while it is laid out.
	flows flowView
	// alone is set for the row of an article's photo, which opens alone,
	// not among the chat's photos.
	alone bool
}
type chatPage struct {
	secret *secretPage
	// speech recognizes recordings on the device; nil where nothing does.
	// secretSpeech are the texts of a secret chat's, which go with the page.
	speech       *speechTools
	secretSpeech speechResults
	// translate translates on the device; nil where nothing does.
	translate          *translateTools
	reactNews          func(model.Message, model.Reaction)
	searchNewsTag      func(layout.Context, string)
	newsDiscussion     bool
	hideDiscussionRoot bool
	// profileFiles is set for the page that draws the files of a profile's
	// sections, not a chat.
	profileFiles     bool
	gramTransferCard walletCardBackground
	walletPrivate    func() bool
	// newerBelow: the history drawn last had newer messages, not loaded,
	// after the last one it held. Its end was not the chat's: a list at it
	// does not follow the end as a page comes (see rebuild).
	newerBelow bool
	// toldErr is the history's error the toast told last: each failure
	// is told once, as it comes (see tellHistoryError).
	toldErr error
	// retryShown: the retry of a failed load was drawn in the last frame.
	retryShown bool
	// pagingWhy is what the journal (historylog) last told of the pages the
	// history asks for at its ends, to tell each change once.
	pagingWhy string
	// act is what others do in the chat now, drawn in the header in place
	// of its status; animated is whether the page animated last frame,
	// which the header, drawn before it, moves its mark by.
	act      activityLine
	animated bool

	shortcuts  shortcutPreferences
	menus      menuPreferences
	membership membershipControl
	// marks are the buttons to the unread mentions and reactions.
	marks                 markButtons
	newsMembershipChanged func()
	// removeChat opens the dialog that clears chat, or deletes or leaves it;
	// blockUser, the one that blocks a user, or unblocks at once.
	removeChat func(chat model.Chat, clear bool)
	blockUser  func(chat model.Chat)
	// pinned is the bar of the chat's pinned messages.
	pinned pinnedBar
	// reacted lists who reacted to a message.
	reacted reactedDialog
	// edits is the history of a message's edits, over the page, whose own
	// page newEditsPage makes; nil where there is none to open. overChat is
	// set for such a page: the one it is over.
	edits     editsView
	journal   journalView
	scheduled scheduledView
	welcome   welcomeView
	templates *welcomeView   // only on the welcome page
	queue     *scheduledView // only on the page displaying its parent's queue
	// pinnedList is the list of the pinned messages, over the page, whose own
	// page newPinnedPage makes; pins is set on that page alone.
	pinnedList    pinnedListView
	newPinnedPage func() *chatPage
	pins          *pinnedListView
	// over is what the last frame drew in place of the page.
	over           pageOver
	journalVisible func() bool
	journalPrefs   func() preferences.Visibility
	showJournal    func(model.MessageID)
	newEditsPage   func(model.ConversationStore) *chatPage
	overChat       *chatPage
	// fileEditSeq is the composer's as the messages were read last.
	fileEditSeq                 int
	overlayEmpty, overlayFailed string
	// overlayTold is what the page over a chat last said in place of
	// messages: it stays while other ones are read.
	overlayTold string
	// polls keep the state of the polls and checklists shown; pollVotes
	// lists who voted in a public poll, and pollStop asks before one is
	// closed.
	polls     map[model.MessageID]*pollState
	pollVotes pollVotesDialog
	// gift is the dialog of a gift of the history, opened by its card.
	gift *giftDialog
	// giftOps converts a gift of the history to Stars.
	giftOps *giftManage
	// openGiftPeer opens the info of a peer the gift's dialog names; nil
	// where there is none to open. me is the account, who sent the gifts
	// outgoing.
	openGiftPeer func(*giftDialog, giftPeer)
	me           func() model.Profile
	// sendGift opens the dialog that sends a gift to the open chat; nil
	// where the client cannot.
	sendGift      func()
	stats         *channelStats
	boosts        *boostDialogs
	pollStop      pollStop
	pinning       pinDialog
	privateReport ephemeralReportDialog
	// translation shows a message translated.
	translation translateDialog
	// chatTr is the chat's translation as a whole (chat_translate.go);
	// prefs keeps its settings, and account names the account they are
	// kept under.
	chatTr chatTranslation
	// fromNews are the channels opened from News that go on translated.
	fromNews map[int64]*newsChat
	prefs    *preferences.Store
	account  func() string
	// chatSearch searches the chat; chatMenu is the menu of its header.
	chatSearch   chatSearch
	chatMenu     chatMenu
	historyTimer historyTimerDialog
	// glide is the history's way to a message, nil when it is on none, and
	// tint what tells the message it went to; infoAsked, set when the menu
	// asks for the chat's info.
	glide *historyGlide
	tint  messageTint
	// writing turns in the footer of the drafts bots stream.
	writing loadingIndicator
	// rowTop is where the row laid out is in the history, as the last
	// frame put it, while rowTopKnown; viewHeight is how high the view
	// of the history, or of an article, is.
	rowTop      int
	rowTopKnown bool
	viewHeight  int
	// anchorJump is the message whose article a link asked to scroll to
	// an anchor of (articleState.jump), while the list was laid out;
	// anchorWait counts the frames the anchor was not laid out in.
	anchorJump model.MessageID
	anchorWait int
	// jumpPending is a message a quote asked to jump to while the list was
	// being laid out: moving the list then draws a frame from a position
	// that is gone, so the jump is made at the start of the next layout.
	jumpPending model.MessageID
	infoAsked   bool
	// themeAsked is set when the menu asks for the chat's theme, which
	// themeShown keeps for the info opened.
	themeAsked, themeShown   bool
	manageAsked, manageShown bool
	editGroupPack            func(emoji bool)
	// filter hides messages, as the settings ask; filtered counts what it
	// hid in the open chat, and showFiltered are the chats that show it.
	filter       *messageFilter
	filterShown  *messageFilter
	filtered     int
	showFiltered map[int64]bool
	// newest is the newest message of the history loaded, a hidden one
	// too: read once its end is.
	newest model.MessageID
	// addFilter saves a pattern made from selected text.
	addFilter func(preferences.FilterPattern)
	deletion  messageDeletion
	stickers  stickerSetDialog
	// dialogStickers are the media of the sticker sets shown in the dialog
	// in this chat; switching chats forgets them.
	dialogStickers map[string]bool
	// releaseMemory gives memory a view dropped back to the system later;
	// keepMemory cancels that when a view is shown again.
	releaseMemory, keepMemory func()
	emojiPacks                emojiPacksDialog
	messageMenu               messageMenu
	// entityMenu is the menu of a phone number, a card or a date clicked.
	entityMenu entityMenu
	composer   *messageComposer
	header     widget.Clickable
	headAvatar avatarViewerTarget
	// stories tells the stories of the chat's peer now, whose ring the
	// header's avatar is drawn in and which a click on it opens; nil for a
	// store without them.
	stories model.PeerStoryRing
	// quotes are the runs of the quotes drawn: see quoteRuns.
	quotes map[model.MessageKey]quotedRuns
	// sizing is set while a caption is laid out for its size alone
	// (captionWidth): its glyphs are left out.
	sizing bool
	// barsHeight is the height of the bars over the history, on its page.
	barsHeight int
	// communityOf is the community a chat is one of, 0 for none, whose
	// badge over the header's avatar communityBadge clicks; nil for none.
	communityOf    func(chat int64) int64
	communityBadge widget.Clickable
	appearance     *chatThemeController
	files          *attachmentFiles
	trace          *diagnostics.Trace
	selection      messageSelection
	keyboard       struct{}
	activeText     *messageRow
	// escaped is set for the frame an Escape came to the history's keyboard
	// and had nothing to clear there (App.updateBackKey).
	escaped    bool
	actions    selectionBar
	forwarding forwardPicker
	// toast tells, over the end of the history, what was done in the chat
	// and what failed there.
	toast    toast
	images   *imageOps
	revision uint64
	previous previousGroup
	dates    []string
	dayStart []bool
	joins    []bubbleJoin
	// joinsUnsure is how many of the first joins what is not loaded may
	// change (joinsOf).
	joinsUnsure int
	// plain is set while others' messages are drawn without bubbles, on the
	// pages that may (canPlain): see history_plain.go.
	plain, canPlain bool
	nextDay         []int
	avatar          avatarLayout
	kind            model.ChatKind
	// senderBadges are the marks beside the name of a message's sender, the
	// user or channel id called name; nil draws none.
	senderBadges func(id int64, name string) (before, after layout.Widget)
	// statusSet brings the set of the emoji status clicked beside a
	// sender's name.
	statusSet chan emojiSetResult
	// readOutbox is the newest of the account's messages the chat read.
	readOutbox  model.MessageID
	direct      bool // the chat of a channel's direct messages
	previewLink surface
	linkModal   modal
	source      model.ConversationStore
	media       *chatmedia.Manager
	animate     bool
	chat        int64
	// forgot is the chat forget dropped, to be loaded again, not left;
	// jumping, that it is loaded again so, until its messages come: the
	// ring of the load is the one over the buttons, not the empty page's.
	forgot   int64
	jumping  bool
	list     scroll.List
	messages []model.Message
	rows     map[model.MessageID]*messageRow
	// textRunes are the rune counts of the messages' texts, which the
	// estimates of unmeasured heights need on every change of width.
	textRunes map[model.MessageID]textRunes
	// articleHeights are the guesses of how high rich messages' rows
	// are, until they are laid out.
	articleHeights map[model.MessageID]articleGuess
	// sourceBusy is set while the article of a Markdown file or of an
	// Instant View is made; sourceDone brings it, and openSourceWindow
	// shows it (markdown_viewer.go, web_preview.go): the article, its
	// title, and what it is of.
	sourceBusy atomic.Bool
	sourceDone chan sourceOpened
	// htmlBusy is set while a message is saved as HTML (rich_html.go),
	// and htmlDone tells how it went.
	htmlBusy         atomic.Bool
	htmlDone         chan htmlSaved
	openSourceWindow func(article model.Message, title string, src articleSource)
	// typing are the carets of drafts bots stream and of the messages
	// they became, as their text types itself in (typing.go).
	typing  map[model.MessageID]*typing
	env     model.RenderEnvironment
	heights *model.HeightIndex
	// reserve is what the cache keeps below the loaded history, and below,
	// the rows of it after the last loaded one, which the list has after
	// its messages (history_reserve.go).
	reserve reserve
	below   []skeletonRow
	// above are the rows of the messages the store let go of above the
	// first loaded one, which keep their room, drawn as skeletons until
	// their pages come again; room, their heights for the rows of the
	// messages that come in their place. olderAbove and newerNow are the
	// history's HasOlder and HasNewer for the build of it
	// (history_window.go).
	above      []skeletonRow
	room       map[model.MessageID]int
	olderAbove bool
	newerNow   bool
	// unsaved are the rows laid out at an end of what is loaded, with more
	// past it: what lies next to them is not known, which their layout
	// depends on, and their heights are not kept in the cache.
	unsaved map[model.MessageID]bool
	// shapes are the bubbles of the skeletons the history had, by message,
	// in its environment: a row loaded and let go of again before any
	// frame laid it out keeps the shape it had (history_window.go).
	shapes map[model.MessageID]skeletonRow
	// shapeCache is what the bubbles of skeletons in view show
	// (skeleton_shape.go).
	shapeCache map[model.MessageID]skeletonShape
	// seenSkeletons are the skeletons drawn in view, for the journal
	// (skeletonReplaced).
	seenSkeletons map[model.MessageID]skeletonRow
	// shapesWanted are the messages of skeletons of no bubble known, whose
	// profiles are to be read from the cache; shapesDone brings them, and
	// shapesAsking is set while a read is on its way.
	shapesWanted map[model.MessageID]bool
	shapesDone   chan shapesResult
	shapesAsking bool
	// loadStart is when the loads the ring stands for began, and loadLast
	// when one was last seen; loadShown is set while it shows (loadRing).
	loadStart, loadLast time.Time
	loadShown           bool
	// leaps counts the leaps the history asked for, for the profiler.
	leaps int
	// reserveDone brings the reserve worked out off the frame, and
	// reserveGrown is set when the measurer grew it, for the history to be
	// built again.
	reserveDone  chan reserveResult
	reserveGrown bool
	// measurer lays out off screen the rows no frame laid out, while
	// measuring is set (history_measure.go); quietAvatars makes the
	// avatars' media start no load meanwhile.
	measurer     measurer
	measuring    bool
	quietAvatars func(bool)
	// pace is how fast the list scrolls; media are held back while it is
	// fast (history_pace.go).
	pace scrollPace
	// profiles cuts texts for rows' profiles; profiled are the revisions of
	// the messages the history has profiles of in profileEnv, the
	// environment without its width; profileStats, what the page took.
	profiles     profileScratch
	profiled     map[model.MessageID]uint64
	profileEnv   model.RenderEnvironment
	profileStats profileStats
	// tail is the room under the last row, for the composer and any
	// discussion notice. The heights kept are the messages' alone.
	tail                                       int
	measures                                   map[model.MessageID]model.MessageLayout
	dirty                                      map[model.MessageID]model.MessageLayout
	restored                                   bool
	view                                       model.Viewport
	saved                                      time.Time
	newer, retry, toStart, toEnd, open, cancel surface
	link                                       string
	// jump is a jump to an end of a thread, waiting for its load.
	jump jump
	// jumpMotion brings and takes away toEnd, toStart and retry.
	jumpMotion [3]cornerMotion
	// startButton is set for a page with a button to its start: the journal.
	startButton bool
	// startAsked is set when the menu asks for the start of the chat.
	startAsked bool
	// openEnd is a chat explicitly opened at its newest message.
	openEnd int64
	// flights are the messages that fly from the composer to their places.
	flights map[model.MessageID]*sendFlight
	// mediaError is a failure of a background task on the chat's media,
	// reported from its goroutine and told in the toast.
	errorMu    sync.Mutex
	mediaError error
	// notice is the outcome of such a task, told likewise.
	notice     string
	invalidate func()
	// online counts the open group's members online.
	online groupOnline
	// audio plays voice messages and music: the window's pages share one
	// player, which goes on when another chat is shown. audioBar shows
	// what it plays over the history. sharedAudio says it is the
	// account's (Music), which goes on when the page closes.
	audio         *audioPlayer
	sharedAudio   bool
	audioBar      audioBar
	floatingRound floatingRound
	openRounds    func(model.Message)
	// audioList, when set, is the list of messages that plays on from one
	// of this page's, in place of the chat's history: the section of the
	// info that is open.
	audioList       func() []model.Message
	audioListOrigin func() musicListOrigin
	saveProfileMove func(savedSongMove, func(error))
	saveProfileSong func(model.Message, int64, func(model.Message, error))
	// videoTimeOnly marks a page of videos alone, as the info's section of
	// them: the plate of a video tells its time, not that it is one.
	videoTimeOnly bool
	// rowTile, while mediaTile draws a GIF of a row played by one FFmpeg
	// (chatmedia's GIFRow), is its part of the row's picture: the tile
	// draws its still under it and plays nothing of its own.
	rowTile *gifRowTile
	// ownGIFs are the GIFs, by media ID, the user paused or moved along
	// their bar: they play from where they were put, each on its own, and
	// a row of GIFs plays them no more. UI thread only.
	ownGIFs map[string]bool
	// openPhoto shows a photo in the viewer; nil leaves photos inline.
	openPhoto    func(model.Message)
	openAlone    func(model.Message)
	tileViewer   *mediaViewer
	viewerArea   byte
	viewerBounds image.Rectangle
	// openStory opens the story a message of the chat carries, among the
	// others the history does; openStoryOf, a story a message replies to.
	openStory   func(model.Message)
	openStoryOf func(model.StoryRef)
	// openGIF opens a GIF in the viewer, among the chat's GIFs.
	openGIF         func(model.Message)
	previewInline   func(*inlinePreview)
	startInline     func(bot int64, param string)
	switchInline    func(layout.Context, int64, model.InlineQueryButton)
	openViaBot      func(layout.Context, int64, string)
	inlineOrigin    func() chatReturn
	openInlineAudio func(chatReturn) *messageComposer
	// openBoxFiles shows files of the box of files in the viewer, isolated
	// from the chat; closed is told when it closes.
	openBoxFiles func(media *boxMedia, chat int64, current model.Message, items []model.Message, closed func()) *mediaViewer
	// openArticle shows the whole of rich message m, at its anchor
	// fragment unless it is empty; nil when it cannot.
	openArticle func(m model.Message, fragment string)
	// openChat opens a chat, at a message unless it is 0.
	openChat  func(model.Chat, model.MessageID)
	openAudio func(model.Message)
	openMusic func()
	// openPlaylist opens the playlist of user's profile, where a song of
	// it that plays is: the bar's click on one.
	openPlaylist func(user int64)
	// songHandle, when set, draws at the end of a song's bubble what the
	// page has there, as the account's playlist the handle that drags it;
	// lifted is the message a drag holds, whose bubble is of the color of
	// what is taken.
	songHandle   func(layout.Context, model.Message) layout.Dimensions
	lifted       model.MessageKey
	tgLinks      tgLinks
	folderInvite folderInviteDialog
	openFolder   func(int64)
	// openComments shows the comments to a channel post; nil hides the
	// comments bar. thread is set for the page that shows comments.
	openComments func(model.Message)
	thread       bool
	// openSender opens the chat with the sender of a group message, whose
	// avatar was clicked; nil leaves the avatars without a click.
	// openReturning opens a chat with a way back to this one, as a
	// channel's discussion; nil opens it by openChat.
	openSender    func(model.Message)
	openReturning func(model.Chat)
	// bot is what the page shows of bots: reply keyboards and the Start
	// button. openWebApp opens the Mini App of a bot's button; nil leaves
	// those buttons off.
	bot        botPage
	openWebApp func(gtx layout.Context, p *chatPage, req model.WebViewRequest, button string)
	// openSite opens a page of a site this client opens in the browser its
	// Mini Apps run in instead of the user's own; nil or false opens it
	// externally. openNewsSite opens a page of a site beside the news feed
	// instead, in the feed's own panel, when the feed is what is shown;
	// nil or false opens it externally. trustSite does the same and trusts
	// the site from then on, as the dialog's checkbox asked. siteBrowser
	// says whether there is a browser to open a site in at all, and gates
	// the checkbox.
	openNewsSite func(target string) bool
	openSite     func(target string) bool
	trustSite    func(target string) bool
	siteBrowser  func() bool
	// linkSite is the dialog's checkbox: open this site in the Mini Apps
	// browser from now on.
	linkSite *checkbox.Checkboxes[string]
	// topic is set when the thread shown is a topic of a forum, whose
	// messages are read like a chat's.
	topic bool
	// Topics inherit the forum wallpaper and any local theme override.
	topicForum int64
	// threadRoot is the root of the thread shown, which replies to it do
	// not quote.
	threadRoot model.MessageID
	// classic reports whether the composer is a bar below the history
	// rather than a capsule floating over it; nil means floating.
	classic func() bool
	// overlays says how the menus and toasts are drawn; nil draws them
	// opaque. bd is the recording of the history behind the overlays in the
	// frame drawn last, nil when nothing blurs it.
	overlays func() overlayPrefs
	bd       *blurBackdrop
	// blur reports whether to blur the history behind the floating
	// composer; nil means not to.
	blur func() bool
	// frozen replaces the composer when the account is frozen.
	frozen *frozenView
	// loader shows that history is loading.
	loader loadingIndicator
	// chats are the account's chats, which messages can be forwarded to.
	chats func() []model.Chat
	// title is the open chat's, for the initials of its avatar.
	title string
	// leavings are the messages erased while in view, on their way out of
	// it, and moves the rows around them on their way into their places;
	// leavingOut is set while the leavings are laid out, and deleteEffect
	// tells how a message leaves (history_leave.go).
	leavings []*leaving
	moves    *rowMoves
	// moving is what the row being laid out has out of its place.
	moving       rowParts
	leavingOut   bool
	deleteEffect func() preferences.DeleteEffect
	// snapshotting is set while the rows of a snapshot are laid out; shot
	// is the dialog that makes one.
	snapshotting           bool
	snapshotRevealSpoilers bool
	shot                   shotDialog
	// deleted is told the messages the page deleted, for a list of them
	// that is not the history, as a chat's shared files.
	// It returns what brings them back, once their deletion is undone.
	deleted func([]model.MessageID) (restore func())
	// undo offers to undo what the page does, nil where it is done for good;
	// restricted, to take back what was given to people of a chat.
	undo       *undoBar
	restricted func(chat int64, given []restrictionGiven, restored func())
	// toastLift is how far the page's toasts are from its bottom, over the
	// message field.
	toastLift int
	// stickerVideo saves a Lottie sticker as a video.
	stickerVideo stickerVideoDialog
	// albumSave asks what of an album to save.
	albumSave albumSaveDialog
	// gifFallback asks where to play a GIF the sandbox cannot.
	gifFallback gifFallback
	// player and setPlayer read and save the external player the user
	// chose; playerChoice asks for it.
	player      func() player.Kind
	setPlayer   func(player.Kind)
	playerPaths func() map[player.Kind]string
	// audioExternal reports whether voice messages and music open in the
	// external player, as chosen in the settings, rather than in the
	// client.
	audioExternal func() bool
	// videoEngine is where a video plays (videoEngineOf), and openVideo
	// shows one in the viewer and plays it there from a time, below 0 from
	// the start; nil for the external player.
	videoEngine func(model.Message) string
	openVideo   func(model.Message, time.Duration)

	playerChoice playerChoice
}

// classicComposer reports whether the composer is a bar below the history.
func (p *chatPage) classicComposer() bool {
	return p.composer != nil && p.classic != nil && p.classic()
}

// overlayPrefs is how the page's overlays are drawn.
func (p *chatPage) overlayPrefs() overlayPrefs {
	if p.overlays == nil {
		return overlayPrefs{opacity: float32(composerBlurOpacity)}
	}
	return p.overlays()
}

// menuBackdrop is what the page's menus blur, nil for opaque ones.
func (p *chatPage) menuBackdrop() *blurBackdrop {
	if p.overlayPrefs().menus {
		return p.bd
	}
	return nil
}

// toastBackdrop is what the page's toast blurs, nil for an opaque one.
func (p *chatPage) toastBackdrop() *blurBackdrop {
	if p.overlayPrefs().toasts {
		return p.bd
	}
	return nil
}

// blurComposer reports whether the history behind the composer is blurred.
func (p *chatPage) blurComposer() bool {
	return p.composer != nil && !p.classicComposer() && p.blur != nil && p.blur()
}

func newChatPage(source model.ConversationStore, changed func()) *chatPage {
	p := &chatPage{composer: newMessageComposer(source, changed), source: source, media: chatmedia.New(source, changed), invalidate: changed, audio: newAudioPlayer(), linkSite: checkbox.NewCheckboxes([]string{"site"}, nil, nil)}
	p.forwarding.invalidate = changed
	p.forwarding.presence, _ = source.(model.PresenceSource)
	p.forwarding.usernames, _ = source.(model.UsernameSource)
	p.stories, _ = source.(model.PeerStoryRing)
	p.setTouch(p.composer.touch)
	return p
}

// headStories are the stories of chat c's peer now, whose ring its header's
// avatar is drawn in, as Telegram Desktop's top bar draws them; ok false for
// none, and for Saved Messages, whose avatar is not the account's.
func (p *chatPage) headStories(c model.Chat) (model.StoryPeer, bool) {
	if p == nil || p.stories == nil || c.Kind == model.KindSaved || c.Kind == model.KindCommunity {
		return model.StoryPeer{}, false
	}
	return p.stories.PeerStoryRing(c.ID)
}

// dropStickerLoops drops, at the end of the frame, the decoded loops of the
// stickers a closed view showed, keeping their first frames for when it is
// shown again, and gives the memory back to the system a while later.
func (p *chatPage) dropStickerLoops() {
	p.media.DropLoops(func(freed int64) {
		if freed >= 1<<20 && p.releaseMemory != nil {
			p.releaseMemory()
		}
	})
}

// stickerViewShown cancels the release of the memory a sticker view
// dropped when it closed: shown again, it decodes its loops again.
func (p *chatPage) stickerViewShown() {
	if p.keepMemory != nil {
		p.keepMemory()
	}
}

// forgetDialogStickers drops the first frames of the sets shown in the
// dialog, once the chat is left: they are not likely to be shown again. The
// composer's picker is the same in every chat, and what it shows stays.
func (p *chatPage) forgetDialogStickers() {
	p.stickers.remember(p)
	var ids []string
	for id := range p.dialogStickers {
		if p.composer == nil || !p.composer.pickerShows(id) {
			ids = append(ids, id)
		}
	}
	p.media.Forget(ids)
	p.dialogStickers = nil
}

// forget drops the open chat without saving where it was, so that the
// next Layout opens it again from where the store says: see
// model.MessageRevealer.
func (p *chatPage) forget() {
	p.forgot, p.chat = p.chat, 0
}

func (p *chatPage) Close() {
	p.secretSpeech.close()
	p.folderInvite.stop()
	if w, ok := p.source.(model.ChatWatcher); ok {
		w.WatchChat(p, 0)
	}
	p.stickers.stop()
	p.emojiPacks.stop()
	p.closeMenu()
	if p.composer != nil {
		p.composer.wallet.close()
		p.composer.cancelRecording()
		p.composer.cancel()
		for path := range p.composer.recorded {
			p.composer.removeRecording(path)
		}
		p.composer.forgetPasted(nil)
	}
	p.save(true)
	if p.welcome.page != nil {
		p.welcome.close()
		p.welcome.page.Close()
	}
	if p.scheduled.page != nil {
		p.scheduled.close()
		p.scheduled.page.Close()
	}
	if p.journal.page != nil {
		p.journal.close()
		p.journal.page.Close()
	}
	if p.pinnedList.page != nil {
		p.pinnedList.close()
		p.pinnedList.page.Close()
	}
	if p.edits.page != nil {
		p.edits.source.clear()
		p.edits.page.Close()
	}
	p.forwarding.preview.close()
	if !p.sharedAudio {
		p.audio.stop()
	}
	p.chatTr.stopDetecting()
	p.media.Close()
	if p.files != nil && !p.files.shared {
		p.files.Close()
	}
}

// photos returns the photos of the loaded history, album members included.
func (p *chatPage) viewerItems() []model.Message {
	var out []model.Message
	for _, m := range p.messages {
		if len(m.Attachments) > 1 {
			out = append(out, m.Attachments...)
		} else {
			out = append(out, m)
		}
	}
	return out
}

// abandon forgets the chat whose layout panicked, with what is open over
// it: laid out again, the chat opens anew, as another one would.
func (p *chatPage) abandon() {
	p.chat, p.forgot = 0, 0
}

func (p *chatPage) save(force bool) {
	// Before it is restored the list is at its end, not where the chat
	// opens: saved, that would take the place of the anchor on its way.
	if len(p.messages) == 0 || p.chat == 0 || !p.restored {
		return
	}
	pos := p.list.Position
	first := pos.First - len(p.above)
	var anchor model.MessageID
	switch {
	case first < 0:
		// In the skeletons of rows let go of, or of the reserve: at the
		// message of the row, which the store keeps its window around and
		// opens the chat at.
		anchor = p.above[pos.First].id
	case first < len(p.messages):
		// The viewport belongs to the supergroup. Anchor it at the
		// boundary when the visible rows start in the basic group.
		if p.messages[first].MigratedID != 0 {
			for first < len(p.messages) && p.messages[first].MigratedID != 0 {
				first++
			}
			if first == len(p.messages) {
				return
			}
			pos.First, pos.Offset = first+len(p.above), 0
		}
		if p.messages[first].Local() {
			return
		}
		anchor = p.messages[first].Key.MessageID
	case first-len(p.messages) < len(p.below):
		anchor = p.below[first-len(p.messages)].id
	default:
		return
	}
	v := model.Viewport{ChatID: p.chat, AnchorMessageID: anchor, AnchorOffsetPx: pos.Offset, AtEnd: !pos.BeforeEnd, Environment: p.env, UpdatedAt: time.Now()}
	if p.heights != nil {
		v.AbsoluteOffsetPx = p.heights.Prefix(pos.First) + int64(pos.Offset)
	}
	if !force && time.Since(p.saved) < 500*time.Millisecond {
		return
	}
	if !force && v.AnchorMessageID == p.view.AnchorMessageID && v.AnchorOffsetPx == p.view.AnchorOffsetPx && v.AtEnd == p.view.AtEnd && v.Environment == p.view.Environment && len(p.dirty) == 0 {
		return
	}
	var ls []model.MessageLayout
	for _, l := range p.dirty {
		ls = append(ls, l)
	}
	p.source.SaveView(v, ls)
	p.logProfiles()
	if p.trace != nil {
		p.trace.Recorder.Event(p.trace.Window, "history.save-view", fmt.Sprintf("anchor:%d offset:%d end:%t", v.AnchorMessageID, v.AnchorOffsetPx, v.AtEnd), 0, len(ls))
	}
	clear(p.dirty)
	p.view = v
	p.saved = time.Now()
}

// Layout draws the bar of what plays, if anything does, the chat's pinned
// bar, if it has pinned messages, and its history under them.
func (p *chatPage) Layout(gtx layout.Context, c model.Chat, l localization.Catalog, animate bool) layout.Dimensions {
	p.animated = animate
	if p.composer != nil {
		p.scheduled.sync(p, c.ID, l)
		defer p.composer.control.local.draw(gtx)
		free := gtx.Focused(nil) || gtx.Focused(&p.keyboard) && !p.holdsKeyboard()
		p.composer.takeKeyboard(gtx, c.ID, free)
	}
	p.sourceEvents(l)
	p.htmlEvents(l)
	playing := p.audioBarSize(gtx)
	pinned := p.pinnedHeight(gtx, c.ID)
	translate := p.translationBarHeight(gtx)
	bar := playing + pinned + translate
	p.barsHeight = bar
	if bar == 0 {
		dims := p.layoutHistory(gtx, c, l, animate)
		p.layoutTranslationOverlays(gtx, 0, l)
		return dims
	}
	size := gtx.Constraints.Max
	body := gtx
	body.Constraints = layout.Exact(image.Pt(size.X, max(size.Y-bar, 0)))
	offset(body, image.Pt(0, bar), func(gtx layout.Context) layout.Dimensions {
		return p.layoutHistory(gtx, c, l, animate)
	})
	// What plays is told over the pinned message, as in Telegram Desktop.
	offset(gtx, image.Pt(0, playing), func(gtx layout.Context) layout.Dimensions {
		p.layoutPinned(gtx, c.ID, l)
		return layout.Dimensions{}
	})
	if translate > 0 {
		offset(gtx, image.Pt(0, playing+pinned), func(gtx layout.Context) layout.Dimensions {
			p.layoutTranslationBar(gtx, l)
			return layout.Dimensions{}
		})
	}
	if playing > 0 {
		p.layoutAudioBar(gtx, l, false)
	}
	p.layoutTranslationOverlays(gtx, playing+pinned, l)
	p.layoutPinnedMenu(gtx, playing, l)
	return layout.Dimensions{Size: size}
}

func (p *chatPage) layoutHistory(gtx layout.Context, c model.Chat, l localization.Catalog, animate bool) layout.Dimensions {
	p.animate = animate
	if plain := p.canPlain && lookOf(gtx).Plain; plain != p.plain {
		p.plain = plain
		p.plainReset()
	}
	if p.composer != nil {
		defer p.composer.control.tips.begin(gtx).Pop()
	}
	p.entityMenu.watch(gtx)
	if id := p.jumpPending; id != 0 {
		p.jumpPending = 0
		p.jumpTo(id)
	}
	if id := p.anchorJump; id != 0 {
		p.anchorJump = 0
		p.scrollToAnchor(gtx, id)
	}
	p.updateDelete(c.ID, l)
	p.updateMembership(c.ID, l)
	p.trace = diagnostics.From(gtx.Values)
	if p.trace != nil {
		p.trace.History = diagnostics.History{Window: p.trace.Window, Chat: c.ID}
		end := p.trace.Begin("history.total")
		defer func() {
			end()
			h := p.trace.History
			h.Messages = len(p.messages)
			h.Visible = p.list.Position.Count
			h.First = p.list.Position.First
			h.Offset = p.list.Position.Offset
			h.RowsCached = len(p.rows)
			h.MeasurementsCached = len(p.measures)
			h.Dirty = len(p.dirty)
			h.Revision = p.revision
			if p.heights != nil {
				h.TotalHeight = p.heights.Total()
			}
			h.Above, h.Below, h.Reserve = len(p.above), len(p.below), len(p.reserve.rows)
			h.ReserveTaken, h.ReserveStopped = p.reserve.taken, p.reserve.stopped
			h.OffScreen, h.Leaps = p.measurer.laidOut, p.leaps
			h.Unsaved, h.Shapes, h.ShapesWanted = len(p.unsaved), len(p.shapes), len(p.shapesWanted)
			p.trace.Recorder.History(h)
			p.trace = nil
		}()
	}
	if p.chat != c.ID {
		// The same chat forgotten is loaded again where a jump asked
		// (forget): what is open over it stays, as the search that
		// jumped to a message not loaded, which closed.
		reload := p.chat == 0 && p.forgot == c.ID
		p.forgot, p.jumping = 0, reload
		if !reload {
			p.folderInvite.stop()
			p.forgetDialogStickers()
			p.stickers.stop()
			p.emojiPacks.stop()
			p.reacted.stop()
			p.pollVotes.stop()
			p.gift = nil
			p.pollStop.modal.Hide()
			p.pinning.modal.Hide()
			p.privateReport.modal.Hide()
			p.closeEdits()
			p.shot.stop()
			p.stickerVideo.close()
			p.albumSave = albumSaveDialog{}
			p.gifFallback.modal.Hide()
			p.translation.stop()
			p.closeChatSearch()
			p.chatMenu.open = false
			p.clearSelection()
		}
		p.closeMenu()
		p.save(true)
		p.activeText = nil
		p.chat = c.ID
		if o, ok := p.source.(model.UnreadOpener); ok {
			o.OpenUnread(c.ID)
		}
		p.revision = 0
		p.previous = previousGroup{}
		p.list = scroll.List{List: layout.List{Axis: layout.Vertical, ScrollToEnd: true}, OneStop: true}
		p.pace = scrollPace{}
		p.messages = nil
		p.rows = map[model.MessageID]*messageRow{}
		p.polls = nil
		p.measures = nil
		p.profiled = nil
		p.reserve, p.below, p.above, p.room, p.unsaved, p.shapes, p.seenSkeletons = reserve{}, nil, nil, nil, nil, nil, nil
		p.shapesWanted, p.shapesDone, p.shapesAsking, p.leaps = nil, nil, false, 0
		p.resetMeasurer()
		p.dirty = map[model.MessageID]model.MessageLayout{}
		p.restored = false
		p.jump = jumpNone
		p.startAsked = false
		if g := p.glide; g != nil && !g.start.IsZero() {
			// On its way over the history before, not to where this one
			// opens.
			p.glide = nil
		}
		p.flights = nil
		p.leavings, p.moves = nil, nil
		p.link = ""
		p.linkModal.Hide()
	}
	p.keyboardEvents(gtx, l)
	p.kind, p.title, p.direct, p.readOutbox = c.Kind, c.Title, c.DirectMessages, c.ReadOutbox
	p.updateStatusSet()
	p.menuUpdate(gtx, l)
	p.updateForward(l)
	p.source.OpenChat(c.ID)
	if w, ok := p.source.(model.ChatWatcher); ok {
		w.WatchChat(p, c.ID)
	}
	p.updateTranslation(gtx, l)
	snapshotEnd := p.trace.Begin("history.snapshot+albums")
	if p.filterShown != p.filter {
		// Other filters: the history is read and filtered again.
		p.filterShown = p.filter
		p.revision = 0
	}
	if c := p.composer; c != nil && p.fileEditSeq != c.fileEditSeq {
		// A file on its way to a message came or went: it is shown again.
		p.fileEditSeq = c.fileEditSeq
		p.revision = 0
	}
	history, fresh := p.historySnapshot()
	p.threadRoot = history.ThreadRoot
	if (p.thread || p.pins != nil) && fresh && p.restored && len(history.Messages) == 0 && history.LoadingOlder {
		// The thread is read anew, as after updates missed: it opens at its
		// end, not where the messages let go of were scrolled to.
		p.restored = false
		p.list = scroll.List{List: layout.List{Axis: layout.Vertical, ScrollToEnd: true}, OneStop: true}
	}
	known := p.newest
	if fresh {
		p.newest = 0
		for _, m := range history.Messages {
			if !m.Local() {
				p.newest = max(p.newest, m.Key.MessageID)
			}
		}
		messages := history.Messages
		if p.hideDiscussionRoot && history.ThreadRoot != 0 {
			for _, m := range messages {
				if m.Key.MessageID == history.ThreadRoot {
					group := m.GroupedID
					messages = slices.DeleteFunc(slices.Clone(messages), func(item model.Message) bool {
						return item.Key.MessageID == history.ThreadRoot || group != 0 && item.GroupedID == group
					})
					break
				}
			}
		}
		if p.composer != nil {
			messages = p.composer.fileEditsShown(c.ID, messages)
		}
		messages = p.translationOverlay(messages)
		history.Messages = p.filterMessages(model.GroupAlbums(messages), c.ID)
		p.revision = history.Revision
		if p.secret == nil && p.restored && !p.newerBelow && !history.HasNewer {
			p.announceNew(history.Messages, known, l)
		}
	} else {
		history.Messages = p.messages
	}
	snapshotEnd()
	if p.trace != nil {
		p.trace.History.SnapshotFresh = fresh
	}
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	// The history is recorded to be drawn again, blurred, behind whatever
	// overlay blurs it: the composer, a menu, the toast.
	overlays := p.overlayPrefs()
	recording := p.blurComposer() || overlays.menus || overlays.toasts
	p.bd = nil
	var record op.MacroOp
	if recording {
		record = op.Record(gtx.Ops)
	}
	// The wallpaper is the page's, as Telegram Desktop's is the window's: the
	// bars over the history cover its top, and it neither moves nor changes
	// its scale when a chat has other ones, or they come and go.
	page := image.Pt(size.X, size.Y+p.barsHeight)
	if p.appearance != nil {
		p.appearance.SetPage(page)
		chat := c.ID
		if p.topic && p.topicForum != 0 {
			chat = p.topicForum
		}
		if p.pins != nil {
			chat = p.pins.paper
		}
		p.appearance.Update(chat, token.IsDarkColorSet(sc.Surface))
	}
	// Past rowsWidth rows are laid out as in it: a wider history keeps the
	// heights, and finds those kept at another such width.
	env := model.RenderEnvironment{WidthPx: layoutWidth(gtx.Metric, size.X, p.plain), ScaleMilli: int(gtx.Metric.PxPerDp * 1000), TextScaleMilli: int(gtx.Metric.PxPerSp * 1000), Locale: string(l.Language()), FontRevision: fonts.Revision(), LookRevision: p.lookRevision(gtx), RendererRevision: rendererRevision(gtx)}
	if p.trace != nil {
		p.trace.History.Environment = fmt.Sprintf("width:%d dp:%d sp:%d locale:%s font:%d look:%x renderer:%d", env.WidthPx, env.ScaleMilli, env.TextScaleMilli, env.Locale, env.FontRevision, env.LookRevision, env.RendererRevision)
	}
	// A reserve worked out builds the history again, with its rows below.
	grown := p.reserveGrown
	p.reserveGrown = false
	p.takeShapes()
	changed := p.takeReserve() || grown || env != p.env || len(history.Messages) != len(p.messages)
	if !changed && fresh {
		for i, m := range history.Messages {
			if m.Key != p.messages[i].Key || m.ContentRevision != p.messages[i].ContentRevision {
				changed = true
				break
			}
		}
	}
	if changed {
		if p.trace != nil {
			p.trace.History.Reason = historyInvalidationReason(p.env, env, len(p.messages), len(history.Messages))
		}
		// A message the composer sent, at the end of a history that shows its
		// end, flies to its place.
		var prev []model.Message
		// Sending a recording also jumps a scrolled history to its end.
		if p.restored && (!p.list.Position.BeforeEnd || p.composer != nil && p.composer.control.departure.chat == c.ID) {
			prev = p.messages
		}
		p.olderAbove, p.newerNow = history.HasOlder, history.HasNewer
		// The messages erased while in view leave it, and the rows around
		// them move into their places.
		gone, olds, anchor := p.leavers(gtx, history.Messages, env)
		p.rebuild(history.Messages, env)
		p.startFlights(gtx, prev, animate)
		p.startLeaving(gtx, gone, olds, anchor, l)
	}
	p.askShapes()
	p.newerBelow = history.HasNewer
	if len(p.messages) > 0 || history.Err != nil || !history.LoadingOlder && !history.LoadingNewer {
		p.jumping = false
	}
	p.updateBot(c, history)
	v, anchored := p.source.Viewport(c.ID)
	anchored = anchored && !v.AtEnd
	// An anchor on its way, as when a search opens the chat at a message,
	// is waited for: restoring before it arrives would stay at another one.
	waiting := anchored && history.LoadingOlder && !p.hasMessage(v.AnchorMessageID)
	if !p.restored && len(p.messages) > 0 && !waiting {
		if anchored {
			p.restore(v.AnchorMessageID, v.AnchorOffsetPx)
			p.list.Position.BeforeEnd = true
		} else {
			p.list.Position.BeforeEnd = false
			if p.trace != nil {
				p.trace.History.Restore = "end"
				p.trace.Recorder.Event(p.trace.Window, "history.restore", "end", 0, 0)
			}
		}
		p.restored = true
	}
	p.finishJump(history)
	p.updateTint(gtx, history.LoadingOlder || history.LoadingNewer)
	if p.openEnd == c.ID && len(p.messages) > 0 {
		p.openEnd = 0
		p.scrollToEnd(history)
		if p.glide != nil {
			// It is opened there.
			p.glide.placed = true
		}
	}
	p.askReserve(history)
	if p.startAsked && len(p.messages) > 0 {
		p.startAsked = false
		p.scrollToStart(history)
	}
	if p.composer != nil && p.composer.takeSentJump(c.ID) {
		// A message sent goes to the end of the history, wherever it was
		// scrolled, as in Telegram's clients.
		p.scrollToEnd(history)
	}
	classic := p.classicComposer()
	// The floating composer covers the end of the history, which scrolls
	// out from under it; the classic one takes its height from the history.
	top, bottom, tail := 0, 0, gtx.Dp(80)
	// cover is how much of the history's bottom the composer hides.
	cover := 0
	reply, bar := 0, composerBarHeight(gtx, size)
	if p.composer != nil {
		if !p.frozen.Frozen() {
			// The strip of the message replied to takes room over the
			// composer.
			reply = p.composer.replyHeight(gtx, c.ID, classic) + p.keyboardHeight(gtx, classic, size)
		}
		// The bar's height leaves room for the strip.
		bar = p.composer.barHeight(gtx, p, c.ID, size, classic)
	}
	if p.composer != nil && !classic {
		cover = floatingComposerCover(gtx, size, bar)
		tail += bar - composerBarHeight(gtx, size)
	}
	if classic {
		bottom, tail = bar, gtx.Dp(8)
	}
	if p.composer == nil {
		// Nothing lies over the end, as in the history of edits.
		tail = gtx.Dp(8)
	}
	if reply > 0 {
		if classic {
			bottom += reply
		} else {
			cover += reply
			tail += reply
		}
	}
	// The composer's middle is below the row's: a floating one is over the
	// tail of the history, a classic one under it.
	flightFrom := tail / 2
	if classic {
		flightFrom = tail + bottom/2
	}
	{
		// The history's background ends where the classic composer's bar
		// begins: the bar is a surface of the window, which shows what is
		// behind a translucent window, not the wallpaper. The wallpaper is
		// cut, not drawn smaller, so that a reply strip does not render it
		// again.
		area := clip.Rect{Max: image.Pt(size.X, max(0, size.Y-bottom))}.Push(gtx.Ops)
		if p.plain {
			page := gtx
			if p.appearance != nil {
				page = p.appearance.plainPage(gtx)
			}
			fillRect(gtx, scheme(page).Surface.Color, size)
		} else {
			fillRect(gtx, sc.SurfaceContainerLow, size)
		}
		if p.appearance != nil && !p.plain {
			paper := gtx
			paper.Constraints = layout.Exact(page)
			offset(paper, image.Pt(0, -p.barsHeight), func(gtx layout.Context) layout.Dimensions {
				p.appearance.Background(gtx)
				return layout.Dimensions{Size: page}
			})
		}
		area.Pop()
	}
	body := gtx
	body.Constraints = layout.Exact(image.Pt(size.X, max(0, size.Y-top-bottom)))
	if p.appearance != nil {
		// Dates and service messages lie on the wallpaper, or the page.
		if p.plain {
			body = p.appearance.plainPage(body)
		} else {
			body = p.appearance.historyContext(body)
		}
	}
	var commentsNotice op.CallOp
	noticeHeight := 0
	under := p.editsNotice(history, l)
	if len(p.below) == 0 && p.emptyComments(history) {
		under = l.T("comments.empty")
	}
	if under != "" {
		record := op.Record(gtx.Ops)
		notice := body
		notice.Constraints.Min.Y = 0
		noticeHeight = layout.Inset{Top: 4, Bottom: 4, Left: rowInsetLeft, Right: rowInsetRight}.Layout(notice, func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return servicePlate(gtx, under, nil)
			})
		}).Size.Y
		commentsNotice = record.Stop()
	}
	p.tail = tail + noticeHeight
	offset(body, image.Pt(0, top), func(gtx layout.Context) layout.Dimensions {
		if len(p.messages) == 0 && len(p.leavings) > 0 {
			// The last message goes before the history tells it is empty.
			p.list.Position, p.moves = layout.Position{}, nil
			p.layoutLeaving(gtx, l)
			if len(p.leavings) > 0 {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			}
		}
		if len(p.messages) == 0 {
			if p.secret != nil && len(p.leavings) > 0 {
				// Let the last bubbles leave before showing the key button.
				p.moves = nil
				p.layoutLeaving(gtx, l)
				if len(p.leavings) > 0 {
					return layout.Dimensions{Size: gtx.Constraints.Max}
				}
			}
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				if p.jumping {
					// The ring over the buttons tells the load.
					return layout.Dimensions{}
				}
				if history.LoadingOlder {
					if p.overChat != nil && !p.loadRing(gtx, true) {
						// Most reads take a few frames: a ring for each blinked.
						if p.overlayTold != "" {
							return pill(gtx, l.T(p.overlayTold))
						}
						return layout.Dimensions{}
					}
					return p.loader.sized(gtx, l, 32)
				}
				if p.hideDiscussionRoot && p.emptyComments(history) {
					return servicePlate(gtx, l.T("comments.empty"), nil)
				}
				if p.templates != nil && history.Err == nil {
					return welcomeEmpty(gtx, l)
				}
				if p.overChat != nil {
					p.overlayTold = p.overlayEmpty
					if history.Err != nil {
						p.overlayTold = p.overlayFailed
					}
					return pill(gtx, l.T(p.overlayTold))
				}
				if p.secret != nil {
					return textIconButton(gtx, &p.secret.compare, l.T("secret_chat.key"), sc.Primary.Color, iconSecretKey)
				}
				return pill(gtx, l.T("history.empty"))
			})
		}
		p.overlayTold = ""
		p.selectionEvents(gtx)
		p.viewHeight = gtx.Constraints.Max.Y
		defer p.boundViewer(gtx, animate)()
		defer func() { p.rowTopKnown = false }()
		above := len(p.above)
		rows := above + len(p.messages) + len(p.below)
		p.holdMedia()
		// While messages come at its end, the list is as much higher as it is
		// under its place, and cut at the view: the rows that go out at the
		// top are there to go.
		lift := p.historyLift(gtx, l)
		view := gtx.Constraints.Max
		lgtx := gtx
		lgtx.Constraints = layout.Exact(view.Add(image.Pt(0, lift)))
		area := clip.Rect{Max: view}.Push(gtx.Ops)
		p.startGlide(gtx, history, cover, l)
		p.list.Layout(lgtx, rows, func(gtx layout.Context, row int) layout.Dimensions {
			i := row - above
			if i < 0 || i >= len(p.messages) {
				// Above and below what is loaded, the rows let go of and
				// those of the reserve: their room, a skeleton in it, until
				// their page comes.
				p.rowContext(gtx)
				s := p.resolveShape(gtx, p.skeletonAt(row))
				p.seenSkeleton(s)
				dims := p.skeleton(gtx, s)
				if row == rows-1 {
					dims.Size.Y += p.tail
				}
				p.heights.Set(row, dims.Size.Y)
				return dims
			}
			msg := p.messages[i]
			date := p.dayStart[i]
			p.rowContext(gtx)
			switch pos := p.list.Position; {
			case p.heights == nil:
			case !pos.BeforeEnd:
				// At its end, the history ends at the bottom of the view.
				p.rowTop = int(p.heights.Prefix(row)) - max(0, int(p.heights.Total())-p.viewHeight) + lift
				p.rowTopKnown = true
			case pos.First < rows:
				p.rowTop = int(p.heights.Prefix(row)-p.heights.Prefix(pos.First)) - pos.Offset
				p.rowTopKnown = true
			}
			if p.trace != nil {
				p.trace.History.RowsLaidOut++
			}
			rowEnd := p.trace.Begin("history.rows")
			end := 0
			if row == rows-1 {
				end = p.tail
			}
			// On its way to its place, after a message among the rows left.
			shift := p.moveShift(gtx, msg.Key.MessageID)
			var moved op.TransformStack
			if shift != 0 {
				moved = op.Offset(image.Pt(0, shift)).Push(gtx.Ops)
			}
			p.moving = p.moveParts(gtx, msg.Key.MessageID)
			dims := p.flyingRow(gtx, i, p.viewHeight-tail+flightFrom, end, lift, func(gtx layout.Context) layout.Dimensions {
				return p.row(gtx, msg, date, p.joins[i], l, animate)
			})
			p.moving = rowParts{}
			if shift != 0 {
				moved.Pop()
			}
			// Keep only the message's own height in the layout cache. The
			// notice and composer room belong to the list's tail.
			height := dims.Size.Y
			if row == rows-1 {
				if noticeHeight > 0 {
					at := op.Offset(image.Pt(0, height)).Push(gtx.Ops)
					commentsNotice.Add(gtx.Ops)
					at.Pop()
				}
				dims.Size.Y += p.tail
			}
			rowEnd()
			p.heights.Set(row, dims.Size.Y)
			p.laidOutOnScreen(msg.Key.MessageID, height)
			p.skeletonReplaced(msg, height)
			p.keepMeasure(msg, height, env, !p.edgeRow(i))
			return dims
		})
		area.Pop()
		p.endGlide()
		p.releaseMedia(gtx, gtx.Now)
		p.layoutLeaving(gtx, l)
		p.measureOffScreen(gtx, l)
		p.stickyAvatars(gtx, cover)
		p.stickyDate(gtx, l)
		p.selectionAreas(gtx)
		p.menuArea(gtx, top)
		return layout.Dimensions{Size: view}
	})
	p.layoutFloatingRound(body, cover, l, animate)
	var composerBackdrop *blurBackdrop
	if recording {
		call := record.Stop()
		call.Add(gtx.Ops)
		p.bd = newBackdrop(call, overlays.opacity)
		if p.blurComposer() {
			composerBackdrop = p.bd
		}
	}
	end := size.Y
	if p.composer != nil {
		p.layoutComposer(gtx, c.ID, l, animate, composerBackdrop, top)
		end = p.composer.top
		if classic && p.newsDiscussion {
			newsPanelEdge(gtx, image.Rect(0, end, size.X, size.Y), true)
		}
	}
	p.updateMarks(gtx, l)
	p.jumpButtons(gtx, size, end, max(0, size.Y-top-bottom), history, l)
	// Taken under the lock and told after it: a panic while it is held
	// would hang every frame after.
	p.errorMu.Lock()
	mediaErr, notice := p.mediaError, p.notice
	p.mediaError, p.notice = nil, ""
	p.errorMu.Unlock()
	if mediaErr != nil {
		p.toast.Show(openErrorText(mediaErr, l))
	}
	if notice != "" {
		p.toast.Show(notice)
	}
	p.tellHistoryError(history.Err, l)
	p.botUpdate(l)
	p.toast.bd = p.toastBackdrop()
	p.toast.Layout(gtx, image.Rect(0, top, size.X, end))
	p.toastLift = size.Y - end
	// Audio of a format no decoder here takes goes to the external player.
	if m, at := p.audio.takeExternal(); m != nil {
		p.playFrom(gtx, *m, at, p.reportMedia, l)
	}
	p.layoutMarkMenu(gtx, l)
	p.menuLayout(gtx, l)
	p.entityMenuLayout(gtx, l)
	// Keep the popup above the jump buttons and reaction counters.
	if p.composer != nil {
		_, right := barSides(gtx, size.X, classic)
		p.composer.sendMenu.layout(gtx, p.menuBackdrop(), image.Pt(right, end-gtx.Dp(4)), l)
	}
	p.logPaging(history)
	// Far in the skeletons, the history leaps there; near the first loaded
	// message, or in the rows let go of above it, it pages.
	leapt := p.leap(history)
	first := p.list.Position.First - len(p.above)
	if !leapt && p.restored && first < 3 && history.HasOlder && !history.LoadingOlder && history.Err == nil {
		p.source.LoadOlder(p.olderChat())
	}
	if !leapt && p.restored && first+p.list.Position.Count >= len(p.messages)-2 && history.HasNewer && !history.LoadingNewer && history.Err == nil {
		p.source.LoadNewer(p.newerChat())
	}
	p.save(false)
	if g, ok := p.source.(model.GhostStore); ok && p.pins == nil && (p.threadRoot == 0 || p.topic) {
		// What the history shows is read, if Ghost allows telling that.
		if id := p.bottomMessage(); id > 0 {
			if !p.list.Position.BeforeEnd && !history.HasNewer {
				// Scrolled to the end: the messages a filter hides after the
				// last one shown are read too.
				id = max(id, p.newest)
			}
			g.MarkRead(c.ID, id, false)
		}
	}
	if len(p.dirty) > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(500 * time.Millisecond)})
		if p.trace != nil {
			p.trace.Recorder.Count(p.trace.Window, "history.invalidate.pending-measurements")
		}
	}
	return layout.Dimensions{Size: size}
}

// boundViewer takes where the view of a list of pictures, the size of gtx, is
// in the window as one of them is clicked, for the viewer to open from what is
// seen of it. It returns what follows the pointer there, called once the list
// is laid out.
func (p *chatPage) boundViewer(gtx layout.Context, animate bool) (track func()) {
	p.viewerBounds = image.Rectangle{}
	if p.tileViewer == nil || !animate || !gtx.Enabled() || !wdk.AnimationAllowed(gtx, wdk.AnimationViewerAttachment) {
		return func() {}
	}
	size := gtx.Constraints.Max
	if at, ok := p.tileViewer.openPointer.origin(gtx, &p.viewerArea, 1); ok {
		p.viewerBounds = image.Rectangle{Min: at, Max: at.Add(size)}
	}
	return func() { trackViewerRelease(gtx, &p.viewerArea, size) }
}

// layoutDialogs draws the page's dialogs over all of it, the header of
// the chat included: see layoutChatPage.
func (p *chatPage) layoutDialogs(gtx layout.Context, l localization.Catalog) {
	if p.link != "" {
		p.linkDialog(gtx, l)
	}
	if p.queue != nil {
		p.queue.dialogs(gtx, l)
	}
	if p.templates != nil {
		p.templates.dialogs(gtx, l)
	}
	p.tgLinkDialog(gtx, l)
	p.layoutFolderInvite(gtx, l)
	p.deleteDialog(gtx, l)
	if p.playerChoice.viewer == nil {
		p.playerDialog(gtx, l)
	}
	p.forwardDialog(gtx, l)
	p.emojiPacks.layout(gtx, p, l)
	p.stickers.layout(gtx, p, l)
	p.reacted.layout(gtx, p, l)
	p.pollVotes.layout(gtx, p, l)
	p.updateGiftConvert(l)
	if d := p.gift; d != nil && (d.update(gtx, p) || !d.layout(gtx, p, l, p.animated)) && p.gift == d {
		p.gift = nil
	}
	p.pollStop.layout(gtx, p, l)
	p.pinning.layout(gtx, p, l)
	p.privateReport.layout(gtx, p, l)
	p.shot.layout(gtx, p, l)
	p.stickerVideo.layout(gtx, p, l)
	p.albumSave.layout(gtx, p, l)
	p.gifFallbackDialog(gtx, l)
	p.translation.layout(gtx, p, l)
	if p.composer != nil {
		p.composer.layoutConfirm(gtx, p, l)
		p.composer.layoutLinkDialog(gtx, l)
		p.composer.layoutFilesBox(gtx, p, l)
		p.composer.consent.layout(gtx, p.composer, l)
		if d := &p.composer.sendMenu.dialog; d.modal.Shown() {
			d.layout(gtx, l)
		}
	}
}

// hasMessage reports whether the history shows the message.
func (p *chatPage) hasMessage(id model.MessageID) bool {
	for _, m := range p.messages {
		if m.Key.MessageID == id {
			return true
		}
	}
	return false
}

func (p *chatPage) restore(id model.MessageID, offset int) {
	var start time.Time
	scanned := 0
	if p.trace != nil {
		start = time.Now()
		defer func() {
			p.trace.History.Restore = "linear-id-anchor"
			p.trace.History.RestoreScanned += scanned
			p.trace.History.RestoreTime += time.Since(start)
			p.trace.Recorder.Event(p.trace.Window, "history.restore", fmt.Sprintf("chat:%d anchor:%d offset:%d linear scan", p.chat, id, offset), time.Since(start), scanned)
		}()
	}
	above := len(p.above)
	index := 0
	for k, s := range p.above {
		// A row let go of above what is loaded.
		if s.id <= id {
			index = k
		}
	}
	for i, m := range p.messages {
		scanned++
		if m.Key.MessageID == id {
			index = above + i
			break
		}
		// A message on its way, at the end with an id below every other,
		// is the anchor only as itself: by its id it would come before
		// every message the anchor follows.
		if m.Local() {
			continue
		}
		if m.Key.MessageID <= id {
			index = above + i
		}
	}
	if _, last, ok := serverSpan(p.messages); ok && id > last {
		// A row of the reserve below what is loaded.
		for k, s := range p.below {
			if s.id <= id {
				index = above + len(p.messages) + k
			}
		}
	}
	p.list.Position.First = index
	p.list.Position.Offset = max(offset, 0)
}
func (p *chatPage) rebuild(messages []model.Message, env model.RenderEnvironment) {
	// Rows of other messages, or of another environment, to lay out.
	p.measurer.loadedDone = false
	if p.trace != nil {
		start := time.Now()
		p.trace.History.Rebuilt = true
		defer func() {
			p.trace.History.RebuildTime = time.Since(start)
			p.trace.Recorder.Event(p.trace.Window, "history.rebuild", p.trace.History.Reason, time.Since(start), len(messages))
		}()
	}
	var anchor model.MessageID
	off := p.list.Position.Offset
	// A list at its end follows it, as a message that comes is shown, only
	// when that end was the chat's. At the end of what is loaded, with
	// newer messages after it, the page of them that comes goes below
	// where the list is: followed, it took the list to its new end, where
	// the next page was asked for, and so on to the chat's end, a dragged
	// scrollbar's thumb scrolling on after it was let go.
	end := !p.list.Position.BeforeEnd && !p.newerBelow
	if first := p.list.Position.First - len(p.above); first < 0 {
		// In the rows let go of above what is loaded.
		anchor = p.above[first+len(p.above)].id
	} else if first < len(p.messages) {
		anchor = p.messages[first].Key.MessageID
	} else if first-len(p.messages) < len(p.below) {
		// In the reserve below what is loaded: at its row, wherever the
		// pages that come put it.
		anchor = p.below[first-len(p.messages)].id
	}
	p.keepRoom(messages, env)
	if env != p.env {
		// Bubbles of another width.
		p.shapes = nil
	}
	if env != p.env || p.measures == nil {
		p.save(true)
		p.measures = map[model.MessageID]model.MessageLayout{}
		cacheEnd := p.trace.Begin("history.read-layout-cache")
		for _, l := range p.source.Layouts(p.chat, env) {
			p.measures[l.Key.MessageID] = l
		}
		cacheEnd()
		p.loadProfiled(env)
		p.dirty = map[model.MessageID]model.MessageLayout{}
	}
	p.env = env
	p.handOverTyping(messages)
	p.messages = messages
	p.dates = make([]string, len(messages))
	p.dayStart = make([]bool, len(messages))
	p.joins, p.joinsUnsure = p.joinsOf(messages)
	p.nextDay = make([]int, len(messages))
	next := len(messages)
	for i := len(messages) - 1; i >= 0; i-- {
		p.dates[i] = messages[i].Date.Local().Format("02.01.2006")
		p.dayStart[i] = i == 0 || p.templates == nil && !sameDay(messages[i].Date, messages[i-1].Date)
		p.nextDay[i] = next
		if p.dayStart[i] {
			next = i
		}
	}

	hs := make([]int, len(messages))
	alive := map[model.MessageID]bool{}
	if p.textRunes == nil {
		p.textRunes = map[model.MessageID]textRunes{}
	}
	for i, m := range messages {
		alive[m.Key.MessageID] = true
		if r := p.rows[m.Key.MessageID]; r != nil && r.resize.height.initialized {
			if old, ok := p.measures[m.Key.MessageID]; ok && old.Environment == env && (r.revision != m.ContentRevision || r.resize.changing) {
				// Keep the row at its last drawn height until its new content
				// is laid out and starts the transition.
				hs[i] = r.resize.rowHeight
				continue
			}
		}
		if l, ok := p.measures[m.Key.MessageID]; ok && l.ContentRevision == m.ContentRevision {
			hs[i] = l.HeightPx
			if p.trace != nil {
				p.trace.History.LayoutHits++
			}
			continue
		}
		if h, ok := p.reserve.heights[m.Key.MessageID]; ok {
			// As high as its skeleton was: a row of the reserve comes in at
			// the height its profile told.
			hs[i] = h
			continue
		}
		if h, ok := p.room[m.Key.MessageID]; ok {
			// As high as it was when it was let go of.
			hs[i] = h
			continue
		}
		if m.Rich != nil && len(m.Rich.Blocks) > 0 {
			hs[i] = p.articleGuess(m, env)
			continue
		}
		runes, ok := p.textRunes[m.Key.MessageID]
		if !ok || runes.revision != m.ContentRevision {
			runes = textRunes{m.ContentRevision, utf8.RuneCountInString(m.Text)}
			p.textRunes[m.Key.MessageID] = runes
		}
		hs[i] = max(56, int(float32(60+runes.n/55*20)*float32(env.ScaleMilli)/1000))
		if m.Media != nil {
			hs[i] += 240
		}
	}
	for id := range p.rows {
		if !alive[id] {
			delete(p.rows, id)
		}
	}
	for id := range p.polls {
		if !alive[id] {
			delete(p.polls, id)
		}
	}
	for id := range p.textRunes {
		if !alive[id] {
			delete(p.textRunes, id)
		}
	}
	for id := range p.articleHeights {
		if !alive[id] {
			delete(p.articleHeights, id)
		}
	}
	p.pruneSelection(alive)
	p.below = p.reserve.after(messages)
	for _, s := range p.below {
		hs = append(hs, s.height)
	}
	if len(p.above) > 0 {
		rows := make([]int, 0, len(p.above)+len(hs))
		for _, s := range p.above {
			rows = append(rows, s.height)
		}
		hs = append(rows, hs...)
	}
	if n := len(hs); n > 0 {
		// The last row takes the composer's room under it, as the frame
		// before laid it out.
		hs[n-1] += p.tail
	}
	p.heights = model.NewHeightIndex(hs)
	p.list.Measurements = p.heights
	if anchor != 0 && !end {
		p.restore(anchor, off)
	}
	p.list.Position.BeforeEnd = !end
}

// keepMeasure keeps height, how high msg's row is laid out in env, as a
// frame laid it out or the measurer did, for the cache; and its profile,
// when the row took one.
//
// A row not to keep, at an end of what is loaded, is measured for the
// history alone: the cache is not told of it.
func (p *chatPage) keepMeasure(msg model.Message, height int, env model.RenderEnvironment, keep bool) {
	id := msg.Key.MessageID
	if r := p.rows[id]; r != nil && r.resize.changing {
		// Only the settled layout belongs in the persistent cache.
		return
	}
	if r := p.rows[id]; msg.Translated != 0 || r != nil && r.transcript != nil && r.transcript.expanded {
		// A translation and an open transcript are this view's: the cache keeps
		// the height of the message as it opens. The row is measured, and not
		// to be measured again, as one at an end of what is loaded is.
		p.measures[id] = model.MessageLayout{Key: msg.Key, Environment: env, ContentRevision: msg.ContentRevision, HeightPx: height, MeasuredAt: time.Now()}
		delete(p.unsaved, id)
		delete(p.dirty, id)
		return
	}
	if !keep {
		if p.unsaved == nil {
			p.unsaved = map[model.MessageID]bool{}
		}
		p.unsaved[id] = true
		p.measures[id] = model.MessageLayout{Key: msg.Key, Environment: env, ContentRevision: msg.ContentRevision, HeightPx: height, MeasuredAt: time.Now()}
		delete(p.dirty, id)
		return
	}
	if p.unsaved[id] {
		// Laid out again with what lies next to it: kept now.
		delete(p.unsaved, id)
		delete(p.measures, id)
	}
	if old, ok := p.measures[msg.Key.MessageID]; !ok || old.HeightPx != height || old.ContentRevision != msg.ContentRevision {
		if p.trace != nil {
			p.trace.History.MeasurementsChanged++
		}
		if ok && old.ContentRevision == msg.ContentRevision && old.Environment == env {
			// The row changed of itself, as media whose state came: its
			// profile is of the layout it had, and is taken anew.
			p.retakeProfile(msg.Key.MessageID)
		}
		measurement := model.MessageLayout{Key: msg.Key, Environment: env, ContentRevision: msg.ContentRevision, HeightPx: height, MeasuredAt: time.Now()}
		p.measures[msg.Key.MessageID] = measurement
		if !msg.Local() {
			// The cache keeps no layout of a draft a bot streams, or of a
			// message on its way.
			p.dirty[msg.Key.MessageID] = measurement
		}
	}
	if r := p.rows[msg.Key.MessageID]; r != nil && r.capture.on {
		if data := p.takeProfile(r, msg, env.WidthPx, height); data != nil {
			m := p.measures[msg.Key.MessageID]
			m.Profile = data
			p.dirty[msg.Key.MessageID] = m
		}
	}
}

// textRunes is how many runes a message's text has, at a revision.
type textRunes struct {
	revision uint64
	n        int
}

// articleGuess is how high a rich message's row was guessed to be, at a
// revision and in an environment.
type articleGuess struct {
	revision uint64
	env      model.RenderEnvironment
	height   int
}

// articleGuess guesses how high the row of rich message m is in env until
// it is laid out: the bubble's padding and footer, and the article.
func (p *chatPage) articleGuess(m model.Message, env model.RenderEnvironment) int {
	if g, ok := p.articleHeights[m.Key.MessageID]; ok && g.revision == m.ContentRevision && g.env == env {
		return g.height
	}
	metric := unit.Metric{PxPerDp: float32(env.ScaleMilli) / 1000, PxPerSp: float32(env.TextScaleMilli) / 1000}
	h := metric.Dp(42) + articleEstimate(m, localization.For(env.Locale), metric, env.WidthPx, p.bubbleless(&m))
	if p.articleHeights == nil {
		p.articleHeights = map[model.MessageID]articleGuess{}
	}
	p.articleHeights[m.Key.MessageID] = articleGuess{m.ContentRevision, env, h}
	return h
}

// drawFlow lays out the text of block at origin and draws it, unless only
// sizes are asked for; textFlow leaves out what an article's view does not
// show.
func (p *chatPage) drawFlow(gtx layout.Context, r *messageRow, block *messageTextBlock, origin image.Point, animate bool) layout.Dimensions {
	runs := r.runs[block.first:block.end]
	fragmentStart := len(r.text.fragments)
	theme := wdk.GetMaterialTheme(gtx)
	ty := theme.Typescale[token.TypestyleBodyLarge]
	sc := &block.scratch
	styles := zeroed(sc.styles, len(runs))
	styleIndices := sc.indices[:0]
	runeStart := block.runeStart
	frames := zeroed(sc.frames, len(runs))
	// formulas are the inline formulas laid out, drawn em px to an em in
	// boxes of their spans.
	formulas := zeroed(sc.formulas, len(runs))
	formulaEm := zeroed(sc.formulaEm, len(runs))
	defer func() {
		// The pictures are let go, not kept until the next frame.
		clear(frames)
		sc.styles, sc.indices, sc.frames, sc.formulas, sc.formulaEm = styles, styleIndices, frames, formulas, formulaEm
	}()
	size, fg := ty.Size, scheme(gtx).Surface.OnColor.AsNRGBA()
	if s := block.style; s.scale != 0 {
		size = unit.Sp(float32(size) * s.scale)
	}
	if block.style.dim {
		fg = scheme(gtx).SurfaceVariant.OnColor.AsNRGBA()
	}
	for i, run := range runs {
		st := styledtext.SpanStyle{Font: font.Font{Typeface: ty.Font, Weight: block.style.weight}, Size: size, Content: run.Text, Color: fg}
		if run.Bold {
			st.Font.Weight = font.Bold
		}
		if run.Italic || block.style.italic {
			st.Font.Style = font.Italic
		}
		if run.Code {
			// Code is in its own color too, as Telegram Desktop's monoFg:
			// in a font of the text, as when the code's font lacks a
			// letter, it would look like the rest.
			st.Font.Typeface = theme.Typescale[token.TypestylePreformatted].Font
			if !run.Math {
				st.Color = codeColor(gtx, codehighlight.Plain)
			}
		}
		if run.URL != "" || run.Action != "" {
			st.Color = scheme(gtx).Primary.Color.AsNRGBA()
		}
		// A subscript and a superscript are smaller, set at the top of the
		// line; the subscript lower.
		if run.Sub || run.Sup {
			st.Size = unit.Sp(float32(size) * .75)
		}
		if run.Sub {
			st.Shift = unit.Sp(float32(size) * .45)
		}
		if run.Faint {
			st.Color.A = uint8(float32(st.Color.A) * faintText)
		}
		if run.Emoji != 0 {
			// A square of its own, as a custom emoji has in any text: see
			// emojiBox.
			st.Box = emojiBox(gtx, st.Size)
			if !run.Spoiler || r.revealed || !r.text.reveal.started.IsZero() {
				frames[i] = customEmoji(p.media, p.images, run.Emoji, st.Box.Size.X, animate && wdk.AnimationAllowed(gtx, wdk.AnimationEmoji), st.Color)
			}
		}
		if run.Math {
			if list := p.formula(run.Text, false); list != nil {
				// A formula wider than the line is set smaller, down to
				// half; past that it stays its source.
				em := float32(gtx.Sp(st.Size))
				if w, _ := list.Size(em); w.X > gtx.Constraints.Max.X {
					em *= float32(gtx.Constraints.Max.X) / float32(w.X)
				}
				if em >= float32(gtx.Sp(st.Size))/2 && formulaFits(list, em, gtx.Constraints.Max.X) {
					box, baseline := list.Size(em)
					st.Box = &styledtext.Box{Size: box, Ascent: baseline}
					formulas[i], formulaEm[i] = list, em
				}
			}
		}
		if i == 0 && block.trimStart {
			st.Content = strings.TrimPrefix(st.Content, "\n")
			runeStart++
		}
		if i == len(runs)-1 && block.trimEnd {
			st.Content = strings.TrimSuffix(st.Content, "\n")
		}
		styles[i] = st
		if st.Content != "" {
			styleIndices = append(styleIndices, i)
		}
	}
	// A code block's runs are cut where its colors change; flowRuns maps
	// each span of the flow back to its run.
	var colors []codehighlight.Span
	if runs[0].Pre {
		colors = p.codeSpans(r, block)
	}
	flowStyles := sc.flowStyles[:0]
	flowRuns := sc.flowRuns[:0]
	base := 0
	runBase := zeroed(sc.base, len(runs))
	sc.base = runBase
	defer func() { sc.flowStyles, sc.flowRuns = flowStyles[:0], flowRuns[:0] }()
	for i, run := range runs {
		runBase[i] = base
		base += len(run.Text)
	}
	for _, i := range styleIndices {
		st := styles[i]
		if len(colors) == 0 || st.Color.A == 0 || runs[i].URL != "" || runs[i].Action != "" || st.Content != runs[i].Text {
			flowStyles = append(flowStyles, st)
			flowRuns = append(flowRuns, i)
			continue
		}
		for _, piece := range codePieces(st.Content, runBase[i], colors) {
			ps := st
			ps.Content = st.Content[piece.start:piece.end]
			if piece.class != codehighlight.Plain {
				ps.Color = codeColor(gtx, piece.class)
			}
			flowStyles = append(flowStyles, ps)
			flowRuns = append(flowRuns, i)
		}
	}
	flowStyles, flowRuns = splitTabs(gtx, theme.TextShaper, flowStyles, flowRuns)
	text := styledtext.Text(theme.TextShaper, flowStyles...)
	// The row's profile takes how the message's text wraps: an article's
	// is not taken.
	capture := r.capture.on && block.style == (flowStyle{})
	if capture {
		text.Advances, text.Extents, text.Ends = &sc.advances, &sc.extents, &sc.ends
	}
	// Nobody sees a row laid out off screen either.
	text.Measure = p.sizing || p.measuring
	text.Alignment = block.style.align
	if runs[0].Pre {
		text.WrapPolicy = styledtext.WrapGraphemes
	}
	text.Clusters = &block.clusters
	text.MaxLines = block.maxLines
	var edges []int
	if !r.revealed && slices.ContainsFunc(runs, func(run model.TextRun) bool { return run.Spoiler }) {
		sc.edges = runEdges(runs, sc.edges)
		edges = sc.edges
	}
	text.Decorate = func(gtx layout.Context, f styledtext.Fragment, draw func()) {
		i := flowRuns[f.Index]
		var join spoilerJoin
		if edges != nil && runs[i].Spoiler {
			// Taken in the text's own coordinates and runes.
			join = fragmentJoin(runs, edges, i, f)
		}
		f.Index = i + block.first
		f.Bounds = f.Bounds.Add(origin)
		f.Line = f.Line.Add(origin)
		for j := range f.Clusters {
			f.Clusters[j].Bounds = f.Clusters[j].Bounds.Add(origin)
			f.Clusters[j].Start += runeStart
			f.Clusters[j].End += runeStart
		}
		r.text.fragments = append(r.text.fragments, f)
		run := runs[i]
		size := f.Bounds.Size()
		paintContent := func() {
			if run.Marked {
				// Marked text is tinted, as Telegram Desktop marks it.
				fillRounded(gtx, scheme(gtx).Primary.Color.SetOpacity(.18), size, gtx.Dp(2))
			}
			draw()
			if frames[i] != nil {
				if run.Faint {
					defer paint.PushOpacity(gtx.Ops, faintText).Pop()
				}
				drawImage(gtx, p.images, frames[i], size)
			}
			if formulas[i] != nil {
				drawFormula(gtx, formulas[i], formulaEm[i], styles[i].Color)
			}
			if run.Underline || run.Strike || run.URL != "" || run.Action != "" {
				y := size.Y - 1
				if run.Strike {
					y = size.Y / 2
				}
				paint.FillShape(gtx.Ops, styles[i].Color, clip.Rect(image.Rect(0, y, size.X, y+max(gtx.Dp(1), 1))).Op())
			}
		}
		if run.Spoiler && !r.revealed {
			radius := float32(0)
			if !r.text.reveal.started.IsZero() {
				radius = r.text.reveal.radius(gtx.Now, r.text.size)
			}
			paintLineSpoiler(gtx, f, r.text.reveal.center, radius, scheme(gtx).OutlineVariant.AsNRGBA(), fg, join, paintContent)
		} else {
			paintContent()
		}
	}
	record := op.Record(gtx.Ops)
	dims := text.Layout(gtx, nil)
	call := record.Stop()
	if capture {
		start := time.Now()
		block.spans = p.profiles.cutFlow(gtx, flowStyles, sc.advances, sc.extents, sc.ends, runs[0].Pre, block.spans)
		block.flowMax = gtx.Constraints.Max.X
		r.capture.took += time.Since(start)
	}
	if p.activeText == r {
		selection := textInteraction{fragments: r.text.fragments[fragmentStart:], anchor: r.text.anchor, caret: r.text.caret}
		for _, rect := range selection.selectionRegions() {
			rect = rect.Sub(origin)
			paint.FillShape(gtx.Ops, scheme(gtx).Primary.Color.SetOpacity(.28).AsNRGBA(), clip.Rect(rect).Op())
		}
	}
	call.Add(gtx.Ops)
	return dims
}

func drawImage(gtx layout.Context, images *imageOps, im image.Image, size image.Point) layout.Dimensions {
	gtx.Constraints = layout.Exact(size)
	return widget.Image{Src: images.Op(im), Fit: widget.Contain}.Layout(gtx)
}
func safeURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, e := url.Parse(raw)
	if e != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", false
	}
	return u.String(), true
}
func (p *chatPage) askLink(raw string) {
	if link, ok := model.ParseTelegramLink(raw); ok && p.openTelegramLink(link) {
		return
	}
	if target, ok := safeURL(raw); ok {
		if p.openNewsSite != nil && p.openNewsSite(target) {
			return
		}
		if p.openSite != nil && p.openSite(target) {
			return
		}
		// The checkbox is about the site of the link shown, not the one
		// before it.
		p.linkSite.SetValues(nil)
		p.link = target
		p.linkModal.Open()
	}
}
func (p *chatPage) linkDialog(gtx layout.Context, l localization.Catalog) {
	if p.cancel.Clicked(gtx) {
		p.linkModal.Close()
	}
	offer := p.secret != nil && p.composer != nil && p.composer.previewSource() != nil
	if offer && p.previewLink.Clicked(gtx) {
		p.composer.consent.open(p.chat, p.link, nil)
		p.linkModal.Hide()
		p.link = ""
		return
	}
	p.linkSite.Update(gtx)
	if p.open.Clicked(gtx) {
		target := p.link
		p.linkModal.Close()
		p.openLinkTarget(target)
	}
	p.linkModal.confirms(&p.open.click)
	shown := p.linkModal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(480))
		return p.linkModal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("history.external"), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 2)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, p.link, token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 8)
				}),
			}
			if offer {
				children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return textButton(gtx, &p.previewLink, l.T("preview.title"))
				}))
			}
			if p.siteBrowser != nil && p.siteBrowser() {
				children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return p.linkSite.Layout(gtx, map[string]string{"site": l.T("miniapp.open_in_browser")})
				}))
			}
			children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				// The buttons sit at the dialog's right end, as a
				// dialog's actions do: the row is as wide as the card,
				// and the space left over goes before them.
				return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &p.cancel, l.T("history.cancel")) }), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &p.open, l.T("history.link")) }))
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}, 20)
	})
	if !shown {
		p.link = ""
	}
}

// openLinkTarget opens the dialog's link as the user chose: in the
// browser the Mini Apps run in, with its site trusted from then on, when
// the dialog's checkbox is set; in the user's browser otherwise.
func (p *chatPage) openLinkTarget(target string) {
	if len(p.linkSite.GetValues()) > 0 && p.trustSite != nil && p.trustSite(target) {
		// Opened in the browser the Mini Apps run in, and the site
		// trusted from now on.
		return
	}
	go func() {
		defer crash.Recover("open link", func(e *crash.Panic) {
			p.errorMu.Lock()
			p.mediaError = e
			p.errorMu.Unlock()
			p.invalidate()
		})
		if err := openBrowser(target); err != nil {
			p.errorMu.Lock()
			p.mediaError = err
			p.errorMu.Unlock()
			p.invalidate()
		}
	}()
}

func historyInvalidationReason(old, next model.RenderEnvironment, previous, current int) string {
	var reasons []string
	if old.WidthPx != next.WidthPx {
		reasons = append(reasons, "width")
	}
	if old.ScaleMilli != next.ScaleMilli || old.TextScaleMilli != next.TextScaleMilli {
		reasons = append(reasons, "dpi/text-scale")
	}
	if old.Locale != next.Locale {
		reasons = append(reasons, "locale")
	}
	if old.FontRevision != next.FontRevision {
		reasons = append(reasons, "font")
	}
	if old.LookRevision != next.LookRevision {
		reasons = append(reasons, "look")
	}
	if old.RendererRevision != next.RendererRevision {
		reasons = append(reasons, "renderer")
	}
	if previous != current {
		reasons = append(reasons, "message-count")
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "message-key/content-revision")
	}
	return strings.Join(reasons, ",")
}
