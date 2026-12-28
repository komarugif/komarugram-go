// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"strings"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// A conversation scoped to one dialog. Only Send runs off the window
// goroutine. Its dependencies are immutable and it has no cloud fallback.
type secretConversation struct {
	store      secretStore
	id         int64
	history    model.History
	language   string
	readOutbox model.MessageID
}

var _ model.ConversationStore = (*secretConversation)(nil)
var _ model.MessageSender = (*secretConversation)(nil)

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

// The inbox supplies the whole history. No remote paging, persistent
// viewport, shared layout cache or media resolver belongs to this page.
func (*secretConversation) OpenChat(int64)                                               {}
func (*secretConversation) LoadOlder(int64)                                              {}
func (*secretConversation) LoadNewer(int64)                                              {}
func (*secretConversation) Viewport(int64) (model.Viewport, bool)                        { return model.Viewport{}, false }
func (*secretConversation) SaveView(model.Viewport, []model.MessageLayout)               {}
func (*secretConversation) Layouts(int64, model.RenderEnvironment) []model.MessageLayout { return nil }
func (*secretConversation) Media(context.Context, model.Message) ([]byte, error) {
	return nil, secretchat.ErrUnsupported
}
func (s *secretConversation) SendPermissions(id int64) model.SendPermissions {
	return model.SendPermissions{Unavailable: id != s.id, Default: model.SendAll &^ model.SendText}
}
func (s *secretConversation) Send(ctx context.Context, id int64, m model.OutgoingMessage) error {
	if id != s.id || model.SecretChatID(id) == 0 || strings.TrimSpace(m.Text) == "" || len(m.Entities) != 0 || m.Item != nil || m.Path != "" || m.Files != nil || m.Inline != nil || m.Voice != nil || m.Round != nil || m.Story != nil || len(m.Tasks) != 0 {
		return secretchat.ErrOperation
	}
	if enabled, online, _ := s.store.SecretStatus(); !enabled || !online {
		return secretchat.ErrOperation
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	messages, err := s.store.SecretMessages(ctx, id, secretchat.Operation{Kind: secretchat.SendText, Text: m.Text, ReplyTo: int(m.ReplyTo)})
	// After local commit the outbox owns the message. Retry its stored
	// packet via the message menu, never submit the same text a second time.
	if err != nil && len(messages) == 0 {
		return secretchat.ErrOperation
	}
	return nil
}

func (p *secretPage) inChat() bool { return p.screen == "chat" && p.state.Ready }

func (p *secretPage) closeHistory() {
	if page := p.page; page != nil {
		p.page = nil
		page.Close()
	}
	if p.data != nil {
		p.data.history = model.History{}
		p.data = nil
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
	return a.info != nil && a.info.visible || a.viewer != nil && a.viewer.open || p.page != nil && (p.page.messageMenu.open || p.page.chatMenu.open || p.page.composer.fieldMenu.open)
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

func (p *secretPage) messageAction(action menuAction, id model.MessageID) {
	for _, m := range p.messages {
		if model.MessageID(m.LocalID) != id {
			continue
		}
		switch action {
		case actionDelete:
			p.selected = m.RandomID
			p.screen = "delete"
		case actionRetryOutgoing:
			p.begin(secretchat.Retry, secretchat.Operation{})
		}
		return
	}
}

func (p *secretPage) prepare(a *App, gtx layout.Context, l localization.Catalog) {
	p.expire(gtx)
	if p.page == nil {
		p.data = &secretConversation{store: p.store, id: p.chat.ID}
		h := newChatPage(p.data, p.invalidate)
		h.secret = p
		h.images = &a.images
		h.kind = model.KindSecret
		h.setTouch(&a.touch)
		if main := a.history; main != nil {
			h.classic, h.blur, h.overlays = main.classic, main.blur, main.overlays
			h.shortcuts, h.composer.shortcuts, h.composer.input = main.shortcuts, main.composer.shortcuts, main.composer.input
			h.frozen = main.frozen
		}
		p.page = h
		p.refresh = true
	}
	s := p.data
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
	for _, v := range p.messages {
		visible[v.LocalID] = true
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
		}
		if !v.Outgoing && !v.Read && v.TTL > 0 {
			m.Text = l.T("secret_chat.hidden")
		}
		if v.Outgoing && v.Read {
			s.readOutbox = max(s.readOutbox, id)
		}
		if v.Outgoing && v.Date == 0 {
			m.Date = gtx.Now
			m.Sending = true
			m.SendError = l.T("secret_chat.pending")
		}
		if v.Delivered && v.Outgoing && !v.Read {
			m.LocalStatus = l.T("secret_chat.delivered")
		}
		if v.TTL > 0 {
			if m.LocalStatus != "" {
				m.LocalStatus += " · "
			}
			m.LocalStatus += secretDuration(l, v.TTL)
		}
		// Appending or acknowledging one message should not invalidate the
		// layout and text shaping of the entire conversation.
		if i < len(s.history.Messages) {
			old := s.history.Messages[i]
			if old.Key == m.Key && old.ReplyToMessageID == m.ReplyToMessageID && old.Text == m.Text && old.LocalStatus == m.LocalStatus && old.SendError == m.SendError && old.Sending == m.Sending && (m.Sending || old.Date.Equal(m.Date)) {
				m.ContentRevision, m.Date = old.ContentRevision, old.Date
			}
		}
		messages[i] = m
	}
	s.history.Messages = messages
}

func (p *secretPage) layoutConversation(a *App, gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	p.prepare(a, gtx, l)
	h := p.page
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
				return dims
			}))
	}, h)
}

func (p *secretPage) notice(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	text, col := "device", sc.SurfaceVariant.OnColor
	if !p.online {
		text, col = "offline", sc.Error.Color
	} else if p.problem != "" {
		text, col = p.problem, sc.Error.Color
	}
	// The history paints only its own bounds. Extend its opaque surface
	// under the whole notice, including wrapped text and button padding.
	record := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 16, Right: 10, Top: 3, Bottom: 3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T("secret_chat."+text), token.TypestyleBodySmall, col, 0)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !p.online {
					return layout.Dimensions{}
				}
				if p.problem == "failed" {
					return textButton(gtx, &p.again, l.T("composer.retry"))
				}
				if p.chat.Unread > 0 {
					return textButton(gtx, &p.read, l.T("secret_chat.read"))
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
	for i := max(pos.First, 0); i < min(pos.First+pos.Count, len(p.messages)); i++ {
		m := p.messages[i]
		if !m.Outgoing && !m.Read {
			p.readThrough = max(p.readThrough, m.Date)
		}
	}
	if p.readThrough > 0 && previous != p.readThrough {
		gtx.Execute(op.InvalidateCmd{})
	}
}
