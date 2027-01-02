// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/countries"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretview"
	"komarugram/internal/messenger/settingrules"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/button"
	"gio-mw/widget/scroll"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

type sharedResult struct {
	cursor     string
	collection bool
	page       model.SharedPage
	counts     map[model.SharedKind]int
	err        error
}
type chatInfo struct {
	manage        *managePage
	photo         photoChange
	manageEdit    surface
	members       settingsItem
	manageOpen    func(model.Chat, bool)
	manageWelcome func(model.Chat, welcomeRead)
	manageDelete  func(model.Chat)
	// askBoosts tells that a channel lacks a level, and asks for boosts; nil
	// where there are none.
	askBoosts func(model.Chat, boostNeed)
	// page is the account's own profile page, and me its profile, for the
	// info of the account itself in a dialog: see mine.
	page *profilePage
	me   func() model.Profile

	summaryHeight  heightTransition
	cardHeights    [8]heightTransition
	offerSecret    func(model.Chat) bool
	startSecret    func(model.Chat)
	secretButton   settingsItem
	secretTimer    settingsItem
	secretView     *secretPage
	private        privateIndex
	loader         loadingIndicator
	giftGeneration uint64
	drawAvatar     avatarLayout
	openAvatar     func(layout.Context, model.Chat)
	avatar         avatarViewerTarget
	gift           *giftDialog
	// giftOps shows, hides and pins the gifts of a profile the account
	// manages, giftMenu is a gift's menu (gift_manage.go), giftDrag the
	// drag of those pinned (gift_reorder.go).
	giftOps           *giftManage
	giftMenu          giftMenu
	giftDrag          giftDrag
	giftRows          map[model.MessageKey]*giftRow
	linkRows          map[model.MessageKey]*sharedLinkRow
	collection        model.SharedCollectionSource
	kinds             []model.SharedKind
	cursor            string
	source            model.SharedMediaSource
	renderer          *chatPage
	invalidate        func()
	chat              model.Chat
	visible           bool
	section           model.SharedKind
	list              scroll.List
	counts            map[model.SharedKind]int
	messages          []model.Message
	next              model.MessageID
	more, loading     bool
	problem           error
	cancel            context.CancelFunc
	result            chan sharedResult
	close, back       surface
	retry, moreButton surface
	// steps are the ways back to what the info showed before the profile it
	// shows, and stepButton the header's that goes back one (info_steps.go).
	steps        []infoStep
	stepButton   surface
	modal        modal
	sections     map[model.SharedKind]*settingsItem
	themesButton settingsItem
	// username copies the chat's @username, and usernameLink its link, as
	// AyuGram's Copy Username and Copy Username as Link.
	usernames              model.UsernameSource
	username, usernameLink settingsItem
	// phone is a user's phone number, over the username; a click copies it.
	phone settingsItem
	// told is the failure to load told in the toast last.
	told error
	// details tells the registration of a user and the data center of a
	// chat's photo, as materialgram's profile, under a user's ID; each row
	// copies its text.
	details model.ChatDetailer
	// archiver counts the chat's messages and saves those the cache lacks;
	// msgs is the row that tells them, and its dialog.
	archiver model.ChatArchiver
	msgs     chatMessages
	// lookup finds a channel's first message, which tells when it was
	// created, in place of the registration.
	lookup                           model.MessageLookup
	userID, registration, dataCenter settingsItem
	themePage                        bool
	// qr is the page of the chat's QR code, and the button that opens it.
	qr     qrPage
	themes *chatThemeController
	// openChat, when set, goes to the chat shown, which is not open: the
	// info of a group's member who has no chat with the account yet.
	openChat func()
	goToChat settingsItem
	// sendGift opens the dialog that sends a gift to the chat, which
	// giftTaker tells to take them; nil where the client cannot. giftButton
	// is its row.
	sendGift   func(model.Chat)
	giftTaker  func(chat int64) model.GiftTaker
	giftButton settingsItem
	// block blocks the user, or unblocks, as blocker tells; blockButton is its
	// row.
	blocker     model.Blocker
	block       func(model.Chat)
	blockButton settingsItem
	// closed is set for a chat the account may not read: its info has none
	// of its media.
	closed bool
	// profile is the chat's profile, as profiles told it: the cover over
	// the info, the user's channel and the collectible usernames, whose
	// chips open collectible; plainNames copy the other usernames, shown
	// as text after the chips.
	profiles      model.PeerProfileSource
	profile       model.PeerProfile
	profileResult chan profileResult
	// emojiSet brings the set of an emoji status that was clicked.
	emojiSet      chan emojiSetResult
	profileCancel context.CancelFunc
	cover         coverState
	fades         coverFades
	motion        coverMotion
	badges        badgesLayout
	channel       settingsItem
	// music is the card of the profile's song, which opens the playlist;
	// musicCover keeps its cover. musicResults are what the changes of the
	// account's playlist brought, and songs the drag that reorders it.
	music       settingsItem
	musicCover  audioRow
	musicWrites profileMusicWrites
	songKeys    map[profileSongID]model.MessageID
	songs       reorderRows
	songHeight  int
	chips       map[string]*folderChip
	plainNames  map[string]*widget.Clickable
	collectible *collectibleDialog
	// openLinked opens the info of the chat a collectible username leads
	// to, in place of this one.
	openLinked func(from *chatInfo, to model.Chat)
	// links is the edit of the usernames' chips: the order of the links,
	// which of them are active, for a channel the account may edit.
	links linksEditor
	// balance is the pill of the wallet card the profile publishes, under
	// the status: its balance, a click opening the card view (tdesktop's
	// BalancePill). slot is the pill's place in the cover, as the last
	// frame drew it; empty while the card view owns the pill's content.
	balance struct {
		pill  surface
		slot  image.Rectangle
		empty bool
		// primary, secondary and fill are the colors the pill was drawn
		// in, as the cover's were: the card view lifts the content out
		// of the pill in the same ones, over the same background.
		primary, secondary, fill token.MatColor
	}
	// walletCard is the view of the wallet card, over the info, opened by
	// the balance pill; nil without one.
	walletCard *profileCardView
	// walletToast is drawn over the card's blur and can outlast the card.
	walletToast toast
	// pageBackdrop is the window's content under the info, recorded by
	// the app, and infoBackdrop the info's own, recorded by Layout: what
	// the wallet card view blurs behind the card.
	pageBackdrop *blurBackdrop
	infoBackdrop op.CallOp
	// collectibleHint points to a lone collectible username.
	collectibleHint collectibleHint
	// own is the account's own profile, which shows the info as a page
	// and edits it; nil in the dialog of another's.
	own               *profilePage
	hideWalletBalance func() bool
	// margin is how far the info's column is from either side of a page,
	// in pixels: see inColumn.
	margin int
	// openChannel opens the user's channel, with a way back.
	openChannel func(model.Chat)
	// avatarSprite is the chat's avatar as a picture of side px, which the
	// avatar's motion blurs; nil while there is none.
	avatarSprite func(gtx layout.Context, id int64, kind model.ChatKind, title string, px int) image.Image
	// The files of the chat's sections may be selected, as the messages
	// of a chat, and have a menu: sharedMenu; cells take their clicks.
	// openMessage goes to a file's message; nil offers it not.
	sharedMenu  sharedMenu
	cells       map[model.MessageKey]*sharedCell
	openMessage func(model.Message)
	// headerHeight is the height of the sections' header, which the
	// selection's buttons take.
	headerHeight int
	// about is the text a user tells of themselves, as a message's, whose
	// links and mentions open as a message's do.
	about *messageRow
	// drag selects the files by a drag across them, from where the last
	// frame placed them: places, made of the rows drawn, drawnRows.
	drag      sharedDrag
	places    []sharedPlace
	drawnRows map[int]sharedRow
	// mode is the menu of how a drag selects, which selectionMode tells
	// and setSelectionMode keeps (preferences' SharedSelection); without
	// them a drag selects in order.
	mode             selectModeMenu
	selectionMode    func() string
	setSelectionMode func(string) error
	// columns tells how many thumbnails a row of the grid has, and
	// setColumns keeps it (preferences' SharedColumns); without them, 4.
	columns    func() int
	setColumns func(int) error

	// gifCopies counts the section's GIFs by media ID, for the rows of
	// GIFs to leave those that repeat to the one player they share
	// (gifRow); laid out with the section, UI thread only.
	gifCopies map[string]int
}

func newChatInfo(source model.ConversationStore, images *imageOps, invalidate func()) *chatInfo {
	p := &chatInfo{invalidate: invalidate, sections: map[model.SharedKind]*settingsItem{}}
	p.source, _ = source.(model.SharedMediaSource)
	p.usernames, _ = source.(model.UsernameSource)
	p.details, _ = source.(model.ChatDetailer)
	p.lookup, _ = source.(model.MessageLookup)
	p.archiver, _ = source.(model.ChatArchiver)
	p.collection, _ = source.(model.SharedCollectionSource)
	p.profiles, _ = source.(model.PeerProfileSource)
	p.links.manager, _ = source.(model.ChatUsernameManager)
	p.chips = map[string]*folderChip{}
	p.plainNames = map[string]*widget.Clickable{}

	p.qr.copy = button.Filled()
	p.renderer = newChatPage(source, invalidate)
	p.renderer.media.Close()
	p.renderer.media = chatmedia.NewShared(source, invalidate)
	p.renderer.images = images
	p.renderer.profileFiles = true
	p.renderer.rows = map[model.MessageID]*messageRow{}
	p.renderer.audioListOrigin = func() musicListOrigin {
		if !p.visible || p.loading && p.messages == nil {
			return musicListOrigin{}
		}
		return musicListOrigin{chat: p.chat.ID, section: p.section, own: p.ownPlaylist() && p.chat.ID == p.own.me.ID}
	}
	p.renderer.audioList = func() []model.Message { return p.messages }
	p.linkRows = map[model.MessageKey]*sharedLinkRow{}
	p.giftRows = map[model.MessageKey]*giftRow{}
	p.gift = nil
	p.cells = map[model.MessageKey]*sharedCell{}
	p.renderer.deleted = p.dropDeleted
	for _, k := range append(append([]model.SharedKind{}, model.SharedKinds...), model.SharedStories, model.SharedStoryArchive, model.SharedSavedMusic, model.SharedGifts, model.SharedGroups) {
		p.sections[k] = new(settingsItem)
	}
	// Escape goes back from a section before it closes the dialog.
	p.modal.canClose = func() bool {
		if m := p.manage; m != nil {
			if m.busy() {
				return false
			}
			if m.dirty() {
				m.leave(func() { p.stopManagement(); p.modal.Close() })
				return false
			}
		}
		return !p.leaveDraft(func() { p.stopManagement(); p.modal.Close() })
	}
	p.modal.back = func() bool {
		if p.selecting() {
			p.renderer.clearSelection()
			return true
		}
		if !p.inSection() {
			return p.stepBack()
		}
		p.goBack()
		return true
	}
	return p
}
func (p *chatInfo) Open(c model.Chat) {
	p.stopManagement()
	p.photo.stop()
	p.stop()
	p.openChat, p.closed, p.steps = nil, false, nil
	p.visible = true
	p.modal.Open()
	p.chat = c
	p.kinds = append([]model.SharedKind{}, model.SharedKinds...)
	if p.collection != nil {
		if c.Kind != model.KindGroup {
			p.kinds = append([]model.SharedKind{model.SharedStories, model.SharedGifts}, p.kinds...)
		}
		if c.Kind == model.KindUser || c.Kind == model.KindBot {
			p.kinds = append(p.kinds, model.SharedGroups)
		}
	}
	mine := p.mine()
	if mine != nil {
		mine.cover()
		p.kinds = p.ownKinds()
	}
	p.private = privateIndex{}
	if p.privatePeer() {
		p.private.id = p.secretView.chat.ID
		p.kinds = privateSections
	}
	p.section = ""
	p.themePage = false
	p.qr.reset()
	p.messages = nil
	p.counts = nil
	p.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	p.renderer.chat = c.ID
	p.renderer.kind = c.Kind
	p.renderer.rows = map[model.MessageID]*messageRow{}
	p.linkRows = map[model.MessageKey]*sharedLinkRow{}
	p.giftRows = map[model.MessageKey]*giftRow{}
	p.gift = nil
	p.clearShared()
	p.closeCollectible()
	p.resetLinks()
	p.renderer.stickers.stop()
	p.emojiSet = nil
	p.profile = model.PeerProfile{}
	p.cover = coverState{}
	p.fades = coverFades{places: shuffledPlaces()}
	p.motion = coverMotion{}
	if c.Kind == model.KindCommunity {
		return
	}
	// The profile known last shows at once, without fading in; Telegram's
	// replaces it when it comes.
	if p.profiles != nil && c.ID != 0 && c.Kind != model.KindSaved {
		p.profile, _ = p.profiles.CachedPeerProfile(c.ID)
	}
	p.loadProfile()
	p.load(true)
	p.resetMessages()
	if mine == nil {
		// The account's chat with itself is Saved Messages.
		p.askMessageCounts(true)
	}
}

// closeCollectible drops the dialog of a collectible username.
func (p *chatInfo) closeCollectible() {
	if p.collectible != nil {
		p.collectible.cancel()
		p.collectible = nil
	}
}

// OpenOver opens the info of c over another chat, open, with a button that
// goes to c by openChat.
func (p *chatInfo) OpenOver(c model.Chat, openChat func()) {
	p.Open(c)
	p.openChat = openChat
}

// OpenClosed opens the info of c, a chat the account may not read: what
// it is, without its media, which are not asked for, and why in the toast.
func (p *chatInfo) OpenClosed(c model.Chat, why string) {
	p.Open(c)
	p.stop()
	p.closed = true
	p.resetMessages()
	p.kinds = nil
	p.modal.Toast(why)
}

func (p *chatInfo) stop() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.loading = false
	p.result = nil
}

// Close closes the dialog at once and releases what it shows.
func (p *chatInfo) privatePeer() bool {
	return p.secretView != nil && p.secretView.inChat() && p.chat.Kind == model.KindUser && p.chat.ID == p.secretView.chat.SecretPeer
}

func (p *chatInfo) Close() {
	p.private = privateIndex{}
	p.stopManagement()
	p.photo.stop()
	p.renderer.folderInvite.stop()
	p.stop()
	p.resetMessages()
	p.visible = false
	p.steps = nil
	p.qr.reset()
	p.modal.Hide()
	p.renderer.media.Clear()
	p.renderer.rows = map[model.MessageID]*messageRow{}
	p.linkRows = map[model.MessageKey]*sharedLinkRow{}
	p.giftRows = map[model.MessageKey]*giftRow{}
	p.gift = nil
	p.messages = nil
	p.clearShared()
	p.closeCollectible()
	p.resetLinks()
	p.walletCard = nil
	p.walletToast.Hide()
	p.balance.empty = false
	p.renderer.stickers.stop()
	p.emojiSet = nil
	if p.profileCancel != nil {
		p.profileCancel()
		p.profileCancel = nil
	}
	p.profileResult = nil
	if p.themes != nil {
		p.themes.DiscardPreview()
	}
}

// Release drops the decoded thumbnails of a hidden window. The open section
// keeps its messages and loads them again when shown.
func (p *chatInfo) Release() {
	p.renderer.media.Release()
	for _, r := range p.giftRows {
		r.background = nil
		r.patternSource = nil
		r.patternTint = nil
	}
	p.cover.gradient, p.cover.gradientKey = nil, ""
	p.cover.glows = nil
	p.cover.patternSource, p.cover.patternTint = nil, nil
	p.collectibleHint = collectibleHint{}
}
func (p *chatInfo) Destroy() { p.Close(); p.renderer.chat = 0; p.renderer.Close() }
func (p *chatInfo) load(counts bool) {
	if p.private.id != 0 {
		p.indexPrivate()
		return
	}
	if p.source == nil || p.loading {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	p.cancel = cancel
	ch := make(chan sharedResult, 1)
	p.result = ch
	p.loading = true
	p.problem = nil
	chat, kind, next := p.chat.ID, p.section, p.next
	cursor := p.cursor
	go func() {
		defer cancel()
		send := func(r sharedResult) {
			select {
			case ch <- r:
				p.invalidate()
			case <-ctx.Done():
			}
		}
		defer crash.Recover("shared media", func(e *crash.Panic) { send(sharedResult{err: e}) })
		var r sharedResult
		if counts {
			r.counts, r.err = p.source.SharedCounts(ctx, chat)
		} else if collectionKind(kind) {
			var page model.SharedCollectionPage
			page, r.err = p.collection.SharedCollection(ctx, chat, kind, cursor, 60)
			r.collection = true
			r.cursor = page.Next
			r.page = model.SharedPage{Messages: page.Messages, Total: page.Total, More: page.Next != ""}
		} else {
			r.page, r.err = p.source.SharedMedia(ctx, chat, kind, next, 60)
		}
		// Also deliver deadline errors, allowing the user to retry.
		ch <- r
		p.invalidate()
	}()
}
func (p *chatInfo) drain() {
	if p.result == nil {
		return
	}
	select {
	case r := <-p.result:
		p.loading = false
		p.problem = r.err
		p.result = nil
		if r.err != nil {
			return
		}
		if p.section == "" {
			p.counts = r.counts
			return
		}
		seen := map[model.MessageKey]bool{}
		for _, m := range p.messages {
			seen[m.Key] = true
		}
		for _, m := range r.page.Messages {
			if p.ownPlaylist() && m.Playlist && m.Media != nil {
				m.Key.MessageID = p.profileSongKey(m)
			}
			if !seen[m.Key] {
				p.messages = append(p.messages, m)
				seen[m.Key] = true
			}
		}
		if r.collection {
			p.more = r.page.More && r.cursor != p.cursor
			p.cursor = r.cursor
		} else {
			p.more = r.page.More && r.page.Next != p.next
		}
		if p.counts == nil {
			p.counts = map[model.SharedKind]int{}
		}
		p.counts[p.section] = r.page.Total
		p.next = r.page.Next
		if p.selectable() {
			p.syncSelection()
		}
	default:
	}
}
func (p *chatInfo) selectSection(k model.SharedKind) {
	p.stop()
	p.section = k
	p.messages = nil
	p.next = 0
	p.cursor = ""
	p.more = false
	p.problem = nil
	p.renderer.rows = map[model.MessageID]*messageRow{}
	p.linkRows = map[model.MessageKey]*sharedLinkRow{}
	p.giftRows = map[model.MessageKey]*giftRow{}
	p.gift = nil
	p.clearShared()
	p.renderer.media.Clear()
	p.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	p.load(false)
}
func (p *chatInfo) Layout(gtx layout.Context, l localization.Catalog, animate bool) {
	if !p.visible {
		return
	}
	covered := p.update(gtx, l)
	overlayGtx := gtx
	if covered {
		gtx = gtx.Disabled()
	}
	p.giftGeneration++
	defer p.trimGiftRows()
	defer mediaFrame(gtx, p.renderer.media)()
	// Under a gift's dialog the animations stand where they are, and play on
	// from there once it closes, rather than from their first pictures.
	p.renderer.media.SetHolding(p.gift != nil)
	viewport := gtx.Constraints.Max
	// The dialog, recorded for the wallet card view's blur over it.
	dialog := op.Record(gtx.Ops)
	shown := p.modal.Layout(gtx, covered, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(640)), min(gtx.Constraints.Max.Y, gtx.Dp(740)))
		gtx.Constraints = layout.Exact(size)
		defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(16)).Push(gtx.Ops).Pop()
		if p.modal.Entered() {
			return p.layoutGiftUnderlay(gtx, viewport, l, animate)
		}
		return p.layoutBody(gtx, l, animate)
	})
	p.infoBackdrop = dialog.Stop()
	p.infoBackdrop.Add(gtx.Ops)
	// The dialog scales the cover after recording it.
	if p.modal.visible < 1 {
		p.avatar.scale *= modalEnterScale + (1-modalEnterScale)*p.modal.visible
	}
	p.renderer.media.SetHolding(false)
	if !shown {
		p.Close()
		return
	}
	p.layoutOverlays(overlayGtx, l, animate)
}

// LayoutPage draws the info as a page of the window rather than a dialog,
// as the account's own profile is: its column in the middle of the page,
// with the dialogs over it, and the toast at its bottom.
func (p *chatInfo) LayoutPage(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	size := gtx.Constraints.Max
	fillRect(gtx, scheme(gtx).SurfaceContainerLow, size)
	if !p.visible {
		return layout.Dimensions{Size: size}
	}
	covered := p.update(gtx, l)
	// Escape goes back from a section, as the dialog's does.
	if !covered && (p.inSection()) {
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				p.modal.back()
			}
		}
	}
	overlayGtx := gtx
	if covered {
		gtx = gtx.Disabled()
	}
	p.giftGeneration++
	defer p.trimGiftRows()
	defer mediaFrame(gtx, p.renderer.media)()
	p.renderer.media.SetHolding(p.gift != nil)
	// The lists take the page's width, their scrollbars at its edge, as the
	// settings' do; what they show takes the column.
	p.margin = (size.X - min(size.X, gtx.Dp(infoPageWidth))) / 2
	gtx.Constraints = layout.Exact(size)
	// The page, recorded for the wallet card view's blur over it.
	page := op.Record(gtx.Ops)
	func() {
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		p.layoutGiftUnderlay(gtx, size, l, animate)
	}()
	p.modal.toast.Layout(overlayGtx, image.Rectangle{Max: size})
	p.infoBackdrop = page.Stop()
	p.infoBackdrop.Add(gtx.Ops)
	p.renderer.media.SetHolding(false)
	p.layoutOverlays(overlayGtx, l, animate)
	return layout.Dimensions{Size: size}
}

// infoPageWidth is how wide the info's column is on a page.
const infoPageWidth = 640

// inColumn lays out w in the info's column: the middle of a page, margin
// off either side, or the whole width of the dialog. It takes the whole
// width, as an element of a list across it.
func (p *chatInfo) inColumn(gtx layout.Context, w layout.Widget) layout.Dimensions {
	if p.margin == 0 {
		return w(gtx)
	}
	full := gtx.Constraints.Max.X
	gtx.Constraints.Max.X = max(0, full-2*p.margin)
	gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, gtx.Constraints.Max.X)
	dims := offset(gtx, image.Pt(p.margin, 0), w)
	dims.Size.X = max(full, dims.Size.X)
	return dims
}

// update takes what was clicked in the info and what came for it; it
// reports whether a dialog of its own is over it, which takes the input.
func (p *chatInfo) update(gtx layout.Context, l localization.Catalog) bool {
	if p.private.id != 0 {
		if !p.privatePeer() || p.secretView.chat.ID != p.private.id {
			p.Close()
			return true
		}
		p.indexPrivate()
	}
	p.drain()
	p.drainProfile()
	p.drainEmojiSet()
	p.drainMusic()
	p.updateLinks(gtx, l)
	if p.problem != nil && p.problem != p.told {
		p.modal.Toast(mediaErrorText(p.problem))
	}
	p.told = p.problem
	if p.themes != nil {
		if err := p.themes.newProblem(); err != nil {
			p.modal.Toast(mediaErrorText(err))
		}
	}
	// What the media shown here tell goes in this dialog's toast: the
	// renderer's own is not drawn.
	p.renderer.errorMu.Lock()
	mediaErr := p.renderer.mediaError
	p.renderer.mediaError = nil
	p.renderer.errorMu.Unlock()
	if mediaErr != nil {
		p.modal.Toast(openErrorText(mediaErr, l))
	}
	if text := p.renderer.toast.Text(); text != "" {
		p.renderer.toast.Hide()
		p.modal.Toast(text)
	}
	// What was forwarded or deleted from the selection or a menu is told.
	p.renderer.updateDelete(p.chat.ID, l)
	p.renderer.updateForward(l)
	p.sharedMenuUpdate(gtx, l)
	p.modeMenuUpdate(gtx)
	// The dialogs over this one take Escape first.
	if p.msgs.dialog.modal.Shown() {
		p.msgs.dialog.modal.Update(gtx, p.msgs.dialog.job != nil)
	}
	if p.renderer.link != "" {
		p.renderer.linkModal.Update(gtx, false)
	}
	for _, m := range p.rendererModals() {
		m.Update(gtx, false)
	}
	p.updateGiftManage(l)
	p.giftMenuUpdate(gtx)
	p.updateGiftDialog(gtx)
	if d := p.collectible; d != nil {
		d.update(gtx, l)
	}
	if p.renderer.stickers.modal.Shown() {
		p.renderer.stickers.modal.Update(gtx, false)
	}
	if p.updatePhoto(gtx, l) {
		return true
	}
	if p.members.click.Clicked(gtx) && !p.inSection() {
		p.openMembers()
	}
	if p.manageEdit.Clicked(gtx) {
		p.openManagement()
	}
	if p.manage != nil {
		if p.manage.batch != nil {
			p.manage.updateBans(gtx, l)
			return true
		}
		if p.manage.menu.update(gtx) {
			return true
		}
		if p.manage.share.modal.Shown() {
			p.manage.share.modal.Update(gtx, p.manage.share.results != nil)
			return true
		}
		if p.manage.question.Shown() {
			p.manage.question.Update(gtx, false)
			return true
		}
		if !p.qr.shown {
			p.manage.update(gtx, l)
		}
	}
	if p.close.Clicked(gtx) {
		p.modal.Close()
	}
	if p.back.Clicked(gtx) {
		p.goBack()
	}
	p.trimSteps()
	if p.stepButton.Clicked(gtx) && !p.inSection() {
		p.stepBack()
	}
	for k, c := range p.sections {
		if c.click.Clicked(gtx) {
			p.selectSection(k)
		}
	}
	if p.avatar.Clicked(gtx) && p.openAvatar != nil {
		p.openAvatar(gtx, p.chat)
	}
	if name := p.chatUsername(); name != "" {
		if p.username.click.Clicked(gtx) {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader("@" + name))})
			p.modal.Toast(l.T("info.username_copied"))
		}
		if p.usernameLink.click.Clicked(gtx) {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader("https://t.me/" + name))})
			p.modal.Toast(l.T("info.link_copied"))
		}
	}
	registration, dataCenter := p.detailTexts(l)
	for _, row := range []struct {
		item *settingsItem
		text string
	}{{&p.phone, p.phoneText()}, {&p.userID, p.userIDText()}, {&p.registration, registration}, {&p.dataCenter, dataCenter}} {
		// A value covered by visual privacy is copied all the same.
		if row.text != "" && row.item.click.Clicked(gtx) {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(row.text))})
			p.modal.Toast(l.T("info.copied"))
		}
	}
	if p.private.id == 0 && p.profile.Music != nil && p.collection != nil && p.music.click.Clicked(gtx) {
		// The song opens the playlist it is the first of.
		p.selectSection(model.SharedSavedMusic)
	}
	if ch := p.profile.Channel; ch != nil && p.channel.click.Clicked(gtx) && p.openChannel != nil {
		open := p.openChannel
		p.modal.Close()
		open(ch.Chat)
	}
	if p.profile.WalletCard != nil && p.balance.pill.Clicked(gtx) {
		p.openWalletCardView(gtx)
	}
	for _, u := range p.profile.Usernames {
		// While the links are edited, the chips tell the edit of their
		// own clicks, not the collectible's dialog. A link not activated
		// tells about itself all the same, outlined as it is.
		if p.links.editing || !u.Active && !u.Collectible {
			continue
		}
		if c := p.chips[u.Name]; c != nil && u.Collectible && c.Clicked(gtx) {
			p.openCollectible(u.Name)
		}
		if c := p.plainNames[u.Name]; c != nil && !u.Collectible && c.Clicked(gtx) {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader("@" + u.Name))})
			p.modal.Toast(l.T("info.username_copied"))
		}
	}
	if p.openChat != nil && p.goToChat.click.Clicked(gtx) {
		open := p.openChat
		p.modal.Close()
		open()
	}
	p.updateArchive(gtx, l)
	p.updateQR(gtx, l)
	if p.themesButton.click.Clicked(gtx) {
		p.OpenTheme()
	}
	if p.giftButton.click.Clicked(gtx) && p.offersGift() {
		p.sendGift(p.chat)
	}
	if p.secretButton.Clicked(gtx) {
		if p.privatePeer() {
			p.modal.Hide()
			p.secretView.showKey()
			return false
		}
		if p.offerSecret != nil && p.offerSecret(p.chat) {
			p.modal.Close()
			p.startSecret(p.chat)
		}
	}
	if p.secretTimer.Clicked(gtx) && p.privatePeer() {
		p.modal.Hide()
		p.secretView.screen = "timer"
		return false
	}
	if p.blockButton.click.Clicked(gtx) && p.blockRights().Can {
		p.block(p.chat)
	}
	if p.retry.Clicked(gtx) {
		p.load(p.section == "")
	}
	if p.moreButton.Clicked(gtx) {
		p.load(false)
	}
	return p.gift != nil || p.collectible != nil || p.walletCard != nil || p.msgs.dialog.modal.Shown() || p.renderer.link != "" || p.renderer.stickers.modal.Shown() || len(p.rendererModals()) > 0
}

// layoutBody draws the info, or a section of it, in the size it is given.
func (p *chatInfo) layoutBody(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	size := gtx.Constraints.Max
	// The header has no color of its own: it is the body's.
	fillRect(gtx, scheme(gtx).SurfaceContainerLow, size)
	if !p.inSection() {
		// The info scrolls under the header, which shows the name
		// only once the cover's has gone under it.
		p.layoutInfo(gtx, l, animate && p.gift == nil)
		p.inColumn(gtx, func(gtx layout.Context) layout.Dimensions {
			p.layoutInfoHeader(gtx, l, animate)
			return layout.Dimensions{}
		})
		return layout.Dimensions{Size: size}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.inColumn(gtx, func(gtx layout.Context) layout.Dimensions { return p.layoutSectionHeader(gtx, l) })
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if p.qr.shown {
				return p.layoutQR(gtx, l)
			}
			if p.manage != nil {
				return p.manage.layout(gtx, l)
			}
			if p.themePage && p.themes != nil {
				return p.themes.LayoutChoices(gtx, l)
			}
			if p.loading && len(p.messages) == 0 {
				return p.loader.page(gtx, l)
			}
			return p.layoutMedia(gtx, l, animate && p.gift == nil)
		}),
	)
}

// layoutSectionHeader is the header over a section, the theme's page or
// the QR code's, or the selection's buttons in its place.
func (p *chatInfo) layoutSectionHeader(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	title := p.sectionTitle(p.section, l)
	if p.manage != nil {
		title = p.manage.text(l, p.manage.top().key)
	}
	if total, ok := p.counts[p.section]; ok {
		title += " · " + settingrules.GroupDigits(total)
	}
	if p.themePage {
		title = l.T("chat_theme.title")
	}
	if p.qr.shown {
		title = l.T("info.qr")
	}
	if p.selecting() && p.headerHeight > 0 {
		// The selection's buttons, as over a chat, in the
		// header's place.
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, p.headerHeight))
		return p.renderer.selectionHeader(gtx, l)
	}
	dims := p.layoutHeader(gtx, l, title)
	p.headerHeight = dims.Size.Y
	return dims
}

// layoutOverlays draws the dialogs over the info.
func (p *chatInfo) layoutOverlays(gtx layout.Context, l localization.Catalog, animate bool) {
	p.layoutPhoto(gtx, l)
	if p.photo.menu.open || p.photo.modal.Shown() {
		return
	}
	if p.manage != nil {
		if p.manage.batch != nil {
			p.manage.batch.layout(gtx, l)
			return
		}
		p.manage.menu.layout(gtx)
		if p.manage.menu.open {
			return
		}
	}
	if p.manage != nil && p.manage.share.modal.Shown() {
		p.manage.share.draw(gtx, l, p.drawAvatar, p.modal.Toast, p.invalidate)
		return
	}
	if p.manage != nil && p.manage.question.Shown() {
		p.manage.dialog(gtx, l)
		return
	}
	p.sharedMenuLayout(gtx, l)
	p.layoutGiftDialog(gtx, l, animate)
	p.layoutGiftMenu(gtx, l)
	p.layoutCollectible(gtx, l, animate)
	p.layoutWalletCardView(gtx, l, animate)
	p.walletToast.Layout(gtx, image.Rectangle{Max: gtx.Constraints.Max})
	p.layoutArchive(gtx, l)
	// The renderer's dialogs: a link's, a sticker set's, and the selection's
	// forward, delete and snapshot. A snapshot is of the chat's look, as
	// the chat's own is, the thumbnails' too, which are drawn without it.
	if p.themes != nil && p.selectable() {
		p.renderer.appearance = p.themes
	}
	p.renderer.layoutDialogs(gtx, l)
}

// rendererModals are the renderer's dialogs over this one that are shown.
func (p *chatInfo) rendererModals() []*modal {
	var shown []*modal
	r := p.renderer
	for _, m := range []*modal{&r.deletion.modal, &r.forwarding.modal, &r.shot.modal, &r.albumSave.modal} {
		if m.Shown() {
			shown = append(shown, m)
		}
	}
	return shown
}

// layoutHeader draws the header of a section or the theme's page: back,
// the title, and the close button. The info's is layoutInfoHeader.
func (p *chatInfo) layoutHeader(gtx layout.Context, l localization.Catalog, title string) layout.Dimensions {
	content := scheme(gtx).Surface.OnColor
	gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
	return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.inSection() {
					return layout.Inset{Right: backButtonGap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return navigationButton(gtx, &p.back, iconBack, l.T("settings.back"))
					})
				}
				return layout.Dimensions{}
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if p.manage != nil && gtx.Constraints.Max.X < gtx.Dp(310) {
					return label(gtx, title, token.TypestyleTitleMedium, content, 2)
				}
				return label(gtx, title, token.TypestyleTitleLarge, content, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				// How a drag selects the files, in a section of them.
				if !p.selectable() || p.setSelectionMode == nil {
					return layout.Dimensions{}
				}
				return navigationButtonColor(gtx, &p.mode.button, iconMore, l.T("shared.selection"), content)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.own != nil {
					return layout.Dimensions{}
				}
				return navigationButtonColor(gtx, &p.close, iconClear, l.T("viewer.close"), content)
			}),
		)
	})
}

// OpenTheme shows the page of the chat's theme.
func (p *chatInfo) OpenTheme() {
	if p.themes == nil {
		return
	}
	p.stop()
	p.themePage = true
	p.list.Position = layout.Position{}
	p.themes.LoadChoices()
}

func (p *chatInfo) goBack() {
	if p.manage != nil && p.qr.shown {
		p.qr.reset()
		return
	}
	if p.manage != nil {
		p.manage.back()
		return
	}
	if p.themes != nil {
		p.themes.DiscardPreview()
	}
	p.stop()
	p.clearShared()
	p.section = ""
	p.themePage = false
	p.qr.shown = false
	p.problem = nil
	p.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	if p.counts == nil {
		p.load(true)
	}
}
func (p *chatInfo) layoutInfo(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	fillRect(gtx, scheme(gtx).SurfaceContainerLow, gtx.Constraints.Max)
	// One measured block gives the thumb exact pixel geometry. Three unequal
	// virtual rows made the average-height estimate change during a thumb drag.
	return p.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		return p.inColumn(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutCover(gtx, l, animate) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutCards(gtx, l, animate) }),
			)
		})
	})
}

// layoutCards are the info's cards under the cover.
func (p *chatInfo) layoutCards(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	if mine := p.mine(); mine != nil {
		mine.animate = animate
	}
	return layout.Inset{Top: 12, Bottom: 16, Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			// Loading is told in the header; a failure here, with a retry.
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.loading || p.problem == nil {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return p.status(gtx, l) })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.openChat == nil || p.mine() != nil {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.cardHeights[4].Card(gtx, func(gtx layout.Context) layout.Dimensions {
						return p.goToChat.Layout(gtx, iconChats, l.T("info.open_chat"), l.T("info.open_chat_new"))
					}, 6)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.groupDirectory() == nil {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return card(gtx, func(gtx layout.Context) layout.Dimensions {
						count := ""
						if p.chat.Members > 0 {
							count = settingrules.GroupDigits(p.chat.Members)
						}
						p.members.alignValue = true
						return p.members.Layout(gtx, iconGroups, l.T("manage_group.subscribers"), count)
					}, 6)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				// The account's own form takes the place of what it edits.
				if p.own == nil || !p.own.editing {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.own.form.Card(gtx, func(gtx layout.Context) layout.Dimensions { return p.own.layoutForm(gtx, l) }, defaultCardPadding)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !p.privatePeer() && (p.offerSecret == nil || !p.offerSecret(p.chat)) {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.cardHeights[7].Card(gtx, func(gtx layout.Context) layout.Dimensions {
						if p.privatePeer() {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return p.secretButton.Layout(gtx, iconSecretKey, l.T("secret_chat.key_title"), l.T("secret_chat.key"))
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return p.secretTimer.Layout(gtx, iconHistory, l.T("secret_chat.timer"), secretview.Duration(l, p.secretView.state.TTL))
								}))
						}
						return p.secretButton.Layout(gtx, iconPrivacy, l.T("secret_chat.start"), l.T("secret_chat.about"))
					}, 6)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.private.id == 0 || len(p.visibleKinds()) == 0 {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return p.sectionCard(gtx, l) })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutSummary(gtx, l, animate) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				name, phone := p.chatUsername(), p.phoneText()
				if name == "" && phone == "" || p.editing() {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.cardHeights[0].Card(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if phone == "" {
									return layout.Dimensions{}
								}
								return p.coveredRow(gtx, &p.phone, iconPhone, phone, l.T("info.phone"), p.ownSpoiler(func(o *profilePage) *spoiler { return &o.phoneCover }), false)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if name == "" {
									return layout.Dimensions{}
								}
								return p.coveredRow(gtx, &p.username, iconCopy, "@"+name, l.T("info.username"), p.ownSpoiler(func(o *profilePage) *spoiler { return &o.handle }), false)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if name == "" {
									return layout.Dimensions{}
								}
								return p.coveredRow(gtx, &p.usernameLink, iconLink, l.T("info.copy_link"), "t.me/"+name, p.ownSpoiler(func(o *profilePage) *spoiler { return &o.link }), true)
							}),
						)
					}, 6)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.editing() {
					return layout.Dimensions{}
				}
				return p.layoutCollectibles(gtx, l)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				id := p.userIDText()
				registration, dataCenter := p.detailTexts(l)
				messages := p.messagesText(l)
				if id == "" && registration == "" && dataCenter == "" && messages == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.cardHeights[1].Card(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if id == "" {
									return layout.Dimensions{}
								}
								return p.coveredRow(gtx, &p.userID, iconUserID, id, l.T("info.user_id"), p.ownSpoiler(func(o *profilePage) *spoiler { return &o.accountID }), false)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if registration == "" {
									return layout.Dimensions{}
								}
								if p.channelLike() {
									return p.registration.Layout(gtx, iconCalendar, registration, l.T("info.created"))
								}
								return p.registration.Layout(gtx, iconCalendar, registration, l.T("info.registration"))
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if dataCenter == "" {
									return layout.Dimensions{}
								}
								if p.mine() != nil {
									// The account's own is where it lives, not its photo.
									return p.dataCenter.Layout(gtx, iconDataCenter, dataCenter, l.T("page.dc"))
								}
								return p.dataCenter.Layout(gtx, iconDataCenter, dataCenter, l.T("info.dc"))
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if messages == "" {
									return layout.Dimensions{}
								}
								return p.msgs.item.Layout(gtx, iconMessages, messages, l.T("info.messages_save"))
							}),
						)
					}, 6)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.themes == nil || p.openChat != nil || p.closed {
					return layout.Dimensions{}
				}
				subtitle := p.themes.appearance.Theme.Title
				if subtitle == "" {
					subtitle = l.T("chat_theme.default")
				}
				return p.cardHeights[2].Card(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.themesButton.Layout(gtx, iconPalette, l.T("chat_theme.title"), subtitle)
				}, 6)
			}), vspace(12),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !p.offersGift() {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.cardHeights[5].Card(gtx, func(gtx layout.Context) layout.Dimensions {
						return p.giftButton.Layout(gtx, iconGift, l.T("gift_send.title"), l.T("gift_send.row_about"))
					}, 6)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.private.id != 0 {
					return layout.Dimensions{}
				}
				return p.sectionCard(gtx, l)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				r := p.blockRights()
				if !r.Can {
					return layout.Dimensions{}
				}
				icon, about := iconBlock, "block.row_about"
				if r.Blocked {
					icon, about = iconUnblock, "block.row_blocked"
				}
				return layout.Inset{Top: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.cardHeights[6].Card(gtx, func(gtx layout.Context) layout.Dimensions {
						return p.blockButton.Layout(gtx, icon, blockLabel(r, l), l.T(about))
					}, 6)
				})
			}),
		)
	})
}

// blockRights are what may be done about the user shown.
func (p *chatInfo) blockRights() model.BlockRights {
	if p.mine() != nil || p.blocker == nil || p.block == nil {
		return model.BlockRights{}
	}
	return p.blocker.BlockRights(p.chat.ID)
}

// offersGift tells whether a gift may be sent to the chat shown.
func (p *chatInfo) offersGift() bool {
	return p.mine() == nil && !p.closed && p.sendGift != nil && p.giftTaker != nil && p.giftTaker(p.chat.ID).Offered
}

// layoutSummary is the shared song, channel and bio card for both profile
// dialogs and the account's profile page.
func (p *chatInfo) layoutSummary(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	music := p.private.id == 0 && p.profile.Music != nil && p.profile.Music.Media != nil
	about := !p.editing() && p.aboutText() != ""
	if !music && p.profile.Channel == nil && !about {
		return layout.Dimensions{}
	}
	content := func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutMusic(gtx, l) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutChannel(gtx, l, animate) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.editing() {
					return layout.Dimensions{}
				}
				return p.layoutAbout(gtx, l, animate)
			}),
		)
	}
	return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return p.summaryHeight.Card(gtx, content, 6)
	})
}

// layoutMusic draws the song row of the summary card; a click opens the
// profile's playlist, as the cards of the sections open theirs.
func (p *chatInfo) layoutMusic(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	m := p.profile.Music
	if p.private.id != 0 || m == nil || m.Media == nil {
		return layout.Dimensions{}
	}
	title, subtitle := m.Media.Title, m.Media.Performer
	if title == "" {
		title = m.Media.FileName
	}
	if title == "" {
		title = l.T("history.file")
	}
	if subtitle == "" {
		subtitle = p.sectionTitle(model.SharedSavedMusic, l)
	}
	size := gtx.Dp(cardAvatarSize)
	return p.music.layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return p.layoutSongCover(gtx, *m, image.Pt(size, size))
	}, size, title, subtitle)
}

// cardAvatarSize is the side of the picture at the start of a card of
// the info: the avatar of a user's channel, the cover of their song.
const cardAvatarSize = 40

// layoutSongCover draws the cover of song m in a circle of size, as the
// channel's avatar beside it is drawn; the note on the primary color while
// it has none, or until it loads.
func (p *chatInfo) layoutSongCover(gtx layout.Context, m model.Message, size image.Point) layout.Dimensions {
	cover := p.renderer.songCover(&p.musicCover, m, size)
	defer clip.Ellipse{Max: size}.Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(size)
	if cover != nil {
		return widget.Image{Src: p.renderer.images.Op(cover), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
	}
	sc := scheme(gtx)
	paint.Fill(gtx.Ops, sc.PrimaryContainer.Color.AsNRGBA())
	icon := gtx.Dp(24)
	offset(gtx, size.Sub(image.Pt(icon, icon)).Div(2), func(gtx layout.Context) layout.Dimensions {
		return exact(gtx, image.Pt(icon, icon), func(gtx layout.Context) layout.Dimensions { return iconMusic(gtx, sc.PrimaryContainer.OnColor) })
	})
	return layout.Dimensions{Size: size}
}

// sectionTitle names the section of kind: the account's own playlist is
// "Your playlist".
func (p *chatInfo) sectionTitle(kind model.SharedKind, l localization.Catalog) string {
	if kind == model.SharedSavedMusic && p.own != nil {
		return l.T("shared.saved_music_own")
	}
	return l.T("shared." + string(kind))
}

// layoutChannel draws the summary's personal channel row: its avatar,
// name, and subscribers with its last post.
func (p *chatInfo) layoutChannel(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	ch := p.profile.Channel
	if ch == nil {
		return layout.Dimensions{}
	}
	title := l.ChatTitle(ch.Chat)
	subtitle := richLabel{runs: channelLine(*ch, l), style: token.TypestyleBodySmall, color: scheme(gtx).SurfaceVariant.OnColor, maxLines: 1,
		media: p.renderer.media, images: p.renderer.images, animate: animate}
	size := gtx.Dp(cardAvatarSize)
	return p.channel.layoutWith(gtx, func(gtx layout.Context) layout.Dimensions {
		if p.drawAvatar == nil {
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}
		return p.drawAvatar(gtx, ch.Chat.ID, ch.Chat.Kind, ch.Chat.Title, cardAvatarSize)
	}, size, title, subtitle.Layout)
}

func (p *chatInfo) aboutText() string {
	if mine := p.mine(); mine != nil {
		// What the account saved last, which its profile may not have yet.
		return strings.TrimSpace(mine.me.Bio)
	}
	return strings.TrimSpace(p.profile.About)
}

// layoutAbout draws the summary's bio or description, with links and
// mentions that open as a message's, and its caption underneath.
func (p *chatInfo) layoutAbout(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	about := p.aboutText()
	if about == "" {
		return layout.Dimensions{}
	}
	caption := p.aboutCaption(l)
	if p.about == nil || p.about.source != about || p.about.language != l.Language() || p.about.key.ChatID != p.chat.ID {
		m := model.Message{Key: model.MessageKey{ChatID: p.chat.ID}, Text: about, Entities: model.PlainEntities(about)}
		p.about = newMessageRow(m, l, gtx.Now)
	}
	return layout.Inset{Top: 10, Bottom: 10, Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.renderer.richText(gtx, p.about, l, animate) }),
			vspace(2),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, caption, token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 1)
			}),
		)
	})
}

// aboutCaption names the card of About: a user's bio, and the description
// of a bot, a channel or a group, as Telegram Desktop names them.
func (p *chatInfo) aboutCaption(l localization.Catalog) string {
	if p.chat.Kind == model.KindUser {
		return l.T("info.about")
	}
	return l.T("info.description")
}

// channelLine is the line under the name of a user's channel: its
// subscribers, then its last post as the chat list words it, but with its
// text whole, custom emoji too.
func channelLine(ch model.PersonalChannel, l localization.Catalog) []model.TextRun {
	var runs []model.TextRun
	if n := ch.Chat.Members; n > 0 {
		runs = append(runs, model.TextRun{Text: l.Count("status.subscribers", n, map[string]string{"count": settingrules.GroupDigits(n)})})
	}
	var post []model.TextRun
	if ch.Post.Service != nil || ch.Post.Text == "" {
		if _, text := l.Preview(ch.Post, ch.Chat.Title, true); text != "" {
			post = append(post, model.TextRun{Text: text})
		}
	} else {
		media := ch.Post
		media.Text = ""
		if _, prefix := l.Preview(media, ch.Chat.Title, true); prefix != "" {
			post = append(post, model.TextRun{Text: prefix + ", "})
		}
		post = append(post, model.TextRuns(ch.Post.Text, ch.Entities)...)
	}
	if len(runs) > 0 && len(post) > 0 {
		runs = append(runs, model.TextRun{Text: " • "})
	}
	return append(runs, post...)
}

// layoutCollectibles are the chips of the collectible usernames, in lines
// as many as they take; a click tells about one. The usernames that are
// not collectible follow them as text, a click copying one, but the one the
// card above shows: with a collectible username put first, the user's own
// is shown here. A link not activated is shown in the edit alone. The edit
// of the links — the order and which of them are active — follows the
// chips, of a channel whose info the account may change.
func (p *chatInfo) layoutCollectibles(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if mine := p.mine(); mine != nil && mine.private && !mine.handle.shown {
		// The account's other usernames tell as much as the one covered
		// in the card above.
		return layout.Dimensions{}
	}
	if p.links.editing {
		return p.layoutLinks(gtx, l)
	}
	var names, plain, inactive []string
	main := p.chatUsername()
	for _, u := range p.profile.Usernames {
		if !u.Active {
			// A link not activated is seen outside the edit as well, an
			// outline beside the active ones.
			if u.Collectible {
				inactive = append(inactive, u.Name)
			}
			continue
		}
		if u.Collectible {
			names = append(names, u.Name)
		} else if u.Name != main {
			plain = append(plain, u.Name)
		}
	}
	// The first assigned collectible may only be visible inside the editor.
	edits := p.linksShown()
	if len(names)+len(plain)+len(inactive) == 0 && !edits {
		return layout.Dimensions{}
	}
	gap := gtx.Dp(8)
	width := gtx.Constraints.Max.X
	gtx.Constraints.Min = image.Point{}
	x, y, line := 0, 0, 0
	for i, name := range append(append(names, plain...), inactive...) {
		macro := op.Record(gtx.Ops)
		var dims layout.Dimensions
		if i < len(names) || i >= len(names)+len(plain) {
			c := p.chips[name]
			if c == nil {
				c = new(folderChip)
				p.chips[name] = c
			}
			dims = c.Layout(gtx, "@"+name, i < len(names), 0)
		} else {
			c := p.plainNames[name]
			if c == nil {
				c = new(widget.Clickable)
				p.plainNames[name] = c
			}
			dims = clickTarget(gtx, c, gtx.Dp(8), func(gtx layout.Context) layout.Dimensions {
				pointer.CursorPointer.Add(gtx.Ops)
				// As tall as the chips, the text in the middle of their line.
				height := gtx.Dp(folderChipHeight)
				macro := op.Record(gtx.Ops)
				text := label(gtx, "@"+name, token.TypestyleLabelLarge, scheme(gtx).SurfaceVariant.OnColor, 1)
				call := macro.Stop()
				offset(gtx, image.Pt(0, (height-text.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
					call.Add(gtx.Ops)
					return text
				})
				return layout.Dimensions{Size: image.Pt(text.Size.X, height)}
			})
		}
		call := macro.Stop()
		if x > 0 && x+dims.Size.X > width {
			x, y = 0, y+line+gap
			line = 0
		}
		offset(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return dims
		})
		x += dims.Size.X + gap
		line = max(line, dims.Size.Y)
	}
	if edits {
		macro := op.Record(gtx.Ops)
		dims := p.layoutLinkButton(gtx, l, false)
		call := macro.Stop()
		if x > 0 && x+dims.Size.X > width {
			x, y = 0, y+line+gap
			line = 0
		}
		offset(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return dims
		})
		x += dims.Size.X + gap
		line = max(line, dims.Size.Y)
	}
	// A lone collectible name has the room beside it, where a hint
	// written by hand points to it.
	if len(names) == 1 && len(plain) == 0 && !edits {
		p.layoutCollectibleHint(gtx, l, x-gap, line, width)
	}
	return layout.Dimensions{Size: image.Pt(width, y+line+gtx.Dp(12))}
}
func (p *chatInfo) visibleKinds() []model.SharedKind {
	if p.own != nil {
		// The account's own sections are there even empty, to tell so.
		return p.kinds
	}
	kinds := make([]model.SharedKind, 0, len(p.kinds))
	for _, kind := range p.kinds {
		if n, known := p.counts[kind]; !known && p.private.id == 0 || n > 0 {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

func (p *chatInfo) status(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if p.loading {
		return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(32), gtx.Dp(32)))
			return p.loader.Layout(gtx, l)
		})
	}
	if p.problem != nil {
		return textButton(gtx, &p.retry, l.T("history.retry"))
	}
	if p.section != "" && len(p.messages) == 0 {
		return label(gtx, l.SharedEmpty(p.section), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 2)
	}
	return layout.Dimensions{}
}
func (p *chatInfo) layoutMedia(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	if p.private.id != 0 {
		return p.layoutPrivateMedia(gtx, l)
	}
	fillRect(gtx, scheme(gtx).SurfaceContainerLow, gtx.Constraints.Max)
	grid := p.section == model.SharedPhotos || p.section == model.SharedVideos || p.section == model.SharedGIFs || p.section == model.SharedStories || p.section == model.SharedStoryArchive
	// The chat's messages are drawn as the chat draws them, in its theme
	// and on its wallpaper; the thumbnails need no wallpaper.
	p.renderer.appearance = nil
	if p.themes != nil && slices.Contains(model.SharedKinds, p.section) && !grid {
		p.renderer.appearance = p.themes
		p.themes.Backdrop(gtx)
		gtx = p.themes.historyContext(gtx)
	}
	if p.section == model.SharedGifts {
		return p.giftsGrid(gtx, l, animate)
	}
	if p.ownPlaylist() {
		return p.layoutOwnPlaylist(gtx, l, animate)
	}
	if grid {
		// The grid's sides are inside the list, whose scrollbar is at the edge.
		margin := p.margin
		p.margin += gtx.Dp(16)
		defer func() { p.margin = margin }()
		return layout.Inset{Top: 12, Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return p.layoutMediaRows(gtx, l, animate, true) })
	}
	return p.layoutMediaRows(gtx, l, animate, false)
}
func (p *chatInfo) layoutMediaRows(gtx layout.Context, l localization.Catalog, animate, grid bool) layout.Dimensions {
	cols := p.gridColumns()
	if p.section == model.SharedGIFs {
		if p.gifCopies == nil {
			p.gifCopies = map[string]int{}
		}
		clear(p.gifCopies)
		for _, m := range p.messages {
			if m.Media != nil {
				p.gifCopies[m.Media.ID]++
			}
		}
	}
	rows := len(p.messages)
	if grid {
		rows = (rows + cols - 1) / cols
	}
	p.dragEvents(gtx, gtx.Constraints.Max.Y)
	defer p.renderer.boundViewer(gtx, animate)()
	dims := p.list.Layout(gtx, rows+1, func(gtx layout.Context, i int) layout.Dimensions {
		return p.inColumn(gtx, func(gtx layout.Context) layout.Dimensions {
			return p.layoutMediaRow(gtx, l, animate, grid, cols, rows, i)
		})
	})
	p.placeFiles(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
	p.dragArea(gtx, gtx.Constraints.Max)
	if p.more && !p.loading && p.problem == nil && p.list.Position.First+p.list.Position.Count >= rows-2 {
		p.load(false)
	}
	return dims
}

// layoutMediaRow is row i of a section of rows, which has a file of the
// section, or a row of its grid of cols; the last, rows, loads more or
// tells the status.
func (p *chatInfo) layoutMediaRow(gtx layout.Context, l localization.Catalog, animate, grid bool, cols, rows, i int) layout.Dimensions {
	if i == rows {
		return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if p.more && !p.loading && p.problem == nil {
				return textButton(gtx, &p.moreButton, l.T("shared.more"))
			}
			return p.status(gtx, l)
		})
	}
	if !grid {
		m := p.messages[i]
		var dims layout.Dimensions
		if p.section == model.SharedLinks {
			dims = p.linkRow(gtx, m, l)
		} else {
			// A playlist's songs have no dates to tell.
			date := p.section != model.SharedSavedMusic && (i == 0 || !sameMessageDay(p.messages[i-1], m))
			dims = p.renderer.row(gtx, m, date, 0, l, animate)
		}
		p.cellInput(gtx, m, dims.Size)
		p.placeRow(i, dims.Size.Y, sharedTile{index: i})
		return dims
	}
	start, end := i*cols, min(len(p.messages), (i+1)*cols)
	gap := gtx.Dp(3)
	width := gtx.Constraints.Max.X
	usable := max(1, width-gap*(cols-1))
	sum := float64(cols)
	aspects := make([]float64, end-start)
	for j := range aspects {
		aspects[j] = 1
	}
	if p.section == model.SharedGIFs {
		usable = max(1, width-gap*(end-start-1))
		sum = 0
		for j, m := range p.messages[start:end] {
			if m.Media != nil && m.Media.Height > 0 {
				aspects[j] = max(.5, min(2.5, float64(m.Media.Width)/float64(m.Media.Height)))
			}
			sum += aspects[j]
		}
	}
	height := max(1, int(float64(usable)/sum))
	if p.section == model.SharedGIFs {
		height = min(height, gtx.Dp(240))
	}
	widths := make([]int, end-start)
	for j := range widths {
		widths[j] = max(1, int(float64(height)*aspects[j]))
		if p.section != model.SharedGIFs {
			widths[j] = max(1, usable/cols)
			if j < usable%cols {
				widths[j]++
			}
		}
	}
	var rowTiles []*gifRowTile
	if p.section == model.SharedGIFs {
		rowTiles = p.gifRow(gtx, p.messages[start:end], widths, height, animate)
	}
	x := 0
	var tiles [8]sharedTile
	placed := tiles[:0]
	for j, m := range p.messages[start:end] {
		w := widths[j]
		r := p.renderer.rows[m.Key.MessageID]
		if r == nil {
			r = &messageRow{}
			p.renderer.rows[m.Key.MessageID] = r
		}
		cell := gtx
		cell.Constraints = layout.Exact(image.Pt(w, height))
		offset(cell, image.Pt(x, 0), func(gtx layout.Context) layout.Dimensions {
			if m.Media == nil {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			}
			// Videos alone need not say they are.
			p.renderer.videoTimeOnly = p.section == model.SharedVideos
			if rowTiles != nil {
				p.renderer.rowTile = rowTiles[j]
			}
			dims := p.renderer.mediaTile(gtx, r, m, image.Pt(w, height), true, l, animate)
			p.renderer.rowTile = nil
			p.selectedMark(gtx, r, m, gtx.Constraints.Max)
			p.cellInput(gtx, m, gtx.Constraints.Max)
			return dims
		})
		placed = append(placed, sharedTile{index: start + j, x0: x, x1: x + w})
		x += w + gap
	}
	p.placeRow(i, height+gap, placed...)
	return layout.Dimensions{Size: image.Pt(width, height+gap)}
}

// gifRow plays the GIFs of a row of the section of GIFs, msgs in tiles
// widths wide and height high, with one FFmpeg, as the picker plays the
// saved ones (chatmedia's GIFRow): a profile's GIFs are as many on a
// screen, and a process for each took the window's time and memory. Where
// hardware decoding is chosen, each goes to the graphics card instead.
//
// Unlike the saved GIFs, a profile's may repeat, and be paused or moved
// along their bars. A row plays each of its GIFs from its own input, and
// each row is a process: a GIF that repeats, in its row or in another,
// plays on its own, all its tiles drawing the one player they share, as
// before rows. One the user paused or moved plays on its own from there
// (chatPage.ownGIFs). Those the row cannot play (a spoiler not revealed,
// one too large to be read whole, autoplay off) play on their own too.
//
// It returns the tiles' parts of the row by msgs' indexes, nil for those
// outside it; nil where no row plays.
func (p *chatInfo) gifRow(gtx layout.Context, msgs []model.Message, widths []int, height int, animate bool) []*gifRowTile {
	media := p.renderer.media
	if media == nil || p.renderer.images == nil {
		return nil
	}
	var gifs []model.Message
	for _, m := range msgs {
		if m.Kind == model.MessageGIF && m.Media != nil && m.Media.Whole() {
			gifs = append(gifs, m)
		}
	}
	// On the graphics card every GIF plays on its own, the repeated ones
	// one stream for all their tiles: all of the row's go there, whatever
	// keeps them out of a row of FFmpeg's.
	if len(gifs) == 0 || media.HardwareGIFs(gifs) {
		return nil
	}
	var in []model.Message
	var inWidths, at []int
	for j, m := range msgs {
		if m.Kind != model.MessageGIF || m.Media == nil || !m.Media.Whole() || m.Media.LocalPreview != nil ||
			!mediaAutoplays(gtx, m, animate) || media.GIFPaused(m) ||
			p.gifCopies[m.Media.ID] > 1 || p.renderer.ownGIFs[m.Media.ID] {
			continue
		}
		if r := p.renderer.rows[m.Key.MessageID]; m.MediaSpoiler && (r == nil || !r.mediaRevealed || !r.mediaReveal.started.IsZero()) {
			continue
		}
		in, inWidths, at = append(in, m), append(inWidths, widths[j]), append(at, j)
	}
	if len(in) == 0 {
		return nil
	}
	media.SetAutomatic(true)
	picture, plays := media.GIFRow(in, inWidths, height)
	media.SetAutomatic(false)
	if !plays {
		return nil
	}
	played := media.GIFRowPosition(in, inWidths, height)
	tiles := make([]*gifRowTile, len(msgs))
	x := 0
	for i, j := range at {
		tile := &gifRowTile{picture: picture, x: x}
		if long := in[i].Media.Duration; long > 0 {
			tile.position = played % long
		}
		tiles[j] = tile
		x += inWidths[i]
	}
	return tiles
}

// gifRowTile is a tile's part of the picture of its row of GIFs: the row's
// picture, nil while it loads, where the tile starts in it, and where in
// its loop the row plays the tile's GIF, for its time and bar.
type gifRowTile struct {
	picture  *image.RGBA
	x        int
	position time.Duration
}

// collectionKind is whether the section of kind is one of Telegram's
// collections, paged by a cursor of their own, rather than of messages.
func collectionKind(kind model.SharedKind) bool {
	switch kind {
	case model.SharedStories, model.SharedStoryArchive, model.SharedSavedMusic, model.SharedGifts, model.SharedGroups:
		return true
	}
	return false
}

func sameMessageDay(a, b model.Message) bool {
	return a.Date.Local().Format("2006-01-02") == b.Date.Local().Format("2006-01-02")
}

var sharedIcons = map[model.SharedKind]wdk.IconWidget{
	model.SharedPhotos: wdk.RequireIconWidget(icons.ImagePhoto), model.SharedVideos: wdk.RequireIconWidget(icons.AVVideocam),
	model.SharedFiles: wdk.RequireIconWidget(icons.EditorInsertDriveFile), model.SharedMusic: wdk.RequireIconWidget(icons.HardwareHeadset),
	model.SharedLinks: wdk.RequireIconWidget(icons.ContentLink), model.SharedVoice: wdk.RequireIconWidget(icons.AVMic),
	model.SharedPolls: wdk.RequireIconWidget(icons.SocialPoll), model.SharedGIFs: wdk.RequireIconWidget(icons.ActionGIF),
	model.SharedSaved: iconSaved, model.SharedStories: iconPlayCircle,
	model.SharedStoryArchive: wdk.RequireIconWidget(icons.ContentArchive),
	model.SharedGifts:        wdk.RequireIconWidget(icons.ActionCardGiftcard), model.SharedGroups: iconGroups,
}

// chatUsername is the open chat's public username, when it has one.
func (p *chatInfo) chatUsername() string {
	if mine := p.mine(); mine != nil {
		return mine.me.Username
	}
	if p.usernames == nil || p.chat.ID == 0 {
		return ""
	}
	return p.usernames.Username(p.chat.ID)
}

// registrationMonthSpread is how far from its estimate a registration may
// be for the info to tell its month rather than its year alone.
const registrationMonthSpread = 92 * 24 * time.Hour

// userIDText is the ID of a user or a bot, the first of the details; empty
// for another chat.
func (p *chatInfo) userIDText() string {
	switch {
	case p.chat.ID == 0:
		return ""
	case p.channelLike():
		// As Telegram's tools tell it: -100 and the channel's number.
		return strconv.FormatInt(p.chat.ID, 10)
	case p.chat.ID < 0 || p.chat.Kind != model.KindUser && p.chat.Kind != model.KindBot:
		return ""
	}
	return strconv.FormatInt(p.chat.ID, 10)
}

// channelLike is whether the chat is a channel of Telegram's, a broadcast
// one or a supergroup (a group with an ID of a channel's, -100 and its
// number), unlike a group of the old kind.
func (p *chatInfo) channelLike() bool {
	return p.chat.Kind == model.KindChannel || p.chat.Kind == model.KindGroup && p.chat.ID <= -1000000000000
}

// channelCreated is when a channel or a supergroup was created, from its
// first message, which Telegram makes a service message of the creation;
// false while it is on its way, and for one whose first message is
// something else. A supergroup that was a group before has the message of
// the move (Telegram's channelMigrateFrom, which the history hides) in its
// place, from the day it became one.
func (p *chatInfo) channelCreated() (time.Time, bool) {
	if p.lookup == nil || !p.channelLike() || p.chat.ID == 0 {
		return time.Time{}, false
	}
	m, state := p.lookup.LookupMessage(p.chat.ID, 1)
	if state != model.LookupFound || m.Service == nil || m.Service.Kind != model.ServiceCreateChannel && m.Service.Kind != model.ServiceHidden || m.Date.IsZero() {
		return time.Time{}, false
	}
	return m.Date, true
}

// phoneText is a user's phone number as it is read, "+7 900 123 45 67",
// empty when the profile tells none.
func (p *chatInfo) phoneText() string {
	if mine := p.mine(); mine != nil {
		return countries.Format(countries.Digits(mine.me.Phone))
	}
	return countries.Format(countries.Digits(p.profile.Phone))
}

// detailTexts are the rows of the chat's details: when a user registered
// or a channel or supergroup was created, and where the chat's photo is kept; empty when
// not known.
func (p *chatInfo) detailTexts(l localization.Catalog) (registration, dataCenter string) {
	if p.chat.ID == 0 {
		return "", ""
	}
	if at, ok := p.channelCreated(); ok {
		registration = at.Local().Format("02.01.2006")
	}
	mine := p.mine()
	if mine != nil {
		dataCenter = dataCenterText(mine.me.DC)
	}
	if p.details == nil {
		return registration, dataCenter
	}
	if p.chat.Kind == model.KindUser || p.chat.Kind == model.KindBot {
		at, how, spread := model.RegisteredAround(p.chat.ID)
		key := map[model.Registration]string{model.RegisteredAbout: "info.registered_about", model.RegisteredBefore: "info.registered_before", model.RegisteredAfter: "info.registered_after"}[how]
		// The month only where the known accounts around tell it.
		date := at.Local().Format("01.2006")
		if spread > registrationMonthSpread {
			date = at.Local().Format("2006")
		}
		registration = l.Format(key, map[string]string{"date": date})
	}
	if mine == nil {
		dataCenter = dataCenterText(p.details.ChatDetails(p.chat.ID).PhotoDC)
	}
	return registration, dataCenter
}

// dataCenterText names data center dc, "DC 2, Amsterdam"; empty for 0.
func dataCenterText(dc int) string {
	if dc <= 0 {
		return ""
	}
	text := "DC " + strconv.Itoa(dc)
	if name := model.DataCenterName(dc); name != "" {
		text += ", " + name
	}
	return text
}

// layoutAvatar draws the chat's avatar in the cover; a click on it shows
// the photo in the viewer.
func (p *chatInfo) layoutAvatar(gtx layout.Context, scale float32) layout.Dimensions {
	if p.drawAvatar == nil {
		return layout.Dimensions{}
	}
	gtx.Constraints.Min = image.Point{}
	dims := p.avatar.layout(gtx, scale, func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		return p.drawAvatar(gtx, p.chat.ID, p.chat.Kind, p.chat.Title, pageAvatarSize)
	})
	p.layoutPhotoHold(gtx, dims.Size)
	return dims
}

func (p *chatInfo) sectionCard(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	kinds := p.visibleKinds()
	if len(kinds) == 0 {
		return layout.Dimensions{}
	}
	return p.cardHeights[3].Card(gtx, func(gtx layout.Context) layout.Dimensions {
		rows := make([]layout.FlexChild, 0, len(kinds))
		for _, kind := range kinds {
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				// While counting, the ring of the status above tells so.
				subtitle := ""
				if n, ok := p.counts[kind]; ok {
					subtitle = l.SharedCount(kind, n)
				}
				return p.sections[kind].Layout(gtx, sharedIcons[kind], l.T("shared."+string(kind)), subtitle)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	}, 6)
}
