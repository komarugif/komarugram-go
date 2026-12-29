// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// The UI owns the snapshot. Background operations only read store and id.
type secretConversation struct {
	restored bool
	// ready is whether something can be sent: not in a chat closed.
	ready      bool
	store      secretStore
	id         int64
	history    model.History
	language   string
	readOutbox model.MessageID
	unread     map[model.MessageID]int
	timers     map[model.MessageID]secretCountdown
	erased     map[model.MessageID]bool
	forget     []string
}

var _ model.ConversationStore = (*secretConversation)(nil)
var _ model.ErasedMessages = (*secretConversation)(nil)
var _ model.ComposerStore = (*secretConversation)(nil)
var _ model.StickerSetStore = (*secretConversation)(nil)
var _ model.StickerSetCache = (*secretConversation)(nil)
var _ model.LocalEmojiFilter = (*secretConversation)(nil)

// Expose the public catalogue to the regular pack dialog. It takes only
// a set reference, independently of the peer and the private history.
func (s *secretConversation) StickerSet(ctx context.Context, ref model.StickerSetRef) (model.StickerSet, error) {
	if store, ok := s.store.(model.StickerSetStore); ok {
		return store.StickerSet(ctx, ref)
	}
	return model.StickerSet{}, secretchat.ErrUnsupported
}
func (s *secretConversation) CachedStickerSet(ctx context.Context, ref model.StickerSetRef) (model.StickerSet, bool) {
	if cache, ok := s.store.(model.StickerSetCache); ok {
		return cache.CachedStickerSet(ctx, ref)
	}
	return model.StickerSet{}, false
}
func (s *secretConversation) SetStickerSetInstalled(ctx context.Context, ref model.StickerSetRef, installed bool) error {
	if store, ok := s.store.(model.StickerSetStore); ok {
		return store.SetStickerSetInstalled(ctx, ref, installed)
	}
	return secretchat.ErrUnsupported
}

// CustomEmoji asks for the document of a custom emoji as any chat does: by its
// id, with nothing of the message or the chat it is in.
func (s *secretConversation) CustomEmoji(ctx context.Context, id int64) (model.Message, error) {
	if store, ok := s.store.(interface {
		CustomEmoji(context.Context, int64) (model.Message, error)
	}); ok {
		return store.CustomEmoji(ctx, id)
	}
	return model.Message{}, secretchat.ErrUnsupported
}

func (s *secretConversation) HidesCustomEmoji(chat, document int64) bool {
	filter, ok := s.store.(model.LocalEmojiFilter)
	return ok && filter.HidesCustomEmoji(chat, document)
}

func (s *secretConversation) CannotSendPaid(chat int64, emoji bool) bool {
	filter, ok := s.store.(model.LocalEmojiFilter)
	return ok && filter.CannotSendPaid(chat, emoji)
}

type secretMediaStore interface {
	SecretFiles(context.Context, int64, model.OutgoingMessage) ([]secretchat.Message, error)
	SecretMedia(context.Context, model.Message) ([]byte, error)
	SecretPicker(context.Context, model.PickerTab) (model.PickerPage, error)
}

func (s *secretConversation) History(id int64) model.History {
	if id != s.id {
		return model.History{}
	}
	return s.history
}
func (s *secretConversation) HistorySince(id int64, revision uint64) (model.History, bool) {
	h := s.History(id)
	if h.Revision == revision && revision != 0 {
		h.Messages = nil
		return h, false
	}
	return h, true
}

func (s *secretConversation) MessageErased(key model.MessageKey) bool {
	return key.ChatID == s.id && s.erased[key.MessageID]
}

// The inbox supplies the whole history. No remote paging, persistent
// viewport or shared layout cache belongs to this page.
func (*secretConversation) OpenChat(int64)                                               {}
func (*secretConversation) LoadOlder(int64)                                              {}
func (*secretConversation) LoadNewer(int64)                                              {}
func (*secretConversation) Viewport(int64) (model.Viewport, bool)                        { return model.Viewport{}, false }
func (*secretConversation) SaveView(model.Viewport, []model.MessageLayout)               {}
func (*secretConversation) Layouts(int64, model.RenderEnvironment) []model.MessageLayout { return nil }
func (s *secretConversation) Media(ctx context.Context, m model.Message) ([]byte, error) {
	files, ok := s.store.(secretMediaStore)
	if !ok || m.Key.ChatID != s.id && m.Key.ChatID != 0 {
		return nil, secretchat.ErrUnsupported
	}
	return files.SecretMedia(ctx, m)
}
func (s *secretConversation) Picker(ctx context.Context, req model.PickerRequest) (model.PickerPage, error) {
	files, ok := s.store.(secretMediaStore)
	if !ok {
		return model.PickerPage{}, nil
	}
	page, err := files.SecretPicker(ctx, req.Tab)
	if err != nil {
		return model.PickerPage{}, err
	}
	page.Next, page.Stale = "", false
	if q := strings.ToLower(strings.TrimSpace(req.Query)); q != "" {
		var found []model.PickerItem
		match := func(title string, items []model.PickerItem) {
			for _, item := range items {
				if strings.Contains(strings.ToLower(title+" "+item.Emoji+" "+item.Keywords), q) {
					found = append(found, item)
				}
			}
		}
		match("", page.Items)
		for _, pack := range page.Packs {
			match(pack.Title, pack.Items)
		}
		page.Items = found
	}
	return page, nil
}

const privateSendKinds = model.SendText | model.SendAttachments | model.SendVoice | model.SendRoundVideo | model.SendSticker

func (s *secretConversation) SendPermissions(id int64) model.SendPermissions {
	return model.SendPermissions{Unavailable: id != s.id || !s.ready, Default: model.SendAll &^ privateSendKinds}
}
func (s *secretConversation) Send(ctx context.Context, id int64, m model.OutgoingMessage) error {
	if id != s.id || model.SecretChatID(id) == 0 || m.InlineChoice() != nil || m.Story != nil || len(m.Tasks) != 0 {
		return secretchat.ErrOperation
	}
	if enabled, _, _ := s.store.SecretStatus(); !enabled || !s.store.SecretHasInbox() {
		return secretchat.ErrOperation
	}
	// A paid emoji of an account without Premium goes as the field shows it:
	// Telegram, which sees nothing here, would not refuse it.
	m.Entities = slices.DeleteFunc(slices.Clone(m.Entities), func(e model.Entity) bool {
		return e.Kind == model.EntityEmoji && s.HidesCustomEmoji(id, e.DocumentID)
	})
	// What was sent goes though the user leaves the chat, or the window
	// locks: the page's composer ends with the page.
	ctx = context.WithoutCancel(ctx)
	var messages []secretchat.Message
	var err error
	if m.Path != "" || m.Files != nil || m.Item != nil {
		files, ok := s.store.(secretMediaStore)
		if !ok {
			return secretchat.ErrUnsupported
		}
		messages, err = files.SecretFiles(ctx, id, m)
	} else {
		if strings.TrimSpace(m.Text) == "" || m.Voice != nil || m.Round != nil {
			return secretchat.ErrOperation
		}
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		messages, err = s.store.SecretMessages(ctx, id, secretchat.Operation{Kind: secretchat.SendText, WebPage: m.WebPage, Silent: m.Silent, Text: m.Text, Entities: m.Entities, ReplyTo: int(m.ReplyTo)})
	}
	// After local commit the outbox owns the message. Retry its stored
	// packet via the message menu, never submit the same text a second time.
	if len(messages) == 0 {
		return err
	}
	return nil
}

// inChat is whether the page shows a conversation, one closed by the other
// side included.
func (p *secretPage) inChat() bool { return p.screen == "chat" && p.state.Readable }

// prompting is whether a question or a list of the page's fills the window,
// and may give way to what the user asks for elsewhere.
func (p *secretPage) prompting() bool {
	return p.screen != "" && !p.inChat() && (p.setup == nil || !p.setup.running)
}

// Neither the phone book nor a map provider sees a private conversation.
func privateCard(action int, first, second string) (secretchat.Upload, bool) {
	first, second = strings.TrimSpace(first), strings.TrimSpace(second)
	var u secretchat.Upload
	switch action {
	case attachContact:
		number := strings.TrimPrefix(second, "+")
		if first == "" || len(first) > 512 || len(number) == 0 || len(number) > 32 || strings.Trim(number, "0123456789") != "" {
			return u, false
		}
		u.Contact = &model.Contact{FirstName: first, Phone: second}
	case attachPlace:
		lat, e1 := strconv.ParseFloat(strings.ReplaceAll(first, ",", "."), 64)
		lon, e2 := strconv.ParseFloat(strings.ReplaceAll(second, ",", "."), 64)
		if e1 != nil || e2 != nil || !(math.Abs(lat) <= 90 && math.Abs(lon) <= 180) {
			return u, false
		}
		u.Place = &model.Place{Lat: lat, Long: lon}
	default:
		return u, false
	}
	return u, true
}

// privateCardReady tells whether the form's contact or place may go.
func (c *messageComposer) privateCardReady(p *secretPage) bool {
	_, ok := privateCard(c.form-1, c.title.Text(), c.path.Text())
	return ok && p.provisioned && p.results == nil && !c.draft(c.chat).sending
}

func (c *messageComposer) sendPrivateCard(p *secretPage, silent bool) {
	u, ok := privateCard(c.form-1, c.title.Text(), c.path.Text())
	if !ok || !c.privateCardReady(p) {
		return
	}
	op := secretchat.Operation{Kind: secretchat.SendFiles, Silent: silent, Files: []secretchat.Upload{u}}
	d := c.draft(c.chat)
	if d.reply != nil {
		op.ReplyTo = int(d.reply.Key.MessageID)
		d.reply = nil
	}
	p.begin(secretchat.List, op)
	c.form = 0
}

func (c *messageComposer) privateForm(gtx layout.Context, l localization.Catalog, p *secretPage, action int) layout.Dimensions {
	first, second := "contact_name", "phone"
	if action == attachPlace {
		first, second = "latitude", "longitude"
	}
	return layout.UniformInset(16).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T("composer."+attachActionID[action]), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 1)
			}), vspace(12),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return flatEditor(gtx, &c.title, l.T("secret_chat."+first))
			}), vspace(8),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return flatEditor(gtx, &c.path, l.T("secret_chat."+second))
			}), vspace(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &c.cancelForm, l.T("composer.cancel"))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						ready := c.form == action+1 && c.privateCardReady(p)
						if c.confirm.Clicked(gtx) && ready {
							c.sendPrivateCard(p, false)
						}
						if !ready {
							gtx = gtx.Disabled()
						}
						return c.sendMenu.button(gtx, &c.confirm, l.T("composer.send"))
					}))
			}))
	})
}

// A hidden history must not replay expired messages on return.
func (p *secretPage) hideEffects() {
	p.cancelOpening()
	if p.page != nil {
		p.page.dropLeaving()
		p.skipMotion = true
	}
}

func (p *secretPage) dropViewer() {
	if p.viewer != nil {
		p.viewer.Destroy()
		for _, m := range []*chatmedia.Manager{p.viewer.full, p.viewer.mid, p.viewer.thumbs} {
			m.Wipe(wipeAfter)
		}
		p.viewer = nil
		p.page.tileViewer = nil
	}
}

func (p *secretPage) closeHistory() {
	p.cancelOpening()
	p.dropViewer()
	if page := p.page; page != nil {
		p.saveDraft(layout.Context{}, true)
		p.draftLoaded, p.keptDraft, p.saveAt = false, nil, time.Time{}
		p.page = nil
		page.dropLeaving()
		page.Close()
		if page.media != nil {
			page.media.Wipe(wipeAfter)
		}
		// The textures go with the pictures: those of the other chats are
		// made again as they are drawn.
		if page.images != nil {
			page.images.Release()
		}
	}
	if p.data != nil {
		clear(p.data.history.Messages)
		p.data.history = model.History{}
		p.data = nil
	}
	for i := range p.messages {
		wipeMessage(&p.messages[i])
	}
	p.messages = nil
	p.readThrough = 0
}

func (p *secretPage) selectPage(a *App) {
	if a.selected == 0 && a.section.kind == sectionAll && a.thread == nil {
		return
	}
	// Keep cloud shortcuts, automatic reads and history jumps off the
	// previous selection. The private page has its own lifetime.
	if a.window != nil {
		a.leaveCloudChat()
	}
	a.section = section{kind: sectionAll}
	a.selected = 0
}

func (p *secretPage) busy(a *App) bool {
	if a.chatDialogShown() || a.chats != nil && a.chats.menu.open {
		// Over the list beside the chat: Escape is theirs.
		return true
	}
	if a.info != nil && a.info.visible || a.viewer != nil && a.viewer.open || p.viewer != nil && p.viewer.open {
		return true
	}
	if p.page == nil {
		return false
	}
	c := p.page.composer
	return p.page.deletion.modal.Shown() || p.page.stickers.modal.Shown() || p.page.emojiPacks.modal.Shown() || p.page.chatSearch.open || p.page.messageMenu.open || p.page.chatMenu.open || c.fieldMenu.open || c.sendMenu.open || c.sendConfirm.modal.Shown() || c.consent.modal.Shown() || p.page.linkModal.Shown() || c.link.modal.Shown() || c.files.Shown() || c.attachOpen || c.pickerOpen || c.form != 0 || c.control.phase != recordIdle
}

func (p *secretPage) showProfile(a *App) {
	if a.info == nil || p.chat.SecretPeer == 0 {
		return
	}
	c, ok := chatByID(a.store.Chats(), p.chat.SecretPeer)
	if !ok {
		c = model.Chat{ID: p.chat.SecretPeer, Kind: model.KindUser, Title: p.chat.Title}
	}
	a.info.Open(c)
}

func (p *secretPage) messageAction(gtx layout.Context, action menuAction, msg model.Message) {
	if p.randomID(msg.Key.MessageID) == 0 {
		return
	}
	switch action {
	case actionDelete:
		p.page.openDeleteParts(gtx, []model.Message{msg}, model.MessageRights{Delete: true, Everyone: true})
	case actionRetryOutgoing:
		p.begin(secretchat.Retry, secretchat.Operation{})
	}
}

func (p *secretPage) randomID(id model.MessageID) int64 {
	for _, m := range p.messages {
		if model.MessageID(m.LocalID) == id {
			return m.RandomID
		}
	}
	return 0
}

// Resolve the sorted selection against the live transcript. A timer or
// the peer can remove messages while the dialog is open.
func (p *secretPage) deleteMessages(d *messageDeletion) {
	if !p.online && !p.provisioned || p.results != nil || d.chat != p.chat.ID || len(d.ids) == 0 {
		return
	}
	ids := make([]int64, 0, len(d.ids))
	for _, m := range p.messages {
		if _, ok := slices.BinarySearch(d.ids, model.MessageID(m.LocalID)); ok {
			ids = append(ids, m.RandomID)
		}
	}
	if len(ids) != len(d.ids) {
		d.modal.Hide()
		return
	}
	d.busy = true
	p.begin(secretchat.List, secretchat.Operation{Kind: secretchat.Delete, RandomIDs: ids})
}

func (p *secretPage) prepare(a *App, gtx layout.Context, l localization.Catalog) {
	p.expire(gtx)
	if p.page == nil {
		p.data = &secretConversation{store: p.store, id: p.chat.ID, ready: p.state.Ready}
		h := newChatPage(p.data, p.invalidate)
		h.secret = p
		h.images = &a.images
		h.kind = model.KindSecret
		h.setTouch(&a.touch)
		h.media.SetPrivate()
		if a.window != nil {
			a.dressPage(h, a.window)
			// A player of its own: neither the music window nor the system's
			// media controls are told what plays here.
			a.tuneAudio(h.audio)
			p.pauseMusic = a.music.player.pause
		}
		h.openPhoto = func(m model.Message) { p.showMedia(a, m, -1, false) }
		h.openAlone = func(m model.Message) { p.showMedia(a, m, -1, true) }
		h.openGIF = h.openPhoto
		h.openVideo = func(m model.Message, at time.Duration) { p.showMedia(a, m, at, false) }
		p.page = h
		p.refresh = true
	}
	s := p.data
	s.ready = p.state.Ready
	if !p.refresh && s.language == string(l.Language()) {
		return
	}
	p.refresh = false
	s.language = string(l.Language())
	s.history.Revision++
	s.readOutbox = 0
	messages := make([]model.Message, len(p.messages))
	// Resolve against the visible snapshot too. TTLs can expire between
	// database reads, including while the account is offline.
	visible := make(map[int]bool, len(messages))
	s.unread = make(map[model.MessageID]int)
	clear(s.timers)
	for _, v := range p.messages {
		visible[v.LocalID] = true
		if v.Expires > 0 && v.TimedMedia() {
			if s.timers == nil {
				s.timers = make(map[model.MessageID]secretCountdown)
			}
			s.timers[model.MessageID(v.LocalID)] = secretCountdown{time.Unix(v.Expires, 0), v.TTL}
		}
		if !v.Outgoing && !v.Read {
			s.unread[model.MessageID(v.LocalID)] = v.Date
		}
	}
	if d := &p.page.deletion; d.modal.Shown() && !d.modal.closing && !d.busy {
		d.ids = slices.DeleteFunc(d.ids, func(id model.MessageID) bool { return !visible[int(id)] })
		if len(d.ids) == 0 {
			d.modal.Close()
		}
	}
	// This is a complete transcript. Missing IDs were deleted locally,
	// removed by the peer or expired, never paged out of the viewport.
	for _, old := range s.history.Messages {
		if visible[int(old.Key.MessageID)] {
			continue
		}
		if s.erased == nil {
			s.erased = make(map[model.MessageID]bool)
		}
		s.erased[old.Key.MessageID] = true
		if old.Media != nil {
			s.forget = append(s.forget, old.Media.ID)
		}
	}
	if len(s.forget) != 0 {
		if files := p.page.files; files != nil && !files.shared {
			files.Close()
			p.page.files = nil
		}
		// A timed item has no gallery neighbours. Keep it on screen when
		// another attachment expires, dropping any older cached pictures.
		if v := p.viewer; v != nil && v.open && visible[int(v.current)] && s.timers[v.current].ttl > 0 {
			v.full.Forget(s.forget)
			v.mid.Forget(s.forget)
			v.thumbs.Forget(s.forget)
		} else {
			p.dropViewer()
		}
		if current, _, _, ok := p.page.audio.current(); ok && !visible[int(current.Key.MessageID)] {
			p.page.audio.stop()
		}
	}
	if draft := p.page.composer.drafts[s.id]; draft != nil && draft.reply != nil && !visible[int(draft.reply.Key.MessageID)] {
		draft.reply = nil
		p.page.composer.replies = replyBar{}
	}
	for i, v := range p.messages {
		id := model.MessageID(v.LocalID)
		m := model.Message{Key: model.MessageKey{ChatID: s.id, MessageID: id}, Outgoing: v.Outgoing, NoForwards: true, Kind: model.MessageText, Text: v.Text, Date: time.Unix(int64(v.Date), 0), ContentRevision: s.history.Revision}
		if visible[v.ReplyTo] {
			m.ReplyToMessageID = model.MessageID(v.ReplyTo)
		}
		if !v.Outgoing {
			m.SenderID = p.chat.SecretPeer
		}
		if v.UnsupportedMedia {
			m.Text = l.T("secret_chat.media")
			if v.Text != "" {
				m.Text += "\n\n" + v.Text
			}
		} else if v.Outgoing || v.Read || v.TTL == 0 {
			m.Entities = v.Entities
			// Telegram may send a plain URL without an explicit URL entity.
			// Recognising one is local and never starts a preview request.
			if len(m.Entities) == 0 && strings.Contains(m.Text, ".") {
				for _, e := range model.PlainEntities(m.Text) {
					if e.Kind == model.EntityURL {
						m.Entities = append(m.Entities, e)
					}
				}
			}
		}
		if !v.Outgoing && !v.Read && v.TTL > 0 {
			m.Text = l.T("secret_chat.hidden")
		} else if a := v.Attachment; a != nil {
			m.Kind, m.Media, m.Contact, m.Place, m.GroupedID = a.Kind, a.Media, a.Contact, a.Place, a.Group
			// Keep short-lived media covered in history, even after viewing.
			m.MediaSpoiler = v.TimedMedia()
			if a.WebPage != nil {
				m.WebPage = a.WebPage
				m.Kind = model.MessageText
			}
			if a.Screenshot {
				m.Kind, m.Text = model.MessageService, l.T("secret_chat.screenshot")
			}
		}
		if v.Timer != nil {
			m.Kind = model.MessageService
			m.Service = &model.ServiceAction{Kind: model.ServiceTTL, Count: int64(*v.Timer)}
		}
		if v.Outgoing && v.Read && v.Timer == nil {
			s.readOutbox = max(s.readOutbox, id)
		}
		if v.Outgoing && v.Date == 0 {
			m.Date = gtx.Now
			m.Sending = true
			// It waits, unless the chat is closed or its sending has stopped.
			// Without a connection it goes on by itself.
			if p.state.Kept || p.state.Stuck && p.online {
				m.SendError = l.T("secret_chat.not_sent")
			}
		}
		if v.Delivered && v.Outgoing && !v.Read {
			m.LocalStatus = l.T("secret_chat.delivered")
		}
		if _, counted := s.timers[id]; counted {
			// Its picture, or its recording's time, counts down.
		} else if v.Expires > 0 {
			m.ExpiresAt, m.LifeTime = time.Unix(v.Expires, 0), v.TTL
		} else if v.TTL > 0 {
			if m.LocalStatus != "" {
				m.LocalStatus += " · "
			}
			m.LocalStatus += secretDuration(l, v.TTL)
		}
		// Appending or acknowledging one message should not invalidate the
		// layout and text shaping of the entire conversation.
		if i < len(s.history.Messages) {
			old := s.history.Messages[i]
			if old.Key == m.Key && old.Kind == m.Kind && old.GroupedID == m.GroupedID && old.ReplyToMessageID == m.ReplyToMessageID && old.Text == m.Text && old.LocalStatus == m.LocalStatus && old.ExpiresAt.Equal(m.ExpiresAt) && old.SendError == m.SendError && old.Sending == m.Sending && (m.Sending || old.Date.Equal(m.Date)) {
				m.ContentRevision, m.Date = old.ContentRevision, old.Date
			}
		}
		messages[i] = m
		// Track the tile and window coordinates before the first click.
		// The ordinary viewer must never receive a private thumbnail.
		if p.viewer == nil && (m.Kind == model.MessagePhoto || m.Kind == model.MessageVideo || m.Kind == model.MessageGIF) {
			p.mediaViewer(a)
		}
	}
	s.history.Messages = messages
	p.restoreDraft(messages)
	if search := &p.page.chatSearch; search.open && search.query != "" {
		search.searchPrivate(messages)
	}
}

func (p *secretPage) mediaViewer(a *App) *mediaViewer {
	if p.viewer == nil {
		v := newMediaViewer(p.data, &a.images, p.invalidate)
		page := p.page
		v.window = a.window
		v.full.SetPrivate()
		v.mid.SetPrivate()
		v.thumbs.SetPrivate()
		v.play = func(gtx layout.Context, m model.Message, start time.Duration, l localization.Catalog) {
			page.playFromViewer(gtx, v, page.media, m, start, l)
		}
		if a.preferences != nil {
			v.configureDecoders = func() {
				g := a.preferences.Global()
				configureViewerDecoders(v, stickersInSandbox(g.StickerPlayer), !systemMP4(g.AnimationPlayer), g.FFmpegPath)
			}
			v.video.setVolume(float64(a.preferences.Global().AudioVolume)/100, false)
		}
		v.videoEngine = p.page.videoEngine
		v.ffmpeg = p.page.composer.ffmpegPath
		v.pauseAudio = func() {
			page.audio.pause()
			if p.pauseMusic != nil {
				p.pauseMusic()
			}
		}
		v.overlays = p.page.overlays
		p.viewer = v
		page.tileViewer = v
	}
	return p.viewer
}

func (p *secretPage) layoutConversation(a *App, gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	p.prepare(a, gtx, l)
	h := p.page
	animate = animate && !p.skipMotion && !a.outOfSight
	p.skipMotion = a.outOfSight
	// Give the deletion effect this frame to record already decoded
	// pictures. Neither the decoder nor the cache is needed afterwards.
	if s := p.data; len(s.erased) != 0 {
		defer func() {
			h.media.Forget(s.forget)
			s.erased, s.forget = nil, nil
		}()
	}
	if h.takesFiles() && (p.viewer == nil || !p.viewer.open) {
		a.drop.page = h
	}
	defer mediaFrame(gtx, h.media)()
	c := p.chat
	c.ReadOutbox = p.data.readOutbox
	c.Title = secretTitle(l, c)
	draw := func(gtx layout.Context, _ int64, _ model.ChatKind, title string, size unit.Dp) layout.Dimensions {
		if a.avatars != nil {
			return a.layoutAvatar(gtx, c.SecretPeer, model.KindUser, title, size)
		}
		return avatar(gtx, c.SecretPeer, model.KindUser, title, size)
	}
	return layoutChatPage(gtx, c, l, draw, nil, a.returnButton(), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.notice(gtx, l) }),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				dims := h.Layout(gtx, c, l, animate)
				p.visible(gtx)
				p.saveDraft(gtx, false)
				return dims
			}))
	}, h)
}

func (p *secretPage) notice(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	text, col := "device", sc.SurfaceVariant.OnColor
	switch {
	case p.state.Kept:
		text = "closed_hint"
	case p.state.Unsupported:
		text, col = "unsupported", sc.Error.Color
	case !p.online:
		text = "queued"
	case p.problem != "":
		text, col = p.problem, sc.Error.Color
	case p.state.Stuck:
		text, col = "failed", sc.Error.Color
	}
	// The history paints only its own bounds. Extend its opaque surface
	// under the whole notice, including wrapped text and button padding.
	record := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 16, Right: 10, Top: 3, Bottom: 3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if o := p.opening; o != nil && o.ready != nil && o.message.Media != nil {
					gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(uploadRedraw)})
					return label(gtx, transferText(o.progress.Load(), o.message.Media.Size), token.TypestyleBodySmall, col, 1)
				}
				return label(gtx, l.T("secret_chat."+text), token.TypestyleBodySmall, col, 0)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !p.online {
					return layout.Dimensions{}
				}
				if o := p.opening; o != nil && o.ready != nil {
					if o.stop.Clicked(gtx) {
						p.cancelOpening()
					}
					return textButton(gtx, &o.stop, l.T("history.cancel"))
				}
				if text == "failed" {
					return textButton(gtx, &p.again, l.T("composer.retry"))
				}
				if p.chat.Unread > 0 {
					return textButton(gtx, &p.read, l.T("secret_chat.read"))
				}
				if !p.state.Ready {
					return layout.Dimensions{}
				}
				return textIconButton(gtx, &p.timer, secretDuration(l, p.state.TTL), sc.Primary.Color, iconHistory)
			}))
	})
	content := record.Stop()
	fillRect(gtx, sc.SurfaceContainerLow, dims.Size)
	content.Add(gtx.Ops)
	return dims
}

func (p *secretPage) visible(gtx layout.Context) {
	previous := p.readThrough
	p.readThrough = 0
	pos := p.page.list.Position
	first := pos.First - len(p.page.above)
	for i := max(first, 0); i < min(first+pos.Count, len(p.page.messages)); i++ {
		m := p.page.messages[i]
		p.readThrough = max(p.readThrough, p.data.unread[m.Key.MessageID])
		for _, part := range m.Attachments {
			p.readThrough = max(p.readThrough, p.data.unread[part.Key.MessageID])
		}
	}
	if p.readThrough > 0 && previous != p.readThrough {
		gtx.Execute(op.InvalidateCmd{})
	}
}

// wipeAfter is how long the pictures of a chat left are kept: the frames
// that show it going may still draw them.
const wipeAfter = time.Second

// wipeMessage forgets what m says. Its text is left to the collector, as strings
// are; what is bytes is overwritten.
func wipeMessage(m *secretchat.Message) {
	if a := m.Attachment; a != nil && a.Media != nil {
		clear(a.Media.Preview)
		clear(a.Media.Waveform)
	}
	*m = secretchat.Message{}
}

// mayKeep reports whether m may be copied and saved: a secret chat keeps
// its messages from being forwarded, as Telegram for Android does, and a
// timed attachment from being kept.
func mayKeep(m model.Message) bool {
	return !m.NoForwards || model.IsSecretDialog(m.Key.ChatID) && !m.MediaSpoiler
}
